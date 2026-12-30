package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/gray0128/memctl/internal/app"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/hookio"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/vault"
)

// DefaultEntryPoint is the file memory_read returns when no path is given.
const DefaultEntryPoint = vault.EntryPointName

// DefaultMCPEntriesLimit is the default page size for memory_entries when the
// caller omits limit (or passes 0).
const DefaultMCPEntriesLimit = 15

// Service is the application surface the tools need. *app.App implements it.
type Service interface {
	ReadFile(ctx context.Context, relPath string) (vault.FileRead, error)
	Apply(ctx context.Context, req app.MutationRequest) (app.MutationResult, error)
	AppendEntry(ctx context.Context, req app.AppendEntryRequest) (app.AppendEntryResult, error)
	ReplaceEntry(ctx context.Context, req app.ReplaceEntryRequest) (app.ReplaceEntryResult, error)
	RemoveEntry(ctx context.Context, req app.RemoveEntryRequest) (app.MutationResult, error)
	// ListEntries backs memory_entries. It is the same read-only query the Web
	// UI uses, so the tool cannot widen the repository boundary.
	ListEntries(ctx context.Context, query app.EntryQuery) (app.EntryPage, error)
	// DreamPrepareLocal and DreamProposeLocal back the local interactive
	// Dreaming tools. Apply is deliberately absent: the MCP channel cannot tell
	// a reviewed proposal from an agent deciding on its own.
	// See docs/12-session-corpus-dreaming.md section 3.2 rule 5.
	DreamPrepareLocal(ctx context.Context, req dream.PrepareRequest) (dream.DreamPrepareBundle, error)
	DreamProposeLocal(ctx context.Context, input dream.DreamProposeInput) (dream.ProposeResult, error)
}

// writeBudget bounds how long a busy repository lock may be retried. A model
// tool call should fail with BUSY rather than hold the session open.
const writeAttempts = 2

// Session carries the identity recorded on every write.
type Session struct {
	Agent         string
	SessionID     string
	SessionOrigin string
	Device        string
}

// Server holds the tool definitions and the application service.
type Server struct {
	service Service
	session Session
}

// NewServer builds a server over one application service.
func NewServer(service Service, session Session) *Server {
	return &Server{service: service, session: session}
}

// readOnlyAnnotations is the declaration for a tool that changes nothing in the
// repository. It is built per tool so no two tools share a mutable value.
func readOnlyAnnotations() *ToolAnnotations {
	return &ToolAnnotations{
		ReadOnlyHint:    boolHint(true),
		DestructiveHint: boolHint(false),
	}
}

