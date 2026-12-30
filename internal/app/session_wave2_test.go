package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/lock"
	"github.com/gray0128/memctl/internal/vault"
)

func TestSessionStaticPrefixByteIdenticalAcrossSessions(t *testing.T) {
	service, repo := newTestService(t)
	ctx := context.Background()

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatalf("mkdir notes: %v", err)
	}
	if err := os.MkdirAll(service.cfg.StateDir, 0o700); err != nil {
		t.Fatalf("mkdir state: %v", err)
	}
	if err := os.WriteFile(filepath.Join(service.cfg.StateDir, "INSTRUCTIONS.md"), []byte("- User rule alpha\n"), 0o600); err != nil {
		t.Fatalf("write INSTRUCTIONS.md: %v", err)
	}

	writeFile(t, service, ctx, "MEMORY.md", strings.Join([]string{
		"# Memory",
		"",
		"## Working preferences",
		"- Keep static prompt prefixes stable",
		"",
		"## Index",
		"- [[notes/alpha]] — Alpha service",
		"",
	}, "\n"))
	writeFile(t, service, ctx, "notes/alpha.md", strings.Join([]string{
		"# Alpha",
		"",
		"- Alpha listens on port 8080 [source: agent://dev/claude/s0; added: 2026-10-10; kind: state]",
		"",
	}, "\n"))

	projDir := filepath.Join(t.TempDir(), "alpha")
	if err := os.MkdirAll(projDir, 0o700); err != nil {
		t.Fatalf("mkdir projDir: %v", err)
	}

	t.Setenv("AGENT_MEMORY_DEVICE", "dev-one")
	out1, err := service.PrepareSession(ctx, SessionOptions{
		Agent:     "claude",
		SessionID: "sid-alpha-1",
		Cwd:       projDir,
	})
	if err != nil {
		t.Fatalf("PrepareSession 1: %v", err)
	}
	if out1.SyncState != SessionSyncLocal {
		t.Fatalf("out1.SyncState = %q, want %q", out1.SyncState, SessionSyncLocal)
	}

	gitDir, err := git.GitDir(ctx, repo)
	if err != nil {
		t.Fatalf("GitDir: %v", err)
	}
	held, ok, err := lock.TryAcquire(gitDir)
	if err != nil || !ok {
		t.Fatalf("TryAcquire: ok=%v err=%v", ok, err)
	}
	defer held.Release()

	t.Setenv("AGENT_MEMORY_DEVICE", "dev-two")
	out2, err := service.PrepareSession(ctx, SessionOptions{
		Agent:           "codex",
		SessionID:       "sid-beta-2",
		Cwd:             projDir,
		NonBlockingLock: true,
	})
	if err != nil {
		t.Fatalf("PrepareSession 2: %v", err)
	}
	if out2.SyncState != SessionSyncBusy {
		t.Fatalf("out2.SyncState = %q, want %q", out2.SyncState, SessionSyncBusy)
	}

	if !strings.HasPrefix(out1.Body, "----- INSTRUCTIONS -----\n") {
		t.Fatalf("out1.Body does not start with INSTRUCTIONS:\n%s", out1.Body)
	}
	if !strings.HasPrefix(out2.Body, "----- INSTRUCTIONS -----\n") {
		t.Fatalf("out2.Body does not start with INSTRUCTIONS:\n%s", out2.Body)
	}

	idx1 := strings.Index(out1.Body, "[agent-memory] repo=")
	idx2 := strings.Index(out2.Body, "[agent-memory] repo=")
	if idx1 <= 0 || idx2 <= 0 {
		t.Fatalf("missing volatile tail marker: idx1=%d idx2=%d", idx1, idx2)
	}
	if out1.Body[:idx1] != out2.Body[:idx2] {
		t.Fatalf("static prefix differs between sessions:\n--- session 1 ---\n%s\n--- session 2 ---\n%s",
			out1.Body[:idx1], out2.Body[:idx2])
	}
	for _, section := range []string{
		"(user instructions) -----",
		"MEMORY.md -----",
		"----- CURRENT PROJECT MEMORY (alpha) -----",
	} {
		if !strings.Contains(out1.Body[:idx1], section) {
			t.Fatalf("static prefix missing %q:\n%s", section, out1.Body[:idx1])
		}
	}
	if out1.Body[idx1:] == out2.Body[idx2:] {
		t.Fatalf("expected volatile tails to differ:\n%s", out1.Body[idx1:])
	}
	if !strings.Contains(out2.Body[idx2:], "[agent-memory] sync detail:") {
		t.Fatalf("expected sync detail in busy volatile tail:\n%s", out2.Body[idx2:])
	}
}

