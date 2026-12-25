package dream

import (
	"fmt"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/vault"
)

// This file assembles a local proposal from structured operations, from
// docs/18-agent-memory-review-and-optimization.md section 4.3.2. The current
// agent names what to change (append, replace or delete one entry) and which
// sessions prove it; memctl builds every `[source: ...; added: ...]` suffix
// itself and edits the baseline files in memory without touching any other
// byte. The assembled tree then goes through exactly the same guards as a
// files[] proposal: provenance, redaction and suspicious-instruction checks,
// parent directories, the 30-day deletion window, links and orphans, the
// MEMORY.md size warning and the patch hash.

// Operation kinds of DreamOperation.Op.
const (
	OpAppendEntry    = "append_entry"
	OpReplaceEntry   = "replace_entry"
	OpDeleteEntry    = "delete_entry"
	OpArchiveEntries = "archive_entries"
)

// MaxProposeOperations bounds the operations of one proposal. It matches the
// newMemories bound, so both channels admit the same amount of change.
const MaxProposeOperations = MaxExtractedCandidates

// MaxArchiveEntriesPerProposal bounds the total number of baseline entries
// moved by archive_entries operations in one proposal.
const MaxArchiveEntriesPerProposal = 200

// DreamOperation is one structured change of DreamProposeInput.operations.
//
//   - append_entry: path, fact and sessionIndices are required; heading,
//     detailLines, until, kind, status and indexSummary are optional. The entry
//     is appended at the end of the heading's section (or of the file); a new
//     file is created when path does not exist yet and its parent directory
//     does. A path other than MEMORY.md that MEMORY.md does not link yet gets
//     one `- [[target]]` line, with ` — <indexSummary>` when given, at the end
//     of MEMORY.md's `## Index`.
//   - replace_entry: path, fact and one of targetEntryId, targetRawLine, or
//     targetEntryIds are required; sessionIndices, heading, detailLines, until,
//     kind, status and indexSummary are optional, and an omitted kind or status
//     keeps the primary target's value. When targetEntryIds names multiple
//     baseline entries across files, one target in path is replaced in place
//     and all other targets are removed; if none are in path, the merged entry
//     is appended to path and all targets are removed. When sessionIndices is
//     empty, sources and added date are derived from the resolved baseline
//     targets. When detailLines is nil/omitted on an in-place replacement, the
//     primary target's DetailLines stay in place; an empty array clears them,
//     and a non-empty array replaces them.
//   - delete_entry: path and one of targetEntryId or targetRawLine are
//     required; reason and sessionIndices are optional. The target line and
//     its DetailLines are removed.
//   - archive_entries: path (must satisfy vault.IsArchiveNotePath) and
//     targetEntryIds are required; heading is optional. Moves each targeted
//     baseline entry (event, state or procedural) verbatim with its
//     DetailLines into path without touching MEMORY.md ## Index, and ensures
//     each active non-MEMORY.md source file links to path.
//
// kind and status are the optional `kind` and `status` metadata of
// docs/18-agent-memory-review-and-optimization.md section 4.4.2. A baseline
// entry marked `kind: event` is never replaced or deleted by a proposal
// (EVENT_PROTECTED).
//
// targetEntryId / targetEntryIds are entry ids of the prepare baseline (the id
// field of relatedExistingEntries or entries[].id); targetRawLine is the exact
// entry line of that baseline file. Each target must resolve to exactly one
// entry.
type DreamOperation struct {
	Op                    string   `json:"op"`
	Path                  string   `json:"path"`
	Heading               string   `json:"heading,omitempty"`
	Fact                  string   `json:"fact,omitempty"`
	DetailLines           []string `json:"detailLines,omitempty"`
	Until                 string   `json:"until,omitempty"`
	Kind                  string   `json:"kind,omitempty"`
	Status                string   `json:"status,omitempty"`
	IndexSummary          string   `json:"indexSummary,omitempty"`
	TargetEntryID         string   `json:"targetEntryId,omitempty"`
	TargetEntryIDs        []string `json:"targetEntryIds,omitempty"`
	TargetRawLine         string   `json:"targetRawLine,omitempty"`
	Reason                string   `json:"reason,omitempty"`
	SessionIndices        []int    `json:"sessionIndices,omitempty"`
	Anchors               []string `json:"anchors,omitempty"`
	Verified              bool     `json:"verified,omitempty"`
	ReclassifyEventReason string   `json:"reclassifyEventReason,omitempty"`
	UserExplicitDirective bool     `json:"userExplicitDirective,omitempty"`
}