// Tools returns the tool list in a stable order. The two pure reads declare
// readOnlyHint so a host that trusts tool annotations stops asking before every
// call; the other three can change the repository, the prepare snapshot or a
// proposal, so they stay unannotated. See docs/16-mcp-tool-annotations.md.
func (s *Server) Tools() []Tool {
	return []Tool{
		{
			Name:        "memory_read",
			Description: "Read one file from the shared memory repository and return its content and 1-hop relatedFiles graph hints. By default (includeRaw: false), Markdown files filter trailing provenance/audit metadata (source, added, verified, anchors, default kind/status) while preserving until, kind: event, status: hypothesis, project tags, custom keys and fenced code blocks, and the JSON response returns content (with metadataFiltered) while omitting fileRevision so filtered text cannot overwrite disk metadata. Pass includeRaw: true (without heading/startLine/endLine) to obtain lossless rawContent and fileRevision required before whole-file memory_write; daily single-entry additions via memory_append do not need a prior read. Optionally read a partial slice by heading or 1-based startLine/endLine (returns partial: true, startLine, endLine, totalLines). The default file is MEMORY.md.",
			Annotations: readOnlyAnnotations(),
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Repository-relative path, for example MEMORY.md or notes/topic.md.",
					},
					"heading": map[string]any{
						"type":        "string",
						"description": "Optional Markdown heading to read only that section (cannot be combined with startLine/endLine). Do not pass this before memory_write.",
					},
					"startLine": map[string]any{
						"type":        "integer",
						"description": "Optional 1-based inclusive start line (cannot be combined with heading). Do not pass this before memory_write.",
					},
					"endLine": map[string]any{
						"type":        "integer",
						"description": "Optional 1-based inclusive end line (cannot be combined with heading). Do not pass this before memory_write.",
					},
					"includeRaw": map[string]any{
						"type":        "boolean",
						"description": "When true, return lossless rawContent and fileRevision baseline (required without heading/startLine/endLine before whole-file memory_write). Defaults to false (filters trailing provenance/audit metadata on Markdown files and omits fileRevision).",
					},
					"sid": map[string]any{
						"type":        "string",
						"description": "Session id of the calling agent session, copied from the source tag the host injected. Used for telemetry attribution only when the server started without --sid.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "memory_entries",
			Description: "List or search memory entries without reading whole files. When q is set, entries are tokenized in memory and ranked by multi-field weighted BM25 (FilePath, Heading, FactText, DetailLines) and recency, returning 1-hop relatedFiles graph hints and optional recent (<= 14d) session transcriptHits. By default (includeRaw: false), returns a compact metadata-filtered projection (metadataFiltered: true) omitting rawLine, metadata, sources, addedDate, verifiedDate, anchors and default kind/status while keeping factText, detailLines, until, kind: event and status: hypothesis; pass includeRaw: true for lossless entries. Use this to find where a fact lives before calling memory_read. Read-only; it never writes.",
			Annotations: readOnlyAnnotations(),
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"q": map[string]any{
						"type":        "string",
						"description": "Search query ranked by multi-field tokenized BM25 and recency.",
					},
					"file": map[string]any{
						"type":        "string",
						"description": "Only entries of this repository-relative file.",
					},
					"project": map[string]any{
						"type":        "string",
						"description": "Only entries belonging to this project (matches notes/<name>.md, notes/<name>-*.md, [project: <name>] in MEMORY.md ## Index, or cold archives linked from project notes / named archive-<name>[-p<N>].md).",
					},
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"all", "active", "archive"},
						"description": "Retrieval tier filter: all (default, applies tier multipliers), active (excludes cold archives), or archive (cold archives only).",
					},
					"includeTranscripts": map[string]any{
						"type":        "boolean",
						"description": "When true and q is non-empty, also search recent (<= 14d) local SessionDigests and return bounded transcriptHits.",
					},
					"agent": map[string]any{
						"type":        "string",
						"description": "Only entries whose source records this agent name.",
					},
					"device": map[string]any{
						"type":        "string",
						"description": "Only entries whose source records this device label.",
					},
					"from": map[string]any{
						"type":        "string",
						"description": "Earliest added date (YYYY-MM-DD, inclusive).",
					},
					"to": map[string]any{
						"type":        "string",
						"description": "Latest added date (YYYY-MM-DD, inclusive).",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Page size, 1-200. Defaults to 15.",
					},
					"offset": map[string]any{
						"type":        "integer",
						"description": "Number of matching entries to skip.",
					},
					"includeRaw": map[string]any{
						"type":        "boolean",
						"description": "When true, return full lossless entries including rawLine, metadata, sources, addedDate, verifiedDate, anchors and default kind/status. Defaults to false (compact metadata-filtered projection).",
					},
					"sid": map[string]any{
						"type":        "string",
						"description": "Session id of the calling agent session, copied from the source tag the host injected. Used for telemetry attribution only when the server started without --sid.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "memory_dream_prepare",
			Description: "Sweep the local session stores, fix a clean baseline and return the memory files, the static diagnosis, the unconsumed SessionDigest list (with bounded toolOutcomes evidence) and up to 20 relatedExistingEntries the current agent organizes from. Follow rules.tasks: distil new memories, and check relatedExistingEntries against the sessions' troubleshooting path and toolOutcomes, correcting a wrong or outdated entry with replace_entry or delete_entry. Requires neither a remote nor the Actions workflow. Run it before memory_dream_propose; session indices from this bundle are the only valid citations.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project": map[string]any{
						"type":        "string",
						"description": "Only this project: a cwdBase name or a full cwdKey. Omit to rank the current project first.",
					},
					"maxBytes": map[string]any{
						"type":        "integer",
						"description": "Total digest budget in bytes, at most 98304. Defaults to 98304.",
					},
					"includeAllFiles": map[string]any{
						"type":        "boolean",
						"description": "When true, return full content for every memory file instead of summarizing non-project topic files.",
					},
					"sid": map[string]any{
						"type":        "string",
						"description": "Session id of the calling agent session, copied from the source tag the host injected. Used to refresh that session's digest before the sweep only when the server started without --sid; a stdio MCP server cannot observe the session otherwise.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "memory_dream_propose",
			Description: "Validate the current agent's structured organization and persist a ready local-agent DreamProposal. Prefer operations[]: append_entry, replace_entry, delete_entry and archive_entries name what changes and which sessionIndices prove it, and memctl assembles the authoritative [source: ...; added: ...] suffix, edits the target files without touching other bytes, links a new active topic file under MEMORY.md ## Index itself, and maintains 1-way archive links from active source files on archive_entries (without adding archives to MEMORY.md ## Index). operations[] cannot be combined with files[] or newMemories[] (INVALID_ARGUMENT). The whole-file channel stays available: every newMemories[] candidate cites integer sessionIndices and its assembled line must appear verbatim in files[], and there memctl never adds index links. Both channels refuse a target whose parent directory does not exist (NOT_FOUND), an expired entry removed or replaced inside its 30-day hidden period (DELETION_DEFERRED) and any newly introduced dangling link or unreachable file (UNSUPPORTED). It never writes the memory repository: review the diff and apply through memctl dream --apply or the Web UI.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"bundleId": map[string]any{
						"type":        "string",
						"description": "bundleId from memory_dream_prepare. When supplied, binds sessionIndices to that exact prepare snapshot.",
					},
					"baseHead": map[string]any{
						"type":        "string",
						"description": "baseHead from memory_dream_prepare.",
					},
					"baseRevision": map[string]any{
						"type":        "string",
						"description": "baseRevision from memory_dream_prepare.",
					},
					"newMemories": map[string]any{
						"type":        "array",
						"description": "Whole-file channel: new memory candidates, at most 30. A candidate is a source binding, not file content. Omit when using operations[].",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"kind": map[string]any{
									"type":        "string",
									"description": "state, event or time_limited.",
								},
								"targetPath": map[string]any{
									"type":        "string",
									"description": "Repository-relative file that must contain the assembled line.",
								},
								"fact": map[string]any{
									"type":        "string",
									"description": "One line, without a leading bullet or metadata suffix.",
								},
								"sessionIndices": map[string]any{
									"type":        "array",
									"description": "Indices into the prepare bundle sessions.",
									"items":       map[string]any{"type": "integer"},
								},
								"until": map[string]any{
									"type":        "string",
									"description": "For time_limited only: YYYY-MM-DD, not earlier than the cited sessions.",
								},
								"rationale": map[string]any{
									"type":        "string",
									"description": "Short reason for the extraction.",
								},
							},
							"required":             []string{"kind", "targetPath", "fact", "sessionIndices", "rationale"},
							"additionalProperties": false,
						},
					},
					"files": map[string]any{
						"type":        "array",
						"description": "Whole-file channel: the complete target files. Omit when using operations[].",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"path": map[string]any{
									"type":        "string",
									"description": "Repository-relative path.",
								},
								"action": map[string]any{
									"type":        "string",
									"enum":        []string{"create", "update", "delete"},
									"description": "create or update carries the full new content.",
								},
								"content": map[string]any{
									"type":        "string",
									"description": "Full new file text; ignored for delete.",
								},
							},
							"required":             []string{"path", "action"},
							"additionalProperties": false,
						},
					},
					"operations": map[string]any{
						"type":        "array",
						"description": "Structured changes, at most 30, applied by memctl to the prepare baseline. Cannot be combined with files[] or newMemories[]. replace_entry targets one baseline entry by targetEntryId/targetRawLine or consolidates one or more entries across files by targetEntryIds; delete_entry targets one baseline entry by targetEntryId or targetRawLine.",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"op": map[string]any{
									"type":        "string",
									"enum":        []string{"append_entry", "replace_entry", "delete_entry", "archive_entries"},
									"description": "append_entry adds one entry; replace_entry rewrites or consolidates one or more entries; delete_entry removes one entry; archive_entries moves baseline entries verbatim to an archive note without adding it to MEMORY.md ## Index.",
								},
								"path": map[string]any{
									"type":        "string",
									"description": "Repository-relative Markdown file. append_entry (and cross-file replace_entry via targetEntryIds when no target is in path) may name a new file whose parent directory exists. archive_entries requires a valid archive path (notes/archive-<slug>.md or notes/daily-work-log-YYYY-wNN.md).",
								},
								"heading": map[string]any{
									"type":        "string",
									"description": "append_entry, archive_entries (and cross-file replace_entry appending to path): section heading to append under; a missing section is created at the end of the file.",
								},
								"fact": map[string]any{
									"type":        "string",
									"description": "append_entry and replace_entry: one line, without a leading bullet or any [source:]/[added:] metadata.",
								},
								"detailLines": map[string]any{
									"type":        "array",
									"description": "append_entry and replace_entry: optional indented detail lines (up to 20 lines, 2048 bytes total). On replace_entry, omitting/null preserves the primary target's existing detail lines, [] clears them, and a non-empty list replaces them.",
									"items":       map[string]any{"type": "string"},
								},
								"until": map[string]any{
									"type":        "string",
									"description": "Optional YYYY-MM-DD expiry, not earlier than the cited sessions or baseline added dates.",
								},
								"kind": map[string]any{
									"type":        "string",
									"enum":        []string{"state", "event", "procedural"},
									"description": "append_entry and replace_entry: optional lifecycle kind written as `kind: <kind>`. Use state for evolving drafts, current architecture or active constraints (rewritten in place); use event strictly for sealed releases, merges or incident milestones (recommended <= 600 B; protected by EVENT_PROTECTED). replace_entry keeps the primary target's kind when omitted.",
								},
								"status": map[string]any{
									"type":        "string",
									"enum":        []string{"verified", "hypothesis"},
									"description": "append_entry and replace_entry: optional verification status written as `status: <status>`; use hypothesis for an unconfirmed conclusion and replace it with verified once a session proves it. replace_entry keeps the primary target's status when omitted.",
								},
								"indexSummary": map[string]any{
									"type":        "string",
									"description": "append_entry (and cross-file replace_entry appending to a new file): summary written after the MEMORY.md index link when memctl adds one.",
								},
								"targetEntryId": map[string]any{
									"type":        "string",
									"description": "replace_entry and delete_entry: single entry id from relatedExistingEntries or entries[].id.",
								},
								"targetEntryIds": map[string]any{
									"type":        "array",
									"description": "replace_entry and archive_entries only: one or more baseline entry ids (resolved across baseline Markdown files, preferring path) to consolidate, rewrite, or archive verbatim (max 200 archived entries per proposal). Cannot be combined with targetEntryId or targetRawLine.",
									"items":       map[string]any{"type": "string"},
								},
								"targetRawLine": map[string]any{
									"type":        "string",
									"description": "replace_entry and delete_entry: the exact entry line of the baseline file.",
								},
								"reason": map[string]any{
									"type":        "string",
									"description": "delete_entry: short reason for the removal.",
								},
								"sessionIndices": map[string]any{
									"type":        "array",
									"description": "Indices into the prepare bundle sessions. Required for append_entry; optional for replace_entry (when omitted, sources and added date are inherited from the resolved baseline targets) and delete_entry.",
									"items":       map[string]any{"type": "integer"},
								},
								"anchors": map[string]any{
									"type":        "array",
									"description": "append_entry and replace_entry: optional workspace-relative code anchors (<relPath>[#<symbol>][@<commit>]). On replace_entry, omitting preserves baseline anchors, [] clears them, and a non-empty list replaces them.",
									"items":       map[string]any{"type": "string"},
								},
								"verified": map[string]any{
									"type":        "boolean",
									"description": "replace_entry only: when true, preserves the baseline added date and stamps `verified: YYYY-MM-DD` from the cited session date or today.",
								},
								"reclassifyEventReason": map[string]any{
									"type":        "string",
									"description": "replace_entry only: non-empty single-line reason exempting EVENT_PROTECTED when reclassifying a misclassified kind: event entry to state/procedural (or consolidating >= 2 kind: event entries into one event <= 600 B). Recorded as an [EVENT_RECLASSIFY] warning and bound into patchHash for manual apply review.",
								},
								"userExplicitDirective": map[string]any{
									"type":        "boolean",
									"description": "replace_entry only: when true, confirms the user explicitly directed promoting a status: hypothesis entry to status: verified without requiring 2 distinct sessions/dates.",
								},
							},
							"required":             []string{"op", "path"},
							"additionalProperties": false,
						},
					},
					"reviewedSessionIndices": map[string]any{
						"type":        "array",
						"description": "Indices into the prepare bundle sessions that were reviewed and confirmed to have no durable memories to extract; marks them consumed on apply (can be combined with operations[]/files[] or submitted alone as a review-only proposal).",
						"items":       map[string]any{"type": "integer"},
					},
					"warnings": map[string]any{
						"type":        "array",
						"description": "Human-readable review notes carried onto the proposal.",
						"items":       map[string]any{"type": "string"},
					},
				},
				"required":             []string{"baseHead", "baseRevision"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "memory_write",
			Description: "Write one full file to the shared memory repository through the managed transaction. Prefer memory_append for daily single-entry additions (and memory_replace/memory_delete for single-entry edits) so you do not need to read or supply a fileRevision baseline; use memory_write only when rewriting, reordering or deleting existing lines. Always pass a fileRevision from a full memory_read with includeRaw: true (no heading/startLine/endLine slice; default memory_read filters metadata and omits fileRevision); use absent to create a new file. A stale base is rejected instead of overwriting another update. Indented lines directly under a bullet belong to that entry, so keep them with it. Use kind: state for evolving drafts, current architecture or active constraints (rewritten in place); reserve kind: event strictly for sealed releases, merges or incident milestones (recommended <= 600 B). Deleting an entry marked kind: event or changing its fact text or added date is refused with EVENT_PROTECTED; moving it unchanged to another file is allowed.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Repository-relative path of the file to write.",
					},
					"base": map[string]any{
						"type":        "string",
						"description": "fileRevision from memory_read with includeRaw: true (full file), or absent when creating a new file.",
					},
					"content": map[string]any{
						"type":        "string",
						"description": "Complete new file text. One bullet per entry, metadata at the end.",
					},
					"sid": map[string]any{
						"type":        "string",
						"description": "Session id of the calling agent session, copied from the source tag the host injected. Recorded as the commit session only when the server started without --sid; a stdio MCP server cannot observe the session otherwise.",
					},
				},
				"required":             []string{"path", "base", "content"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "memory_append",
			Description: "Append one single-line memory entry (plus optional indented detailLines) to a Markdown file in the shared memory repository under the exclusive write lock, without requiring a prior memory_read or fileRevision baseline. memctl assembles the trailing [source: ...; added: ...] metadata on the server and, when path is an active non-MEMORY.md file (cold archive paths such as notes/archive-*.md or notes/daily-work-log-YYYY-wNN.md skip root index linking), idempotently adds a [[link]] under ## Index in MEMORY.md in the same transaction. Returns optional warnings and same-file conflictCandidates.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Repository-relative Markdown path, for example MEMORY.md or notes/topic.md. The parent directory must already exist.",
					},
					"fact": map[string]any{
						"type":        "string",
						"description": "Single-line fact text, without a leading bullet or trailing [source: ...; added: ...] metadata. Soft warning above 600 B; hard limit 1200 B (600 B for kind: event).",
					},
					"detailLines": map[string]any{
						"type":        "array",
						"description": "Optional indented detail lines appended directly under the entry (up to 20 lines, 2048 B total).",
						"items":       map[string]any{"type": "string"},
					},
					"heading": map[string]any{
						"type":        "string",
						"description": "Optional Markdown section heading (for example Decisions or ## Decisions). Inserts at the end of the matching section or creates a new section at the end of the file.",
					},
					"until": map[string]any{
						"type":        "string",
						"description": "Optional expiration date (YYYY-MM-DD) for a time-limited entry.",
					},
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"state", "event", "procedural"},
						"description": "Optional lifecycle kind written as `kind: <kind>`: state for evolving drafts, current architecture, preferences or active constraints (rewritten in place when changed); event strictly for sealed releases, merges or incident milestones (<= 600 B; later deletes and rewrites are refused with EVENT_PROTECTED); procedural for a verified recipe.",
					},
					"status": map[string]any{
						"type":        "string",
						"enum":        []string{"verified", "hypothesis"},
						"description": "Optional verification status written as `status: <status>`; use hypothesis for a conclusion that is not proven yet so doctor and dream prepare remind later sessions to verify or remove it.",
					},
					"anchors": map[string]any{
						"type":        "array",
						"description": "Optional workspace-relative code anchors (<relPath>[#<symbol>][@<commit>]) written as `anchors: ...` for drift checking.",
						"items":       map[string]any{"type": "string"},
					},
					"indexSummary": map[string]any{
						"type":        "string",
						"description": "Optional one-line summary appended as '— <indexSummary>' when adding a new [[link]] to MEMORY.md ## Index.",
					},
					"project": map[string]any{
						"type":        "string",
						"description": "Optional project name written as `[project: <name>]` in MEMORY.md ## Index (also tags an existing bare index line idempotently).",
					},
					"sid": map[string]any{
						"type":        "string",
						"description": "Session id of the calling agent session, copied from the source tag the host injected. Recorded as the commit session only when the server started without --sid; a stdio MCP server cannot observe the session otherwise.",
					},
				},
				"required":             []string{"path", "fact"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "memory_replace",
			Description: "Replace one existing memory entry in place under the exclusive write lock, locating it by entryId or unique targetRawLine. Preserves the original added date and custom metadata keys, deduplicate-appends the current session source URI, and returns optional warnings and same-file conflictCandidates. Refuses baseline kind: event entries (EVENT_PROTECTED) and expired entries inside their 30-day hidden period (DELETION_DEFERRED).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Repository-relative Markdown path.",
					},
					"entryId": map[string]any{
						"type":        "string",
						"description": "Content-stable entry id to replace (exactly one of entryId or targetRawLine is required).",
					},
					"targetRawLine": map[string]any{
						"type":        "string",
						"description": "Exact baseline bullet line to replace (exactly one of entryId or targetRawLine is required).",
					},
					"fact": map[string]any{
						"type":        "string",
						"description": "Replacement single-line fact text, without a leading bullet or hand-written [source: ...; added: ...] metadata.",
					},
					"detailLines": map[string]any{
						"type":        "array",
						"description": "Optional indented detail lines (omit to keep existing, pass [] to clear, or pass a non-empty array to replace).",
						"items":       map[string]any{"type": "string"},
					},
					"until": map[string]any{
						"type":        "string",
						"description": "Optional expiration date (YYYY-MM-DD; omit to keep existing, pass empty string to clear).",
					},
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"state", "procedural", "event"},
						"description": "Optional lifecycle kind override. Baseline kind: event entries remain EVENT_PROTECTED.",
					},
					"status": map[string]any{
						"type":        "string",
						"enum":        []string{"verified", "hypothesis"},
						"description": "Optional verification status override.",
					},
					"anchors": map[string]any{
						"type":        "array",
						"description": "Optional code anchors (omit to keep existing, pass [] to clear, or pass a non-empty array to replace).",
						"items":       map[string]any{"type": "string"},
					},
					"verified": map[string]any{
						"type":        "boolean",
						"description": "When true, stamps verified: <today> while preserving the original added date.",
					},
					"base": map[string]any{
						"type":        "string",
						"description": "Optional fileRevision precondition (returns REVISION_MISMATCH if stale).",
					},
					"sid": map[string]any{
						"type":        "string",
						"description": "Session id of the calling agent session, copied from the source tag the host injected.",
					},
				},
				"required":             []string{"path", "fact"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "memory_delete",
			Description: "Delete one existing memory entry and all of its detailLines under the exclusive write lock, locating it by entryId or unique targetRawLine. Enforces the 30-day hidden period (DELETION_DEFERRED) and protects kind: event entries (EVENT_PROTECTED). forceDeleteEvent is never exposed over MCP.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Repository-relative Markdown path.",
					},
					"entryId": map[string]any{
						"type":        "string",
						"description": "Content-stable entry id to delete (exactly one of entryId or targetRawLine is required).",
					},
					"targetRawLine": map[string]any{
						"type":        "string",
						"description": "Exact baseline bullet line to delete (exactly one of entryId or targetRawLine is required).",
					},
					"reason": map[string]any{
						"type":        "string",
						"description": "Optional single-line deletion reason recorded in the commit Reason trailer.",
					},
					"base": map[string]any{
						"type":        "string",
						"description": "Optional fileRevision precondition (returns REVISION_MISMATCH if stale).",
					},
					"sid": map[string]any{
						"type":        "string",
						"description": "Session id of the calling agent session, copied from the source tag the host injected.",
					},
				},
				"required":             []string{"path"},
				"additionalProperties": false,
			},
		},
	}
}

