package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/lock"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/vault"
)

// TestSnapshotServesStaleInProtectedState verifies the documented stale branch:
// once a complete snapshot exists, a protected state returns it with
// stale: true instead of BUSY.
func TestSnapshotServesStaleInProtectedState(t *testing.T) {
	t.Parallel()
	service, repo := newTestService(t)
	ctx := context.Background()

	fresh, err := service.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if fresh.Stale {
		t.Fatal("a clean repository must not report stale")
	}

	gitDir, err := git.GitDir(ctx, repo)
	if err != nil {
		t.Fatalf("git dir: %v", err)
	}
	held, ok, err := lock.TryAcquire(gitDir)
	if err != nil || !ok {
		t.Fatalf("hold the repository lock: ok=%v err=%v", ok, err)
	}
	defer held.Release()

	stale, err := service.Snapshot(ctx)
	if err != nil {
		t.Fatalf("stale snapshot: %v", err)
	}
	if !stale.Stale {
		t.Fatal("a protected state must return the cached snapshot with stale: true")
	}
	if stale.Revision != fresh.Revision || len(stale.Files) != len(fresh.Files) {
		t.Fatalf("stale snapshot content changed: %+v", stale)
	}
}

// TestConflictStateDoesNotWaitForLock verifies that the read-only conflict view
// takes the lock without waiting, unlike the blocking resolve write path.
func TestConflictStateDoesNotWaitForLock(t *testing.T) {
	t.Parallel()
	service, repo := newTestService(t)
	ctx := context.Background()

	gitDir, err := git.GitDir(ctx, repo)
	if err != nil {
		t.Fatalf("git dir: %v", err)
	}
	held, ok, err := lock.TryAcquire(gitDir)
	if err != nil || !ok {
		t.Fatalf("hold the repository lock: ok=%v err=%v", ok, err)
	}
	defer held.Release()

	start := time.Now()
	_, _, err = service.ConflictState(ctx)
	if err == nil {
		t.Fatal("a conflict read should report the busy repository lock")
	}
	if contractErr, ok := memerr.As(err); !ok || contractErr.Code != memerr.Busy {
		t.Fatalf("expected BUSY, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("conflict read waited %v for the repository lock", elapsed)
	}
}

// TestAuditResolvesRootAndWorkflowSource covers the provenance gap behind the
// audit view's "未记录来源": every commit memctl creates records its source, so
// only history written by something else can lack one. The repository
// initialization commit and an applied Dreaming proposal commit must both
// resolve.
func TestAuditResolvesRootAndWorkflowSource(t *testing.T) {
	isolateGit(t)
	t.Setenv("GIT_AUTHOR_NAME", "Memctl Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "memctl-test@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "Memctl Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "memctl-test@example.invalid")
	repo := t.TempDir()
	service := New(config.Config{
		RepoPath: config.Canonical(repo),
		StateDir: filepath.Join(t.TempDir(), "state"),
	})
	service.SetCommitSource(git.Source{Agent: git.LocalAgent, Device: "laptop"})
	ctx := context.Background()

	if _, err := service.Init(ctx, InitOptions{}); err != nil {
		t.Fatalf("init: %v", err)
	}
	proposal := proposeNewTopic(t, service)
	if _, err := service.ApplyDream(ctx, proposal.ProposalID, proposal.PatchHash); err != nil {
		t.Fatalf("apply dream: %v", err)
	}

	page, err := service.Audit(ctx, AuditQuery{Limit: 2})
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(page.Commits) != 2 {
		t.Fatalf("audit returned %d commits, want 2", len(page.Commits))
	}
	applied := page.Commits[0]
	if applied.Subject != "memctl dream apply" {
		t.Fatalf("newest commit = %q", applied.Subject)
	}
	if applied.Agent != git.LocalAgent || applied.Device != "laptop" {
		t.Fatalf("dream apply commit source = %+v, want agent %q on laptop", applied, git.LocalAgent)
	}
	root := page.Commits[1]
	if root.Subject != "Initialize memory repository" {
		t.Fatalf("second commit = %q", root.Subject)
	}
	if root.Agent != git.LocalAgent || root.Device != "laptop" {
		t.Fatalf("root commit source = %+v, want agent %q on laptop", root, git.LocalAgent)
	}
}

func TestListEntriesSortAddedDesc(t *testing.T) {
	t.Parallel()
	service, repo := newTestService(t)
	ctx := context.Background()

	applyPut(t, service, repo, "alpha.md", "# Alpha\n\n- old note [added: 2026-11-28]\n- undated note\n", vault.AbsentRevision)
	applyPut(t, service, repo, "zeta.md", "# Zeta\n\n- latest note [added: 2026-12-01]\n- middle note [added: 2026-11-30]\n", vault.AbsentRevision)

	page, err := service.ListEntries(ctx, EntryQuery{Sort: EntrySortAddedDesc})
	if err != nil {
		t.Fatalf("ListEntries(added_desc): %v", err)
	}
	var got []string
	for _, item := range page.Items {
		if item.FilePath == "MEMORY.md" {
			continue
		}
		got = append(got, item.FactText)
	}
	want := []string{"latest note", "middle note", "old note", "undated note"}
	if len(got) != len(want) {
		t.Fatalf("sorted items = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sorted items = %v, want %v", got, want)
		}
	}

	paged, err := service.ListEntries(ctx, EntryQuery{Sort: EntrySortAddedDesc, Limit: 2, Offset: 0})
	if err != nil {
		t.Fatalf("ListEntries(paged): %v", err)
	}
	if len(paged.Items) != 2 || paged.Items[0].FactText != "latest note" || paged.Items[1].FactText != "middle note" {
		t.Fatalf("paged top 2 = %+v", paged.Items)
	}

	searched, err := service.ListEntries(ctx, EntryQuery{Q: "note", Sort: EntrySortAddedDesc})
	if err != nil {
		t.Fatalf("ListEntries(q + added_desc): %v", err)
	}
	if len(searched.Items) < 3 || searched.Items[0].AddedDate != "2026-12-01" || searched.Items[1].AddedDate != "2026-11-30" {
		t.Fatalf("searched added_desc order = %+v", searched.Items)
	}

	_, err = service.ListEntries(ctx, EntryQuery{Sort: "bogus"})
	if contractErr, ok := memerr.As(err); !ok || contractErr.Code != memerr.InvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT for unsupported sort, got %v", err)
	}
}