// validateOperationsShape enforces the per-input rules of the operations
// channel before any repository access.
func validateOperationsShape(input DreamProposeInput) error {
	if len(input.Files) > 0 || len(input.NewMemories) > 0 {
		return memerr.New(memerr.InvalidArgument,
			"operations[] cannot be combined with files[] or newMemories[]; submit either structured operations or whole files")
	}
	if len(input.Operations) > MaxProposeOperations {
		return memerr.New(memerr.LimitExceeded,
			"the proposal carries %d operations; at most %d are accepted per proposal",
			len(input.Operations), MaxProposeOperations)
	}
	archivedTotal := 0
	for index, op := range input.Operations {
		if _, err := vault.ValidateRelPath(op.Path); err != nil {
			return memerr.New(memerr.InvalidArgument, "operations[%d].path: %v", index, err)
		}
		if op.Op != OpReplaceEntry && op.ReclassifyEventReason != "" {
			return memerr.New(memerr.InvalidArgument,
				"operations[%d] (%s) does not accept reclassifyEventReason; it is only valid on replace_entry", index, op.Op)
		}
		if op.Op != OpReplaceEntry && op.UserExplicitDirective {
			return memerr.New(memerr.InvalidArgument,
				"operations[%d] (%s) does not accept userExplicitDirective; it is only valid on replace_entry", index, op.Op)
		}
		switch op.Op {
		case OpAppendEntry:
			if len(op.SessionIndices) == 0 {
				return memerr.New(memerr.InvalidArgument,
					"operations[%d] (%s) has no sessionIndices; every written fact must cite at least one session", index, op.Op)
			}
			if len(op.TargetEntryIDs) > 0 {
				return memerr.New(memerr.InvalidArgument,
					"operations[%d] (%s) does not accept targetEntryIds", index, op.Op)
			}
			if op.Verified {
				return memerr.New(memerr.InvalidArgument,
					"operations[%d] (%s) does not accept verified; use status: verified for new entries", index, op.Op)
			}
		case OpReplaceEntry:
			if len(op.TargetEntryIDs) > 0 {
				if op.TargetEntryID != "" || op.TargetRawLine != "" {
					return memerr.New(memerr.InvalidArgument,
						"operations[%d] (%s) cannot combine targetEntryIds with targetEntryId or targetRawLine", index, op.Op)
				}
				seenIDs := make(map[string]bool, len(op.TargetEntryIDs))
				for _, id := range op.TargetEntryIDs {
					if strings.TrimSpace(id) == "" {
						return memerr.New(memerr.InvalidArgument,
							"operations[%d].targetEntryIds must not contain empty entry ids", index)
					}
					if seenIDs[id] {
						return memerr.New(memerr.InvalidArgument,
							"operations[%d].targetEntryIds contains duplicate entry id %q", index, id)
					}
					seenIDs[id] = true
				}
			} else if op.TargetEntryID == "" && op.TargetRawLine == "" {
				return memerr.New(memerr.InvalidArgument,
					"operations[%d] (%s) needs targetEntryId, targetRawLine or targetEntryIds", index, op.Op)
			}
		case OpDeleteEntry:
			if len(op.TargetEntryIDs) > 0 {
				return memerr.New(memerr.InvalidArgument,
					"operations[%d] (%s) does not accept targetEntryIds", index, op.Op)
			}
			if len(op.DetailLines) > 0 {
				return memerr.New(memerr.InvalidArgument,
					"operations[%d] (%s) does not accept detailLines", index, op.Op)
			}
			if len(op.Anchors) > 0 || op.Verified {
				return memerr.New(memerr.InvalidArgument,
					"operations[%d] (%s) does not accept anchors or verified", index, op.Op)
			}
			if op.TargetEntryID == "" && op.TargetRawLine == "" {
				return memerr.New(memerr.InvalidArgument,
					"operations[%d] (%s) needs targetEntryId or targetRawLine", index, op.Op)
			}
		case OpArchiveEntries:
			if !vault.IsArchiveNotePath(op.Path) {
				return memerr.New(memerr.InvalidArgument,
					"operations[%d].path %q is not a valid archive note path (expected notes/archive-<slug>.md or notes/daily-work-log-YYYY-wNN.md)", index, op.Path)
			}
			if op.TargetEntryID != "" || op.TargetRawLine != "" || op.Fact != "" ||
				op.DetailLines != nil || op.Until != "" || op.Kind != "" ||
				op.Status != "" || op.Anchors != nil || op.Verified {
				return memerr.New(memerr.InvalidArgument,
					"operations[%d] (%s) cannot be combined with targetEntryId, targetRawLine, fact, detailLines, until, kind, status, anchors or verified", index, op.Op)
			}
			if len(op.TargetEntryIDs) == 0 {
				return memerr.New(memerr.InvalidArgument,
					"operations[%d] (%s) needs non-empty targetEntryIds", index, op.Op)
			}
			seenIDs := make(map[string]bool, len(op.TargetEntryIDs))
			for _, id := range op.TargetEntryIDs {
				if strings.TrimSpace(id) == "" {
					return memerr.New(memerr.InvalidArgument,
						"operations[%d].targetEntryIds must not contain empty entry ids", index)
				}
				if seenIDs[id] {
					return memerr.New(memerr.InvalidArgument,
						"operations[%d].targetEntryIds contains duplicate entry id %q", index, id)
				}
				seenIDs[id] = true
			}
			archivedTotal += len(op.TargetEntryIDs)
			if archivedTotal > MaxArchiveEntriesPerProposal {
				return memerr.New(memerr.LimitExceeded,
					"the proposal archives %d entries; at most %d are accepted per proposal",
					archivedTotal, MaxArchiveEntriesPerProposal)
			}
		default:
			return memerr.New(memerr.InvalidArgument,
				"operations[%d] uses the unsupported op %q; use append_entry, replace_entry, delete_entry or archive_entries", index, op.Op)
		}
	}
	return nil
}

// fileEdit collects the operations of one target file. Replacements and
// deletions address baseline line numbers, so they are applied before the
// appends and never shift each other.
type fileEdit struct {
	replace map[int]string
	remove  map[int]bool
	appends []appendLine
	summary string
}

// appendLine is one entry line (and optional detail lines) appended to a section.
type appendLine struct {
	heading string
	line    string
}

type resolvedTarget struct {
	rel   string
	entry vault.MemoryEntry
}

type archiveLinkPair struct {
	srcRel  string
	archRel string
}