// readArgs is the memory_read argument object.
type readArgs struct {
	Path       string `json:"path"`
	Heading    string `json:"heading"`
	StartLine  *int   `json:"startLine"`
	EndLine    *int   `json:"endLine"`
	IncludeRaw bool   `json:"includeRaw"`
	SID        string `json:"sid"`
}

// entriesArgs is the memory_entries argument object.
type entriesArgs struct {
	Q                  string `json:"q"`
	File               string `json:"file"`
	Project            string `json:"project"`
	Scope              string `json:"scope"`
	IncludeTranscripts bool   `json:"includeTranscripts"`
	Agent              string `json:"agent"`
	Device             string `json:"device"`
	From               string `json:"from"`
	To                 string `json:"to"`
	Limit              int    `json:"limit"`
	Offset             int    `json:"offset"`
	IncludeRaw         bool   `json:"includeRaw"`
	SID                string `json:"sid"`
}

// writeArgs is the memory_write argument object.
type writeArgs struct {
	Path    string `json:"path"`
	Base    string `json:"base"`
	Content string `json:"content"`
	SID     string `json:"sid"`
}

// appendArgs is the memory_append argument object.
type appendArgs struct {
	Path         string   `json:"path"`
	Fact         string   `json:"fact"`
	DetailLines  []string `json:"detailLines"`
	Heading      string   `json:"heading"`
	Until        string   `json:"until"`
	Kind         string   `json:"kind"`
	Status       string   `json:"status"`
	Anchors      []string `json:"anchors"`
	IndexSummary string   `json:"indexSummary"`
	Project      string   `json:"project"`
	SID          string   `json:"sid"`
}

