package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type w3Bundle struct {
	BundleID     string `json:"bundleId"`
	BaseHead     string `json:"baseHead"`
	BaseRevision string `json:"baseRevision"`
	Rules        struct {
		Tasks []string `json:"tasks"`
	} `json:"rules"`
	Findings []struct {
		Code     string `json:"code"`
		Path     string `json:"path"`
		Line     int    `json:"lineNumber"`
		Severity string `json:"severity"`
	} `json:"findings"`
	Sessions []struct {
		SessionIndex int    `json:"sessionIndex"`
		SessionID    string `json:"sessionId"`
		Turns        []struct {
			User         string   `json:"user"`
			Assistant    string   `json:"assistant"`
			Tools        []string `json:"tools"`
			ToolOutcomes []string `json:"toolOutcomes"`
		} `json:"turns"`
	} `json:"sessions"`
	RelatedExistingEntries []struct {
		ID           string   `json:"id"`
		FilePath     string   `json:"filePath"`
		LineNumber   int      `json:"lineNumber"`
		FactText     string   `json:"factText"`
		Anchors      []string `json:"anchors"`
		StaleAnchors []string `json:"staleAnchors"`
	} `json:"relatedExistingEntries"`
}

func TestW3RelativeTimeRejectionAcrossAddMCPAndDreamPropose(t *testing.T) {
	bin := buildMemctlBinary(t)
	home, repo := h3Home(t)
	env := h3Env(home)
	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(t.TempDir(), "reltime-proj")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}

	headBefore := strings.TrimSpace(gitOutput(t, env, repo, "rev-parse", "HEAD"))

	// 1. CLI `memctl add` rejects unanchored relative time without creating a commit.
	for _, badFact := range []string{"昨天修了端口", "Deployed hotfix yesterday"} {
		res := runMemctl(t, bin, home, env, "add", "notes/a.md", "--fact", badFact)
		if res.code == 0 || !strings.Contains(res.stderr, "INVALID_ARGUMENT") {
			t.Fatalf("memctl add(%q): code=%d stderr=%q, want non-zero INVALID_ARGUMENT", badFact, res.code, res.stderr)
		}
	}
	if headAfter := strings.TrimSpace(gitOutput(t, env, repo, "rev-parse", "HEAD")); headAfter != headBefore {
		t.Fatalf("rejected memctl add mutated HEAD: %s -> %s", headBefore, headAfter)
	}

	// 2. Exemptions on `memctl add`: --until, explicit YYYY-MM-DD, and backticks, plus --anchors.
	untilDate := h3Day(30)
	explicitDate := h3Day(0)
	for _, args := range [][]string{
		{"add", "notes/a.md", "--fact", "Temporarily disabled check yesterday", "--until", untilDate},
		{"add", "notes/a.md", "--fact", explicitDate + " 修复了昨天的问题"},
		{"add", "notes/a.md", "--fact", "CLI flag `--when yesterday` is validated", "--anchors", "pkg/svc.go#Serve,cmd/main.go"},
	} {
		res := runMemctl(t, bin, home, env, args...)
		if res.code != 0 {
			t.Fatalf("exempted memctl add %v failed: code=%d stderr=%q", args, res.code, res.stderr)
		}
	}
	aBytes, err := os.ReadFile(filepath.Join(repo, "notes", "a.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(aBytes), "; anchors: pkg/svc.go#Serve, cmd/main.go]") {
		t.Fatalf("notes/a.md missing persisted anchors:\n%s", string(aBytes))
	}

	// 3. MCP `memory_append` rejects unanchored relative time and forwards anchors.
	responses, stderr := runMCPSession(t, bin, home, env,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_append","arguments":{"path":"notes/a.md","fact":"Updated config last week"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_append","arguments":{"path":"notes/a.md","fact":"Pinned anchor via MCP","anchors":["internal/app/entries.go#AppendEntry"]}}}`,
	)
	if stderr != "" {
		t.Fatalf("unexpected mcp stderr: %s", stderr)
	}
	badMCP := decodeCallResult(t, responses[0])
	if !badMCP.IsError || !strings.HasPrefix(badMCP.Content[0].Text, "INVALID_ARGUMENT:") {
		t.Fatalf("MCP relative time should fail with INVALID_ARGUMENT, got %+v", badMCP)
	}
	goodMCP := decodeCallResult(t, responses[1])
	if goodMCP.IsError {
		t.Fatalf("MCP memory_append with anchors failed: %+v", goodMCP)
	}
	if !strings.Contains(goodMCP.Content[0].Text, `"internal/app/entries.go#AppendEntry"`) {
		t.Fatalf("MCP memory_append response missing anchors: %s", goodMCP.Content[0].Text)
	}

	// 4. `memctl dream --propose` rejects unanchored relative time and accepts explicit date exemption.
	writeH3Digest(t, home, "claude-code", "sess-rel", project, 0, "updated configuration")
	prepRes := runMemctl(t, bin, project, env, "dream", "--prepare")
	if prepRes.code != 0 {
		t.Fatalf("dream --prepare failed: code=%d stderr=%q", prepRes.code, prepRes.stderr)
	}
	var bundle w3Bundle
	if err := json.Unmarshal([]byte(prepRes.stdout), &bundle); err != nil {
		t.Fatalf("decode bundle: %v", err)
	}
	badPropose, _ := json.Marshal(map[string]any{
		"bundleId":     bundle.BundleID,
		"baseHead":     bundle.BaseHead,
		"baseRevision": bundle.BaseRevision,
		"operations": []map[string]any{{
			"op":             "append_entry",
			"path":           "notes/a.md",
			"fact":           "Updated configuration yesterday",
			"sessionIndices": []int{0},
		}},
	})
	refused := runMemctlStdin(t, bin, repo, env, string(badPropose), "dream", "--propose", "--stdin")
	if refused.code == 0 || !strings.Contains(refused.stderr, "INVALID_ARGUMENT") {
		t.Fatalf("dream --propose should reject relative time: code=%d stderr=%q", refused.code, refused.stderr)
	}

	goodPropose, _ := json.Marshal(map[string]any{
		"bundleId":     bundle.BundleID,
		"baseHead":     bundle.BaseHead,
		"baseRevision": bundle.BaseRevision,
		"operations": []map[string]any{{
			"op":             "append_entry",
			"path":           "notes/a.md",
			"fact":           explicitDate + " Updated configuration yesterday",
			"anchors":        []string{"pkg/svc.go#Serve"},
			"sessionIndices": []int{0},
		}},
	})
	accepted := runMemctlStdin(t, bin, repo, env, string(goodPropose), "dream", "--propose", "--stdin")
	if accepted.code != 0 {
		t.Fatalf("exempted dream --propose failed: code=%d stderr=%q", accepted.code, accepted.stderr)
	}
}

func TestW3ReplaceEntryVerifiedRefreshesRecencyAndBoost(t *testing.T) {
	bin := buildMemctlBinary(t)
	home, repo := h3Home(t)
	env := h3Env(home)
	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(t.TempDir(), "verify-proj")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}

	oldAdded := h3Day(-90)
	midAdded := h3Day(-10)
	today := h3Day(0)

	a4WriteFile(t, bin, home, repo, env, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/cache]] — Cache\n")
	a4WriteFile(t, bin, home, repo, env, "notes/cache.md", strings.Join([]string{
		"# Cache",
		"",
		"- sentinel_proxy_rule uses shared lock [source: agent://d/c/s0; added: " + oldAdded + "; status: hypothesis; anchors: pkg/missing.go]",
		"- sentinel_proxy_rule uses local pool [source: agent://d/c/s1; added: " + midAdded + "]",
		"",
	}, "\n"))

	// Initially midAdded (-10d) ranks ahead of oldAdded (-90d).
	before := runMemctl(t, bin, repo, env, "entries", "--q", "sentinel_proxy_rule", "--raw", "--json")
	if before.code != 0 {
		t.Fatalf("entries before failed: code=%d stderr=%q", before.code, before.stderr)
	}
	var beforePage struct {
		Items []struct {
			ID        string `json:"id"`
			AddedDate string `json:"addedDate"`
			FactText  string `json:"factText"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(before.stdout), &beforePage); err != nil {
		t.Fatal(err)
	}
	if len(beforePage.Items) != 2 || beforePage.Items[0].AddedDate != midAdded {
		t.Fatalf("expected midAdded (%s) first before verify, got %+v", midAdded, beforePage.Items)
	}
	oldID := beforePage.Items[1].ID

	// Prepare and propose replace_entry with verified: true via MCP memory_dream_propose.
	writeH3Digest(t, home, "claude-code", "sess-verify", project, 0, "verified sentinel_proxy_rule")
	prepRes := runMemctl(t, bin, project, env, "dream", "--prepare")
	if prepRes.code != 0 {
		t.Fatalf("dream --prepare failed: code=%d stderr=%q", prepRes.code, prepRes.stderr)
	}
	var bundle w3Bundle
	if err := json.Unmarshal([]byte(prepRes.stdout), &bundle); err != nil {
		t.Fatal(err)
	}

	proposeArgs, _ := json.Marshal(map[string]any{
		"bundleId":     bundle.BundleID,
		"baseHead":     bundle.BaseHead,
		"baseRevision": bundle.BaseRevision,
		"operations": []map[string]any{{
			"op":             "replace_entry",
			"path":           "notes/cache.md",
			"targetEntryId":  oldID,
			"fact":           "sentinel_proxy_rule uses shared lock",
			"status":         "verified",
			"verified":       true,
			"anchors":        []string{"pkg/svc.go#KeepSym"},
			"sessionIndices": []int{0},
		}},
	})
	responses, stderr := runMCPSession(t, bin, project, env,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_dream_propose","arguments":`+string(proposeArgs)+`}}`)
	if stderr != "" {
		t.Fatalf("mcp stderr: %s", stderr)
	}
	propRes := decodeCallResult(t, responses[0])
	if propRes.IsError {
		t.Fatalf("memory_dream_propose failed: %s", propRes.Content[0].Text)
	}
	var proposal struct {
		ProposalID string `json:"proposalId"`
		PatchHash  string `json:"patchHash"`
	}
	if err := json.Unmarshal([]byte(propRes.Content[0].Text), &proposal); err != nil {
		t.Fatal(err)
	}

	applied := runMemctl(t, bin, repo, env, "dream", "--apply", proposal.ProposalID, "--patch-hash", proposal.PatchHash)
	if applied.code != 0 {
		t.Fatalf("dream --apply failed: code=%d stderr=%q", applied.code, applied.stderr)
	}

	cacheRead := runMemctl(t, bin, repo, env, "read", "notes/cache.md", "--raw")
	if cacheRead.code != 0 {
		t.Fatalf("read notes/cache.md --raw failed: %s", cacheRead.stderr)
	}
	wantMeta := "added: " + oldAdded + "; status: verified; verified: " + today + "; anchors: pkg/svc.go#KeepSym]"
	if !strings.Contains(cacheRead.stdout, wantMeta) {
		t.Fatalf("notes/cache.md missing preserved added + refreshed verified + anchors (%q):\n%s", wantMeta, cacheRead.stdout)
	}

	// Re-verified entry must now rank FIRST ahead of midAdded (-10d).
	after := runMemctl(t, bin, repo, env, "entries", "--q", "sentinel_proxy_rule", "--raw", "--json")
	if after.code != 0 {
		t.Fatalf("entries after failed: code=%d stderr=%q", after.code, after.stderr)
	}
	var afterPage struct {
		Items []struct {
			AddedDate    string   `json:"addedDate"`
			VerifiedDate string   `json:"verifiedDate"`
			Anchors      []string `json:"anchors"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(after.stdout), &afterPage); err != nil {
		t.Fatal(err)
	}
	if len(afterPage.Items) != 2 {
		t.Fatalf("afterPage = %+v", afterPage.Items)
	}
	if afterPage.Items[0].AddedDate != oldAdded || afterPage.Items[0].VerifiedDate != today {
		t.Fatalf("expected re-verified entry first with original added (%s) and refreshed verified (%s), got %+v", oldAdded, today, afterPage.Items)
	}
}

func TestW3DoctorWorkspaceAndPreparePinStaleAnchorsWithZeroModelCalls(t *testing.T) {
	bin := buildMemctlBinary(t)
	home, repo := h3Home(t)
	env := h3Env(home)
	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}

	// Build a workspace Git repository with commit c1 -> c2 dropping OldSym.
	ws := filepath.Join(t.TempDir(), "atlas-ws")
	if err := os.MkdirAll(filepath.Join(ws, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "pkg", "svc.go"), []byte("package pkg\n\nfunc KeepSym() {}\nfunc OldSym() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, env, ws, "init", "-q", "-b", "main")
	gitOutput(t, env, ws, "add", "--", "pkg/svc.go")
	gitOutput(t, env, ws, "commit", "-q", "-m", "initial")
	c1 := strings.TrimSpace(gitOutput(t, env, ws, "rev-parse", "HEAD"))

	if err := os.WriteFile(filepath.Join(ws, "pkg", "svc.go"), []byte("package pkg\n\nfunc KeepSym() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, env, ws, "add", "--", "pkg/svc.go")
	gitOutput(t, env, ws, "commit", "-q", "-m", "drop OldSym")

	recent := h3Day(-5)
	staleHypDate := h3Day(-30)
	a4WriteFile(t, bin, home, repo, env, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/atlas-ws]] — Atlas\n- [[notes/other]] — Other\n")
	a4WriteFile(t, bin, home, repo, env, "notes/other.md", "# Other\n\n"+
		"- gardening tomatoes soil moisture rule [source: test; added: "+recent+"; anchors: pkg/missing.go]\n")
	a4WriteFile(t, bin, home, repo, env, "notes/atlas-ws.md", strings.Join([]string{
		"# Atlas",
		"",
		"- redis eviction policy is allkeys-lru [source: test; added: " + recent + "]",
		"- deleted symbol rule [source: test; added: " + recent + "; anchors: pkg/svc.go#OldSym]",
		"- old commit rule [source: test; added: " + recent + "; anchors: pkg/svc.go#KeepSym@" + c1 + "]",
		"- stale hypothesis about retries [source: test; added: " + staleHypDate + "; status: hypothesis]",
		"- api gateway listenPort is :8080 in dev [source: test; added: " + recent + "]",
		"- api gateway listenPort uses :9090 in dev [source: test; added: " + recent + "]",
		"",
	}, "\n"))

	// 1. `memctl doctor --workspace <ws> --json` reports STALE_CODE_ANCHOR, STALE_HYPOTHESIS, CONTRADICTION_CANDIDATE.
	doc := runMemctl(t, bin, home, env, "doctor", "--workspace", ws, "--json")
	if doc.code != 0 {
		t.Fatalf("doctor --workspace failed: code=%d stderr=%q", doc.code, doc.stderr)
	}
	report := decodeDoctorReport(t, doc.stdout)
	if report.Counts.Error != 0 {
		t.Fatalf("unexpected error issues: %+v", report.Issues)
	}
	counts := map[string]int{}
	for _, issue := range report.Issues {
		counts[issue.Code]++
		if issue.Code == "STALE_CODE_ANCHOR" || issue.Code == "STALE_HYPOTHESIS" || issue.Code == "CONTRADICTION_CANDIDATE" {
			if issue.Severity != "warning" || issue.AutoFixable {
				t.Fatalf("unexpected issue metadata: %+v", issue)
			}
		}
	}
	if counts["STALE_CODE_ANCHOR"] != 2 {
		t.Fatalf("STALE_CODE_ANCHOR count = %d, want 2 (scoped to atlas-ws, excluding notes/other.md): %+v", counts["STALE_CODE_ANCHOR"], report.Issues)
	}
	if counts["STALE_HYPOTHESIS"] != 1 {
		t.Fatalf("STALE_HYPOTHESIS count = %d, want 1: %+v", counts["STALE_HYPOTHESIS"], report.Issues)
	}
	if counts["CONTRADICTION_CANDIDATE"] != 1 {
		t.Fatalf("CONTRADICTION_CANDIDATE count = %d, want 1: %+v", counts["CONTRADICTION_CANDIDATE"], report.Issues)
	}

	// 1b. `memctl doctor --workspace <ws> --all-projects --json` opts back into scanning unrelated notes/other.md.
	docAll := runMemctl(t, bin, home, env, "doctor", "--workspace", ws, "--all-projects", "--json")
	if docAll.code != 0 {
		t.Fatalf("doctor --workspace --all-projects failed: code=%d stderr=%q", docAll.code, docAll.stderr)
	}
	reportAll := decodeDoctorReport(t, docAll.stdout)
	allStale := 0
	for _, issue := range reportAll.Issues {
		if issue.Code == "STALE_CODE_ANCHOR" {
			allStale++
		}
	}
	if allStale != 3 {
		t.Fatalf("doctor --all-projects STALE_CODE_ANCHOR count = %d, want 3: %+v", allStale, reportAll.Issues)
	}

	// 2. `memctl dream --prepare` from <ws> runs locally (zero model calls), emits STALE_CODE_ANCHOR,
	//    and pins stale-anchor + hypothesis entries ahead of the regular BM25 match.
	writeH3Digest(t, home, "claude-code", "sess-ws", ws, 0, "check redis eviction policy allkeys-lru")
	prep := runMemctl(t, bin, ws, env, "dream", "--prepare")
	if prep.code != 0 {
		t.Fatalf("dream --prepare failed: code=%d stderr=%q", prep.code, prep.stderr)
	}
	var bundle w3Bundle
	if err := json.Unmarshal([]byte(prep.stdout), &bundle); err != nil {
		t.Fatal(err)
	}
	findingCounts := map[string]int{}
	for _, f := range bundle.Findings {
		findingCounts[f.Code]++
	}
	if findingCounts["STALE_CODE_ANCHOR"] != 2 || findingCounts["STALE_HYPOTHESIS"] != 1 || findingCounts["CONTRADICTION_CANDIDATE"] != 1 {
		t.Fatalf("prepare finding counts = %v (%+v)", findingCounts, bundle.Findings)
	}
	if !strings.Contains(strings.Join(bundle.Rules.Tasks, "\n"), "STALE_CODE_ANCHOR") {
		t.Fatalf("rules.tasks missing STALE_CODE_ANCHOR: %v", bundle.Rules.Tasks)
	}
	if len(bundle.RelatedExistingEntries) < 5 {
		t.Fatalf("relatedExistingEntries len = %d, want >= 5: %+v", len(bundle.RelatedExistingEntries), bundle.RelatedExistingEntries)
	}
	stalePinned := 0
	lastPinnedIdx := -1
	regularIdx := -1
	for i, entry := range bundle.RelatedExistingEntries {
		if len(entry.StaleAnchors) > 0 {
			stalePinned++
			lastPinnedIdx = i
		}
		if strings.Contains(entry.FactText, "stale hypothesis") {
			lastPinnedIdx = i
		}
		if strings.Contains(entry.FactText, "redis eviction policy") {
			regularIdx = i
		}
	}
	if stalePinned != 2 || regularIdx < 0 || lastPinnedIdx >= regularIdx {
		t.Fatalf("pinned ordering invalid (stalePinned=%d lastPinnedIdx=%d regularIdx=%d): %+v",
			stalePinned, lastPinnedIdx, regularIdx, bundle.RelatedExistingEntries)
	}
}

func TestW3SyncCorpusOnlyPreCompactSurvivesCompactionWithoutGitMutations(t *testing.T) {
	bin := buildMemctlBinary(t)
	home, repo := h3Home(t)
	env := h3Env(home)

	// Verify claude-code adapter installs PreCompact -> `sync --corpus-only`.
	claudeBinDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(claudeBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeClaude := filepath.Join(claudeBinDir, "claude")
	if err := os.WriteFile(fakeClaude, []byte("#!/bin/sh\necho claude 2.1.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	installEnv := envWith(env, "PATH="+claudeBinDir+":"+os.Getenv("PATH"))
	inst := runMemctl(t, bin, home, installEnv, "install", "claude-code")
	if inst.code != 0 {
		t.Fatalf("install claude-code failed: code=%d stderr=%q", inst.code, inst.stderr)
	}
	settingsBytes, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(settingsBytes), `"PreCompact"`) || !strings.Contains(string(settingsBytes), "sync --corpus-only --agent claude-code --stdin") {
		t.Fatalf("claude-code settings.json missing PreCompact hook:\n%s", string(settingsBytes))
	}

	ws := filepath.Join(t.TempDir(), "compact-ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "claude-session.jsonl")
	preCompact := strings.Join([]string{
		`{"type":"user","timestamp":"2026-12-16T11:00:00Z","sessionId":"precompact-s1","cwd":"` + ws + `","message":{"role":"user","content":"investigate pool timeout"}}`,
		`{"type":"assistant","timestamp":"2026-12-16T11:00:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"psql -c show"}}]}}`,
		`{"type":"user","timestamp":"2026-12-16T11:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"ERROR: unrecognized parameter pool_timeout"}]}}`,
		`{"type":"assistant","timestamp":"2026-12-16T11:00:03Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"go test ./..."}}]}}`,
		`{"type":"user","timestamp":"2026-12-16T11:00:04Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t2","content":"ok  github.com/x/db\t0.1s"}]}}`,
		`{"type":"assistant","timestamp":"2026-12-16T11:00:05Z","message":{"role":"assistant","content":[{"type":"text","text":"use statement_timeout"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(preCompact), 0o600); err != nil {
		t.Fatal(err)
	}

	headBefore := strings.TrimSpace(gitOutput(t, env, repo, "rev-parse", "HEAD"))
	countBefore := strings.TrimSpace(gitOutput(t, env, repo, "rev-list", "--count", "HEAD"))

	hookPayload, _ := json.Marshal(map[string]string{
		"session_id":      "precompact-s1",
		"transcript_path": logPath,
		"cwd":             ws,
	})
	preSync := runMemctlStdin(t, bin, home, env, string(hookPayload), "sync", "--corpus-only", "--agent", "claude-code", "--stdin")
	if preSync.code != 0 || preSync.stdout != "" {
		t.Fatalf("PreCompact sync --corpus-only failed: code=%d stdout=%q stderr=%q", preSync.code, preSync.stdout, preSync.stderr)
	}

	// Simulate compaction shrinking the transcript to a single summary turn.
	postCompact := strings.Join([]string{
		`{"type":"user","timestamp":"2026-12-16T11:05:00Z","sessionId":"precompact-s1","cwd":"` + ws + `","message":{"role":"user","content":"compacted summary"}}`,
		`{"type":"assistant","timestamp":"2026-12-16T11:05:05Z","message":{"role":"assistant","content":[{"type":"text","text":"resumed after compaction"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(postCompact), 0o600); err != nil {
		t.Fatal(err)
	}

	postSync := runMemctlStdin(t, bin, home, env, string(hookPayload), "sync", "--corpus-only", "--agent", "claude-code", "--stdin")
	if postSync.code != 0 || postSync.stdout != "" {
		t.Fatalf("post-compaction sync --corpus-only failed: code=%d stdout=%q stderr=%q", postSync.code, postSync.stdout, postSync.stderr)
	}

	// Zero Git mutations in memory repository.
	if headAfter := strings.TrimSpace(gitOutput(t, env, repo, "rev-parse", "HEAD")); headAfter != headBefore {
		t.Fatalf("sync --corpus-only mutated HEAD: %s -> %s", headBefore, headAfter)
	}
	if countAfter := strings.TrimSpace(gitOutput(t, env, repo, "rev-list", "--count", "HEAD")); countAfter != countBefore {
		t.Fatalf("sync --corpus-only changed commit count: %s -> %s", countBefore, countAfter)
	}
	if status := strings.TrimSpace(gitOutput(t, env, repo, "status", "--porcelain")); status != "" {
		t.Fatalf("sync --corpus-only left dirty worktree: %s", status)
	}

	// dream --prepare must recover both pre-compact evidence and post-compact summary.
	prep := runMemctl(t, bin, ws, env, "dream", "--prepare")
	if prep.code != 0 {
		t.Fatalf("dream --prepare failed: code=%d stderr=%q", prep.code, prep.stderr)
	}
	var bundle w3Bundle
	if err := json.Unmarshal([]byte(prep.stdout), &bundle); err != nil {
		t.Fatal(err)
	}
	if len(bundle.Sessions) != 1 || bundle.Sessions[0].SessionID != "precompact-s1" {
		t.Fatalf("unexpected sessions: %+v", bundle.Sessions)
	}
	turns := bundle.Sessions[0].Turns
	if len(turns) != 2 {
		t.Fatalf("turns = %d, want 2 (pre-compact + post-compact summary): %+v", len(turns), turns)
	}
	joinedOutcomes := strings.Join(turns[0].ToolOutcomes, "\n")
	if !strings.Contains(joinedOutcomes, "pool_timeout") || !strings.Contains(joinedOutcomes, "go test") {
		t.Fatalf("pre-compact toolOutcomes lost after compaction: %+v", turns[0])
	}
	if turns[1].User != "compacted summary" {
		t.Fatalf("post-compact turn missing: %+v", turns[1])
	}
}