// assembleOperations turns operations[] into the target tree. It returns the
// tree, the accepted lines the provenance guard must find verbatim, the cited
// sessions that apply marks consumed, review warnings, allowed event removal
// signatures, and any bare index lines auto-inserted by linkAppendedFiles.
func (s *Service) assembleOperations(ops []DreamOperation, snapshot prepareSnapshot, base *baseline) (map[string]workFile, []acceptedCandidate, []acceptedCandidate, []string, []string, map[string]bool, error) {
	now := s.timeNow()
	known := knownFacts(base)
	seen := map[string]bool{}
	edits := map[string]*fileEdit{}
	var accepted, cited []acceptedCandidate
	var warnings, allowedEvents []string
	var archiveLinks []archiveLinkPair
	editFor := func(rel string) *fileEdit {
		if edits[rel] == nil {
			edits[rel] = &fileEdit{replace: map[int]string{}, remove: map[int]bool{}}
		}
		return edits[rel]
	}

	for index, op := range ops {
		rel, err := vault.ValidateRelPath(op.Path)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, err
		}
		if protectedPath(rel) {
			return nil, nil, nil, nil, nil, nil, memerr.New(memerr.Unsupported,
				"operations[%d] modifies the protected path %q; proposals never rewrite Git or workflow configuration", index, rel)
		}
		if kind := vault.ClassifyKind(rel); kind != vault.KindEntryPoint && kind != vault.KindMarkdown {
			return nil, nil, nil, nil, nil, nil, memerr.New(memerr.InvalidArgument,
				"operations[%d].path %q is not a Markdown memory file", index, rel)
		}
		if base.skipped[rel] {
			return nil, nil, nil, nil, nil, nil, memerr.New(memerr.Unsupported,
				"operations[%d].path %q is not exported to proposals", index, rel)
		}

		entryKind, entryStatus, err := vault.CheckKindStatus(op.Kind, op.Status)
		if err != nil {
			if contractErr, ok := memerr.As(err); ok {
				return nil, nil, nil, nil, nil, nil, memerr.New(contractErr.Code, "operations[%d]: %s", index, contractErr.Message)
			}
			return nil, nil, nil, nil, nil, nil, err
		}
		var tags, sessionIDs []string
		latest := ""
		if len(op.SessionIndices) > 0 {
			tags, sessionIDs, latest, err = citedSessions(index, op.SessionIndices, snapshot)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
		}

		switch op.Op {
		case OpAppendEntry:
			fact, err := s.operationFact(index, op.Fact)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			detailLines, err := s.operationDetailLines(index, op.DetailLines)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			if err := singleLineField(index, "heading", op.Heading); err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			summary, err := s.operationIndexSummary(index, op.IndexSummary)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			until, err := operationUntil(index, op.Until, latest)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			if err := vault.CheckRelativeTime(fact, until); err != nil {
				if contractErr, ok := memerr.As(err); ok {
					return nil, nil, nil, nil, nil, nil, memerr.New(contractErr.Code, "operations[%d]: %s", index, contractErr.Message)
				}
				return nil, nil, nil, nil, nil, nil, err
			}
			if warn, err := vault.CheckFactLength(fact, entryKind); err != nil {
				if contractErr, ok := memerr.As(err); ok {
					return nil, nil, nil, nil, nil, nil, memerr.New(contractErr.Code, "operations[%d]: %s", index, contractErr.Message)
				}
				return nil, nil, nil, nil, nil, nil, err
			} else if warn != "" {
				warnings = append(warnings, fmt.Sprintf("operations[%d]: %s", index, warn))
			}
			anchors, err := operationAnchors(index, op.Anchors)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			key := normalizeFact(fact)
			if key != "" && (known[key] || seen[key]) {
				warnings = append(warnings, fmt.Sprintf(
					"operations[%d] duplicates an existing entry and was skipped", index))
				continue
			}
			seen[key] = true
			if _, exists := base.files[rel]; !exists {
				parent := path.Dir(rel)
				if parent != "." && !base.dirs[parent] {
					return nil, nil, nil, nil, nil, nil, memerr.New(memerr.NotFound,
						"operations[%d].path %q sits under %s/, which does not exist; memctl does not create directories, so create the directory first",
						index, rel, parent)
				}
			}
			line := assembleEntryLine(fact, tags, latest, until, entryKind, entryStatus, "", anchors)
			entryText := line
			if len(detailLines) > 0 {
				entryText += "\n" + strings.Join(detailLines, "\n")
			}
			edit := editFor(rel)
			edit.appends = append(edit.appends, appendLine{heading: op.Heading, line: entryText})
			if edit.summary == "" {
				edit.summary = summary
			}
			candidate := acceptedCandidate{line: line, path: rel, sessionIDs: sessionIDs}
			accepted = append(accepted, candidate)
			if len(sessionIDs) > 0 {
				cited = append(cited, candidate)
			}

		case OpDeleteEntry:
			entry, err := resolveTarget(index, op, rel, base)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			if entry.UntilDate != "" && vault.EntryExpired(entry.UntilDate, now) && !vault.DeletionDue(entry.UntilDate, now) {
				return nil, nil, nil, nil, nil, nil, memerr.New(memerr.DeletionDeferred,
					"operations[%d] (%s) targets an expired entry of %s that is still inside its hidden period: %s",
					index, op.Op, rel, vault.DeletionBlockedReason(entry.UntilDate, now))
			}
			edit := editFor(rel)
			if _, taken := edit.replace[entry.LineNumber]; taken || edit.remove[entry.LineNumber] {
				return nil, nil, nil, nil, nil, nil, memerr.New(memerr.InvalidArgument,
					"operations[%d] targets line %d of %s, which another operation already changes", index, entry.LineNumber, rel)
			}
			if entry.IsEvent() {
				return nil, nil, nil, nil, nil, nil, memerr.New(memerr.EventProtected,
					"operations[%d] (%s) targets a kind: event entry of %s; events are append-only, so record the change as a new append_entry instead",
					index, op.Op, rel)
			}
			// The whole block goes, so no detail line is left behind.
			for number := entry.LineNumber; number <= entry.LastLine(); number++ {
				edit.remove[number] = true
			}
			if len(sessionIDs) > 0 {
				cited = append(cited, acceptedCandidate{path: rel, sessionIDs: sessionIDs})
			}

		case OpReplaceEntry:
			var targets []resolvedTarget
			if len(op.TargetEntryIDs) > 0 {
				targets, err = resolveTargetsByIDs(index, op, rel, base)
				if err != nil {
					return nil, nil, nil, nil, nil, nil, err
				}
			} else {
				entry, err := resolveTarget(index, op, rel, base)
				if err != nil {
					return nil, nil, nil, nil, nil, nil, err
				}
				targets = []resolvedTarget{{rel: rel, entry: entry}}
			}

			seenTargetLines := make(map[string]bool, len(targets))
			var eventTargets []resolvedTarget
			for _, target := range targets {
				if target.entry.UntilDate != "" && vault.EntryExpired(target.entry.UntilDate, now) && !vault.DeletionDue(target.entry.UntilDate, now) {
					return nil, nil, nil, nil, nil, nil, memerr.New(memerr.DeletionDeferred,
						"operations[%d] (%s) targets an expired entry of %s that is still inside its hidden period: %s",
						index, op.Op, target.rel, vault.DeletionBlockedReason(target.entry.UntilDate, now))
				}
				tEdit := editFor(target.rel)
				if _, taken := tEdit.replace[target.entry.LineNumber]; taken || tEdit.remove[target.entry.LineNumber] {
					return nil, nil, nil, nil, nil, nil, memerr.New(memerr.InvalidArgument,
						"operations[%d] targets line %d of %s, which another operation already changes", index, target.entry.LineNumber, target.rel)
				}
				lineKey := fmt.Sprintf("%s\x00%d", target.rel, target.entry.LineNumber)
				if seenTargetLines[lineKey] {
					return nil, nil, nil, nil, nil, nil, memerr.New(memerr.InvalidArgument,
						"operations[%d] targets line %d of %s more than once", index, target.entry.LineNumber, target.rel)
				}
				seenTargetLines[lineKey] = true
				if target.entry.IsEvent() {
					eventTargets = append(eventTargets, target)
				}
			}

			reclassifyReason, err := s.operationReclassifyReason(index, op.ReclassifyEventReason)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			fact, err := s.operationFact(index, op.Fact)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			detailLines, err := s.operationDetailLines(index, op.DetailLines)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			if err := singleLineField(index, "heading", op.Heading); err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			summary, err := s.operationIndexSummary(index, op.IndexSummary)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}

			anchors, err := operationAnchors(index, op.Anchors)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}

			verifiedDate := ""
			switch {
			case op.Verified:
				baseTags, baseAdded := collectBaselineProvenance(targets)
				if len(op.SessionIndices) == 0 {
					tags = baseTags
					if len(tags) == 0 {
						return nil, nil, nil, nil, nil, nil, memerr.New(memerr.InvalidArgument,
							"operations[%d] (%s) has no sessionIndices and target entries carry no source metadata", index, op.Op)
					}
					verifiedDate = now.UTC().Format("2006-01-02")
				} else {
					tags = mergeUniqueStrings(baseTags, tags)
					verifiedDate = latest
				}
				latest = baseAdded
			case len(op.SessionIndices) == 0:
				tags, latest = collectBaselineProvenance(targets)
				if len(tags) == 0 {
					return nil, nil, nil, nil, nil, nil, memerr.New(memerr.InvalidArgument,
						"operations[%d] (%s) has no sessionIndices and target entries carry no source metadata", index, op.Op)
				}
			case len(op.TargetEntryIDs) > 0:
				baseTags, baseLatest := collectBaselineProvenance(targets)
				tags = mergeUniqueStrings(baseTags, tags)
				if baseLatest > latest {
					latest = baseLatest
				}
			}

			untilCheckBase := latest
			if verifiedDate > untilCheckBase {
				untilCheckBase = verifiedDate
			}
			until, err := operationUntil(index, op.Until, untilCheckBase)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			if err := vault.CheckRelativeTime(fact, until); err != nil {
				if contractErr, ok := memerr.As(err); ok {
					return nil, nil, nil, nil, nil, nil, memerr.New(contractErr.Code, "operations[%d]: %s", index, contractErr.Message)
				}
				return nil, nil, nil, nil, nil, nil, err
			}

			primaryIdx := -1
			for i, target := range targets {
				if target.rel == rel {
					primaryIdx = i
					break
				}
			}
			primary := targets[0]
			if primaryIdx >= 0 {
				primary = targets[primaryIdx]
			}
			if entryKind == "" {
				entryKind = primary.entry.Kind
			}
			if len(eventTargets) > 0 {
				allowReclassify := reclassifyReason != "" &&
					(entryKind == vault.KindState || entryKind == vault.KindProcedural ||
						(entryKind == vault.KindEvent && len(eventTargets) >= 2 && len(fact) <= vault.MaxEventFactBytes))
				if !allowReclassify {
					return nil, nil, nil, nil, nil, nil, memerr.New(memerr.EventProtected,
						"operations[%d] (%s) targets a kind: event entry of %s; events are append-only, so record the change as a new append_entry instead",
						index, op.Op, eventTargets[0].rel)
				}
				warnings = append(warnings, fmt.Sprintf("[EVENT_RECLASSIFY] %s: %s", rel, reclassifyReason))
				for _, target := range eventTargets {
					allowedEvents = append(allowedEvents, vault.EventRemovalSignature(target.rel, target.entry))
				}
			}
			if warn, err := vault.CheckFactLength(fact, entryKind); err != nil {
				if contractErr, ok := memerr.As(err); ok {
					return nil, nil, nil, nil, nil, nil, memerr.New(contractErr.Code, "operations[%d]: %s", index, contractErr.Message)
				}
				return nil, nil, nil, nil, nil, nil, err
			} else if warn != "" {
				warnings = append(warnings, fmt.Sprintf("operations[%d]: %s", index, warn))
			}
			if entryStatus == "" {
				entryStatus = primary.entry.Status
			}
			if err := checkHypothesisPromotionGate(index, rel, targets, entryStatus, op, snapshot); err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			if op.Anchors == nil {
				anchors = collectBaselineAnchors(targets)
			}
			if !op.Verified && len(op.SessionIndices) == 0 && primary.entry.VerifiedDate > latest {
				verifiedDate = primary.entry.VerifiedDate
			}

			line := assembleEntryLine(fact, tags, latest, until, entryKind, entryStatus, verifiedDate, anchors)
			entryText := line
			if op.DetailLines != nil {
				if len(detailLines) > 0 {
					entryText += "\n" + strings.Join(detailLines, "\n")
				}
			} else if len(primary.entry.DetailLines) > 0 {
				entryText += "\n" + strings.Join(primary.entry.DetailLines, "\n")
			}

			if primaryIdx >= 0 {
				pEdit := editFor(rel)
				if op.DetailLines != nil {
					for number := primary.entry.LineNumber + 1; number <= primary.entry.LastLine(); number++ {
						pEdit.remove[number] = true
					}
					pEdit.replace[primary.entry.LineNumber] = entryText
				} else {
					pEdit.replace[primary.entry.LineNumber] = line
				}
				for i, target := range targets {
					if i == primaryIdx {
						continue
					}
					tEdit := editFor(target.rel)
					for number := target.entry.LineNumber; number <= target.entry.LastLine(); number++ {
						tEdit.remove[number] = true
					}
				}
			} else {
				if _, exists := base.files[rel]; !exists {
					parent := path.Dir(rel)
					if parent != "." && !base.dirs[parent] {
						return nil, nil, nil, nil, nil, nil, memerr.New(memerr.NotFound,
							"operations[%d].path %q sits under %s/, which does not exist; memctl does not create directories, so create the directory first",
							index, rel, parent)
					}
				}
				pEdit := editFor(rel)
				pEdit.appends = append(pEdit.appends, appendLine{heading: op.Heading, line: entryText})
				if pEdit.summary == "" {
					pEdit.summary = summary
				}
				for _, target := range targets {
					tEdit := editFor(target.rel)
					for number := target.entry.LineNumber; number <= target.entry.LastLine(); number++ {
						tEdit.remove[number] = true
					}
				}
			}

			candidate := acceptedCandidate{line: line, path: rel, sessionIDs: sessionIDs}
			accepted = append(accepted, candidate)
			if len(sessionIDs) > 0 {
				cited = append(cited, candidate)
			}

		case OpArchiveEntries:
			if err := singleLineField(index, "heading", op.Heading); err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			if _, exists := base.files[rel]; !exists {
				parent := path.Dir(rel)
				if parent != "." && !base.dirs[parent] {
					return nil, nil, nil, nil, nil, nil, memerr.New(memerr.NotFound,
						"operations[%d].path %q sits under %s/, which does not exist; memctl does not create directories, so create the directory first",
						index, rel, parent)
				}
			}
			targets, err := resolveTargetsByIDs(index, op, rel, base)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			seenTargetLines := make(map[string]bool, len(targets))
			for _, target := range targets {
				if target.entry.UntilDate != "" && vault.EntryExpired(target.entry.UntilDate, now) && !vault.DeletionDue(target.entry.UntilDate, now) {
					return nil, nil, nil, nil, nil, nil, memerr.New(memerr.DeletionDeferred,
						"operations[%d] (%s) targets an expired entry of %s that is still inside its hidden period: %s",
						index, op.Op, target.rel, vault.DeletionBlockedReason(target.entry.UntilDate, now))
				}
				tEdit := editFor(target.rel)
				if _, taken := tEdit.replace[target.entry.LineNumber]; taken || tEdit.remove[target.entry.LineNumber] {
					return nil, nil, nil, nil, nil, nil, memerr.New(memerr.InvalidArgument,
						"operations[%d] targets line %d of %s, which another operation already changes", index, target.entry.LineNumber, target.rel)
				}
				lineKey := fmt.Sprintf("%s\x00%d", target.rel, target.entry.LineNumber)
				if seenTargetLines[lineKey] {
					return nil, nil, nil, nil, nil, nil, memerr.New(memerr.InvalidArgument,
						"operations[%d] targets line %d of %s more than once", index, target.entry.LineNumber, target.rel)
				}
				seenTargetLines[lineKey] = true
			}
			archEdit := editFor(rel)
			for _, target := range targets {
				tEdit := editFor(target.rel)
				for number := target.entry.LineNumber; number <= target.entry.LastLine(); number++ {
					tEdit.remove[number] = true
				}
				block := vault.EntryBlock(target.entry.RawLine, target.entry)
				archEdit.appends = append(archEdit.appends, appendLine{heading: op.Heading, line: block})
				if target.rel != rel && target.rel != vault.EntryPointName && !vault.IsArchiveNotePath(target.rel) {
					archiveLinks = append(archiveLinks, archiveLinkPair{srcRel: target.rel, archRel: rel})
				}
			}
			if len(sessionIDs) > 0 {
				cited = append(cited, acceptedCandidate{path: rel, sessionIDs: sessionIDs})
			}
		}
	}

	targets := make(map[string]workFile, len(base.files)+len(edits))
	for rel, file := range base.files {
		targets[rel] = workFile{content: append([]byte(nil), file.content...), fsMode: file.fsMode}
	}
	paths := make([]string, 0, len(edits))
	for rel := range edits {
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	for _, rel := range paths {
		targets[rel] = applyFileEdit(rel, base, edits[rel])
	}
	addArchiveBacklinks(targets, archiveLinks)
	autoLinkedBare, err := linkAppendedFiles(targets, paths, edits)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	for line := range autoLinkedBare {
		warnings = append(warnings, fmt.Sprintf("BARE_INDEX_LINK: auto-linked %s in %s ## Index without indexSummary", line, vault.EntryPointName))
	}
	return targets, accepted, cited, warnings, allowedEvents, autoLinkedBare, nil
}

