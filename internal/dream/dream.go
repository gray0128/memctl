// Package dream implements the local Dreaming pipeline: it fixes a clean
// repository baseline, prepares unconsumed session digests and static
// diagnostics, validates structured operations or candidate proposals against
// that baseline, and persists a reviewable proposal. None of the prepare or
// propose paths modifies the main repository before an explicit apply. See
// docs/03-workflows-and-dataflows.md section 6,
// docs/02-domain-models-and-contracts.md section 2.3 and
// docs/12-session-corpus-dreaming.md.
package dream

// Proposal status values. StatusGenerating is kept for legacy persisted record
// reconciliation; terminal ready/failed states and applying/applied/stale are
// used by the explicit local prepare/propose/apply workflow.
const (
	StatusGenerating = "generating"
	StatusReady      = "ready"
	StatusApplying   = "applying"
	StatusApplied    = "applied"
	StatusStale      = "stale"
	StatusFailed     = "failed"
)

// Change actions of one ordered proposal change.
const (
	ChangeCreate = "create"
	ChangeUpdate = "update"
	ChangeDelete = "delete"
)

// Documented runtime limits. They mirror the request limits of
// docs/02-domain-models-and-contracts.md section 4.1 and the text limit of
// internal/vault.
const (
	// MaxChanges bounds the number of files one proposal may touch.
	MaxChanges = 100
	// MaxChangeBytes bounds the total planned content of one proposal.
	MaxChangeBytes = 8 << 20
	// MaxPatchBytes bounds the human-readable unified diff stored with a
	// proposal. A larger diff is replaced by a truncation notice; the ordered
	// change list remains authoritative.
	MaxPatchBytes = 4 << 20
	// DefaultListLimit is the page size of a proposal listing without an
	// explicit limit.
	DefaultListLimit = 50
	// MaxListLimit bounds one proposal listing page.
	MaxListLimit = 200
)

// Change is one ordered entry of a proposal. Path uses `/` separators and is
// root-relative to the exported memory tree. BaseRevision is the file revision
// at the fixed baseline (absent for a creation) and PlannedRevision binds the
// proposed content, so patchHash does not depend on the rendered patch text.
type Change struct {
	Path            string `json:"path"`
	Action          string `json:"action"`
	BaseRevision    string `json:"baseRevision,omitempty"`
	PlannedRevision string `json:"plannedRevision"`
	Patch           string `json:"patch,omitempty"`
}

// RunnerLocal names the local current-agent整理 path: the proposal was
// produced from SessionDigest material inside the owning agent session, with no
// remote model call. See docs/12-session-corpus-dreaming.md section 2.3.
const RunnerLocal = "local-agent"

// Proposal is the DreamProposal of docs/02-domain-models-and-contracts.md
// section 2.3. It is persisted under $STATE/repos/<repoId>/proposals and stays
// queryable after the generating process exits.
type Proposal struct {
	ProposalID   string `json:"proposalId"`
	RepoID       string `json:"repoId"`
	BaseRevision string `json:"baseRevision"`
	BaseHead     string `json:"baseHead"`
	Runner       string `json:"runner"`
	Status       string `json:"status"`
	// HeadDrifted is a derived read-only flag populated when a ready proposal's
	// baseHead no longer matches the repository's current branch commit. It is
	// never persisted to disk.
	HeadDrifted bool `json:"headDrifted,omitempty"`
	// TargetDrifted is a derived read-only flag populated when any target file
	// of a ready proposal drifted from its baseline in a way that cannot be
	// reconciled by merging appended MEMORY.md ## Index links. It is never
	// persisted to disk.
	TargetDrifted bool     `json:"targetDrifted,omitempty"`
	PatchHash     string   `json:"patchHash,omitempty"`
	Diff          string   `json:"diff,omitempty"`
	Changes       []Change `json:"changes,omitempty"`
	// SessionsScanned and NewMemoriesExtracted are only recorded for a
	// local-agent proposal: how many unconsumed digests the bundle carried and
	// how many candidates survived the provenance guard.
	SessionsScanned      int      `json:"sessionsScanned,omitempty"`
	NewMemoriesExtracted int      `json:"newMemoriesExtracted,omitempty"`
	Warnings             []string `json:"warnings"`
	CreatedAt            string   `json:"createdAt"`
	AppliedAt            string   `json:"appliedAt,omitempty"`
	AppliedCommit        string   `json:"appliedCommit,omitempty"`
	Error                string   `json:"error,omitempty"`
}

// CorpusDigest binds one SessionDigest file to the content hash read at
// prepare time. The apply path recomputes it before writing consumedBy, so a
// digest that was re-distilled in between is never marked as consumed by a
// proposal that saw different material.
type CorpusDigest struct {
	File     string `json:"file"`
	Revision string `json:"revision"`
}

// Source identifies the repository and state root the service operates on.
// RepoPath is the canonical absolute repository root; RepoID is its local
// state partition key.
type Source struct {
	RepoPath string
	RepoID   string
	StateDir string
}

// plannedFile is the internal apply input of one create or update change: the
// exact bytes produced for the proposal and the Git mode they were read with.
// It is persisted with the proposal record but deliberately not part of the
// DreamProposal API shape. See
// docs/03-workflows-and-dataflows.md section 6 steps 5-6.
type plannedFile struct {
	Content string `json:"content"`
	GitMode string `json:"gitMode"`
	// BaseGitMode is the fixed baseline mode. An apply rejects a proposal that
	// changes the mode because the managed write preserves it.
	BaseGitMode string `json:"baseGitMode,omitempty"`
}

// ApplyChange is one validated change of an applyable proposal.
type ApplyChange struct {
	Path             string
	Action           string
	ExpectedRevision string
	Content          string
}

// ApplyPlan is the validated, ordered change set of one proposal that
// app.ApplyDream hands to the managed transaction. It carries no repository
// state: the caller revalidates the baseline under the repository lock.
type ApplyPlan struct {
	ProposalID           string
	BaseRevision         string
	BaseHead             string
	Changes              []ApplyChange
	AllowedEventRemovals []string
}