func TestSessionProjectDashboardExcludesKindEvent(t *testing.T) {
	t.Parallel()
	service, repo := newTestService(t)
	ctx := context.Background()

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatalf("mkdir notes: %v", err)
	}
	writeFile(t, service, ctx, "MEMORY.md", strings.Join([]string{
		"# Memory",
		"",
		"## Index",
		"- [[notes/alpha]] — Alpha service",
		"- [[notes/onlyevent]] — Event-only project",
		"",
	}, "\n"))
	writeFile(t, service, ctx, "notes/alpha.md", strings.Join([]string{
		"# Alpha",
		"",
		"- Active state fact [source: agent://dev/claude/s1; added: 2026-10-15; kind: state]",
		"- Active procedural rule [source: agent://dev/claude/s1; added: 2026-10-14; kind: procedural]",
		"- Untyped legacy fact [source: agent://dev/claude/s1; added: 2026-10-13]",
		"- Append-only deploy event [source: agent://dev/claude/s1; added: 2026-10-19; kind: event]",
		"",
	}, "\n"))
	writeFile(t, service, ctx, "notes/onlyevent.md", strings.Join([]string{
		"# OnlyEvent",
		"",
		"- Historical migration event [source: agent://dev/claude/s1; added: 2026-10-19; kind: event]",
		"",
	}, "\n"))

	alphaOut, err := service.PrepareSession(ctx, SessionOptions{
		Agent:     "claude",
		SessionID: "s-alpha",
		Cwd:       "/workspace/alpha",
	})
	if err != nil {
		t.Fatalf("PrepareSession alpha: %v", err)
	}
	if !strings.Contains(alphaOut.Body, "----- CURRENT PROJECT MEMORY (alpha) -----") {
		t.Fatalf("missing CURRENT PROJECT MEMORY (alpha):\n%s", alphaOut.Body)
	}
	for _, want := range []string{
		"[notes/alpha.md] Active state fact",
		"[notes/alpha.md] Active procedural rule",
		"[notes/alpha.md] Untyped legacy fact",
	} {
		if !strings.Contains(alphaOut.Body, want) {
			t.Fatalf("dashboard missing %q:\n%s", want, alphaOut.Body)
		}
	}
	if strings.Contains(alphaOut.Body, "Append-only deploy event") {
		t.Fatalf("dashboard leaked kind: event entry:\n%s", alphaOut.Body)
	}

	onlyEventOut, err := service.PrepareSession(ctx, SessionOptions{
		Agent:     "claude",
		SessionID: "s-onlyevent",
		Cwd:       "/workspace/onlyevent",
	})
	if err != nil {
		t.Fatalf("PrepareSession onlyevent: %v", err)
	}
	if strings.Contains(onlyEventOut.Body, "----- CURRENT PROJECT MEMORY") {
		t.Fatalf("event-only project should omit CURRENT PROJECT MEMORY section:\n%s", onlyEventOut.Body)
	}
}

