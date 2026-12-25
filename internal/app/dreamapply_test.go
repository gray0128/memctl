package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/memerr"
)

// This file verifies the explicit Dreaming apply of stage D-2 (T036) at the
// application layer: an ordered proposal commits through the managed
// transaction, a repeated apply returns the original commit, a moved baseline
// is refused and an interrupted apply recovers without committing twice.

// proposeLocalWithOps prepares a local bundle with one live digest and submits
// the given structured operations to DreamProposeLocal, returning the stored
// ready proposal.
func proposeLocalWithOps(t *testing.T, service *App, now time.Time, ops ...dream.DreamOperation) dream.Proposal {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()

	dreamSvc := dream.NewService(dream.Source{
		RepoPath: config.Canonical(service.cfg.RepoPath),
		RepoID:   config.RepoID(service.cfg.RepoPath),
		StateDir: service.cfg.StateDir,
	})
	if !now.IsZero() {
		dreamSvc.Now = func() time.Time { return now }
	} else {
		now = time.Now().UTC()
	}
	service.SetDreamService(dreamSvc)

	project := filepath.Join(t.TempDir(), "memctl")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatalf("create project: %v", err)
	}
	day := now.UTC().Format("2006-01-02")
	cache := corpus.OpenCache(service.cfg.StateDir, config.RepoID(service.cfg.RepoPath))
	if err := cache.Save(corpus.Digest{
		SchemaVersion: corpus.SchemaVersion,
		Agent:         "claude-code",
		SessionID:     "sess-app",
		SourceTag:     "agent://device-1/claude-code/sess-app",
		Date:          day,
		UpdatedAt:     now.UTC().Format(time.RFC3339),
		CwdBase:       corpus.CwdBase(project),
		CwdKey:        corpus.CwdKey(project),
		Turns:         []corpus.Turn{{User: "apply dream test", Assistant: "ok"}},
	}); err != nil {
		t.Fatalf("save digest: %v", err)
	}

	bundle, err := service.DreamPrepareLocal(ctx, dream.PrepareRequest{Cwd: project})
	if err != nil {
		t.Fatalf("DreamPrepareLocal: %v", err)
	}
	result, err := service.DreamProposeLocal(ctx, dream.DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations:   ops,
	})
	if err != nil {
		t.Fatalf("DreamProposeLocal: %v", err)
	}
	proposal, err := service.DreamProposal(ctx, result.ProposalID)
	if err != nil {
		t.Fatalf("DreamProposal: %v", err)
	}
	return proposal
}

// proposeNewTopic generates one ready local-agent proposal that creates new.md
// and links it from MEMORY.md.
func proposeNewTopic(t *testing.T, service *App) dream.Proposal {
	t.Helper()
	return proposeLocalWithOps(t, service, time.Time{}, dream.DreamOperation{
		Op:             dream.OpAppendEntry,
		Path:           "new.md",
		Fact:           "added",
		SessionIndices: []int{0},
	})
}

// TestApplyDreamCommitsAndIsIdempotentCoversD04 covers the successful apply and
// the repeated apply of D04: the second call returns the same commit and does
// not create a second commit.
func TestApplyDreamCommitsAndIsIdempotentCoversD04(t *testing.T) {
	service, repo := newTestService(t)
	ctx := context.Background()

	proposal := proposeNewTopic(t, service)
	if proposal.Status != dream.StatusReady || proposal.PatchHash == "" {
		t.Fatalf("proposal = %+v, want ready with a patch hash", proposal)
	}

	result, err := service.ApplyDream(ctx, proposal.ProposalID, proposal.PatchHash)
	if err != nil {
		t.Fatalf("ApplyDream: %v", err)
	}
	if result.Commit == "" {
		t.Fatalf("apply returned no commit: %+v", result)
	}
	// The apply commit carries the Dreaming provenance trailers, so the audit
	// view resolves it instead of reporting an unattributed commit.
	message := runGit(t, repo, "log", "-1", "--format=%B", result.Commit)
	for _, want := range []string{"memctl dream apply", "Memctl-Transaction:", "Agent: "} {
		if !strings.Contains(message, want) {
			t.Fatalf("apply commit message %q is missing %q", message, want)
		}
	}
	if got := readTestFile(t, filepath.Join(repo, "new.md")); !strings.Contains(got, "- added [source: agent://device-1/claude-code/sess-app; added: ") {
		t.Fatalf("created file content = %q", got)
	}
	if got := readTestFile(t, filepath.Join(repo, "MEMORY.md")); got == testInitialMemory {
		t.Fatalf("MEMORY.md was not updated")
	}
	applied, err := service.DreamProposal(ctx, proposal.ProposalID)
	if err != nil {
		t.Fatalf("DreamProposal: %v", err)
	}
	if applied.Status != dream.StatusApplied || applied.AppliedCommit != result.Commit {
		t.Fatalf("applied proposal = %+v, want applied as %s", applied, result.Commit)
	}

	commits := commitCount(t, repo)
	again, err := service.ApplyDream(ctx, proposal.ProposalID, proposal.PatchHash)
	if err != nil {
		t.Fatalf("second ApplyDream: %v", err)
	}
	if again.Commit != result.Commit {
		t.Fatalf("repeated apply commit = %q, want %q", again.Commit, result.Commit)
	}
	if again.SyncState == "" {
		t.Fatalf("repeated apply returned an empty syncState: %+v", again)
	}
	if got := commitCount(t, repo); got != commits {
		t.Fatalf("repeated apply created a commit: %s -> %s", commits, got)
	}
}