// checkHypothesisPromotionGate enforces multi-session evidence (and
// multi-day evidence for MEMORY.md and notes/personal-*.md) before upgrading
// any status: hypothesis target to status: verified unless
// op.UserExplicitDirective is set.
func checkHypothesisPromotionGate(index int, destRel string, targets []resolvedTarget, effectiveStatus string, op DreamOperation, snapshot prepareSnapshot) error {
	if effectiveStatus != vault.StatusVerified || op.UserExplicitDirective {
		return nil
	}
	hasHypothesis := false
	needsMultiDay := requiresMultiDayPromotion(destRel)
	for _, t := range targets {
		if t.entry.Status == vault.StatusHypothesis {
			hasHypothesis = true
		}
		if requiresMultiDayPromotion(t.rel) {
			needsMultiDay = true
		}
	}
	if !hasHypothesis {
		return nil
	}
	sessions := map[string]bool{}
	dates := map[string]bool{}
	for _, t := range targets {
		for _, meta := range t.entry.Metadata {
			if !strings.EqualFold(meta.Key, "source") {
				continue
			}
			if sid := extractSessionIDFromSource(meta.Value); sid != "" {
				sessions[sid] = true
			}
		}
		if d := strings.TrimSpace(t.entry.AddedDate); d != "" {
			dates[d] = true
		}
	}
	for _, idx := range op.SessionIndices {
		session, ok := sessionByIndex(snapshot.Sessions, idx)
		if !ok {
			continue
		}
		sid := strings.TrimSpace(session.SessionID)
		if sid == "" {
			sid = extractSessionIDFromSource(session.SourceTag)
		}
		if sid != "" {
			sessions[sid] = true
		}
		if d := strings.TrimSpace(session.Date); d != "" {
			dates[d] = true
		}
	}
	if len(sessions) < implicitPreferenceMinSessions {
		return memerr.New(memerr.InvalidArgument,
			"operations[%d] (%s) promotes status: hypothesis to status: verified with only %d distinct session(s); require at least %d distinct sessions or set userExplicitDirective: true",
			index, op.Op, len(sessions), implicitPreferenceMinSessions)
	}
	if needsMultiDay && len(dates) < implicitPreferenceMinSessions {
		return memerr.New(memerr.InvalidArgument,
			"operations[%d] (%s) promotes status: hypothesis in %s with only %d distinct date(s); require at least %d distinct dates or set userExplicitDirective: true",
			index, op.Op, destRel, len(dates), implicitPreferenceMinSessions)
	}
	return nil
}