// replaceArgs is the memory_replace argument object.
type replaceArgs struct {
	Path          string    `json:"path"`
	EntryID       string    `json:"entryId"`
	TargetRawLine string    `json:"targetRawLine"`
	Fact          string    `json:"fact"`
	DetailLines   *[]string `json:"detailLines"`
	Until         *string   `json:"until"`
	Kind          string    `json:"kind"`
	Status        string    `json:"status"`
	Anchors       *[]string `json:"anchors"`
	Verified      bool      `json:"verified"`
	Base          string    `json:"base"`
	SID           string    `json:"sid"`
}

// deleteArgs is the memory_delete argument object.
type deleteArgs struct {
	Path          string `json:"path"`
	EntryID       string `json:"entryId"`
	TargetRawLine string `json:"targetRawLine"`
	Reason        string `json:"reason"`
	Base          string `json:"base"`
	SID           string `json:"sid"`
}

// maxSessionArgumentBytes bounds a per-call session id. Every documented host
// session id is far shorter; the bound only keeps a caller from writing an
// arbitrarily large trailer into the commit message.
const maxSessionArgumentBytes = 200

// sessionFor returns the provenance session id of one write. A session fixed at
// startup wins because the host configured it for the whole server; only a
// server started without one — the DSH profile — accepts the id the model read
// from the injected source tag. The value is rejected rather than sanitized: a
// silent rewrite would record an identity the caller did not supply.
func (s *Server) sessionFor(candidate string) (string, error) {
	sid, _, err := s.sessionForWithOrigin(candidate)
	return sid, err
}