func TestSessionDreamHint(t *testing.T) {
	seedDigestFor := func(t *testing.T, cache *corpus.Cache, sid string, updatedAt time.Time, consumedBy string, consumedTurns int, turnCount int, cwdBase, cwdKey string) {
		t.Helper()
		turns := make([]corpus.Turn, turnCount)
		for i := range turns {
			turns[i] = corpus.Turn{User: fmt.Sprintf("turn %d", i), Assistant: "ok"}
		}
		if err := cache.Save(corpus.Digest{
			SchemaVersion: corpus.SchemaVersion,
			Agent:         "claude-code",
			SessionID:     sid,
			SourceTag:     "agent://dev/claude-code/" + sid,
			Date:          updatedAt.UTC().Format("2006-01-02"),
			UpdatedAt:     updatedAt.UTC().Format(time.RFC3339),
			CwdBase:       cwdBase,
			CwdKey:        cwdKey,
			ConsumedBy:    consumedBy,
			ConsumedTurns: consumedTurns,
			Turns:         turns,
		}); err != nil {
			t.Fatalf("save digest %s: %v", sid, err)
		}
	}

	t.Run("unconsumed session threshold and corpus exclusions", func(t *testing.T) {
		service, _ := newTestService(t)
		ctx := context.Background()
		t0 := time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)
		service.SetClock(fixedClock(t, t0))

		projDir := filepath.Join(t.TempDir(), "memctl")
		if err := os.MkdirAll(projDir, 0o700); err != nil {
			t.Fatalf("mkdir projDir: %v", err)
		}
		projRoot := corpus.ResolveProjectRoot(ctx, git.Run, projDir)
		projBase := corpus.CwdBase(projRoot)
		projKey := corpus.CwdKey(projRoot)

		cache := corpus.OpenCache(service.StateDir(), config.RepoID(service.RepoPath()))
		for i := 1; i <= 4; i++ {
			seedDigestFor(t, cache, fmt.Sprintf("fresh-%d", i), t0.Add(-time.Hour), "", 0, 1, projBase, projKey)
		}
		// Non-qualifying digests: expired, empty turns, and fully consumed.
		seedDigestFor(t, cache, "expired", t0.Add(-corpus.CorpusStateTTL-time.Minute), "", 0, 1, projBase, projKey)
		seedDigestFor(t, cache, "empty", t0.Add(-time.Hour), "", 0, 0, projBase, projKey)
		seedDigestFor(t, cache, "consumed-full", t0.Add(-time.Hour), "dp-1", 2, 2, projBase, projKey)

		out, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-4", Cwd: projDir})
		if err != nil {
			t.Fatalf("PrepareSession (<5): %v", err)
		}
		if strings.Contains(out.Body, "[agent-memory] dream:") {
			t.Fatalf("unexpected dream hint with only 4 qualifying digests:\n%s", out.Body)
		}

		// Incremental digest (ConsumedTurns > 0 && len(Turns) > ConsumedTurns) counts as the 5th.
		seedDigestFor(t, cache, "consumed-incremental", t0.Add(-30*time.Minute), "dp-1", 1, 2, projBase, projKey)

		out, err = service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-5", Cwd: projDir})
		if err != nil {
			t.Fatalf("PrepareSession (==5): %v", err)
		}
		want := "[agent-memory] dream: 5 unconsumed session(s) for memctl ready (>= 5 sessions, >= 24h since last apply); run 'memctl dream --prepare'\n"
		if !strings.HasSuffix(out.Body, want) {
			t.Fatalf("expected dream hint suffix %q, got:\n%s", want, out.Body)
		}

		// When no single project resolves (e.g. host config dir), hint falls back to global count.
		globalOut, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-global", Cwd: "/Users/dev/.gemini/config"})
		if err != nil {
			t.Fatalf("PrepareSession (global): %v", err)
		}
		wantGlobal := "[agent-memory] dream: 5 unconsumed session(s) ready (>= 5 sessions, >= 24h since last apply); run 'memctl dream --prepare'\n"
		if !strings.HasSuffix(globalOut.Body, wantGlobal) {
			t.Fatalf("expected global dream hint suffix %q, got:\n%s", wantGlobal, globalOut.Body)
		}

		// Disabling corpus suppresses the unconsumed-session hint.
		t.Setenv("AGENT_MEMORY_CORPUS", "0")
		disabledOut, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-disabled", Cwd: projDir})
		if err != nil {
			t.Fatalf("PrepareSession (corpus disabled): %v", err)
		}
		if strings.Contains(disabledOut.Body, "[agent-memory] dream:") {
			t.Fatalf("unexpected dream hint when AGENT_MEMORY_CORPUS=0:\n%s", disabledOut.Body)
		}
	})

	t.Run("ready proposal precedence and 24h apply cooldown", func(t *testing.T) {
		service, _ := newTestService(t)
		ctx := context.Background()
		t0 := time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)
		service.SetClock(fixedClock(t, t0))

		projDir := filepath.Join(t.TempDir(), "memctl")
		if err := os.MkdirAll(projDir, 0o700); err != nil {
			t.Fatalf("mkdir projDir: %v", err)
		}
		projRoot := corpus.ResolveProjectRoot(ctx, git.Run, projDir)
		projBase := corpus.CwdBase(projRoot)
		projKey := corpus.CwdKey(projRoot)

		cache := corpus.OpenCache(service.StateDir(), config.RepoID(service.RepoPath()))
		for i := 1; i <= 5; i++ {
			seedDigestFor(t, cache, fmt.Sprintf("sess-%d", i), t0.Add(-time.Hour), "", 0, 1, projBase, projKey)
		}

		proposal := proposeLocalWithOps(t, service, t0, dream.DreamOperation{
			Op:             dream.OpAppendEntry,
			Path:           "new.md",
			Fact:           "ready hint fact",
			SessionIndices: []int{0},
		})
		if proposal.Status != dream.StatusReady {
			t.Fatalf("proposal status = %q, want ready", proposal.Status)
		}

		// Even with AGENT_MEMORY_CORPUS=0 and 5 unconsumed sessions, ready proposal hint wins.
		t.Setenv("AGENT_MEMORY_CORPUS", "0")
		readyOut, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-ready", Cwd: projDir})
		if err != nil {
			t.Fatalf("PrepareSession (ready): %v", err)
		}
		wantReady := "[agent-memory] dream: 1 ready proposal(s) pending review; run 'memctl dream --list' or open 'memctl ui'\n"
		if !strings.HasSuffix(readyOut.Body, wantReady) {
			t.Fatalf("expected ready dream hint %q, got:\n%s", wantReady, readyOut.Body)
		}

		// Apply the proposal at t0, then verify 24h cooldown at +23h and +24h.
		if _, err := service.ApplyDream(ctx, proposal.ProposalID, proposal.PatchHash); err != nil {
			t.Fatalf("ApplyDream: %v", err)
		}
		t.Setenv("AGENT_MEMORY_CORPUS", "1")
		for i := 1; i <= 5; i++ {
			seedDigestFor(t, cache, fmt.Sprintf("after-%d", i), t0.Add(22*time.Hour), "", 0, 1, projBase, projKey)
		}

		service.SetClock(fixedClock(t, t0.Add(23*time.Hour)))
		cooldownOut, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-23h", Cwd: projDir})
		if err != nil {
			t.Fatalf("PrepareSession (23h): %v", err)
		}
		if strings.Contains(cooldownOut.Body, "[agent-memory] dream:") {
			t.Fatalf("expected 24h cooldown to suppress hint at 23h:\n%s", cooldownOut.Body)
		}

		service.SetClock(fixedClock(t, t0.Add(24*time.Hour)))
		elapsedOut, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-24h", Cwd: projDir})
		if err != nil {
			t.Fatalf("PrepareSession (24h): %v", err)
		}
		if !strings.Contains(elapsedOut.Body, "[agent-memory] dream: 10 unconsumed session(s) for memctl ready") {
			t.Fatalf("expected dream hint after 24h:\n%s", elapsedOut.Body)
		}
	})

	t.Run("applied proposal falls back to createdAt and norepo skips hint", func(t *testing.T) {
		service, repo := newTestService(t)
		ctx := context.Background()
		t0 := time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)
		repoID := config.RepoID(service.RepoPath())

		projDir := filepath.Join(t.TempDir(), "memctl")
		if err := os.MkdirAll(projDir, 0o700); err != nil {
			t.Fatalf("mkdir projDir: %v", err)
		}
		projRoot := corpus.ResolveProjectRoot(ctx, git.Run, projDir)
		projBase := corpus.CwdBase(projRoot)
		projKey := corpus.CwdKey(projRoot)

		storeDir := dream.OpenStore(service.StateDir(), repoID).Dir()
		if err := os.MkdirAll(storeDir, 0o700); err != nil {
			t.Fatalf("mkdir store: %v", err)
		}
		appliedNoAppliedAt := dream.Proposal{
			ProposalID: "dp-00000000000000000000000000000001",
			RepoID:     repoID,
			Status:     dream.StatusApplied,
			CreatedAt:  t0.Format(time.RFC3339),
			Warnings:   []string{},
		}
		data, err := json.Marshal(appliedNoAppliedAt)
		if err != nil {
			t.Fatalf("marshal proposal: %v", err)
		}
		if err := os.WriteFile(filepath.Join(storeDir, appliedNoAppliedAt.ProposalID+".json"), data, 0o600); err != nil {
			t.Fatalf("write proposal: %v", err)
		}

		cache := corpus.OpenCache(service.StateDir(), repoID)
		for i := 1; i <= 5; i++ {
			seedDigestFor(t, cache, fmt.Sprintf("fallback-%d", i), t0.Add(12*time.Hour), "", 0, 1, projBase, projKey)
		}

		service.SetClock(fixedClock(t, t0.Add(20*time.Hour)))
		suppressed, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-fallback-20h", Cwd: projDir})
		if err != nil {
			t.Fatalf("PrepareSession (20h): %v", err)
		}
		if strings.Contains(suppressed.Body, "[agent-memory] dream:") {
			t.Fatalf("expected CreatedAt fallback cooldown to suppress hint:\n%s", suppressed.Body)
		}

		service.SetClock(fixedClock(t, t0.Add(24*time.Hour)))
		allowed, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-fallback-24h", Cwd: projDir})
		if err != nil {
			t.Fatalf("PrepareSession (24h): %v", err)
		}
		if !strings.Contains(allowed.Body, "[agent-memory] dream: 5 unconsumed session(s) for memctl ready") {
			t.Fatalf("expected hint after 24h from CreatedAt fallback:\n%s", allowed.Body)
		}

		// When the repository becomes unreadable (MEMORY.md removed -> SessionSyncNoRepo),
		// no dream hint should be emitted.
		if err := os.Remove(filepath.Join(repo, vault.EntryPointName)); err != nil {
			t.Fatalf("remove MEMORY.md: %v", err)
		}
		noRepoOut, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-norepo", Cwd: projDir})
		if err != nil {
			t.Fatalf("PrepareSession (norepo): %v", err)
		}
		if noRepoOut.SyncState != SessionSyncNoRepo {
			t.Fatalf("SyncState = %q, want %q", noRepoOut.SyncState, SessionSyncNoRepo)
		}
		if strings.Contains(noRepoOut.Body, "[agent-memory] dream:") {
			t.Fatalf("unexpected dream hint when repo is unreadable:\n%s", noRepoOut.Body)
		}
	})
}