func extractSessionIDFromSource(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "agent://") {
		parts := strings.Split(strings.TrimPrefix(s, "agent://"), "/")
		if len(parts) >= 3 {
			sid := strings.TrimSpace(strings.Join(parts[2:], "/"))
			if sid != "" {
				return sid
			}
		}
	}
	return s
}

func requiresMultiDayPromotion(rel string) bool {
	if vault.IsEntryPoint(rel) {
		return true
	}
	lower := strings.ToLower(rel)
	return strings.HasPrefix(lower, "notes/personal-") && (strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown"))
}

// collectBaselineProvenance extracts the deduplicated, order-preserving union
// of `source` metadata values and the newest valid `AddedDate` across targets.
func collectBaselineProvenance(targets []resolvedTarget) ([]string, string) {
	seen := map[string]bool{}
	var tags []string
	latest := ""
	for _, target := range targets {
		for _, meta := range target.entry.Metadata {
			if meta.Key != "source" {
				continue
			}
			val := strings.TrimSpace(meta.Value)
			if val == "" || seen[val] {
				continue
			}
			seen[val] = true
			tags = append(tags, val)
		}
		if target.entry.AddedDate > latest {
			latest = target.entry.AddedDate
		}
	}
	return tags, latest
}

// mergeUniqueStrings appends b onto a while preserving order and deduplicating.
func mergeUniqueStrings(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, group := range [][]string{a, b} {
		for _, val := range group {
			if val == "" || seen[val] {
				continue
			}
			seen[val] = true
			out = append(out, val)
		}
	}
	return out
}

// citedSessions resolves sessionIndices against the prepare snapshot and
// returns the source tags, the session ids and the newest session date.
func citedSessions(index int, indices []int, snapshot prepareSnapshot) ([]string, []string, string, error) {
	var tags, ids []string
	latest := ""
	seen := map[int]bool{}
	for _, value := range indices {
		if seen[value] {
			continue
		}
		seen[value] = true
		session, ok := sessionByIndex(snapshot.Sessions, value)
		if !ok {
			return nil, nil, "", memerr.New(memerr.InvalidArgument,
				"operations[%d].sessionIndices references %d, which the prepare bundle does not contain", index, value)
		}
		tags = append(tags, session.SourceTag)
		ids = append(ids, session.SessionID)
		if session.Date > latest {
			latest = session.Date
		}
	}
	return tags, ids, latest, nil
}

// operationFact validates one fact: a single non-empty line without a
// hand-written metadata suffix, the expired placeholder, an unredacted
// credential or an injected instruction.
func (s *Service) operationFact(index int, raw string) (string, error) {
	if strings.ContainsAny(raw, "\r\n") {
		return "", memerr.New(memerr.InvalidArgument, "operations[%d].fact must be one line without a newline", index)
	}
	fact := strings.TrimSpace(raw)
	if fact == "" {
		return "", memerr.New(memerr.InvalidArgument, "operations[%d].fact is empty", index)
	}
	lower := strings.ToLower(fact)
	if strings.Contains(lower, "[source:") || strings.Contains(lower, "[added:") {
		return "", memerr.New(memerr.InvalidArgument,
			"operations[%d].fact must not carry source or added metadata; memctl assembles it from sessionIndices", index)
	}
	if strings.Contains(fact, vault.ExpiredFactPlaceholder) {
		return "", memerr.New(memerr.InvalidArgument,
			"operations[%d].fact must not contain the expired entry placeholder", index)
	}
	cleaned := corpus.Clean(fact)
	if corpus.Suspicious(s.suspiciousMatcher(), fact, cleaned) {
		return "", memerr.New(memerr.InvalidArgument,
			"operations[%d].fact carries a suspicious instruction pattern and is refused", index)
	}
	if cleaned != fact || corpus.Redact(cleaned) != cleaned {
		return "", memerr.New(memerr.InvalidArgument,
			"operations[%d].fact contains an unredacted credential or an injected block; remove it and submit again", index)
	}
	return fact, nil
}

// operationDetailLines validates and normalizes optional indented detail lines.
func (s *Service) operationDetailLines(index int, raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > vault.MaxDetailLines {
		return nil, memerr.New(memerr.LimitExceeded,
			"operations[%d].detailLines has %d lines; at most %d are accepted per entry", index, len(raw), vault.MaxDetailLines)
	}
	normalized := make([]string, 0, len(raw))
	totalBytes := 0
	for elemIdx, item := range raw {
		if strings.ContainsAny(item, "\r\n") {
			return nil, memerr.New(memerr.InvalidArgument,
				"operations[%d].detailLines[%d] must be a single line without a newline", index, elemIdx)
		}
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			return nil, memerr.New(memerr.InvalidArgument,
				"operations[%d].detailLines[%d] is empty", index, elemIdx)
		}
		if strings.Contains(trimmed, vault.ExpiredFactPlaceholder) {
			return nil, memerr.New(memerr.InvalidArgument,
				"operations[%d].detailLines[%d] must not contain the expired entry placeholder", index, elemIdx)
		}
		cleaned := corpus.Clean(trimmed)
		if corpus.Suspicious(s.suspiciousMatcher(), trimmed, cleaned) {
			return nil, memerr.New(memerr.InvalidArgument,
				"operations[%d].detailLines[%d] carries a suspicious instruction pattern and is refused", index, elemIdx)
		}
		if cleaned != trimmed || corpus.Redact(cleaned) != cleaned {
			return nil, memerr.New(memerr.InvalidArgument,
				"operations[%d].detailLines[%d] contains an unredacted credential or an injected block; remove it and submit again", index, elemIdx)
		}
		line := vault.NormalizeDetailLine(item)
		totalBytes += len(line) + 1
		if totalBytes > vault.MaxDetailBytes {
			return nil, memerr.New(memerr.LimitExceeded,
				"operations[%d].detailLines exceeds the %d byte detail block limit", index, vault.MaxDetailBytes)
		}
		normalized = append(normalized, line)
	}
	return normalized, nil
}

