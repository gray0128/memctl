package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/assets"
	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/lock"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/state"
	"github.com/gray0128/memctl/internal/syncer"
)

func TestInjectionProjectionNoiseZeroAndDiskLosslessWithBudgets(t *testing.T) {
	t.Parallel()
	service, repo := newTestService(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	service.SetClock(fixedClock(t, t0))

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatalf("mkdir notes: %v", err)
	}

	ws := filepath.Join(t.TempDir(), "dds")
	if err := os.MkdirAll(filepath.Join(ws, "pkg"), 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ws, "pkg", "ok.go"), []byte("package pkg\nfunc Alive() {}\n"), 0o644); err != nil {
		t.Fatalf("write ok.go: %v", err)
	}

	uuidA := "fb9061ef-4f60-4e5b-ac5c-cec50c25365f"
	uuidB := "01a19787-8f92-77f4-900d-a7ee4d828a1e"

	var memLines []string
	memLines = append(memLines,
		"# Memory",
		"",
		"## Working preferences",
		fmt.Sprintf("- Prefer deterministic Go builds [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-20; kind: state; status: verified]", uuidA),
		fmt.Sprintf("- Keep temporary freeze window [source: agent://MacMini.local/pi/%s; added: 2026-12-21; until: 2027-01-15; owner: release-ops; kind: state; status: verified]", uuidB),
		"",
		"## Index",
	)
	for i := 1; i <= 18; i++ {
		memLines = append(memLines, fmt.Sprintf("- [[notes/unrelated-%02d]] — Unrelated project %02d [project: unrelated-%02d; source: agent://MacMini.local/pi/%s; added: 2026-12-01]", i, i, i, uuidB))
	}
	memLines = append(memLines,
		fmt.Sprintf("- [[notes/dds]] — DDS primary notes [project: dds; source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-28]", uuidA),
		"",
	)
	writeFile(t, service, ctx, "MEMORY.md", strings.Join(memLines, "\n"))

	var noteLines []string
	noteLines = append(noteLines, "# DDS", "")
	// 18 active entries (> MaxProjectMemoryItems = 15) + 1 stale anchor + 1 with details + 1 with until/custom key.
	noteLines = append(noteLines,
		fmt.Sprintf("- Release freeze rule [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-29; until: 2027-01-20; owner: ops; ticket: DDS-99; kind: state; status: verified; anchors: pkg/ok.go#Alive]", uuidA),
		fmt.Sprintf("- Deploy recipe [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-28; verified: 2026-12-29; kind: procedural; status: verified]", uuidA),
		"  step 1: make build",
		"  step 2: make verify",
		"  step 3: make push",
	)
	for i := 1; i <= 16; i++ {
		noteLines = append(noteLines, fmt.Sprintf("- Active DDS fact %02d [source: agent://MacBookPro.local/antigravity/%s; source: agent://MacMini.local/pi/%s; added: 2026-12-%02d; kind: state; status: verified]", i, uuidA, uuidB, 10+i))
	}
	noteLines = append(noteLines,
		fmt.Sprintf("- Stale DDS rule [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-29; anchors: pkg/gone.go#GoneFn; kind: state; status: verified]", uuidA),
		"",
	)
	rawNote := strings.Join(noteLines, "\n")
	writeFile(t, service, ctx, "notes/dds.md", rawNote)

	out, err := service.PrepareSession(ctx, SessionOptions{
		Agent:     "antigravity",
		SessionID: "sid-bench-1",
		Cwd:       ws,
	})
	if err != nil {
		t.Fatalf("PrepareSession: %v", err)
	}

	tailIdx := strings.Index(out.Body, "[agent-memory] repo=")
	if tailIdx <= 0 {
		t.Fatalf("missing volatile tail:\n%s", out.Body)
	}
	staticPrefix := out.Body[:tailIdx]

	// 1. 0.0% UUID / provenance / default-enum noise in injected static content.
	for _, forbidden := range []string{
		"[source:",
		uuidA,
		uuidB,
		"agent://",
		"; added:",
		"; verified:",
		"; anchors:",
		"kind: state",
		"kind: procedural",
		"status: verified",
		"[project:",
	} {
		if strings.Contains(staticPrefix, forbidden) {
			t.Fatalf("injected static prefix leaked stripped metadata %q:\n%s", forbidden, staticPrefix)
		}
	}

	// 2. High-signal operational metadata and custom keys are preserved.
	for _, want := range []string{
		"[until: 2027-01-15; owner: release-ops]",
		"[until: 2027-01-20; owner: ops; ticket: DDS-99]",
		"- [notes/dds.md] Deploy recipe (+3 details, L4)",
		"[+6 other project topics omitted; query with 'memctl entries --q <keyword>']",
	} {
		if !strings.Contains(staticPrefix, want) {
			t.Fatalf("injected static prefix missing preserved signal %q:\n%s", want, staticPrefix)
		}
	}

	// 3. Project panel enforces MaxProjectMemoryItems (15) and MaxProjectMemoryBytes (6 KiB) with omission notice.
	projHeader := "----- CURRENT PROJECT MEMORY (dds) -----\n"
	projIdx := strings.Index(staticPrefix, projHeader)
	if projIdx < 0 {
		t.Fatalf("missing project header in static prefix:\n%s", staticPrefix)
	}
	projSection := staticPrefix[projIdx:]
	if len(projSection) > MaxProjectMemoryBytes {
		t.Fatalf("project section bytes = %d > MaxProjectMemoryBytes (%d)", len(projSection), MaxProjectMemoryBytes)
	}
	entryCount := 0
	for _, line := range strings.Split(projSection, "\n") {
		if strings.HasPrefix(line, "- ") {
			entryCount++
		}
	}
	if entryCount != MaxProjectMemoryItems {
		t.Fatalf("project section emitted %d entries, want %d\n%s", entryCount, MaxProjectMemoryItems, projSection)
	}
	wantOmit := "[+4 more project entries omitted in notes/dds.md; use 'memctl read <path>' or 'memctl entries --q <kw>']"
	if !strings.Contains(projSection, wantOmit) {
		t.Fatalf("project section missing omission notice %q:\n%s", wantOmit, projSection)
	}

	// 4. Byte-cap truncation inside MaxProjectMemoryBytes reserves room for omission notice.
	var hugeLines []string
	hugeLines = append(hugeLines, "# DDS", "")
	for i := 1; i <= 10; i++ {
		hugeLines = append(hugeLines, fmt.Sprintf("- Large DDS entry %02d %s [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-%02d]", i, strings.Repeat("x", 900), uuidA, 10+i))
	}
	writeFile(t, service, ctx, "notes/dds.md", strings.Join(hugeLines, "\n")+"\n")
	byteCapOut, err := service.PrepareSession(ctx, SessionOptions{
		Agent:     "antigravity",
		SessionID: "sid-bench-bytecap",
		Cwd:       ws,
	})
	if err != nil {
		t.Fatalf("PrepareSession byte-cap: %v", err)
	}
	bTail := strings.Index(byteCapOut.Body, "[agent-memory] repo=")
	bProjIdx := strings.Index(byteCapOut.Body[:bTail], projHeader)
	if bProjIdx < 0 {
		t.Fatalf("byte-cap run missing project header:\n%s", byteCapOut.Body)
	}
	bProj := byteCapOut.Body[bProjIdx:bTail]
	if len(bProj) > MaxProjectMemoryBytes {
		t.Fatalf("byte-capped project section = %d bytes > %d", len(bProj), MaxProjectMemoryBytes)
	}
	if !strings.Contains(bProj, "more project entries omitted in notes/dds.md; use 'memctl read <path>' or 'memctl entries --q <kw>'") {
		t.Fatalf("byte-capped project section missing omission notice:\n%s", bProj)
	}

	// 5. Restore original note and prove on-disk, ReadFile, and ListEntries remain 100% lossless.
	writeFile(t, service, ctx, "notes/dds.md", rawNote)
	diskBytes, err := os.ReadFile(filepath.Join(repo, "notes", "dds.md"))
	if err != nil {
		t.Fatalf("read disk note: %v", err)
	}
	if string(diskBytes) != rawNote {
		t.Fatalf("on-disk note was mutated")
	}
	readNote, err := service.ReadFile(ctx, "notes/dds.md")
	if err != nil {
		t.Fatalf("ReadFile(notes/dds.md): %v", err)
	}
	if !strings.Contains(readNote.RawContent, uuidA) || !strings.Contains(readNote.RawContent, "anchors: pkg/ok.go#Alive") {
		t.Fatalf("ReadFile lost metadata:\n%s", readNote.RawContent)
	}
	entriesPage, err := service.ListEntries(ctx, EntryQuery{File: "notes/dds.md"})
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if entriesPage.Total != 19 || len(entriesPage.Items[0].Sources) == 0 || !strings.Contains(entriesPage.Items[0].RawLine, uuidA) {
		t.Fatalf("ListEntries lost lossless source metadata: total=%d first=%+v", entriesPage.Total, entriesPage.Items[0])
	}
	// Also verify [STALE_ANCHOR] renders cleanly when within top 15 items.
	writeFile(t, service, ctx, "notes/dds.md", "# DDS\n\n"+
		fmt.Sprintf("- Stale DDS rule [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-29; anchors: pkg/gone.go#GoneFn; until: 2027-02-01]\n", uuidA))
	staleOut, err := service.PrepareSession(ctx, SessionOptions{
		Agent:     "antigravity",
		SessionID: "sid-stale-check",
		Cwd:       ws,
	})
	if err != nil {
		t.Fatalf("PrepareSession stale: %v", err)
	}
	if !strings.Contains(staleOut.Body, "- [STALE_ANCHOR: pkg/gone.go#GoneFn] [notes/dds.md] Stale DDS rule [until: 2027-02-01]\n") {
		t.Fatalf("expected [STALE_ANCHOR] + [until] without UUID noise:\n%s", staleOut.Body)
	}
}