// TestApplyDreamRefusesStaleBaselineCoversD02 covers the old-baseline rejection
// of D02: a repository that moved after generation refuses the apply, marks the
// proposal stale and leaves every proposed path untouched.
func TestApplyDreamRefusesStaleBaselineCoversD02(t *testing.T) {
	service, repo := newTestService(t)
	ctx := context.Background()

	proposal := proposeNewTopic(t, service)
	// Move a target file (MEMORY.md with a non-index edit) after generation.
	// Under Wave 2 D10, unrelated files never invalidate a proposal; a modified
	// target file still triggers PROPOSAL_STALE.
	memoryFile, err := service.ReadFile(ctx, "MEMORY.md")
	if err != nil {
		t.Fatalf("read MEMORY.md: %v", err)
	}
	if _, err := service.Apply(ctx, MutationRequest{
		BaseRevision: proposal.BaseRevision,
		Changes: []FileChange{{
			Path:             "MEMORY.md",
			ExpectedRevision: memoryFile.FileRevision,
			Action:           ActionPut,
			RawContent:       memoryFile.RawContent + "- concurrent non-index fact\n",
		}},
	}); err != nil {
		t.Fatalf("target apply: %v", err)
	}

	before := readTestFile(t, filepath.Join(repo, "MEMORY.md"))
	commits := commitCount(t, repo)
	_, applyErr := service.ApplyDream(ctx, proposal.ProposalID, proposal.PatchHash)
	requireContractCode(t, applyErr, memerr.ProposalStale)

	if got := readTestFile(t, filepath.Join(repo, "MEMORY.md")); got != before {
		t.Fatalf("a stale apply modified MEMORY.md")
	}
	if _, statErr := os.Stat(filepath.Join(repo, "new.md")); !os.IsNotExist(statErr) {
		t.Fatalf("a stale apply created new.md (stat err=%v)", statErr)
	}
	if got := commitCount(t, repo); got != commits {
		t.Fatalf("a stale apply created a commit: %s -> %s", commits, got)
	}
	stored, err := service.DreamProposal(ctx, proposal.ProposalID)
	if err != nil {
		t.Fatalf("DreamProposal: %v", err)
	}
	if stored.Status != dream.StatusStale {
		t.Fatalf("proposal status = %q, want stale", stored.Status)
	}
}

// TestApplyDreamRecoversInterruptedApplyCoversD04 covers the interrupted-apply
// half of D04: a crash after the local commit but before the proposal status is
// written must not commit the proposal twice.
func TestApplyDreamRecoversInterruptedApplyCoversD04(t *testing.T) {
	service, repo := newTestService(t)
	ctx := context.Background()

	proposal := proposeNewTopic(t, service)

	service.testFault = func(stage string) error {
		if stage == "after-commit" {
			return errSimulatedCrash
		}
		return nil
	}
	if _, err := service.ApplyDream(ctx, proposal.ProposalID, proposal.PatchHash); err == nil {
		t.Fatal("expected the injected interruption to fail the apply")
	}
	service.testFault = nil

	commits := commitCount(t, repo)
	result, err := service.ApplyDream(ctx, proposal.ProposalID, proposal.PatchHash)
	if err != nil {
		t.Fatalf("retry ApplyDream: %v", err)
	}
	if got := commitCount(t, repo); got != commits {
		t.Fatalf("retry created a second commit: %s -> %s", commits, got)
	}
	head := headHash(t, repo)
	if result.Commit != head {
		t.Fatalf("retry commit = %q, want the existing HEAD %q", result.Commit, head)
	}
	stored, err := service.DreamProposal(ctx, proposal.ProposalID)
	if err != nil {
		t.Fatalf("DreamProposal: %v", err)
	}
	if stored.Status != dream.StatusApplied || stored.AppliedCommit != head {
		t.Fatalf("reconciled proposal = %+v, want applied as %s", stored, head)
	}
}