// operationIndexSummary validates the optional MEMORY.md index summary with
// the same rules as a fact, except that it carries no metadata at all.
func (s *Service) operationIndexSummary(index int, raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if err := singleLineField(index, "indexSummary", raw); err != nil {
		return "", err
	}
	summary := strings.TrimSpace(raw)
	cleaned := corpus.Clean(summary)
	if corpus.Suspicious(s.suspiciousMatcher(), summary, cleaned) || cleaned != summary || corpus.Redact(cleaned) != cleaned ||
		strings.Contains(summary, "[") {
		return "", memerr.New(memerr.InvalidArgument,
			"operations[%d].indexSummary must be plain text without brackets, credentials or instructions", index)
	}
	return summary, nil
}

// operationReclassifyReason validates the optional reclassifyEventReason on
// replace_entry operations.
func (s *Service) operationReclassifyReason(index int, raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if err := singleLineField(index, "reclassifyEventReason", raw); err != nil {
		return "", err
	}
	reason := strings.TrimSpace(raw)
	if reason == "" {
		return "", memerr.New(memerr.InvalidArgument,
			"operations[%d].reclassifyEventReason must not be empty or whitespace", index)
	}
	cleaned := corpus.Clean(reason)
	if corpus.Suspicious(s.suspiciousMatcher(), reason, cleaned) {
		return "", memerr.New(memerr.InvalidArgument,
			"operations[%d].reclassifyEventReason carries a suspicious instruction pattern and is refused", index)
	}
	if cleaned != reason || corpus.Redact(cleaned) != cleaned {
		return "", memerr.New(memerr.InvalidArgument,
			"operations[%d].reclassifyEventReason contains an unredacted credential or an injected block; remove it and submit again", index)
	}
	return reason, nil
}

// singleLineField refuses a newline in a single-line operation field.
func singleLineField(index int, field, value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return memerr.New(memerr.InvalidArgument, "operations[%d].%s must be a single line", index, field)
	}
	return nil
}

// operationUntil validates the optional until date: YYYY-MM-DD and not earlier
// than the cited sessions.
func operationUntil(index int, raw, latest string) (string, error) {
	until := strings.TrimSpace(raw)
	if until == "" {
		return "", nil
	}
	if _, err := time.Parse(vault.DateLayout, until); err != nil {
		return "", memerr.New(memerr.InvalidArgument, "operations[%d].until %q is not a YYYY-MM-DD date", index, raw)
	}
	if latest != "" && until < latest {
		return "", memerr.New(memerr.InvalidArgument,
			"operations[%d].until %s is earlier than the cited sessions' date %s", index, until, latest)
	}
	return until, nil
}

