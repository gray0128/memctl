package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/assets"
	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/state"
)

func initCLIWave2Repo(t *testing.T) (home, memRepo, stateDir string) {
	t.Helper()
	home = t.TempDir()
	memRepo = filepath.Join(home, "memory")
	stateDir = filepath.Join(home, ".agent-memory")
	t.Setenv("HOME", home)
	t.Setenv("AGENT_MEMORY_DIR", memRepo)
	t.Setenv("AGENT_MEMORY_STATE", stateDir)
	t.Setenv("AGENT_MEMORY_BACKGROUND", "0")
	t.Setenv("AGENT_MEMORY_INSTRUCTIONS", "")
	t.Setenv("AGENT_MEMORY_SID", "")
	t.Setenv("DSH_HOOK_SESSION_ID", "")
	t.Setenv("DSH_SESSION_ID", "")
	t.Setenv("PI_SESSION_ID", "")
	t.Setenv("DELTA_CURRENT_THREAD_ID", "")
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	var out, errBuf bytes.Buffer
	if code := Run([]string{"init"}, strings.NewReader(""), &out, &errBuf, "v2.0.0-dev"); code != ExitOK {
		t.Fatalf("init failed: code=%d stderr=%s", code, errBuf.String())
	}
	return home, memRepo, stateDir
}

