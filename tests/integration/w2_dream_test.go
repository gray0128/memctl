package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/lock"
)

type w2Bundle struct {
	BundleID            string `json:"bundleId"`
	BaseHead            string `json:"baseHead"`
	BaseRevision        string `json:"baseRevision"`
	RemainingUnconsumed int    `json:"remainingUnconsumed"`
	Sessions            []struct {
		SessionIndex int    `json:"sessionIndex"`
		Agent        string `json:"agent"`
		SessionID    string `json:"sessionId"`
	} `json:"sessions"`
}

func runW2Prepare(t *testing.T, bin, home, dir string) w2Bundle {
	t.Helper()
	result := runMemctl(t, bin, dir, h3Env(home), "dream", "--prepare")
	if result.code != 0 {
		t.Fatalf("dream --prepare exited %d: %s", result.code, result.stderr)
	}
	var bundle w2Bundle
	if err := json.Unmarshal([]byte(result.stdout), &bundle); err != nil {
		t.Fatalf("decode prepare bundle: %v (%s)", err, result.stdout)
	}
	return bundle
}

// TestW2SessionStaticFirstDreamHintAndEventExclusion verifies the Wave 2
// session injection contract through the real binary:
//  1. Static-first / volatile-last ordering yields a byte-identical prefix across
//     different sessions and sync states.
//  2. `kind: event` entries are excluded from CURRENT PROJECT MEMORY.
//  3. Dream hints appear at the volatile tail for >= 5 unconsumed sessions and
//     ready proposals.
func TestW2SessionStaticFirstDreamHintAndEventExclusion(t *testing.T) {
	bin := buildMemctlBinary(t)
	home, repo := h3Home(t)
	env := h3Env(home)

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatalf("mkdir notes: %v", err)
	}
	project := filepath.Join(t.TempDir(), "atlas")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}

	a4WriteFile(t, bin, home, repo, env, "MEMORY.md", strings.Join([]string{
		"# Memory",
		"",
		"## Index",
		"- [[notes/atlas]] — Atlas service",
		"",
	}, "\n"))
	a4WriteFile(t, bin, home, repo, env, "notes/atlas.md", strings.Join([]string{
		"# Atlas",
		"",
		"- Atlas state fact [source: agent://dev/claude/s0; added: 2026-10-15; kind: state]",
		"- Atlas event fact [source: agent://dev/claude/s0; added: 2026-10-16; kind: event]",
		"",
	}, "\n"))

	payload1, _ := json.Marshal(map[string]string{"session_id": "w2-s1", "cwd": project})
	out1 := runMemctlStdin(t, bin, home, env, string(payload1), "start", "--agent", "claude", "--stdin")
	if out1.code != 0 {
		t.Fatalf("start s1: code=%d stderr=%s", out1.code, out1.stderr)
	}
	if !strings.HasPrefix(out1.stdout, "----- INSTRUCTIONS -----") {
		t.Fatalf("start output did not start with INSTRUCTIONS:\n%s", out1.stdout)
	}
	if !strings.Contains(out1.stdout, "----- CURRENT PROJECT MEMORY (atlas) -----") ||
		!strings.Contains(out1.stdout, "[notes/atlas.md] Atlas state fact") {
		t.Fatalf("missing state fact in project dashboard:\n%s", out1.stdout)
	}
	if strings.Contains(out1.stdout, "Atlas event fact") {
		t.Fatalf("kind: event entry leaked into project dashboard:\n%s", out1.stdout)
	}

	// Hold the repository lock so session 2 produces sync=busy + sync detail.
	gitDir, err := git.GitDir(context.Background(), repo)
	if err != nil {
		t.Fatalf("GitDir: %v", err)
	}
	held, ok, err := lock.TryAcquire(gitDir)
	if err != nil || !ok {
		t.Fatalf("TryAcquire: ok=%v err=%v", ok, err)
	}
	payload2, _ := json.Marshal(map[string]string{"session_id": "w2-s2", "cwd": project})
	out2 := runMemctlStdin(t, bin, home, env, string(payload2), "start", "--agent", "codex", "--stdin")
	_ = held.Release()
	if out2.code != 0 {
		t.Fatalf("start s2: code=%d stderr=%s", out2.code, out2.stderr)
	}

	idx1 := strings.Index(out1.stdout, "[agent-memory] repo=")
	idx2 := strings.Index(out2.stdout, "[agent-memory] repo=")
	if idx1 <= 0 || idx2 <= 0 {
		t.Fatalf("missing [agent-memory] repo= marker: idx1=%d idx2=%d", idx1, idx2)
	}
	if out1.stdout[:idx1] != out2.stdout[:idx2] {
		t.Fatalf("static prefix differs between s1 and s2:\n--- s1 ---\n%s\n--- s2 ---\n%s",
			out1.stdout[:idx1], out2.stdout[:idx2])
	}
	if !strings.Contains(out2.stdout[idx2:], "sync=busy") {
		t.Fatalf("expected sync=busy in volatile tail:\n%s", out2.stdout[idx2:])
	}

	// Seed 5 unexpired unconsumed digests -> unconsumed-sessions dream hint appears.
	for i := 1; i <= 5; i++ {
		writeH3Digest(t, home, "claude-code", fmt.Sprintf("w2-sess-%d", i), project, 0, fmt.Sprintf("fact %d", i))
	}
	outUnconsumed := runMemctlStdin(t, bin, home, env, string(payload1), "start", "--agent", "claude", "--stdin")
	if outUnconsumed.code != 0 {
		t.Fatalf("start with 5 digests: code=%d stderr=%s", outUnconsumed.code, outUnconsumed.stderr)
	}
	if !strings.HasSuffix(outUnconsumed.stdout, "[agent-memory] dream: 5 unconsumed session(s) for atlas ready (>= 5 sessions, >= 24h since last apply); run 'memctl dream --prepare'\n") {
		t.Fatalf("missing unconsumed dream hint at volatile tail:\n%s", outUnconsumed.stdout)
	}

	// Create a ready proposal -> ready-proposal dream hint supersedes unconsumed hint.
	bundle := runW2Prepare(t, bin, home, project)
	proposeInput, _ := json.Marshal(map[string]any{
		"bundleId":               bundle.BundleID,
		"baseHead":               bundle.BaseHead,
		"baseRevision":           bundle.BaseRevision,
		"reviewedSessionIndices": []int{0},
	})
	proposed := runMemctlStdin(t, bin, repo, env, string(proposeInput), "dream", "--propose", "--stdin")
	if proposed.code != 0 {
		t.Fatalf("dream --propose: code=%d stderr=%s", proposed.code, proposed.stderr)
	}
	outReady := runMemctlStdin(t, bin, home, env, string(payload1), "start", "--agent", "claude", "--stdin")
	if outReady.code != 0 {
		t.Fatalf("start with ready proposal: code=%d stderr=%s", outReady.code, outReady.stderr)
	}
	if !strings.HasSuffix(outReady.stdout, "[agent-memory] dream: 1 ready proposal(s) pending review; run 'memctl dream --list' or open 'memctl ui'\n") {
		t.Fatalf("missing ready proposal dream hint at volatile tail:\n%s", outReady.stdout)
	}
}