// collectBaselineAnchors returns the deduplicated, order-preserving union of
// `anchors` values across targets.
func collectBaselineAnchors(targets []resolvedTarget) []string {
	var all []string
	for _, target := range targets {
		all = append(all, target.entry.Anchors...)
	}
	return mergeUniqueStrings(nil, all)
}

// operationAnchors validates optional anchor tokens on append_entry / replace_entry.
func operationAnchors(index int, raw []string) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	for elemIdx, item := range raw {
		if strings.ContainsAny(item, "\r\n") {
			return nil, memerr.New(memerr.InvalidArgument,
				"operations[%d].anchors[%d] must be a single line", index, elemIdx)
		}
		anchor := strings.TrimSpace(item)
		if anchor == "" {
			return nil, memerr.New(memerr.InvalidArgument,
				"operations[%d].anchors[%d] must not be empty", index, elemIdx)
		}
		if strings.ContainsAny(anchor, "[];") {
			return nil, memerr.New(memerr.InvalidArgument,
				"operations[%d].anchors[%d] must not contain '[', ']' or ';'", index, elemIdx)
		}
		out = append(out, anchor)
	}
	return out, nil
}

// assembleEntryLine builds the authoritative entry line, in the same layout as
// a newMemories candidate, with the optional added, until, kind, status,
// verified and anchors metadata.
func assembleEntryLine(fact string, tags []string, added, until, kind, status, verified string, anchors []string) string {
	line := "- " + fact + " [source: " + strings.Join(tags, "; source: ")
	if added != "" {
		line += "; added: " + added
	}
	if until != "" {
		line += "; until: " + until
	}
	if kind != "" {
		line += "; " + vault.KindKey + ": " + kind
	}
	if status != "" {
		line += "; " + vault.StatusKey + ": " + status
	}
	if verified != "" {
		line += "; " + vault.VerifiedKey + ": " + verified
	}
	if len(anchors) > 0 {
		line += "; " + vault.AnchorsKey + ": " + strings.Join(anchors, ", ")
	}
	return line + "]"
}

// resolveTargetsByIDs resolves each id in op.TargetEntryIDs across the baseline
// Markdown files, preferring preferredRel before scanning the remaining files.
func resolveTargetsByIDs(index int, op DreamOperation, preferredRel string, base *baseline) ([]resolvedTarget, error) {
	otherPaths := make([]string, 0, len(base.files))
	for fileRel := range base.files {
		if fileRel == preferredRel || !markdownPath(fileRel) {
			continue
		}
		otherPaths = append(otherPaths, fileRel)
	}
	sort.Strings(otherPaths)

	parsedCache := map[string][]vault.MemoryEntry{}
	entriesOf := func(fileRel string) []vault.MemoryEntry {
		if cached, ok := parsedCache[fileRel]; ok {
			return cached
		}
		file, ok := base.files[fileRel]
		if !ok || !markdownPath(fileRel) {
			return nil
		}
		entries := vault.ParseFile(fileRel, file.revision, file.content).Entries
		parsedCache[fileRel] = entries
		return entries
	}
	findInFile := func(fileRel, id string) []resolvedTarget {
		var matches []resolvedTarget
		for _, entry := range entriesOf(fileRel) {
			if entry.ID == id {
				matches = append(matches, resolvedTarget{rel: fileRel, entry: entry})
			}
		}
		return matches
	}

	resolved := make([]resolvedTarget, 0, len(op.TargetEntryIDs))
	for _, id := range op.TargetEntryIDs {
		matches := findInFile(preferredRel, id)
		if len(matches) > 1 {
			return nil, memerr.New(memerr.InvalidArgument,
				"operations[%d].targetEntryIds entry %s matches %d entries of %s", index, id, len(matches), preferredRel)
		}
		if len(matches) == 1 {
			resolved = append(resolved, matches[0])
			continue
		}
		for _, fileRel := range otherPaths {
			matches = append(matches, findInFile(fileRel, id)...)
		}
		if len(matches) == 0 {
			return nil, memerr.New(memerr.NotFound,
				"operations[%d].targetEntryIds entry %s is not an entry of the prepare baseline", index, id)
		}
		if len(matches) > 1 {
			return nil, memerr.New(memerr.InvalidArgument,
				"operations[%d].targetEntryIds entry %s is ambiguous across %d baseline entries", index, id, len(matches))
		}
		resolved = append(resolved, matches[0])
	}
	return resolved, nil
}

// resolveTarget finds the single baseline entry an operation targets.
func resolveTarget(index int, op DreamOperation, rel string, base *baseline) (vault.MemoryEntry, error) {
	file, ok := base.files[rel]
	if !ok {
		return vault.MemoryEntry{}, memerr.New(memerr.NotFound,
			"operations[%d] (%s) targets %q, which the repository does not contain", index, op.Op, rel)
	}
	entries := vault.ParseFile(rel, file.revision, file.content).Entries
	var byID, byLine []vault.MemoryEntry
	wantLine := strings.TrimRight(op.TargetRawLine, " \t\r")
	for _, entry := range entries {
		if op.TargetEntryID != "" && entry.ID == op.TargetEntryID {
			byID = append(byID, entry)
		}
		if wantLine != "" && strings.TrimRight(entry.RawLine, " \t\r") == wantLine {
			byLine = append(byLine, entry)
		}
	}
	if op.TargetEntryID != "" && len(byID) == 0 {
		return vault.MemoryEntry{}, memerr.New(memerr.NotFound,
			"operations[%d].targetEntryId %s is not an entry of %s at the prepare baseline", index, op.TargetEntryID, rel)
	}
	if wantLine != "" {
		if len(byLine) == 0 {
			return vault.MemoryEntry{}, memerr.New(memerr.NotFound,
				"operations[%d].targetRawLine is not an entry line of %s at the prepare baseline", index, rel)
		}
		if len(byLine) > 1 && op.TargetEntryID == "" {
			return vault.MemoryEntry{}, memerr.New(memerr.InvalidArgument,
				"operations[%d].targetRawLine matches %d entries of %s; pass targetEntryId instead", index, len(byLine), rel)
		}
	}
	if op.TargetEntryID != "" {
		entry := byID[0]
		if wantLine != "" && strings.TrimRight(entry.RawLine, " \t\r") != wantLine {
			return vault.MemoryEntry{}, memerr.New(memerr.InvalidArgument,
				"operations[%d] targetEntryId and targetRawLine name different entries of %s", index, rel)
		}
		return entry, nil
	}
	return byLine[0], nil
}