func TestInstructionsModesAndConfigPrecedence(t *testing.T) {
	service, _ := newTestService(t)
	ctx := context.Background()

	if err := os.MkdirAll(service.StateDir(), 0o700); err != nil {
		t.Fatalf("mkdir state: %v", err)
	}
	userInstr := "- Always verify migration rollback steps\n"
	if err := os.WriteFile(filepath.Join(service.StateDir(), "INSTRUCTIONS.md"), []byte(userInstr), 0o600); err != nil {
		t.Fatalf("write INSTRUCTIONS.md: %v", err)
	}

	// Default with no config.json / env -> full embedded instructions + user instructions.
	t.Setenv("AGENT_MEMORY_INSTRUCTIONS", "")
	fullOut, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-full", Cwd: "/Users/dev/.gemini/config"})
	if err != nil {
		t.Fatalf("PrepareSession full: %v", err)
	}
	if !strings.Contains(fullOut.Body, "----- INSTRUCTIONS -----\n") ||
		!strings.Contains(fullOut.Body, strings.TrimRight(assets.Instructions, "\n")) ||
		!strings.Contains(fullOut.Body, userInstr) {
		t.Fatalf("full mode mismatch:\n%s", fullOut.Body)
	}

	// $STATE/config.json sets minimal -> embedded MinimalInstructions + user instructions.
	if err := os.WriteFile(state.ConfigPath(service.StateDir()), []byte(`{"instructions":"minimal"}`), 0o600); err != nil {
		t.Fatalf("write config.json: %v", err)
	}
	minOut, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-min", Cwd: "/Users/dev/.gemini/config"})
	if err != nil {
		t.Fatalf("PrepareSession minimal from config: %v", err)
	}
	if !strings.Contains(minOut.Body, "----- INSTRUCTIONS -----\n") ||
		!strings.Contains(minOut.Body, strings.TrimRight(assets.MinimalInstructions, "\n")) ||
		strings.Contains(minOut.Body, "## Organizing memory") ||
		!strings.Contains(minOut.Body, userInstr) {
		t.Fatalf("minimal mode from config.json mismatch:\n%s", minOut.Body)
	}

	// AGENT_MEMORY_INSTRUCTIONS overrides config.json -> none omits embedded block while keeping $STATE/INSTRUCTIONS.md.
	t.Setenv("AGENT_MEMORY_INSTRUCTIONS", "none")
	noneOut, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-none", Cwd: "/Users/dev/.gemini/config"})
	if err != nil {
		t.Fatalf("PrepareSession none from env: %v", err)
	}
	if strings.Contains(noneOut.Body, "----- INSTRUCTIONS -----\n") ||
		!strings.Contains(noneOut.Body, userInstr) {
		t.Fatalf("none mode mismatch:\n%s", noneOut.Body)
	}

	// Explicit SessionOptions.InstructionsMode overrides env.
	explicitFull, err := service.PrepareSession(ctx, SessionOptions{
		Agent:            "claude",
		SessionID:        "s-explicit",
		Cwd:              "/Users/dev/.gemini/config",
		InstructionsMode: state.InstructionsModeFull,
	})
	if err != nil {
		t.Fatalf("PrepareSession explicit full: %v", err)
	}
	if !strings.Contains(explicitFull.Body, strings.TrimRight(assets.Instructions, "\n")) {
		t.Fatalf("explicit InstructionsMode did not override env:\n%s", explicitFull.Body)
	}

	// Invalid env returns INVALID_ARGUMENT.
	t.Setenv("AGENT_MEMORY_INSTRUCTIONS", "verbose")
	if _, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-bad-env"}); err == nil {
		t.Fatal("expected error for invalid AGENT_MEMORY_INSTRUCTIONS")
	} else if c, ok := memerr.As(err); !ok || c.Code != memerr.InvalidArgument {
		t.Fatalf("bad env err = %v, want INVALID_ARGUMENT", err)
	}

	// Corrupt config.json falls back cleanly to full without breaking PrepareSession.
	t.Setenv("AGENT_MEMORY_INSTRUCTIONS", "")
	if err := os.WriteFile(state.ConfigPath(service.StateDir()), []byte(`{corrupt`), 0o600); err != nil {
		t.Fatalf("write corrupt config.json: %v", err)
	}
	corruptOut, err := service.PrepareSession(ctx, SessionOptions{Agent: "claude", SessionID: "s-corrupt", Cwd: "/Users/dev/.gemini/config"})
	if err != nil {
		t.Fatalf("corrupt config.json should fall back to full, got err: %v", err)
	}
	if !strings.Contains(corruptOut.Body, strings.TrimRight(assets.Instructions, "\n")) {
		t.Fatalf("corrupt config.json did not fall back to full:\n%s", corruptOut.Body)
	}
}