// sessionForWithOrigin resolves both the session id and its Session-Origin
// trailer label ("host-flag", "env", or "model").
func (s *Server) sessionForWithOrigin(candidate string) (string, string, error) {
	if s.session.SessionID != "" {
		origin := s.session.SessionOrigin
		if origin == "" {
			origin = hookio.SessionOriginHostFlag
		}
		return s.session.SessionID, origin, nil
	}
	sid := hookio.NormalizeSID(candidate, s.session.Agent)
	if sid == "" {
		return "", "", nil
	}
	if len(sid) > maxSessionArgumentBytes {
		return "", "", memerr.New(memerr.InvalidArgument,
			"sid exceeds %d bytes", maxSessionArgumentBytes)
	}
	for _, r := range sid {
		if r < 0x20 || r == 0x7f {
			return "", "", memerr.New(memerr.InvalidArgument, "sid contains a control character")
		}
	}
	return sid, hookio.SessionOriginModel, nil
}

// CallTool dispatches one tool call. A contract failure becomes an
// isError result so the model can read the code; only an unknown tool name
// is a protocol error.
func (s *Server) CallTool(ctx context.Context, name string, params json.RawMessage) (CallToolResult, *JSONRPCError) {
	switch name {
	case "memory_read":
		return s.memoryRead(ctx, params)
	case "memory_entries":
		return s.memoryEntries(ctx, params)
	case "memory_write":
		return s.memoryWrite(ctx, params)
	case "memory_append":
		return s.memoryAppend(ctx, params)
	case "memory_replace":
		return s.memoryReplace(ctx, params)
	case "memory_delete":
		return s.memoryDelete(ctx, params)
	case "memory_dream_prepare":
		return s.dreamPrepare(ctx, params)
	case "memory_dream_propose":
		return s.dreamPropose(ctx, params)
	default:
		return CallToolResult{}, &JSONRPCError{
			Code:    codeInvalidParams,
			Message: "unknown tool " + name,
		}
	}
}

