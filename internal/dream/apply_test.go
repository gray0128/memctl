package dream

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// This file verifies the explicit-apply validation of stage D-2 (T036): the
// ordered change list is turned into an apply plan, a wrong patch hash is
// refused, a moved baseline marks the proposal stale and a mode change is
// rejected instead of committing a different revision.

func proposeLocalNewFile(t *testing.T, path, fact string) (*Service, ProposeResult) {
	t.Helper()
	hermeticHome(t)
	repo := initLocalRepo(t)
	service := newTestService(t, repo, t.TempDir())
	project := filepath.Join(t.TempDir(), "memctl")
	seedDigest(t, service, "claude-code", "sess-apply", project, 0, "seed fact")

	ctx := context.Background()
	bundle, err := service.PrepareLocal(ctx, PrepareRequest{Cwd: project})
	if err != nil {
		t.Fatalf("PrepareLocal: %v", err)
	}
	result, err := service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:             OpAppendEntry,
			Path:           path,
			Fact:           fact,
			SessionIndices: []int{0},
		}},
	})
	if err != nil {
		t.Fatalf("ProposeLocal: %v", err)
	}
	return service, result
}

func TestPrepareApplyBuildsOrderedPlan(t *testing.T) {
	service, proposal := proposeLocalNewFile(t, "new.md", "added")
	ctx := context.Background()

	plan, err := service.PrepareApply(ctx, proposal.ProposalID, proposal.PatchHash)
	if err != nil {
		t.Fatalf("PrepareApply: %v", err)
	}
	if plan.ProposalID != proposal.ProposalID || plan.BaseRevision == "" {
		t.Fatalf("plan does not quote the proposal: %+v", plan)
	}
	if len(plan.Changes) != 2 {
		t.Fatalf("plan changes = %+v, want 2", plan.Changes)
	}
	byPath := map[string]ApplyChange{}
	for _, change := range plan.Changes {
		byPath[change.Path] = change
	}
	if got := byPath["MEMORY.md"]; got.Action != ChangeUpdate || got.Content == "" || got.ExpectedRevision == "" {
		t.Fatalf("update change = %+v", got)
	}
	if got := byPath["new.md"]; got.Action != ChangeCreate || got.ExpectedRevision != "absent" || !strings.Contains(got.Content, "- added [source: ") {
		t.Fatalf("create change = %+v", got)
	}

	// A wrong hash is refused without changing the proposal.
	if _, err := service.PrepareApply(ctx, proposal.ProposalID, "sha256:not-the-hash"); !contractCode(err, "INVALID_ARGUMENT") {
		t.Fatalf("wrong hash: err=%v, want INVALID_ARGUMENT", err)
	}
	if _, err := service.PrepareApply(ctx, "dp-00000000000000000000000000000000", proposal.PatchHash); !contractCode(err, "NOT_FOUND") {
		t.Fatalf("unknown proposal: err=%v, want NOT_FOUND", err)
	}
}

func TestPrepareApplyRejectsStaleAndModeChange(t *testing.T) {
	service, proposal := proposeLocalNewFile(t, "new.md", "added")
	ctx := context.Background()

	// A mode change cannot be reproduced by the managed write, so it is
	// rejected instead of committing under the original planned revision.
	value, err := service.store.Load(proposal.ProposalID)
	if err != nil {
		t.Fatalf("load record: %v", err)
	}
	entry := value.Planned["new.md"]
	entry.GitMode = "100755"
	value.Planned["new.md"] = entry
	if err := service.store.Save(value); err != nil {
		t.Fatalf("save record: %v", err)
	}
	if _, err := service.PrepareApply(ctx, proposal.ProposalID, proposal.PatchHash); !contractCode(err, "UNSUPPORTED") {
		t.Fatalf("mode change: err=%v, want UNSUPPORTED", err)
	}

	// A stale proposal cannot be applied at all.
	if err := service.MarkStale(ctx, proposal.ProposalID); err != nil {
		t.Fatalf("MarkStale: %v", err)
	}
	if _, err := service.PrepareApply(ctx, proposal.ProposalID, proposal.PatchHash); !contractCode(err, "PROPOSAL_STALE") {
		t.Fatalf("stale proposal: err=%v, want PROPOSAL_STALE", err)
	}
	if err := service.MarkApplying(ctx, proposal.ProposalID); !contractCode(err, "PROPOSAL_STALE") {
		t.Fatalf("reopening a stale proposal: err=%v, want PROPOSAL_STALE", err)
	}
}

func TestMarkAppliedIsTerminal(t *testing.T) {
	service, proposal := proposeLocalNewFile(t, "extra.md", "added")
	ctx := context.Background()

	if err := service.MarkApplying(ctx, proposal.ProposalID); err != nil {
		t.Fatalf("MarkApplying: %v", err)
	}
	if err := service.MarkApplied(ctx, proposal.ProposalID, "abc123"); err != nil {
		t.Fatalf("MarkApplied: %v", err)
	}
	stored, err := service.Load(ctx, proposal.ProposalID)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if stored.AppliedAt == "" {
		t.Fatalf("AppliedAt was not recorded on MarkApplied: %+v", stored)
	}
	// The idempotent repeat is accepted; moving an applied proposal forward is
	// not.
	if err := service.MarkApplied(ctx, proposal.ProposalID, "abc123"); err != nil {
		t.Fatalf("idempotent MarkApplied: %v", err)
	}
	storedAgain, err := service.Load(ctx, proposal.ProposalID)
	if err != nil {
		t.Fatalf("Load again: %v", err)
	}
	if storedAgain.AppliedAt != stored.AppliedAt {
		t.Fatalf("idempotent MarkApplied overwrote AppliedAt: %q -> %q", stored.AppliedAt, storedAgain.AppliedAt)
	}
	if err := service.MarkApplied(ctx, proposal.ProposalID, "other"); !contractCode(err, "INVALID_ARGUMENT") {
		t.Fatalf("reapplying with another commit: err=%v, want INVALID_ARGUMENT", err)
	}
	if _, err := service.PrepareApply(ctx, proposal.ProposalID, proposal.PatchHash); !contractCode(err, "INVALID_ARGUMENT") {
		t.Fatalf("applying an applied proposal: err=%v, want INVALID_ARGUMENT", err)
	}
}