func TestDriftedReadyProposalSkippedLockFreeAndMarkedReadOnly(t *testing.T) {
	service, repo := newTestService(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	service.SetClock(fixedClock(t, t0))

	repoID := config.RepoID(service.RepoPath())
	projDir := filepath.Join(t.TempDir(), "memctl")
	if err := os.MkdirAll(projDir, 0o700); err != nil {
		t.Fatalf("mkdir projDir: %v", err)
	}
	projRoot := corpus.ResolveProjectRoot(ctx, git.Run, projDir)
	projBase := corpus.CwdBase(projRoot)
	projKey := corpus.CwdKey(projRoot)

	cache := corpus.OpenCache(service.StateDir(), repoID)
	for i := 1; i <= 5; i++ {
		if err := cache.Save(corpus.Digest{
			SchemaVersion: corpus.SchemaVersion,
			Agent:         "antigravity",
			SessionID:     fmt.Sprintf("drift-sess-%d", i),
			SourceTag:     fmt.Sprintf("agent://dev/antigravity/drift-sess-%d", i),
			Date:          t0.Format("2006-01-02"),
			UpdatedAt:     t0.Add(-time.Hour).Format(time.RFC3339),
			CwdBase:       projBase,
			CwdKey:        projKey,
			Turns:         []corpus.Turn{{User: "u", Assistant: "a"}},
		}); err != nil {
			t.Fatalf("save digest %d: %v", i, err)
		}
	}

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatalf("mkdir notes: %v", err)
	}
	proposal := proposeLocalWithOps(t, service, t0, dream.DreamOperation{
		Op:             dream.OpAppendEntry,
		Path:           "notes/drift.md",
		Fact:           "fact awaiting review",
		SessionIndices: []int{0},
	})
	if proposal.Status != dream.StatusReady {
		t.Fatalf("proposal status = %q, want ready", proposal.Status)
	}

	proposalFile := filepath.Join(dream.OpenStore(service.StateDir(), repoID).Dir(), proposal.ProposalID+".json")
	origBytes, err := os.ReadFile(proposalFile)
	if err != nil {
		t.Fatalf("read proposal file: %v", err)
	}
	origStat, err := os.Stat(proposalFile)
	if err != nil {
		t.Fatalf("stat proposal file: %v", err)
	}

	// BaseHead == HEAD: hint surfaces ready proposal and HeadDrifted is false.
	outMatched, err := service.PrepareSession(ctx, SessionOptions{Agent: "antigravity", SessionID: "s-matched", Cwd: projDir})
	if err != nil {
		t.Fatalf("PrepareSession (matched): %v", err)
	}
	wantReady := "[agent-memory] dream: 1 ready proposal(s) pending review; run 'memctl dream --list' or open 'memctl ui'\n"
	if !strings.HasSuffix(outMatched.Body, wantReady) {
		t.Fatalf("expected ready hint %q, got:\n%s", wantReady, outMatched.Body)
	}
	listMatched, err := service.DreamList(ctx, 10)
	if err != nil || len(listMatched) != 1 || listMatched[0].HeadDrifted {
		t.Fatalf("DreamList (matched) = %+v, err=%v, want HeadDrifted=false", listMatched, err)
	}
	showMatched, err := service.DreamProposal(ctx, proposal.ProposalID)
	if err != nil || showMatched.HeadDrifted {
		t.Fatalf("DreamProposal (matched) = %+v, err=%v, want HeadDrifted=false", showMatched, err)
	}

	// Advance HEAD via AppendEntry.
	if _, err := service.AppendEntry(ctx, AppendEntryRequest{
		FilePath: "MEMORY.md",
		FactText: "advance HEAD after proposal",
		Agent:    "antigravity",
		Device:   "dev",
	}); err != nil {
		t.Fatalf("AppendEntry: %v", err)
	}

	// Hold .git/memctl.lock to simulate sync=busy and verify lock-free check.
	gitDir, err := git.GitDir(ctx, repo)
	if err != nil {
		t.Fatalf("GitDir: %v", err)
	}
	held, ok, err := lock.TryAcquire(gitDir)
	if err != nil || !ok {
		t.Fatalf("TryAcquire: ok=%v err=%v", ok, err)
	}
	defer held.Release()

	outDrifted, err := service.PrepareSession(ctx, SessionOptions{
		Agent:           "antigravity",
		SessionID:       "s-drifted",
		Cwd:             projDir,
		NonBlockingLock: true,
	})
	if err != nil {
		t.Fatalf("PrepareSession (drifted): %v", err)
	}
	if outDrifted.SyncState != SessionSyncBusy {
		t.Fatalf("outDrifted.SyncState = %q, want %q", outDrifted.SyncState, SessionSyncBusy)
	}
	if strings.Contains(outDrifted.Body, "ready proposal(s) pending review") {
		t.Fatalf("drifted ready proposal should be skipped in hint:\n%s", outDrifted.Body)
	}
	if !strings.Contains(outDrifted.Body, "unconsumed session(s) for memctl ready") {
		t.Fatalf("expected unconsumed session hint after skipping drifted proposal:\n%s", outDrifted.Body)
	}

	// DreamList and DreamProposal report status=ready and headDrifted=true in memory only.
	listDrifted, err := service.DreamList(ctx, 10)
	if err != nil || len(listDrifted) != 1 {
		t.Fatalf("DreamList (drifted) = %+v, err=%v", listDrifted, err)
	}
	if listDrifted[0].Status != dream.StatusReady || !listDrifted[0].HeadDrifted {
		t.Fatalf("DreamList[0] = status:%q headDrifted:%v, want ready/true", listDrifted[0].Status, listDrifted[0].HeadDrifted)
	}
	showDrifted, err := service.DreamProposal(ctx, proposal.ProposalID)
	if err != nil {
		t.Fatalf("DreamProposal (drifted): %v", err)
	}
	if showDrifted.Status != dream.StatusReady || !showDrifted.HeadDrifted {
		t.Fatalf("DreamProposal = status:%q headDrifted:%v, want ready/true", showDrifted.Status, showDrifted.HeadDrifted)
	}

	// Verify proposal JSON on disk was not modified (bytes and mtime unchanged).
	afterBytes, err := os.ReadFile(proposalFile)
	if err != nil {
		t.Fatalf("read proposal file after: %v", err)
	}
	afterStat, err := os.Stat(proposalFile)
	if err != nil {
		t.Fatalf("stat proposal file after: %v", err)
	}
	if string(afterBytes) != string(origBytes) {
		t.Fatalf("proposal file content changed on disk:\n--- before ---\n%s\n--- after ---\n%s", origBytes, afterBytes)
	}
	if !afterStat.ModTime().Equal(origStat.ModTime()) {
		t.Fatalf("proposal file mtime changed: before=%v after=%v", origStat.ModTime(), afterStat.ModTime())
	}
}