// memoryRead reads one file (or an optional heading / line-range slice) and
// returns the same baseline fields as `read --json`.
func (s *Server) memoryRead(ctx context.Context, params json.RawMessage) (CallToolResult, *JSONRPCError) {
	var args readArgs
	if len(params) > 0 {
		if err := json.Unmarshal(params, &args); err != nil {
			return CallToolResult{}, &JSONRPCError{Code: codeInvalidParams, Message: "invalid arguments: " + err.Error()}
		}
	}
	heading := strings.TrimSpace(args.Heading)
	hasLineRange := args.StartLine != nil || args.EndLine != nil
	if heading != "" && hasLineRange {
		return textResult("INVALID_ARGUMENT: heading cannot be combined with startLine or endLine", true), nil
	}
	if args.StartLine != nil && *args.StartLine < 1 {
		return textResult("INVALID_ARGUMENT: startLine must be >= 1", true), nil
	}
	if args.EndLine != nil && *args.EndLine < 1 {
		return textResult("INVALID_ARGUMENT: endLine must be >= 1", true), nil
	}
	if args.StartLine != nil && args.EndLine != nil && *args.StartLine > *args.EndLine {
		return textResult("INVALID_ARGUMENT: startLine must not exceed endLine", true), nil
	}
	telemetrySID, err := s.sessionFor(args.SID)
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	path := args.Path
	if path == "" {
		path = DefaultEntryPoint
	}

	ctx = app.WithTelemetryContext(ctx, "mcp", telemetrySID)
	file, err := s.service.ReadFile(ctx, path)
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	if heading == "" && !hasLineRange {
		if !args.IncludeRaw {
			isMarkdown := vault.IsMarkdownPath(file.RelPath)
			content := file.RawContent
			if isMarkdown {
				content = vault.StripFileInjectionMetadata(content, false)
			}
			payload := struct {
				FilePath         string              `json:"filePath"`
				Content          string              `json:"content"`
				MetadataFiltered bool                `json:"metadataFiltered"`
				HiddenExpired    int                 `json:"hiddenExpired,omitempty"`
				RelatedFiles     []vault.RelatedFile `json:"relatedFiles,omitempty"`
			}{
				FilePath:         file.RelPath,
				Content:          content,
				MetadataFiltered: isMarkdown,
				HiddenExpired:    file.HiddenExpired,
				RelatedFiles:     file.RelatedFiles,
			}
			encoded, err := json.Marshal(payload)
			if err != nil {
				return textResult(errorText(err), true), nil
			}
			return textResult(string(encoded), false), nil
		}
		payload := struct {
			FilePath      string              `json:"filePath"`
			FileRevision  string              `json:"fileRevision"`
			RawContent    string              `json:"rawContent"`
			HiddenExpired int                 `json:"hiddenExpired,omitempty"`
			RelatedFiles  []vault.RelatedFile `json:"relatedFiles,omitempty"`
		}{
			FilePath:      file.RelPath,
			FileRevision:  file.FileRevision,
			RawContent:    file.RawContent,
			HiddenExpired: file.HiddenExpired,
			RelatedFiles:  file.RelatedFiles,
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return textResult(errorText(err), true), nil
		}
		return textResult(string(encoded), false), nil
	}

	sliced, startLine, endLine, totalLines, found := sliceFileContent(file.RawContent, heading, args.StartLine, args.EndLine)
	if heading != "" && !found {
		return textResult(fmt.Sprintf("NOT_FOUND: heading %q not found in %s", heading, file.RelPath), true), nil
	}
	if !args.IncludeRaw {
		isMarkdown := vault.IsMarkdownPath(file.RelPath)
		content := sliced
		if isMarkdown && sliced != "" {
			if startLine >= 1 && endLine >= startLine && startLine <= totalLines {
				filteredFull := vault.StripFileInjectionMetadata(file.RawContent, false)
				content, _, _, _, _ = sliceFileContent(filteredFull, "", &startLine, &endLine)
			} else {
				content = vault.StripFileInjectionMetadata(sliced, false)
			}
		}
		payload := struct {
			FilePath         string              `json:"filePath"`
			Content          string              `json:"content"`
			MetadataFiltered bool                `json:"metadataFiltered"`
			HiddenExpired    int                 `json:"hiddenExpired,omitempty"`
			RelatedFiles     []vault.RelatedFile `json:"relatedFiles,omitempty"`
			Partial          bool                `json:"partial"`
			StartLine        int                 `json:"startLine"`
			EndLine          int                 `json:"endLine"`
			TotalLines       int                 `json:"totalLines"`
		}{
			FilePath:         file.RelPath,
			Content:          content,
			MetadataFiltered: isMarkdown,
			HiddenExpired:    file.HiddenExpired,
			RelatedFiles:     file.RelatedFiles,
			Partial:          true,
			StartLine:        startLine,
			EndLine:          endLine,
			TotalLines:       totalLines,
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return textResult(errorText(err), true), nil
		}
		return textResult(string(encoded), false), nil
	}
	payload := struct {
		FilePath      string              `json:"filePath"`
		FileRevision  string              `json:"fileRevision"`
		RawContent    string              `json:"rawContent"`
		HiddenExpired int                 `json:"hiddenExpired,omitempty"`
		RelatedFiles  []vault.RelatedFile `json:"relatedFiles,omitempty"`
		Partial       bool                `json:"partial"`
		StartLine     int                 `json:"startLine"`
		EndLine       int                 `json:"endLine"`
		TotalLines    int                 `json:"totalLines"`
	}{
		FilePath:      file.RelPath,
		FileRevision:  file.FileRevision,
		RawContent:    sliced,
		HiddenExpired: file.HiddenExpired,
		RelatedFiles:  file.RelatedFiles,
		Partial:       true,
		StartLine:     startLine,
		EndLine:       endLine,
		TotalLines:    totalLines,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	return textResult(string(encoded), false), nil
}

func sliceFileContent(raw, heading string, startArg, endArg *int) (content string, startLine, endLine, totalLines int, found bool) {
	var lines []string
	trailingNewline := false
	if raw != "" {
		trailingNewline = strings.HasSuffix(raw, "\n")
		trimmed := raw
		if trailingNewline {
			trimmed = raw[:len(raw)-1]
		}
		lines = strings.Split(trimmed, "\n")
	}
	totalLines = len(lines)

	if heading != "" {
		target := normalizeHeadingText(heading)
		startIdx, endIdx := -1, totalLines
		targetLevel := 0
		inFence := false
		fenceChar := byte(0)
		fenceLen := 0
		for i, line := range lines {
			if fc, fl, ok := parseFenceMarker(line); ok {
				if !inFence {
					inFence = true
					fenceChar = fc
					fenceLen = fl
				} else if fc == fenceChar && fl >= fenceLen {
					inFence = false
					fenceChar = 0
					fenceLen = 0
				}
				continue
			}
			if inFence {
				continue
			}
			level, text, isHeading := parseATXHeading(line)
			if !isHeading {
				continue
			}
			if startIdx < 0 {
				if strings.EqualFold(text, target) {
					startIdx = i
					targetLevel = level
				}
			} else if level <= targetLevel {
				endIdx = i
				break
			}
		}
		if startIdx < 0 {
			return "", 0, 0, totalLines, false
		}
		startLine = startIdx + 1
		endLine = endIdx
		part := strings.Join(lines[startIdx:endIdx], "\n")
		if part != "" && (trailingNewline || endIdx < totalLines) {
			part += "\n"
		}
		return part, startLine, endLine, totalLines, true
	}

	startLine = 1
	if startArg != nil {
		startLine = *startArg
	}
	endLine = totalLines
	if endArg != nil {
		endLine = *endArg
	}
	if endLine > totalLines {
		endLine = totalLines
	}
	if totalLines == 0 {
		return "", 0, 0, 0, true
	}
	if startLine > totalLines {
		return "", startLine, totalLines, totalLines, true
	}
	part := strings.Join(lines[startLine-1:endLine], "\n")
	if part != "" && (trailingNewline || endLine < totalLines) {
		part += "\n"
	}
	return part, startLine, endLine, totalLines, true
}

func normalizeHeadingText(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimLeft(s, "#")
	return strings.TrimSpace(s)
}

func parseATXHeading(line string) (level int, text string, ok bool) {
	trimmed := strings.TrimRight(line, "\r")
	spaces := 0
	for spaces < len(trimmed) && spaces < 3 && trimmed[spaces] == ' ' {
		spaces++
	}
	rest := trimmed[spaces:]
	for level < len(rest) && level < 6 && rest[level] == '#' {
		level++
	}
	if level == 0 || level >= len(rest) || (rest[level] != ' ' && rest[level] != '\t') {
		return 0, "", false
	}
	return level, strings.TrimSpace(rest[level:]), true
}

func parseFenceMarker(line string) (char byte, count int, ok bool) {
	trimmed := strings.TrimRight(line, "\r")
	spaces := 0
	for spaces < len(trimmed) && spaces < 3 && trimmed[spaces] == ' ' {
		spaces++
	}
	rest := trimmed[spaces:]
	if len(rest) < 3 || (rest[0] != '`' && rest[0] != '~') {
		return 0, 0, false
	}
	char = rest[0]
	for count < len(rest) && rest[count] == char {
		count++
	}
	if count < 3 {
		return 0, 0, false
	}
	return char, count, true
}

// memoryEntries lists one page of entries. By default it returns the shared
// compact metadata-filtered projection (app.CompactEntryPage); includeRaw=true
// returns the full lossless app.EntryPage shape shared with the Web UI.
func (s *Server) memoryEntries(ctx context.Context, params json.RawMessage) (CallToolResult, *JSONRPCError) {
	var args entriesArgs
	if len(params) > 0 {
		if err := json.Unmarshal(params, &args); err != nil {
			return CallToolResult{}, &JSONRPCError{Code: codeInvalidParams, Message: "invalid arguments: " + err.Error()}
		}
	}
	if args.Limit < 0 || args.Offset < 0 {
		return textResult("INVALID_ARGUMENT: limit and offset must not be negative", true), nil
	}
	telemetrySID, err := s.sessionFor(args.SID)
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	limit := args.Limit
	if limit == 0 {
		limit = DefaultMCPEntriesLimit
	}
	ctx = app.WithTelemetryContext(ctx, "mcp", telemetrySID)
	page, err := s.service.ListEntries(ctx, app.EntryQuery{
		Q:                  args.Q,
		Agent:              args.Agent,
		Device:             args.Device,
		File:               args.File,
		Project:            args.Project,
		Scope:              args.Scope,
		IncludeTranscripts: args.IncludeTranscripts,
		From:               args.From,
		To:                 args.To,
		Limit:              limit,
		Offset:             args.Offset,
	})
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	var payload any = page
	if !args.IncludeRaw {
		payload = app.ProjectCompactEntryPage(page)
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	return textResult(string(encoded), false), nil
}

// memoryWrite applies one managed write. A busy lock is retried once; every
// other failure is reported immediately with its contract code.
func (s *Server) memoryWrite(ctx context.Context, params json.RawMessage) (CallToolResult, *JSONRPCError) {
	var args writeArgs
	if err := json.Unmarshal(params, &args); err != nil {
		return CallToolResult{}, &JSONRPCError{Code: codeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}
	if args.Path == "" {
		return textResult("INVALID_ARGUMENT: path is required", true), nil
	}
	if args.Base == "" {
		return textResult("INVALID_ARGUMENT: base is required (a fileRevision from memory_read with includeRaw: true, or absent)", true), nil
	}
	sessionID, sessionOrigin, err := s.sessionForWithOrigin(args.SID)
	if err != nil {
		return textResult(errorText(err), true), nil
	}

	var result app.MutationResult
	for attempt := 1; attempt <= writeAttempts; attempt++ {
		result, err = s.service.Apply(ctx, app.MutationRequest{
			Changes: []app.FileChange{{
				Path:             args.Path,
				ExpectedRevision: args.Base,
				Action:           app.ActionPut,
				RawContent:       args.Content,
			}},
			Agent:         s.session.Agent,
			SessionID:     sessionID,
			SessionOrigin: sessionOrigin,
			Device:        s.session.Device,
		})
		if err == nil || !isBusy(err) || attempt == writeAttempts {
			break
		}
	}
	if err != nil {
		return textResult(errorText(err), true), nil
	}

	payload := struct {
		Transaction string `json:"transaction"`
		Commit      string `json:"commit"`
		Revision    string `json:"revision"`
		Sync        string `json:"sync"`
	}{
		Transaction: result.TransactionID,
		Commit:      result.Commit,
		Revision:    result.Revision,
		Sync:        result.SyncState,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	return textResult(string(encoded), false), nil
}

// memoryAppend appends one single-line entry inside the repository write lock
// without requiring a caller-supplied baseline revision, and idempotently
// maintains MEMORY.md ## Index in the same transaction.
func (s *Server) memoryAppend(ctx context.Context, params json.RawMessage) (CallToolResult, *JSONRPCError) {
	var args appendArgs
	if err := json.Unmarshal(params, &args); err != nil {
		return CallToolResult{}, &JSONRPCError{Code: codeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}
	if strings.TrimSpace(args.Path) == "" {
		return textResult("INVALID_ARGUMENT: path is required", true), nil
	}
	if strings.TrimSpace(args.Fact) == "" {
		return textResult("INVALID_ARGUMENT: fact is required", true), nil
	}
	sessionID, sessionOrigin, err := s.sessionForWithOrigin(args.SID)
	if err != nil {
		return textResult(errorText(err), true), nil
	}

	var result app.AppendEntryResult
	for attempt := 1; attempt <= writeAttempts; attempt++ {
		result, err = s.service.AppendEntry(ctx, app.AppendEntryRequest{
			FilePath:      args.Path,
			Heading:       args.Heading,
			FactText:      args.Fact,
			DetailLines:   args.DetailLines,
			Until:         args.Until,
			Kind:          args.Kind,
			Status:        args.Status,
			Anchors:       args.Anchors,
			IndexSummary:  args.IndexSummary,
			Project:       args.Project,
			Agent:         s.session.Agent,
			SessionID:     sessionID,
			SessionOrigin: sessionOrigin,
			Device:        s.session.Device,
		})
		if err == nil || !isBusy(err) || attempt == writeAttempts {
			break
		}
	}
	if err != nil {
		return textResult(errorText(err), true), nil
	}

	payload := struct {
		Transaction        string                     `json:"transaction"`
		Commit             string                     `json:"commit"`
		Revision           string                     `json:"revision"`
		Sync               string                     `json:"sync"`
		IndexUpdated       bool                       `json:"indexUpdated"`
		Entry              app.MemoryEntryDTO         `json:"entry"`
		Warnings           []string                   `json:"warnings,omitempty"`
		ConflictCandidates []app.ConflictCandidateDTO `json:"conflictCandidates,omitempty"`
	}{
		Transaction:        result.Result.TransactionID,
		Commit:             result.Result.Commit,
		Revision:           result.Result.Revision,
		Sync:               result.Result.SyncState,
		IndexUpdated:       result.IndexUpdated,
		Entry:              result.Entry,
		Warnings:           result.Warnings,
		ConflictCandidates: result.ConflictCandidates,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	return textResult(string(encoded), false), nil
}

// memoryReplace replaces one existing entry in place inside the repository
// write lock.
func (s *Server) memoryReplace(ctx context.Context, params json.RawMessage) (CallToolResult, *JSONRPCError) {
	var args replaceArgs
	dec := json.NewDecoder(strings.NewReader(string(params)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return CallToolResult{}, &JSONRPCError{Code: codeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}
	if strings.TrimSpace(args.Path) == "" {
		return textResult("INVALID_ARGUMENT: path is required", true), nil
	}
	if strings.TrimSpace(args.Fact) == "" {
		return textResult("INVALID_ARGUMENT: fact is required", true), nil
	}
	hasID := strings.TrimSpace(args.EntryID) != ""
	hasRaw := strings.TrimSpace(args.TargetRawLine) != ""
	if hasID == hasRaw {
		return textResult("INVALID_ARGUMENT: exactly one of entryId or targetRawLine is required", true), nil
	}
	sessionID, sessionOrigin, err := s.sessionForWithOrigin(args.SID)
	if err != nil {
		return textResult(errorText(err), true), nil
	}

	var result app.ReplaceEntryResult
	for attempt := 1; attempt <= writeAttempts; attempt++ {
		result, err = s.service.ReplaceEntry(ctx, app.ReplaceEntryRequest{
			FilePath:         args.Path,
			EntryID:          args.EntryID,
			TargetRawLine:    args.TargetRawLine,
			ExpectedRevision: args.Base,
			FactText:         args.Fact,
			DetailLines:      args.DetailLines,
			Until:            args.Until,
			Kind:             args.Kind,
			Status:           args.Status,
			Anchors:          args.Anchors,
			Verified:         args.Verified,
			Agent:            s.session.Agent,
			SessionID:        sessionID,
			SessionOrigin:    sessionOrigin,
			Device:           s.session.Device,
		})
		if err == nil || !isBusy(err) || attempt == writeAttempts {
			break
		}
	}
	if err != nil {
		return textResult(errorText(err), true), nil
	}

	payload := struct {
		Transaction        string                     `json:"transaction"`
		Commit             string                     `json:"commit"`
		Revision           string                     `json:"revision"`
		Sync               string                     `json:"sync"`
		Entry              app.MemoryEntryDTO         `json:"entry"`
		Warnings           []string                   `json:"warnings,omitempty"`
		ConflictCandidates []app.ConflictCandidateDTO `json:"conflictCandidates,omitempty"`
	}{
		Transaction:        result.Result.TransactionID,
		Commit:             result.Result.Commit,
		Revision:           result.Result.Revision,
		Sync:               result.Result.SyncState,
		Entry:              result.Entry,
		Warnings:           result.Warnings,
		ConflictCandidates: result.ConflictCandidates,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	return textResult(string(encoded), false), nil
}

// memoryDelete deletes one existing entry and its detailLines inside the
// repository write lock. Unknown fields (including forceDeleteEvent) are
// rejected strictly.
func (s *Server) memoryDelete(ctx context.Context, params json.RawMessage) (CallToolResult, *JSONRPCError) {
	var args deleteArgs
	dec := json.NewDecoder(strings.NewReader(string(params)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return CallToolResult{}, &JSONRPCError{Code: codeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}
	if strings.TrimSpace(args.Path) == "" {
		return textResult("INVALID_ARGUMENT: path is required", true), nil
	}
	hasID := strings.TrimSpace(args.EntryID) != ""
	hasRaw := strings.TrimSpace(args.TargetRawLine) != ""
	if hasID == hasRaw {
		return textResult("INVALID_ARGUMENT: exactly one of entryId or targetRawLine is required", true), nil
	}
	sessionID, sessionOrigin, err := s.sessionForWithOrigin(args.SID)
	if err != nil {
		return textResult(errorText(err), true), nil
	}

	var result app.MutationResult
	for attempt := 1; attempt <= writeAttempts; attempt++ {
		result, err = s.service.RemoveEntry(ctx, app.RemoveEntryRequest{
			FilePath:         args.Path,
			EntryID:          args.EntryID,
			TargetRawLine:    args.TargetRawLine,
			ExpectedRevision: args.Base,
			Reason:           args.Reason,
			Agent:            s.session.Agent,
			SessionID:        sessionID,
			SessionOrigin:    sessionOrigin,
			Device:           s.session.Device,
		})
		if err == nil || !isBusy(err) || attempt == writeAttempts {
			break
		}
	}
	if err != nil {
		return textResult(errorText(err), true), nil
	}

	payload := struct {
		Transaction string `json:"transaction"`
		Commit      string `json:"commit"`
		Revision    string `json:"revision"`
		Sync        string `json:"sync"`
	}{
		Transaction: result.TransactionID,
		Commit:      result.Commit,
		Revision:    result.Revision,
		Sync:        result.SyncState,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	return textResult(string(encoded), false), nil
}

// dreamPrepareArgs is the memory_dream_prepare argument object.
type dreamPrepareArgs struct {
	Project         string `json:"project"`
	MaxBytes        int    `json:"maxBytes"`
	IncludeAllFiles bool   `json:"includeAllFiles"`
	SID             string `json:"sid"`
}

// dreamProposeArgs is the memory_dream_propose argument object. The candidate
// and file shapes are the documented DreamProposeInput members.
type dreamProposeArgs struct {
	BundleID               string                 `json:"bundleId"`
	BaseHead               string                 `json:"baseHead"`
	BaseRevision           string                 `json:"baseRevision"`
	NewMemories            []dream.NewCandidate   `json:"newMemories"`
	Files                  []dream.ProposeFile    `json:"files"`
	Operations             []dream.DreamOperation `json:"operations"`
	ReviewedSessionIndices []int                  `json:"reviewedSessionIndices"`
	Warnings               []string               `json:"warnings"`
}

// dreamPrepare returns the bundle the current agent organizes from. The session
// identity of the calling host refreshes its own digest first, exactly like the
// CLI path.
func (s *Server) dreamPrepare(ctx context.Context, params json.RawMessage) (CallToolResult, *JSONRPCError) {
	var args dreamPrepareArgs
	if len(params) > 0 {
		if err := json.Unmarshal(params, &args); err != nil {
			return CallToolResult{}, &JSONRPCError{Code: codeInvalidParams, Message: "invalid arguments: " + err.Error()}
		}
	}
	if args.MaxBytes < 0 {
		return textResult("INVALID_ARGUMENT: maxBytes must be positive", true), nil
	}
	// The session resolves exactly like memory_write: a server-fixed --sid
	// wins, and only a server without one accepts the id the model supplies.
	sessionID, err := s.sessionFor(args.SID)
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	bundle, err := s.service.DreamPrepareLocal(ctx, dream.PrepareRequest{
		Project:         args.Project,
		Device:          s.session.Device,
		Agent:           s.session.Agent,
		SID:             sessionID,
		MaxBytes:        args.MaxBytes,
		IncludeAllFiles: args.IncludeAllFiles,
	})
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	encoded, err := json.Marshal(bundle)
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	return textResult(string(encoded), false), nil
}

// dreamPropose validates one structured organization and persists the proposal.
func (s *Server) dreamPropose(ctx context.Context, params json.RawMessage) (CallToolResult, *JSONRPCError) {
	var args dreamProposeArgs
	if err := json.Unmarshal(params, &args); err != nil {
		return CallToolResult{}, &JSONRPCError{Code: codeInvalidParams, Message: "invalid arguments: " + err.Error()}
	}
	if args.BaseHead == "" || args.BaseRevision == "" {
		return textResult("INVALID_ARGUMENT: baseHead and baseRevision are required (from memory_dream_prepare)", true), nil
	}
	result, err := s.service.DreamProposeLocal(ctx, dream.DreamProposeInput{
		BundleID:               args.BundleID,
		BaseHead:               args.BaseHead,
		BaseRevision:           args.BaseRevision,
		NewMemories:            args.NewMemories,
		Files:                  args.Files,
		Operations:             args.Operations,
		ReviewedSessionIndices: args.ReviewedSessionIndices,
		Warnings:               args.Warnings,
	})
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return textResult(errorText(err), true), nil
	}
	return textResult(string(encoded), false), nil
}

// isBusy reports whether err carries the BUSY contract code, so the retry
// stays narrow and never hides another failure.
func isBusy(err error) bool {
	contractErr, ok := memerr.As(err)
	return ok && contractErr.Code == memerr.Busy
}

// ToolNames returns the tool names in the order Tools reports them. It exists
// for tests and for the install-time capability check.
func ToolNames() []string {
	names := []string{
		"memory_append", "memory_delete", "memory_dream_prepare", "memory_dream_propose",
		"memory_entries", "memory_read", "memory_replace", "memory_write",
	}
	sort.Strings(names)
	return names
}