func TestMultiRootPointerOnlyZeroLeakageAndDeterministicOrder(t *testing.T) {
	t.Parallel()
	service, repo := newTestService(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	service.SetClock(fixedClock(t, t0))

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatalf("mkdir notes: %v", err)
	}

	base := t.TempDir()
	taskBox := filepath.Join(base, "task-box")
	login17 := filepath.Join(base, "17-login")
	dds := filepath.Join(base, "dds")
	for _, dir := range []string{taskBox, login17, dds} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := git.Init(ctx, dir); err != nil {
			t.Fatalf("git init %s: %v", dir, err)
		}
	}

	var memLines []string
	memLines = append(memLines, "# Memory", "", "## Index")
	for i := 1; i <= 15; i++ {
		memLines = append(memLines, fmt.Sprintf("- [[notes/other-%02d]] — Unrelated %02d", i, i))
	}
	memLines = append(memLines,
		"- [[notes/task-box]] — Task Box CNB workflows [project: task-box]",
		"- [[notes/dds-a]] — DDS alpha [project: dds]",
		"- [[notes/dds-b]] — DDS beta [project: dds]",
		"",
	)
	writeFile(t, service, ctx, "MEMORY.md", strings.Join(memLines, "\n"))
	writeFile(t, service, ctx, "notes/task-box.md", strings.Join([]string{
		"# Task Box",
		"",
		"- SECRET_TASK_BOX_BODY_MUST_NOT_PRELOAD_1 [source: agent://d/c/s1; added: 2026-12-20]",
		"- SECRET_TASK_BOX_BODY_MUST_NOT_PRELOAD_2 [source: agent://d/c/s1; added: 2026-12-21]",
		"",
	}, "\n"))
	writeFile(t, service, ctx, "notes/dds-a.md", "# DDS A\n\n- DDS_A_BODY_SHOULD_NOT_PRELOAD [added: 2026-12-20]\n")
	writeFile(t, service, ctx, "notes/dds-b.md", "# DDS B\n\n- DDS_B_BODY_1 [added: 2026-12-20]\n- DDS_B_BODY_2 [added: 2026-12-21]\n")

	out1, err := service.PrepareSession(ctx, SessionOptions{
		Agent:          "antigravity",
		SessionID:      "sid-mr-1",
		Cwd:            taskBox,
		WorkspacePaths: []string{taskBox, login17, dds},
	})
	if err != nil {
		t.Fatalf("PrepareSession multi-root 1: %v", err)
	}
	out2, err := service.PrepareSession(ctx, SessionOptions{
		Agent:          "antigravity",
		SessionID:      "sid-mr-2",
		Cwd:            dds,
		WorkspacePaths: []string{dds, login17, taskBox},
	})
	if err != nil {
		t.Fatalf("PrepareSession multi-root 2: %v", err)
	}

	idx1 := strings.Index(out1.Body, "[agent-memory] repo=")
	idx2 := strings.Index(out2.Body, "[agent-memory] repo=")
	if idx1 <= 0 || idx2 <= 0 {
		t.Fatalf("missing volatile tail: idx1=%d idx2=%d", idx1, idx2)
	}
	// KV-cache prefix stability regardless of workspace array order!
	if out1.Body[:idx1] != out2.Body[:idx2] {
		t.Fatalf("multi-root static prefix is not order-independent:\n--- out1 ---\n%s\n--- out2 ---\n%s",
			out1.Body[:idx1], out2.Body[:idx2])
	}

	static := out1.Body[:idx1]
	// Zero full entry body leakage from any workspace.
	for _, leaked := range []string{
		"CURRENT PROJECT MEMORY",
		"SECRET_TASK_BOX_BODY_MUST_NOT_PRELOAD_1",
		"DDS_A_BODY_SHOULD_NOT_PRELOAD",
		"DDS_B_BODY_1",
	} {
		if strings.Contains(static, leaked) {
			t.Fatalf("multi-root pointer-only mode leaked %q:\n%s", leaked, static)
		}
	}

	// Deterministic pointer-only section and tier-1 pinning of all active index lines.
	for _, want := range []string{
		"[[notes/task-box]] — Task Box CNB workflows",
		"[[notes/dds-a]] — DDS alpha",
		"[[notes/dds-b]] — DDS beta",
		"----- ACTIVE WORKSPACE MEMORY (multi-root: 17-login, dds, task-box) -----",
		"- 17-login: (no dedicated project note yet)",
		"- dds: notes/dds-a.md (1), notes/dds-b.md (2) — DDS alpha; DDS beta",
		"- task-box: notes/task-box.md (2) — Task Box CNB workflows",
		"[multi-root workspace: project entries not preloaded; query target repo with 'memctl entries --project <name>' or 'memctl read <path>']",
	} {
		if !strings.Contains(static, want) {
			t.Fatalf("multi-root static prefix missing %q:\n%s", want, static)
		}
	}

	// Two subdirectories of the same git repo collapse to single-root mode.
	sub1 := filepath.Join(taskBox, "cmd")
	sub2 := filepath.Join(taskBox, "pkg")
	if err := os.MkdirAll(sub1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub2, 0o755); err != nil {
		t.Fatal(err)
	}
	singleOut, err := service.PrepareSession(ctx, SessionOptions{
		Agent:          "antigravity",
		SessionID:      "sid-dedup-single",
		Cwd:            sub1,
		WorkspacePaths: []string{sub1, sub2, filepath.Join(base, ".gemini", "config")},
	})
	if err != nil {
		t.Fatalf("PrepareSession deduped single-root: %v", err)
	}
	if !strings.Contains(singleOut.Body, "----- CURRENT PROJECT MEMORY (task-box) -----") ||
		!strings.Contains(singleOut.Body, "SECRET_TASK_BOX_BODY_MUST_NOT_PRELOAD_1") {
		t.Fatalf("expected deduplicated same-repo subdirs to use single-root mode:\n%s", singleOut.Body)
	}
}

