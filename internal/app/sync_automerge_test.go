package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/syncer"
	"github.com/gray0128/memctl/internal/vault"
)

func setupTwoSyncedClones(t *testing.T) (ctx context.Context, bare string, appA *App, repoA string, appB *App, repoB string) {
	t.Helper()
	isolateGit(t)
	ctx = context.Background()

	bare = filepath.Join(t.TempDir(), "origin.git")
	runGit(t, filepath.Dir(bare), "init", "-q", "--bare", "-b", "main", bare)

	repoA = t.TempDir()
	if err := git.Init(ctx, repoA); err != nil {
		t.Fatalf("git init A: %v", err)
	}
	runGit(t, repoA, "config", "user.name", "Clone A")
	runGit(t, repoA, "config", "user.email", "a@example.invalid")
	if err := os.MkdirAll(filepath.Join(repoA, "notes"), 0o755); err != nil {
		t.Fatalf("mkdir notes: %v", err)
	}
	writeTestFile(t, filepath.Join(repoA, "MEMORY.md"), "# Memory\n\n## Index\n\n- [[notes/agent-hub]] — Agent Hub\n", 0o644)
	writeTestFile(t, filepath.Join(repoA, "notes", "agent-hub.md"), "# Agent Hub\n\n## Decisions\n\n- initial decision [source: agent://a/init/1; added: 2026-12-10]\n", 0o644)
	runGit(t, repoA, "add", "--", "MEMORY.md", "notes/agent-hub.md")
	runGit(t, repoA, "commit", "-q", "-m", "init")
	runGit(t, repoA, "remote", "add", "origin", bare)

	appA = New(config.Config{
		RepoPath: config.Canonical(repoA),
		StateDir: filepath.Join(t.TempDir(), "stateA"),
	})
	if _, err := appA.Init(ctx, InitOptions{RemoteURL: bare, ConfirmPrivate: true, Interactive: false}); err != nil {
		t.Fatalf("appA Init: %v", err)
	}
	if _, err := appA.SyncWait(ctx, false); err != nil {
		t.Fatalf("appA initial SyncWait: %v", err)
	}

	repoB = filepath.Join(t.TempDir(), "cloneB")
	if err := git.Clone(ctx, git.Options{NonInteractive: true}, bare, repoB); err != nil {
		t.Fatalf("git clone B: %v", err)
	}
	runGit(t, repoB, "config", "user.name", "Clone B")
	runGit(t, repoB, "config", "user.email", "b@example.invalid")
	appB = New(config.Config{
		RepoPath: config.Canonical(repoB),
		StateDir: filepath.Join(t.TempDir(), "stateB"),
	})
	if _, err := appB.Init(ctx, InitOptions{RemoteURL: bare, ConfirmPrivate: true, Interactive: false}); err != nil {
		t.Fatalf("appB Init: %v", err)
	}
	return ctx, bare, appA, repoA, appB, repoB
}

func TestSyncAutoMergesConcurrentAppendEntry(t *testing.T) {
	t.Parallel()
	ctx, _, appA, _, appB, repoB := setupTwoSyncedClones(t)

	// Clone A appends and pushes.
	if _, err := appA.AppendEntry(ctx, AppendEntryRequest{
		FilePath:  "notes/agent-hub.md",
		Heading:   "## Decisions",
		FactText:  "remote decision from macmini",
		Kind:      "event",
		Status:    "verified",
		Agent:     "antigravity",
		SessionID: "sess-a",
		Device:    "MacMini.local",
	}); err != nil {
		t.Fatalf("appA AppendEntry: %v", err)
	}
	if res, err := appA.SyncWait(ctx, false); err != nil || res.RemoteState != syncer.StateSynced {
		t.Fatalf("appA SyncWait: res=%+v err=%v", res, err)
	}

	// Clone B (stale) appends to same file with a new heading -> would conflict under plain rebase.
	if _, err := appB.AppendEntry(ctx, AppendEntryRequest{
		FilePath:  "notes/agent-hub.md",
		Heading:   "## Nodes & Agents",
		FactText:  "local node update from nuc",
		Kind:      "event",
		Status:    "verified",
		Agent:     "discord-bot",
		SessionID: "sess-b",
		Device:    "nuc",
	}); err != nil {
		t.Fatalf("appB AppendEntry: %v", err)
	}

	resB, err := appB.SyncWait(ctx, false)
	if err != nil {
		t.Fatalf("appB SyncWait failed: %v", err)
	}
	if resB.RemoteState != syncer.StateSynced {
		t.Fatalf("appB RemoteState = %s, want synced", resB.RemoteState)
	}

	contentB := readTestFile(t, filepath.Join(repoB, "notes", "agent-hub.md"))
	for _, want := range []string{"initial decision", "remote decision from macmini", "## Nodes & Agents", "local node update from nuc"} {
		if !strings.Contains(contentB, want) {
			t.Fatalf("merged notes/agent-hub.md missing %q:\n%s", want, contentB)
		}
	}
}