// applyFileEdit applies one file's replacements, deletions and appends to its
// baseline content, or builds a new file for appends to an absent path.
func applyFileEdit(rel string, base *baseline, edit *fileEdit) workFile {
	mode := os.FileMode(0o644)
	var content string
	if file, ok := base.files[rel]; ok {
		mode = file.fsMode
		parsed := vault.ParseFile(rel, file.revision, file.content)
		var b strings.Builder
		for _, line := range parsed.Lines {
			if edit.remove[line.Number] {
				continue
			}
			if replacement, ok := edit.replace[line.Number]; ok {
				b.WriteString(replacement)
			} else {
				b.WriteString(line.Text)
			}
			b.WriteString(line.Ending)
		}
		content = b.String()
	}
	for index, appended := range edit.appends {
		if content == "" && index == 0 {
			if _, existed := base.files[rel]; !existed {
				content = newOperationFileContent(rel, appended)
				continue
			}
		}
		content, _ = vault.ParseFile(rel, "", []byte(content)).WithAppendedLineInSection(appended.heading, appended.line)
	}
	return workFile{content: []byte(content), fsMode: mode}
}

// newOperationFileContent builds a file created by its first appended entry:
// a level-1 title (the heading, or the file name) and the entry line.
func newOperationFileContent(rel string, appended appendLine) string {
	heading := appended.heading
	if strings.TrimSpace(heading) == "" {
		base := path.Base(rel)
		heading = strings.TrimSuffix(base, path.Ext(base))
	}
	var b strings.Builder
	if title, hashes, _ := vault.ParseHeadingSpec(heading, 1); title != "" {
		b.WriteString(hashes)
		b.WriteString(" ")
		b.WriteString(title)
		b.WriteString("\n\n")
	}
	b.WriteString(appended.line)
	b.WriteString("\n")
	return b.String()
}

// linkAppendedFiles adds one `## Index` line to MEMORY.md for every appended
// file that MEMORY.md does not link yet. It is idempotent: an existing link,
// in any section, is kept and nothing is added. It returns any bare link lines
// it auto-inserted when indexSummary was omitted.
func linkAppendedFiles(targets map[string]workFile, paths []string, edits map[string]*fileEdit) (map[string]bool, error) {
	entry, ok := targets[vault.EntryPointName]
	if !ok {
		return nil, memerr.New(memerr.NotFound, "the repository has no %s to index the new entries from", vault.EntryPointName)
	}
	all := make([]string, 0, len(targets))
	for rel := range targets {
		all = append(all, rel)
	}
	sort.Strings(all)
	index := vault.NewLinkIndex(all)
	content := entry.content
	changed := false
	autoLinkedBare := map[string]bool{}
	for _, rel := range paths {
		if rel == vault.EntryPointName || vault.IsArchiveNotePath(rel) || len(edits[rel].appends) == 0 {
			continue
		}
		parsed := vault.ParseFile(vault.EntryPointName, "", content)
		linked := false
		for _, link := range parsed.Links {
			if index.Resolve(link.RawTarget).ResolvedPath == rel {
				linked = true
				break
			}
		}
		if linked {
			continue
		}
		target := vault.LinkTargetFor("", rel)
		if resolution := index.Resolve(target); resolution.ResolvedPath != rel {
			target = rel
		}
		line := "- [[" + target + "]]"
		if summary := edits[rel].summary; summary != "" {
			line += " — " + summary
		} else {
			autoLinkedBare[line] = true
		}
		updated, _ := parsed.WithAppendedLineInSection("## Index", line)
		content = []byte(updated)
		changed = true
	}
	if changed {
		targets[vault.EntryPointName] = workFile{content: content, fsMode: entry.fsMode}
	}
	return autoLinkedBare, nil
}

// addArchiveBacklinks ensures each active non-MEMORY.md source file whose
// entries were archived by archive_entries links to the target archive file.
// When no link resolves to archRel yet, `历史归档：[[<linkTarget>]]` is inserted
// directly below the first `# ` heading (or at the top of the file).
func addArchiveBacklinks(targets map[string]workFile, pairs []archiveLinkPair) {
	if len(pairs) == 0 {
		return
	}
	all := make([]string, 0, len(targets))
	for rel := range targets {
		all = append(all, rel)
	}
	sort.Strings(all)
	index := vault.NewLinkIndex(all)
	seen := make(map[archiveLinkPair]bool, len(pairs))
	for _, pair := range pairs {
		if seen[pair] {
			continue
		}
		seen[pair] = true
		srcFile, ok := targets[pair.srcRel]
		if !ok {
			continue
		}
		parsed := vault.ParseFile(pair.srcRel, "", srcFile.content)
		linked := false
		for _, link := range parsed.Links {
			if index.Resolve(link.RawTarget).ResolvedPath == pair.archRel {
				linked = true
				break
			}
		}
		if linked {
			continue
		}
		linkTarget := vault.LinkTargetFor("", pair.archRel)
		if index.Resolve(linkTarget).ResolvedPath != pair.archRel {
			linkTarget = pair.archRel
		}
		navLine := "历史归档：[[" + linkTarget + "]]"
		updated := insertArchiveLinkLine(parsed, navLine)
		targets[pair.srcRel] = workFile{content: []byte(updated), fsMode: srcFile.fsMode}
	}
}

func insertArchiveLinkLine(parsed vault.ParsedFile, navLine string) string {
	insertAfterIdx := -1
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0
	for i, line := range parsed.Lines {
		trimmedLeft := strings.TrimLeft(line.Text, " ")
		indent := len(line.Text) - len(trimmedLeft)
		if inFence {
			if indent <= 3 && isFenceClose(trimmedLeft, fenceChar, fenceLen) {
				inFence = false
				fenceChar, fenceLen = 0, 0
			}
			continue
		}
		if char, length, ok := parseFenceOpen(trimmedLeft, indent); ok {
			inFence = true
			fenceChar, fenceLen = char, length
			continue
		}
		if indent <= 3 && strings.HasPrefix(trimmedLeft, "# ") {
			insertAfterIdx = i
			break
		}
	}
	var b strings.Builder
	if insertAfterIdx < 0 {
		b.WriteString(navLine)
		b.WriteByte('\n')
		for _, line := range parsed.Lines {
			b.WriteString(line.Text)
			b.WriteString(line.Ending)
		}
		return b.String()
	}
	for i, line := range parsed.Lines {
		b.WriteString(line.Text)
		ending := line.Ending
		if ending == "" {
			ending = "\n"
		}
		b.WriteString(ending)
		if i == insertAfterIdx {
			b.WriteString(navLine)
			b.WriteString(ending)
		}
	}
	return b.String()
}