func TestSessionSyncFreshnessCoalescingAndSkipBackgroundSync(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	bareRemote := filepath.Join(root, "remote.git")
	if _, err := git.Run(ctx, "", "init", "--bare", "-b", "main", bareRemote); err != nil {
		t.Fatalf("init bare remote: %v", err)
	}

	repoDir := filepath.Join(root, "memory")
	stateDir := filepath.Join(root, "state")
	service := New(config.Config{RepoPath: repoDir, StateDir: stateDir})
	service.SetCommitSource(git.Source{Agent: "test", SessionID: "init", Device: "dev"})
	t.Setenv("GIT_AUTHOR_NAME", "Memctl Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "memctl@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Memctl Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "memctl@example.com")

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	service.SetClock(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	})
	advanceClock := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	if _, err := service.Init(ctx, InitOptions{
		RemoteURL:      bareRemote,
		ConfirmPrivate: true,
	}); err != nil {
		t.Fatalf("Init with remote: %v", err)
	}

	// 1. Initial PrepareSession performs remote sync and writes fresh sync.json.
	out1, err := service.PrepareSession(ctx, SessionOptions{
		Agent:           "antigravity",
		SessionID:       "s-sync-1",
		Cwd:             "/Users/dev/.gemini/config",
		NonBlockingLock: true,
	})
	if err != nil {
		t.Fatalf("PrepareSession 1: %v", err)
	}
	if out1.SyncState != SessionSyncOK || out1.RemoteState != syncer.StateSynced || out1.HookFailed {
		t.Fatalf("initial sync = state:%q remote:%q failed:%v, want ok/synced/false", out1.SyncState, out1.RemoteState, out1.HookFailed)
	}

	// 2. While holding memctl.lock within 30s, a second session hits the lock-free freshness fast-path -> sync=cached!
	gitDir, err := git.GitDir(ctx, repoDir)
	if err != nil {
		t.Fatalf("GitDir: %v", err)
	}
	held, ok, err := lock.TryAcquire(gitDir)
	if err != nil || !ok {
		t.Fatalf("TryAcquire: ok=%v err=%v", ok, err)
	}
	advanceClock(10 * time.Second)
	out2, err := service.PrepareSession(ctx, SessionOptions{
		Agent:           "antigravity",
		SessionID:       "s-sync-2",
		Cwd:             "/Users/dev/.gemini/config",
		NonBlockingLock: true,
	})
	if err != nil {
		_ = held.Release()
		t.Fatalf("PrepareSession 2 (freshness): %v", err)
	}
	if out2.SyncState != SessionSyncCached || out2.RemoteState != syncer.StateSynced || out2.HookFailed {
		_ = held.Release()
		t.Fatalf("freshness fast-path = state:%q remote:%q failed:%v, want cached/synced/false", out2.SyncState, out2.RemoteState, out2.HookFailed)
	}

	// 3. ShouldSkipBackgroundSync returns true when synced, HEAD unchanged, and tree clean.
	if !service.ShouldSkipBackgroundSync(ctx) {
		_ = held.Release()
		t.Fatal("ShouldSkipBackgroundSync = false on clean synced repo, want true")
	}

	// 4. Advance clock past 30s window -> single-flight coalescing while lock holder finishes sync!
	advanceClock(35 * time.Second)
	repoID := config.RepoID(repoDir)
	head, err := git.Head(ctx, repoDir)
	if err != nil {
		_ = held.Release()
		t.Fatalf("Head: %v", err)
	}

	go func() {
		time.Sleep(120 * time.Millisecond)
		clockMu.Lock()
		ts := now.UTC().Format(time.RFC3339)
		clockMu.Unlock()
		_ = state.OpenCache(stateDir, repoID).SaveSync(state.SyncSummary{
			RepoID:        repoID,
			LocalState:    "clean",
			RemoteState:   syncer.StateSynced,
			Branch:        "main",
			Head:          head,
			HasRemote:     true,
			HasUpstream:   true,
			Ahead:         0,
			Behind:        0,
			LastAttemptAt: ts,
			LastSuccessAt: ts,
		})
		_ = held.Release()
	}()

	out3, err := service.PrepareSession(ctx, SessionOptions{
		Agent:           "antigravity",
		SessionID:       "s-sync-3",
		Cwd:             "/Users/dev/.gemini/config",
		NonBlockingLock: true,
		LockWait:        2500 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("PrepareSession 3 (coalesced): %v", err)
	}
	if out3.SyncState != SessionSyncCached || out3.RemoteState != syncer.StateSynced || out3.HookFailed {
		t.Fatalf("coalesced sync = state:%q remote:%q failed:%v, want cached/synced/false", out3.SyncState, out3.RemoteState, out3.HookFailed)
	}

	// 5. When lock stays held past LockWait and cache stays stale, PrepareSession falls back to sync=busy.
	advanceClock(60 * time.Second)
	held2, ok, err := lock.TryAcquire(gitDir)
	if err != nil || !ok {
		t.Fatalf("TryAcquire 2: ok=%v err=%v", ok, err)
	}
	out4, err := service.PrepareSession(ctx, SessionOptions{
		Agent:           "antigravity",
		SessionID:       "s-sync-4",
		Cwd:             "/Users/dev/.gemini/config",
		NonBlockingLock: true,
		LockWait:        150 * time.Millisecond,
	})
	_ = held2.Release()
	if err != nil {
		t.Fatalf("PrepareSession 4 (busy fallback): %v", err)
	}
	if out4.SyncState != SessionSyncBusy || !out4.HookFailed {
		t.Fatalf("expired LockWait = state:%q failed:%v, want busy/true", out4.SyncState, out4.HookFailed)
	}

	// 6. After a managed write (new local commit), ShouldSkipBackgroundSync returns false.
	if _, err := service.AppendEntry(ctx, AppendEntryRequest{
		FilePath: "MEMORY.md",
		FactText: "New local commit invalidates background skip",
		Agent:    "antigravity",
		Device:   "dev",
	}); err != nil {
		t.Fatalf("AppendEntry: %v", err)
	}
	if service.ShouldSkipBackgroundSync(ctx) {
		t.Fatal("ShouldSkipBackgroundSync = true after local commit, want false")
	}
}