func TestSyncAutoMergesConcurrentMemoryIndexUpdates(t *testing.T) {
	t.Parallel()
	ctx, _, appA, repoA, appB, repoB := setupTwoSyncedClones(t)

	// Ensure notes dir exists on both (already has notes/agent-hub.md).
	if _, err := appA.AppendEntry(ctx, AppendEntryRequest{
		FilePath:     "notes/topic-a.md",
		Heading:      "Topic A",
		FactText:     "topic a fact",
		IndexSummary: "Topic A summary",
		Agent:        "antigravity",
		SessionID:    "sess-a",
		Device:       "MacMini.local",
	}); err != nil {
		t.Fatalf("appA AppendEntry new file: %v", err)
	}
	if _, err := appA.SyncWait(ctx, false); err != nil {
		t.Fatalf("appA SyncWait: %v", err)
	}

	if _, err := appB.AppendEntry(ctx, AppendEntryRequest{
		FilePath:     "notes/topic-b.md",
		Heading:      "Topic B",
		FactText:     "topic b fact",
		IndexSummary: "Topic B summary",
		Agent:        "discord-bot",
		SessionID:    "sess-b",
		Device:       "nuc",
	}); err != nil {
		t.Fatalf("appB AppendEntry new file: %v", err)
	}

	resB, err := appB.SyncWait(ctx, false)
	if err != nil || resB.RemoteState != syncer.StateSynced {
		t.Fatalf("appB SyncWait: res=%+v err=%v", resB, err)
	}

	memB := readTestFile(t, filepath.Join(repoB, "MEMORY.md"))
	for _, want := range []string{"[[notes/agent-hub]]", "[[notes/topic-a]]", "[[notes/topic-b]]"} {
		if !strings.Contains(memB, want) {
			t.Fatalf("MEMORY.md missing %q:\n%s", want, memB)
		}
	}
	if _, err := appA.SyncWait(ctx, false); err != nil {
		t.Fatalf("appA follow-up SyncWait: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repoA, "notes", "topic-b.md")); err != nil {
		t.Fatalf("appA missing synced notes/topic-b.md: %v", err)
	}
}

func TestSyncSkipsDuplicateAppendCommit(t *testing.T) {
	t.Parallel()
	ctx, _, appA, _, appB, repoB := setupTwoSyncedClones(t)

	req := AppendEntryRequest{
		FilePath:  "notes/agent-hub.md",
		Heading:   "## Decisions",
		FactText:  "identical fact",
		Agent:     "antigravity",
		SessionID: "same-sid",
		Device:    "same-dev",
	}
	if _, err := appA.AppendEntry(ctx, req); err != nil {
		t.Fatalf("appA AppendEntry: %v", err)
	}
	if _, err := appA.SyncWait(ctx, false); err != nil {
		t.Fatalf("appA SyncWait: %v", err)
	}
	if _, err := appB.AppendEntry(ctx, req); err != nil {
		t.Fatalf("appB AppendEntry: %v", err)
	}

	resB, err := appB.SyncWait(ctx, false)
	if err != nil || resB.RemoteState != syncer.StateSynced {
		t.Fatalf("appB SyncWait duplicate: res=%+v err=%v", resB, err)
	}
	contentB := readTestFile(t, filepath.Join(repoB, "notes", "agent-hub.md"))
	if count := strings.Count(contentB, "identical fact"); count != 1 {
		t.Fatalf("expected 1 occurrence of identical fact, got %d:\n%s", count, contentB)
	}
}

func TestSyncMixedStackFallsBackCleanlyWithoutStaleConflict(t *testing.T) {
	t.Parallel()
	ctx, _, appA, _, appB, _ := setupTwoSyncedClones(t)

	// Clone A appends to notes/agent-hub.md and pushes.
	if _, err := appA.AppendEntry(ctx, AppendEntryRequest{
		FilePath:  "notes/agent-hub.md",
		Heading:   "## Decisions",
		FactText:  "remote decision",
		Agent:     "antigravity",
		SessionID: "sess-a",
		Device:    "MacMini.local",
	}); err != nil {
		t.Fatalf("appA AppendEntry: %v", err)
	}
	if _, err := appA.SyncWait(ctx, false); err != nil {
		t.Fatalf("appA SyncWait: %v", err)
	}

	// Clone B has commit 1 (AppendEntry -> auto-mergeable) followed by commit 2 (WriteFile rewrite -> not auto-mergeable).
	if _, err := appB.AppendEntry(ctx, AppendEntryRequest{
		FilePath:  "notes/agent-hub.md",
		Heading:   "## Decisions",
		FactText:  "local append before rewrite",
		Agent:     "discord-bot",
		SessionID: "sess-b1",
		Device:    "nuc",
	}); err != nil {
		t.Fatalf("appB AppendEntry: %v", err)
	}
	readB, err := appB.ReadFile(ctx, "notes/agent-hub.md")
	if err != nil {
		t.Fatalf("appB ReadFile: %v", err)
	}
	if _, err := appB.Apply(ctx, MutationRequest{
		Agent:     "discord-bot",
		SessionID: "sess-b2",
		Device:    "nuc",
		Changes: []FileChange{{
			Path:             "notes/agent-hub.md",
			ExpectedRevision: readB.FileRevision,
			Action:           ActionPut,
			RawContent:       "# Agent Hub\n\n## Renamed Section\n\n- rewritten completely\n",
		}},
	}); err != nil {
		t.Fatalf("appB Apply: %v", err)
	}

	_, syncErr := appB.SyncWait(ctx, false)
	requireContractCode(t, syncErr, memerr.ContentConflict)

	// Ensure ResolveStatus + ResolveApply does NOT hit CONFLICT_STALE!
	view, err := appB.ResolveStatus(ctx)
	if err != nil {
		t.Fatalf("ResolveStatus: %v", err)
	}
	ontoContent := ""
	if view.Files[0].Onto.Content != nil {
		ontoContent = *view.Files[0].Onto.Content
	}
	applyRes, err := appB.ResolveApply(ctx, false, view.ConflictID, view.BaseRevision, []ResolvedFile{{
		Path:       "notes/agent-hub.md",
		Action:     ActionPut,
		RawContent: ontoContent + "- local append before rewrite\n",
	}})
	if err != nil {
		t.Fatalf("ResolveApply stage 1 failed (must not be CONFLICT_STALE): %v", err)
	}
	if applyRes.Conflict != nil {
		if _, err := appB.ResolveApply(ctx, false, applyRes.Conflict.ConflictID, applyRes.Conflict.BaseRevision, []ResolvedFile{{
			Path:       "notes/agent-hub.md",
			Action:     ActionPut,
			RawContent: "# Agent Hub\n\n## Renamed Section\n\n- rewritten completely\n",
		}}); err != nil {
			t.Fatalf("ResolveApply stage 2 failed: %v", err)
		}
	}
	resB, err := appB.SyncWait(ctx, false)
	if err != nil || resB.RemoteState != syncer.StateSynced {
		t.Fatalf("final SyncWait after resolve failed: res=%+v err=%v", resB, err)
	}
	_ = vault.EntryPointName
}