// TestW2ReviewOnlyReviewedSessionIndicesClears12SessionWindow verifies that a
// review-only proposal using `reviewedSessionIndices` clears a full 12-session
// prepare window without creating an empty Git commit, advancing the next
// `dream --prepare` call to the 13th session.
func TestW2ReviewOnlyReviewedSessionIndicesClears12SessionWindow(t *testing.T) {
	bin := buildMemctlBinary(t)
	home, repo := h3Home(t)
	env := h3Env(home)

	project := filepath.Join(t.TempDir(), "window-proj")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}

	for i := 1; i <= 13; i++ {
		writeH3Digest(t, home, "claude-code", fmt.Sprintf("win-%02d", i), project, 0, fmt.Sprintf("routine check %02d", i))
	}

	bundle1 := runW2Prepare(t, bin, home, project)
	if len(bundle1.Sessions) != 12 || bundle1.RemainingUnconsumed != 1 {
		t.Fatalf("bundle1 sessions=%d remaining=%d, want 12 and 1", len(bundle1.Sessions), bundle1.RemainingUnconsumed)
	}

	headBefore := strings.TrimSpace(gitOutput(t, env, repo, "rev-parse", "HEAD"))
	indices := make([]int, 12)
	for i := range indices {
		indices[i] = i
	}
	proposePayload, _ := json.Marshal(map[string]any{
		"bundleId":               bundle1.BundleID,
		"baseHead":               bundle1.BaseHead,
		"baseRevision":           bundle1.BaseRevision,
		"reviewedSessionIndices": indices,
	})
	proposed := runMemctlStdin(t, bin, repo, env, string(proposePayload), "dream", "--propose", "--stdin")
	if proposed.code != 0 {
		t.Fatalf("dream --propose: code=%d stderr=%s", proposed.code, proposed.stderr)
	}
	var prop struct {
		ProposalID           string `json:"proposalId"`
		Status               string `json:"status"`
		Runner               string `json:"runner"`
		PatchHash            string `json:"patchHash"`
		SessionsScanned      int    `json:"sessionsScanned"`
		NewMemoriesExtracted int    `json:"newMemoriesExtracted"`
		Changes              []any  `json:"changes"`
	}
	if err := json.Unmarshal([]byte(proposed.stdout), &prop); err != nil {
		t.Fatalf("decode proposal: %v (%s)", err, proposed.stdout)
	}
	if prop.Status != "ready" || prop.Runner != "local-agent" || prop.PatchHash == "" {
		t.Fatalf("unexpected proposal: %+v", prop)
	}
	if len(prop.Changes) != 0 || prop.SessionsScanned != 12 || prop.NewMemoriesExtracted != 0 {
		t.Fatalf("unexpected review-only proposal counters/changes: %+v", prop)
	}

	applied := runMemctl(t, bin, repo, env, "dream", "--apply", prop.ProposalID, "--patch-hash", prop.PatchHash)
	if applied.code != 0 {
		t.Fatalf("dream --apply: code=%d stderr=%s", applied.code, applied.stderr)
	}
	headAfter := strings.TrimSpace(gitOutput(t, env, repo, "rev-parse", "HEAD"))
	if headAfter != headBefore {
		t.Fatalf("review-only apply created unexpected commit: before=%s after=%s", headBefore, headAfter)
	}

	cache := corpus.OpenCache(filepath.Join(home, ".agent-memory"), config.RepoID(config.Canonical(repo)))
	consumedIDs := map[string]bool{}
	for _, s := range bundle1.Sessions {
		consumedIDs[s.SessionID] = true
		d, ok := cache.Load(s.Agent, s.SessionID)
		if !ok {
			t.Fatalf("digest %s missing", s.SessionID)
		}
		if d.ConsumedBy != prop.ProposalID || d.ConsumedTurns != len(d.Turns) {
			t.Fatalf("digest %s not marked consumed: %+v", s.SessionID, d)
		}
	}
	for i := 1; i <= 13; i++ {
		sid := fmt.Sprintf("win-%02d", i)
		if consumedIDs[sid] {
			continue
		}
		d, ok := cache.Load("claude-code", sid)
		if !ok {
			t.Fatalf("remaining digest %s missing", sid)
		}
		if d.ConsumedBy != "" {
			t.Fatalf("13th digest %s was unexpectedly marked consumed: %+v", sid, d)
		}
	}

	// Second prepare sees only the remaining 13th session.
	bundle2 := runW2Prepare(t, bin, home, project)
	if len(bundle2.Sessions) != 1 || bundle2.RemainingUnconsumed != 0 {
		t.Fatalf("bundle2 sessions=%d remaining=%d, want 1 and 0", len(bundle2.Sessions), bundle2.RemainingUnconsumed)
	}
	if consumedIDs[bundle2.Sessions[0].SessionID] {
		t.Fatalf("bundle2 returned an already-reviewed session: %s", bundle2.Sessions[0].SessionID)
	}

	// Clearing the 13th session leaves zero unconsumed sessions.
	propose2, _ := json.Marshal(map[string]any{
		"bundleId":               bundle2.BundleID,
		"baseHead":               bundle2.BaseHead,
		"baseRevision":           bundle2.BaseRevision,
		"reviewedSessionIndices": []int{0},
	})
	p2 := runMemctlStdin(t, bin, repo, env, string(propose2), "dream", "--propose", "--stdin")
	if p2.code != 0 {
		t.Fatalf("dream --propose 2: code=%d stderr=%s", p2.code, p2.stderr)
	}
	var prop2 struct {
		ProposalID string `json:"proposalId"`
		PatchHash  string `json:"patchHash"`
	}
	if err := json.Unmarshal([]byte(p2.stdout), &prop2); err != nil {
		t.Fatalf("decode proposal 2: %v", err)
	}
	if app2 := runMemctl(t, bin, repo, env, "dream", "--apply", prop2.ProposalID, "--patch-hash", prop2.PatchHash); app2.code != 0 {
		t.Fatalf("dream --apply 2: code=%d stderr=%s", app2.code, app2.stderr)
	}
	bundle3 := runW2Prepare(t, bin, home, project)
	if len(bundle3.Sessions) != 0 || bundle3.RemainingUnconsumed != 0 {
		t.Fatalf("bundle3 sessions=%d remaining=%d, want 0 and 0", len(bundle3.Sessions), bundle3.RemainingUnconsumed)
	}
}