func TestSharedNoteCrossRepoAnchorResolutionZeroFalsePositives(t *testing.T) {
	t.Parallel()
	service, repo := newTestService(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	service.SetClock(fixedClock(t, t0))

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatalf("mkdir notes: %v", err)
	}

	base := t.TempDir()
	agentHub := filepath.Join(base, "agent-hub")
	ahubAssistant := filepath.Join(base, "ahub-assistant")
	if err := os.MkdirAll(filepath.Join(agentHub, "cmd", "ahub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ahubAssistant, "src", "gateway"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentHub, "cmd", "ahub", "main.go"), []byte("package main\nfunc RunHub() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ahubAssistant, "src", "gateway", "router.ts"), []byte("export function routeMsg() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := git.Init(ctx, agentHub); err != nil {
		t.Fatal(err)
	}
	if err := git.Init(ctx, ahubAssistant); err != nil {
		t.Fatal(err)
	}

	// Register both sibling roots in local projects.json (0 git calls during resolution).
	cache := corpus.OpenCache(service.StateDir(), config.RepoID(service.RepoPath()))
	cache.SaveProjectRoot(agentHub, t0)
	cache.SaveProjectRoot(ahubAssistant, t0)

	writeFile(t, service, ctx, "MEMORY.md", strings.Join([]string{
		"# Memory",
		"",
		"## Index",
		"- [[notes/agent-hub]] — ahub architecture and assistant [project: agent-hub; project: ahub-assistant]",
		"",
	}, "\n"))
	writeFile(t, service, ctx, "notes/agent-hub.md", strings.Join([]string{
		"# Agent Hub",
		"",
		"- Hub entrypoint [source: agent://d/c/s1; added: 2026-12-20; anchors: cmd/ahub/main.go#RunHub]",
		"- Assistant gateway router [source: agent://d/c/s1; added: 2026-12-21; anchors: src/gateway/router.ts#routeMsg]",
		"",
	}, "\n"))

	// SessionStart in agent-hub: 0 false-positive [STALE_ANCHOR] tags!
	sessOut, err := service.PrepareSession(ctx, SessionOptions{
		Agent:     "antigravity",
		SessionID: "s-shared-1",
		Cwd:       agentHub,
	})
	if err != nil {
		t.Fatalf("PrepareSession(agent-hub): %v", err)
	}
	if strings.Contains(sessOut.Body, "[STALE_ANCHOR:") || strings.Contains(sessOut.Body, doctor.CodeStaleCodeAnchor) {
		t.Fatalf("shared note triggered false-positive stale anchor in SessionStart:\n%s", sessOut.Body)
	}

	// DoctorWithOptions in agent-hub: 0 false-positive STALE_CODE_ANCHOR!
	rep, err := service.DoctorWithOptions(ctx, doctor.CheckOptions{WorkspacePath: agentHub})
	if err != nil {
		t.Fatalf("DoctorWithOptions(agent-hub): %v", err)
	}
	for _, iss := range rep.Issues {
		if iss.Code == doctor.CodeStaleCodeAnchor {
			t.Fatalf("DoctorWithOptions reported false-positive STALE_CODE_ANCHOR: %+v", iss)
		}
	}

	// DreamPrepareLocal in agent-hub: 0 false-positive STALE_CODE_ANCHOR!
	dreamSvc := dream.NewService(dream.Source{
		RepoPath: config.Canonical(service.cfg.RepoPath),
		RepoID:   config.RepoID(service.cfg.RepoPath),
		StateDir: service.cfg.StateDir,
	})
	dreamSvc.Now = func() time.Time { return t0 }
	service.SetDreamService(dreamSvc)
	bundle, err := service.DreamPrepareLocal(ctx, dream.PrepareRequest{Cwd: agentHub})
	if err != nil {
		t.Fatalf("DreamPrepareLocal: %v", err)
	}
	for _, f := range bundle.Findings {
		if f.Code == doctor.CodeStaleCodeAnchor {
			t.Fatalf("DreamPrepareLocal reported false-positive STALE_CODE_ANCHOR: %+v", f)
		}
	}

	// Now add a genuinely missing anchor (absent in BOTH agent-hub and ahub-assistant): both SessionStart and Doctor detect it!
	writeFile(t, service, ctx, "notes/agent-hub.md", strings.Join([]string{
		"# Agent Hub",
		"",
		"- Hub entrypoint [source: agent://d/c/s1; added: 2026-12-20; anchors: cmd/ahub/main.go#RunHub]",
		"- Assistant gateway router [source: agent://d/c/s1; added: 2026-12-21; anchors: src/gateway/router.ts#routeMsg]",
		"- Deleted endpoint [source: agent://d/c/s1; added: 2026-12-22; anchors: src/deleted.ts#GoneFn]",
		"",
	}, "\n"))
	sessStale, err := service.PrepareSession(ctx, SessionOptions{
		Agent:     "antigravity",
		SessionID: "s-shared-2",
		Cwd:       agentHub,
	})
	if err != nil {
		t.Fatalf("PrepareSession stale: %v", err)
	}
	if !strings.Contains(sessStale.Body, "[STALE_ANCHOR: src/deleted.ts#GoneFn]") {
		t.Fatalf("expected genuine missing anchor to be flagged:\n%s", sessStale.Body)
	}
	repStale, err := service.DoctorWithOptions(ctx, doctor.CheckOptions{WorkspacePath: agentHub})
	if err != nil {
		t.Fatalf("DoctorWithOptions stale: %v", err)
	}
	foundStale := false
	for _, iss := range repStale.Issues {
		if iss.Code == doctor.CodeStaleCodeAnchor && strings.Contains(iss.Message, "src/deleted.ts#GoneFn") {
			foundStale = true
		}
	}
	if !foundStale {
		t.Fatalf("DoctorWithOptions missed genuinely missing anchor: %+v", repStale.Issues)
	}
}

func TestDenoisedProjectScopedDreamHintAndPruneDreamCorpus(t *testing.T) {
	service, repo := newTestService(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	service.SetClock(fixedClock(t, t0))
	t.Setenv("AGENT_MEMORY_CORPUS", "1")

	base := t.TempDir()
	projA := filepath.Join(base, "proj-a")
	projB := filepath.Join(base, "proj-b")
	for _, d := range []string{projA, projB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := git.Init(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	rootA := corpus.ResolveProjectRoot(ctx, git.Run, projA)
	rootB := corpus.ResolveProjectRoot(ctx, git.Run, projB)
	keyA, baseA := corpus.CwdKey(rootA), corpus.CwdBase(rootA)
	keyB, baseB := corpus.CwdKey(rootB), corpus.CwdBase(rootB)

	cache := corpus.OpenCache(service.StateDir(), config.RepoID(service.RepoPath()))
	save := func(sid, cwdBase, cwdKey string, updated time.Time, wroteMem bool, consumedBy string, turns []corpus.Turn) {
		t.Helper()
		if err := cache.Save(corpus.Digest{
			SchemaVersion:     corpus.SchemaVersion,
			Agent:             "antigravity",
			SessionID:         sid,
			SourceTag:         "agent://dev/antigravity/" + sid,
			Date:              updated.UTC().Format("2006-01-02"),
			UpdatedAt:         updated.UTC().Format(time.RFC3339),
			CwdBase:           cwdBase,
			CwdKey:            cwdKey,
			WroteMemoryInSess: wroteMem,
			ConsumedBy:        consumedBy,
			Turns:             turns,
		}); err != nil {
			t.Fatalf("save digest %s: %v", sid, err)
		}
	}

	richTurn := []corpus.Turn{{User: "investigate bug", Tools: []string{"run_command"}, Assistant: "fixed"}}
	lowTurn := []corpus.Turn{{User: "check status", Assistant: "ok"}}

	// proj-a: 3 unmined + 3 wroteMemoryInSession=true -> only 3 qualify (below 5).
	for i := 1; i <= 3; i++ {
		save(fmt.Sprintf("a-unmined-%d", i), baseA, keyA, t0.Add(-2*time.Hour), false, "", richTurn)
		save(fmt.Sprintf("a-wrote-%d", i), baseA, keyA, t0.Add(-10*24*time.Hour), true, "", richTurn)
	}
	// proj-b: 6 unmined -> must NOT trigger dreamHint when working in proj-a!
	for i := 1; i <= 6; i++ {
		save(fmt.Sprintf("b-unmined-%d", i), baseB, keyB, t0.Add(-2*time.Hour), false, "", richTurn)
	}
	// Consumed tombstone + empty-project + old low-signal for prune test.
	save("consumed-keep", baseA, keyA, t0.Add(-10*24*time.Hour), true, "dp-done", richTurn)
	save("empty-proj-old", "", "", t0.Add(-10*24*time.Hour), false, "", lowTurn)

	outA3, err := service.PrepareSession(ctx, SessionOptions{Agent: "antigravity", SessionID: "s-a3", Cwd: projA})
	if err != nil {
		t.Fatalf("PrepareSession proj-a (3): %v", err)
	}
	if strings.Contains(outA3.Body, "[agent-memory] dream:") {
		t.Fatalf("proj-a with only 3 unmined sessions should not emit dream hint:\n%s", outA3.Body)
	}

	// Add 2 more unmined sessions to proj-a -> 5 qualifying -> scoped hint!
	for i := 4; i <= 5; i++ {
		save(fmt.Sprintf("a-unmined-%d", i), baseA, keyA, t0.Add(-time.Hour), false, "", richTurn)
	}
	outA5, err := service.PrepareSession(ctx, SessionOptions{Agent: "antigravity", SessionID: "s-a5", Cwd: projA})
	if err != nil {
		t.Fatalf("PrepareSession proj-a (5): %v", err)
	}
	wantScoped := "[agent-memory] dream: 5 unconsumed session(s) for proj-a ready (>= 5 sessions, >= 24h since last apply); run 'memctl dream --prepare'\n"
	if !strings.HasSuffix(outA5.Body, wantScoped) {
		t.Fatalf("expected project-scoped dream hint %q, got:\n%s", wantScoped, outA5.Body)
	}

	// Multi-root falls back to global denoised count (5 proj-a + 6 proj-b + 1 empty-proj = 12, excluding 3 wroteMemoryInSess and 1 consumed).
	outMulti, err := service.PrepareSession(ctx, SessionOptions{
		Agent:          "antigravity",
		SessionID:      "s-multi",
		Cwd:            projA,
		WorkspacePaths: []string{projA, projB},
	})
	if err != nil {
		t.Fatalf("PrepareSession multi-root: %v", err)
	}
	wantGlobal := "[agent-memory] dream: 12 unconsumed session(s) ready (>= 5 sessions, >= 24h since last apply); run 'memctl dream --prepare'\n"
	if !strings.HasSuffix(outMulti.Body, wantGlobal) {
		t.Fatalf("expected global denoised dream hint %q, got:\n%s", wantGlobal, outMulti.Body)
	}

	// PruneDreamCorpus: bare options rejected with INVALID_ARGUMENT.
	if _, err := service.PruneDreamCorpus(corpus.PruneOptions{}); err == nil {
		t.Fatal("expected bare PruneDreamCorpus to fail with INVALID_ARGUMENT")
	} else if c, ok := memerr.As(err); !ok || c.Code != memerr.InvalidArgument {
		t.Fatalf("bare prune err = %v, want INVALID_ARGUMENT", err)
	}

	// DryRun preview does not delete files.
	headBefore, _ := git.Head(ctx, repo)
	dryRes, err := service.PruneDreamCorpus(corpus.PruneOptions{
		OlderThan:    7 * 24 * time.Hour,
		WroteMemory:  true,
		EmptyProject: true,
		DryRun:       true,
	})
	if err != nil {
		t.Fatalf("PruneDreamCorpus dry-run: %v", err)
	}
	if !dryRes.DryRun || dryRes.Matched != 4 || dryRes.Removed != 0 || len(dryRes.RemovedIDs) != 4 {
		t.Fatalf("unexpected dry-run result: %+v", dryRes)
	}

	// Real prune deletes the 4 matched unconsumed digests, preserves consumed tombstone, leaves repo HEAD untouched.
	realRes, err := service.PruneDreamCorpus(corpus.PruneOptions{
		OlderThan:    7 * 24 * time.Hour,
		WroteMemory:  true,
		EmptyProject: true,
	})
	if err != nil {
		t.Fatalf("PruneDreamCorpus real: %v", err)
	}
	if realRes.DryRun || realRes.Matched != 4 || realRes.Removed != 4 {
		t.Fatalf("unexpected real prune result: %+v", realRes)
	}
	if _, ok := cache.Load("antigravity", "consumed-keep"); !ok {
		t.Fatal("consumed audit tombstone was unexpectedly pruned")
	}
	if _, ok := cache.Load("antigravity", "a-wrote-1"); ok {
		t.Fatal("old wroteMemory digest was not pruned")
	}
	if _, ok := cache.Load("antigravity", "empty-proj-old"); ok {
		t.Fatal("old empty-project digest was not pruned")
	}
	headAfter, _ := git.Head(ctx, repo)
	if headAfter != headBefore {
		t.Fatalf("PruneDreamCorpus modified memory repo HEAD: %s -> %s", headBefore, headAfter)
	}
}