func TestCLIInstructionsFlagEnvConfigAndCorruptFallback(t *testing.T) {
	_, _, stateDir := initCLIWave2Repo(t)
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	userInstr := "- User custom reminder\n"
	if err := os.WriteFile(filepath.Join(stateDir, "INSTRUCTIONS.md"), []byte(userInstr), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Corrupt $STATE/config.json warns to stderr ONLY without breaking Hook JSON stdout.
	if err := os.WriteFile(state.ConfigPath(stateDir), []byte(`{"instructions": "bogus"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	code := Run([]string{"start", "--stdin", "--json", "--agent", "claude-code"}, strings.NewReader(`{"session_id":"s-cfg-1"}`), &out, &errBuf, "v2.0.0-dev")
	if code != ExitOK {
		t.Fatalf("start with invalid config.json: code=%d stderr=%q", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "warning:") {
		t.Fatalf("expected stderr warning for invalid config.json, got %q", errBuf.String())
	}
	var env struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("stdout broke Hook JSON envelope: %v\nstdout=%q", err, out.String())
	}
	if !strings.Contains(env.HookSpecificOutput.AdditionalContext, strings.TrimRight(assets.Instructions, "\n")) {
		t.Fatalf("invalid config.json did not fall back to full instructions:\n%s", env.HookSpecificOutput.AdditionalContext)
	}

	// 2. Valid config.json minimal works on `context --json`.
	if err := os.WriteFile(state.ConfigPath(stateDir), []byte(`{"instructions": "minimal"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	code = Run([]string{"context", "--stdin", "--json", "--agent", "claude-code"}, strings.NewReader(`{"session_id":"s-cfg-2"}`), &out, &errBuf, "v2.0.0-dev")
	if code != ExitOK || errBuf.Len() != 0 {
		t.Fatalf("context minimal from config.json: code=%d stderr=%q", code, errBuf.String())
	}
	env = struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}{}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal context JSON: %v", err)
	}
	if !strings.Contains(env.HookSpecificOutput.AdditionalContext, strings.TrimRight(assets.MinimalInstructions, "\n")) ||
		strings.Contains(env.HookSpecificOutput.AdditionalContext, "## Organizing memory") ||
		!strings.Contains(env.HookSpecificOutput.AdditionalContext, userInstr) {
		t.Fatalf("unexpected minimal context:\n%s", env.HookSpecificOutput.AdditionalContext)
	}

	// 3. Explicit --instructions=none wins over config.json and AGENT_MEMORY_INSTRUCTIONS.
	t.Setenv("AGENT_MEMORY_INSTRUCTIONS", "full")
	out.Reset()
	errBuf.Reset()
	code = Run([]string{"start", "--stdin", "--instructions=none", "--agent", "claude-code"}, strings.NewReader(`{"session_id":"s-cfg-3"}`), &out, &errBuf, "v2.0.0-dev")
	if code != ExitOK {
		t.Fatalf("start --instructions=none: code=%d stderr=%q", code, errBuf.String())
	}
	if strings.Contains(out.String(), "----- INSTRUCTIONS -----") || !strings.Contains(out.String(), userInstr) {
		t.Fatalf("--instructions=none output unexpected:\n%s", out.String())
	}

	// 4. Invalid explicit --instructions and invalid AGENT_MEMORY_INSTRUCTIONS fail with INVALID_ARGUMENT.
	out.Reset()
	errBuf.Reset()
	if code = Run([]string{"start", "--instructions", "invalid"}, strings.NewReader(""), &out, &errBuf, "v2.0.0-dev"); code != ExitError || !strings.Contains(errBuf.String(), "INVALID_ARGUMENT") {
		t.Fatalf("bad --instructions: code=%d stderr=%q, want 1 INVALID_ARGUMENT", code, errBuf.String())
	}
	t.Setenv("AGENT_MEMORY_INSTRUCTIONS", "nope")
	out.Reset()
	errBuf.Reset()
	if code = Run([]string{"context"}, strings.NewReader(""), &out, &errBuf, "v2.0.0-dev"); code != ExitError || !strings.Contains(errBuf.String(), "INVALID_ARGUMENT") {
		t.Fatalf("bad env: code=%d stderr=%q, want 1 INVALID_ARGUMENT", code, errBuf.String())
	}

	// 5. pull rejects --instructions with ExitUsageError.
	t.Setenv("AGENT_MEMORY_INSTRUCTIONS", "")
	out.Reset()
	errBuf.Reset()
	if code = Run([]string{"pull", "--instructions", "minimal"}, strings.NewReader(""), &out, &errBuf, "v2.0.0-dev"); code != ExitUsageError {
		t.Fatalf("pull --instructions: code=%d stderr=%q, want %d", code, errBuf.String(), ExitUsageError)
	}
}

func TestCLIMultiRootCorpusAttributionUsesPathVoter(t *testing.T) {
	home, _, _ := initCLIWave2Repo(t)
	base := t.TempDir()
	repoA := filepath.Join(base, "task-box")
	repoB := filepath.Join(base, "17-login")
	for _, r := range []string{repoA, repoB} {
		if err := os.MkdirAll(filepath.Join(r, "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("git", "-C", r, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init %s: %v (%s)", r, err, out)
		}
	}

	// Antigravity transcript whose tool calls run in repoB (17-login) while payload.cwd is repoA (task-box).
	transcriptPath := filepath.Join(home, "agy-transcript.jsonl")
	cwdJSON, _ := json.Marshal(repoB)
	lines := []string{
		`{"type":"USER_INPUT","source":"USER_EXPLICIT","created_at":"2026-12-30T01:00:00Z","content":"<USER_REQUEST>修复登录页表单校验逻辑并补充单测覆盖边界</USER_REQUEST>"}`,
		`{"type":"PLANNER_RESPONSE","created_at":"2026-12-30T01:00:02Z","content":"已修复登录页校验并通过测试。","tool_calls":[{"name":"run_command","args":{"CommandLine":"\"npm test\"","Cwd":` + string(cwdJSON) + `}}]}`,
	}
	if err := os.WriteFile(transcriptPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	payloadBytes, _ := json.Marshal(map[string]any{
		"session_id":      "sess-mr-vote",
		"transcript_path": transcriptPath,
		"cwd":             repoA,
		"workspacePaths":  []string{repoA, repoB},
	})
	var out, errBuf bytes.Buffer
	if code := Run([]string{"end", "--stdin", "--agent", "antigravity"}, bytes.NewReader(payloadBytes), &out, &errBuf, "v2.0.0-dev"); code != ExitOK {
		t.Fatalf("end multi-root failed: code=%d stderr=%q", code, errBuf.String())
	}

	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cache := corpus.OpenCache(cfg.StateDir, config.RepoID(cfg.RepoPath))
	digest, ok := cache.Load("antigravity", "sess-mr-vote")
	if !ok {
		t.Fatal("missing distilled digest for sess-mr-vote")
	}
	wantKey := corpus.CwdKey(repoB)
	if digest.CwdBase != "17-login" || digest.CwdKey != wantKey {
		t.Fatalf("multi-root digest attributed to %q (%s), want 17-login (%s)", digest.CwdBase, digest.CwdKey, wantKey)
	}

	// Contrast: single-root payload (len(workspacePaths) == 1) preserves overrideCwd = true -> repoA wins.
	singleBytes, _ := json.Marshal(map[string]any{
		"session_id":      "sess-sr-override",
		"transcript_path": transcriptPath,
		"cwd":             repoA,
	})
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"end", "--stdin", "--agent", "antigravity"}, bytes.NewReader(singleBytes), &out, &errBuf, "v2.0.0-dev"); code != ExitOK {
		t.Fatalf("end single-root failed: code=%d stderr=%q", code, errBuf.String())
	}
	srDigest, ok := cache.Load("antigravity", "sess-sr-override")
	if !ok {
		t.Fatal("missing distilled digest for sess-sr-override")
	}
	if srDigest.CwdBase != "task-box" || srDigest.CwdKey != corpus.CwdKey(repoA) {
		t.Fatalf("single-root digest attributed to %q (%s), want task-box (%s)", srDigest.CwdBase, srDigest.CwdKey, corpus.CwdKey(repoA))
	}

	// When transcript has no path signal, multi-root falls back to payload.Cwd (repoA).
	noPathTranscript := filepath.Join(home, "agy-nopath.jsonl")
	noPathLines := []string{
		`{"type":"USER_INPUT","source":"USER_EXPLICIT","created_at":"2026-12-30T02:00:00Z","content":"<USER_REQUEST>请详细解释一下项目部署架构和构建流水线步骤</USER_REQUEST>"}`,
		`{"type":"PLANNER_RESPONSE","created_at":"2026-12-30T02:00:05Z","content":"部署步骤如下。"}`,
	}
	if err := os.WriteFile(noPathTranscript, []byte(strings.Join(noPathLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fallbackBytes, _ := json.Marshal(map[string]any{
		"session_id":      "sess-mr-fallback",
		"transcript_path": noPathTranscript,
		"cwd":             repoA,
		"workspacePaths":  []string{repoA, repoB},
	})
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"end", "--stdin", "--agent", "antigravity"}, bytes.NewReader(fallbackBytes), &out, &errBuf, "v2.0.0-dev"); code != ExitOK {
		t.Fatalf("end multi-root fallback failed: code=%d stderr=%q", code, errBuf.String())
	}
	fbDigest, ok := cache.Load("antigravity", "sess-mr-fallback")
	if !ok {
		t.Fatal("missing distilled digest for sess-mr-fallback")
	}
	if fbDigest.CwdBase != "task-box" || fbDigest.CwdKey != corpus.CwdKey(repoA) {
		t.Fatalf("multi-root fallback attributed to %q (%s), want task-box (%s)", fbDigest.CwdBase, fbDigest.CwdKey, corpus.CwdKey(repoA))
	}
}

func TestCLIDreamPruneModesValidationAndExecution(t *testing.T) {
	_, memRepo, stateDir := initCLIWave2Repo(t)
	cache := corpus.OpenCache(stateDir, config.RepoID(memRepo))
	oldTime := time.Now().Add(-10 * 24 * time.Hour).UTC().Format(time.RFC3339)
	recentTime := time.Now().Add(-1 * time.Hour).UTC().Format(time.RFC3339)

	seed := func(sid, updated string, wroteMem bool, consumedBy string, cwdBase, cwdKey string, turns []corpus.Turn) {
		t.Helper()
		if err := cache.Save(corpus.Digest{
			SchemaVersion:     corpus.SchemaVersion,
			Agent:             "claude-code",
			SessionID:         sid,
			SourceTag:         "agent://dev/claude-code/" + sid,
			Date:              "2026-12-20",
			UpdatedAt:         updated,
			CwdBase:           cwdBase,
			CwdKey:            cwdKey,
			WroteMemoryInSess: wroteMem,
			ConsumedBy:        consumedBy,
			Turns:             turns,
		}); err != nil {
			t.Fatalf("seed %s: %v", sid, err)
		}
	}

	rich := []corpus.Turn{{User: "fix build", Tools: []string{"bash"}, Assistant: "ok"}}
	low := []corpus.Turn{{User: "status?", Assistant: "ok"}}
	seed("old-wrote", oldTime, true, "", "proj", "sha256:p", rich)
	seed("old-low", oldTime, false, "", "proj", "sha256:p", low)
	seed("recent-wrote", recentTime, true, "", "proj", "sha256:p", rich)
	seed("old-consumed", oldTime, true, "dp-1", "proj", "sha256:p", rich)

	// 1. Bare --prune returns ExitError with INVALID_ARGUMENT.
	var out, errBuf bytes.Buffer
	if code := Run([]string{"dream", "--prune"}, strings.NewReader(""), &out, &errBuf, "v2.0.0-dev"); code != ExitError || !strings.Contains(errBuf.String(), "INVALID_ARGUMENT") {
		t.Fatalf("bare dream --prune: code=%d stderr=%q, want 1 INVALID_ARGUMENT", code, errBuf.String())
	}

	// 2. Mode exclusivity and invalid flags return ExitUsageError.
	for _, bad := range [][]string{
		{"dream", "--prune", "--list"},
		{"dream", "--list", "--dry-run"},
		{"dream", "--prepare", "--wrote-memory"},
		{"dream", "--prune", "--older-than", "0d"},
		{"dream", "--prune", "--older-than=-5h"},
		{"dream", "--prune", "--older-than", "bogus"},
	} {
		out.Reset()
		errBuf.Reset()
		if code := Run(bad, strings.NewReader(""), &out, &errBuf, "v2.0.0-dev"); code != ExitUsageError {
			t.Fatalf("%v: code=%d stderr=%q, want %d", bad, code, errBuf.String(), ExitUsageError)
		}
	}

	// 3. Dry-run with --older-than 7d --wrote-memory --low-signal --dry-run --json.
	out.Reset()
	errBuf.Reset()
	code := Run([]string{"dream", "--prune", "--wrote-memory", "--low-signal", "--older-than", "7d", "--dry-run", "--json"}, strings.NewReader(""), &out, &errBuf, "v2.0.0-dev")
	if code != ExitOK {
		t.Fatalf("dream --prune --dry-run: code=%d stderr=%q", code, errBuf.String())
	}
	var dryRes corpus.PruneResult
	if err := json.Unmarshal(out.Bytes(), &dryRes); err != nil {
		t.Fatalf("decode dry-run json: %v (%s)", err, out.String())
	}
	if !dryRes.DryRun || dryRes.Scanned != 4 || dryRes.Matched != 2 || dryRes.Removed != 0 {
		t.Fatalf("unexpected dry-run result: %+v", dryRes)
	}

	// 4. Execute prune: removes old-wrote and old-low, keeps recent-wrote and old-consumed.
	out.Reset()
	errBuf.Reset()
	code = Run([]string{"dream", "--prune", "--wrote-memory", "--low-signal", "--older-than=7d", "--json"}, strings.NewReader(""), &out, &errBuf, "v2.0.0-dev")
	if code != ExitOK {
		t.Fatalf("dream --prune execute: code=%d stderr=%q", code, errBuf.String())
	}
	var realRes corpus.PruneResult
	if err := json.Unmarshal(out.Bytes(), &realRes); err != nil {
		t.Fatalf("decode real prune json: %v (%s)", err, out.String())
	}
	if realRes.DryRun || realRes.Matched != 2 || realRes.Removed != 2 {
		t.Fatalf("unexpected real prune result: %+v", realRes)
	}
	if _, ok := cache.Load("claude-code", "old-consumed"); !ok {
		t.Fatal("consumed digest was deleted by --prune")
	}
	if _, ok := cache.Load("claude-code", "recent-wrote"); !ok {
		t.Fatal("recent digest was deleted despite --older-than=7d")
	}
	if _, ok := cache.Load("claude-code", "old-wrote"); ok {
		t.Fatal("old-wrote should have been deleted")
	}
	if _, ok := cache.Load("claude-code", "old-low"); ok {
		t.Fatal("old-low should have been deleted")
	}
}

func TestCLIHelpCoversInstructionsAndDreamPrune(t *testing.T) {
	for _, lang := range []string{"en", "zh"} {
		t.Setenv("MEMCTL_LANG", lang)
		var out, errBuf bytes.Buffer
		if code := Run([]string{"help"}, strings.NewReader(""), &out, &errBuf, "v2.0.0-dev"); code != ExitOK {
			t.Fatalf("%s help: code=%d stderr=%q", lang, code, errBuf.String())
		}
		if !strings.Contains(out.String(), "AGENT_MEMORY_INSTRUCTIONS") {
			t.Fatalf("%s root help missing AGENT_MEMORY_INSTRUCTIONS", lang)
		}

		for _, cmd := range []string{"start", "context"} {
			out.Reset()
			errBuf.Reset()
			if code := Run([]string{"help", cmd}, strings.NewReader(""), &out, &errBuf, "v2.0.0-dev"); code != ExitOK {
				t.Fatalf("%s help %s: code=%d stderr=%q", lang, cmd, code, errBuf.String())
			}
			if !strings.Contains(out.String(), "--instructions") {
				t.Fatalf("%s help %s missing --instructions", lang, cmd)
			}
		}

		out.Reset()
		errBuf.Reset()
		if code := Run([]string{"help", "dream", "--json"}, strings.NewReader(""), &out, &errBuf, "v2.0.0-dev"); code != ExitOK {
			t.Fatalf("%s help dream --json: code=%d stderr=%q", lang, code, errBuf.String())
		}
		for _, want := range []string{"--prune", "--older-than", "--wrote-memory", "--empty-project", "--low-signal", "--all", "--dry-run"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("%s help dream --json missing %q", lang, want)
			}
		}
	}
}