// TestApplyDreamRefusesToOverwriteManualEdit covers the W06 rule for an
// interrupted apply: a file the user edited by hand after the interruption is
// never overwritten, and the retry stops for manual recovery.
func TestApplyDreamRefusesToOverwriteManualEdit(t *testing.T) {
	service, repo := newTestService(t)
	ctx := context.Background()

	proposal := proposeNewTopic(t, service)

	service.testFault = func(stage string) error {
		if stage == "after-write:0" {
			return errSimulatedCrash
		}
		return nil
	}
	if _, err := service.ApplyDream(ctx, proposal.ProposalID, proposal.PatchHash); err == nil {
		t.Fatal("expected the injected interruption to fail the apply")
	}
	service.testFault = nil

	// The user edits the partially written file before retrying.
	handEdit := "# Memory\n\n## Index\n- [[topic]]\n- hand edit\n"
	writeTestFile(t, filepath.Join(repo, "MEMORY.md"), handEdit, 0o644)
	commits := commitCount(t, repo)

	_, applyErr := service.ApplyDream(ctx, proposal.ProposalID, proposal.PatchHash)
	requireContractCode(t, applyErr, memerr.RecoveryRequired)
	if got := readTestFile(t, filepath.Join(repo, "MEMORY.md")); got != handEdit {
		t.Fatalf("the manual edit was overwritten: %q", got)
	}
	if got := commitCount(t, repo); got != commits {
		t.Fatalf("a refused recovery created a commit: %s -> %s", commits, got)
	}
}

// TestApplyDreamRejectsPatchHashMismatch verifies that a proposal can only be
// applied under the exact patch hash it was reviewed with.
func TestApplyDreamRejectsPatchHashMismatch(t *testing.T) {
	service, repo := newTestService(t)
	ctx := context.Background()

	proposal := proposeNewTopic(t, service)
	commits := commitCount(t, repo)
	_, applyErr := service.ApplyDream(ctx, proposal.ProposalID, "sha256:not-the-hash")
	requireContractCode(t, applyErr, memerr.InvalidArgument)
	if got := commitCount(t, repo); got != commits {
		t.Fatalf("a rejected apply created a commit: %s -> %s", commits, got)
	}
	stored, err := service.DreamProposal(ctx, proposal.ProposalID)
	if err != nil {
		t.Fatalf("DreamProposal: %v", err)
	}
	if stored.Status != dream.StatusReady {
		t.Fatalf("proposal status = %q, want ready after a rejected hash", stored.Status)
	}
}

// TestApplyDreamRefusesDirtyTreeWithoutStaling covers that a dirty worktree is
// a retryable precondition, not a moved baseline: the reviewed proposal must
// stay applyable instead of being turned into a terminal stale record.
func TestApplyDreamRefusesDirtyTreeWithoutStaling(t *testing.T) {
	service, repo := newTestService(t)
	ctx := context.Background()

	proposal := proposeNewTopic(t, service)
	// An untracked file makes the worktree dirty without moving the revision
	// digest a clean checkout would report.
	writeTestFile(t, filepath.Join(repo, "untracked.md"), "# untracked\n", 0o644)

	commits := commitCount(t, repo)
	_, applyErr := service.ApplyDream(ctx, proposal.ProposalID, proposal.PatchHash)
	requireContractCode(t, applyErr, memerr.ExternalChanges)
	if got := commitCount(t, repo); got != commits {
		t.Fatalf("a dirty-tree rejection created a commit: %s -> %s", commits, got)
	}
	stored, err := service.DreamProposal(ctx, proposal.ProposalID)
	if err != nil {
		t.Fatalf("DreamProposal: %v", err)
	}
	if stored.Status != dream.StatusReady {
		t.Fatalf("proposal status = %q, want ready after a dirty-tree rejection", stored.Status)
	}
}

// TestRecoverRollbackRecordsAppliedDream covers the W05 window for an explicit
// apply: the commit exists but the proposal status was not written, and the
// documented recover entry must record the applied status instead of deleting
// the only proof and leaving the proposal stale.
func TestRecoverRollbackRecordsAppliedDream(t *testing.T) {
	service, repo := newTestService(t)
	ctx := context.Background()

	proposal := proposeNewTopic(t, service)

	service.testFault = func(stage string) error {
		if stage == "after-commit" {
			return errSimulatedCrash
		}
		return nil
	}
	if _, err := service.ApplyDream(ctx, proposal.ProposalID, proposal.PatchHash); err == nil {
		t.Fatal("expected the injected interruption to fail the apply")
	}
	service.testFault = nil
	head := headHash(t, repo)

	if _, err := service.RecoverRollback(ctx); err != nil {
		t.Fatalf("RecoverRollback: %v", err)
	}
	stored, err := service.DreamProposal(ctx, proposal.ProposalID)
	if err != nil {
		t.Fatalf("DreamProposal: %v", err)
	}
	if stored.Status != dream.StatusApplied || stored.AppliedCommit != head {
		t.Fatalf("proposal after recovery = %+v, want applied as %s", stored, head)
	}

	commits := commitCount(t, repo)
	again, err := service.ApplyDream(ctx, proposal.ProposalID, proposal.PatchHash)
	if err != nil {
		t.Fatalf("repeated ApplyDream: %v", err)
	}
	if again.Commit != head {
		t.Fatalf("repeated apply commit = %q, want %q", again.Commit, head)
	}
	if got := commitCount(t, repo); got != commits {
		t.Fatalf("repeated apply created a commit: %s -> %s", commits, got)
	}
}
