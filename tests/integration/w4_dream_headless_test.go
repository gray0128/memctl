package integration_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dreamHeadlessScript(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "scripts", "dream-headless.sh"))
	if err != nil {
		t.Fatalf("resolve dream-headless.sh: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("stat dream-headless.sh: %v", err)
	}
	return path
}

func runHeadlessScript(t *testing.T, script, dir string, env []string, args ...string) cliResult {
	t.Helper()
	cmd := exec.Command(script, args...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	code := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("run %s %v: %v", script, args, err)
		}
		code = exitErr.ExitCode()
	}
	return cliResult{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// writeFakeHeadlessAgent writes an executable Python script that:
//   - records AGENT_MEMORY_CORPUS and invocation count to logDir
//   - optionally signals startedFile and waits for releaseFile (for concurrency/kill tests)
//   - transforms a DreamPrepareBundle on stdin into a valid DreamProposeInput on stdout.
func writeFakeHeadlessAgent(t *testing.T, logDir, targetNotePath string) string {
	t.Helper()
	scriptPath := filepath.Join(t.TempDir(), "fake-agent.py")
	body := fmt.Sprintf(`#!/usr/bin/env python3
import json
import os
import sys
import time

log_dir = %q
target_path = %q

bundle = json.load(sys.stdin)
count_file = os.path.join(log_dir, "calls.log")
env_file = os.path.join(log_dir, "env.log")

existing = 0
if os.path.exists(count_file):
    with open(count_file, "r", encoding="utf-8") as f:
        existing = len([line for line in f if line.strip()])
seq = existing + 1

with open(env_file, "a", encoding="utf-8") as f:
    f.write(f"AGENT_MEMORY_CORPUS={os.environ.get('AGENT_MEMORY_CORPUS', '<unset>')}\n")

with open(count_file, "a", encoding="utf-8") as f:
    f.write(f"call-{seq}\n")

started_file = os.environ.get("FAKE_AGENT_STARTED_FILE", "")
release_file = os.environ.get("FAKE_AGENT_RELEASE_FILE", "")
if started_file:
    with open(started_file, "w", encoding="utf-8") as f:
        f.write(str(os.getpid()))
if release_file:
    parent_pid = os.getppid()
    deadline = time.monotonic() + 5.0
    while not os.path.exists(release_file) and time.monotonic() < deadline:
        try:
            os.kill(parent_pid, 0)
        except OSError:
            sys.exit(1)
        time.sleep(0.02)

sessions = bundle.get("sessions") or []
if sessions:
    ops = [{
        "op": "append_entry",
        "path": target_path,
        "fact": f"headless dream distilled item {seq}",
        "sessionIndices": [0],
    }]
else:
    related = bundle.get("relatedExistingEntries") or []
    stale = [e for e in related if e.get("staleAnchors")]
    target = stale[0] if stale else related[0]
    ops = [{
        "op": "delete_entry",
        "path": target["filePath"],
        "targetEntryId": target["id"],
        "reason": "stale code anchor cleanup",
    }]

out = {
    "bundleId": bundle["bundleId"],
    "baseHead": bundle["baseHead"],
    "baseRevision": bundle["baseRevision"],
    "operations": ops,
}
json.dump(out, sys.stdout)
`, logDir, targetNotePath)

	if err := os.WriteFile(scriptPath, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake agent: %v", err)
	}
	return scriptPath
}

type w4Proposal struct {
	ProposalID string `json:"proposalId"`
	Status     string `json:"status"`
	Runner     string `json:"runner"`
	PatchHash  string `json:"patchHash"`
}

func listW4Proposals(t *testing.T, bin, repo string, env []string) []w4Proposal {
	t.Helper()
	res := runMemctl(t, bin, repo, env, "dream", "--list", "--json")
	if res.code != 0 {
		t.Fatalf("dream --list failed: code=%d stderr=%s", res.code, res.stderr)
	}
	var payload struct {
		Proposals []w4Proposal `json:"proposals"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &payload); err != nil {
		t.Fatalf("decode dream --list: %v (%s)", err, res.stdout)
	}
	return payload.Proposals
}

func assertRepoUnchanged(t *testing.T, env []string, repo, headBefore, countBefore string) {
	t.Helper()
	if got := gitOutput(t, env, repo, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("repo HEAD mutated: before=%s after=%s", headBefore, got)
	}
	if got := gitOutput(t, env, repo, "rev-list", "--count", "HEAD"); got != countBefore {
		t.Fatalf("repo commit count mutated: before=%s after=%s", countBefore, got)
	}
	if status := gitOutput(t, env, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("repo worktree dirty: %s", status)
	}
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatalf("read %s: %v", path, err)
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// TestW4DreamHeadlessGateCorpusEnvAndReadyProposal verifies:
//  1. Gate skips cleanly when < 5 unconsumed sessions and no STALE_CODE_ANCHOR.
//  2. Gate runs when >= 5 sessions, exports AGENT_MEMORY_CORPUS=0 to --agent-cmd,
//     and persists a ready proposal without modifying the main repo (no --apply).
//  3. Gate skips during the 24h cooldown after an applied proposal unless --force is set.
func TestW4DreamHeadlessGateCorpusEnvAndReadyProposal(t *testing.T) {
	bin := buildMemctlBinary(t)
	script := dreamHeadlessScript(t)
	home, repo := h3Home(t)
	// Start with AGENT_MEMORY_CORPUS=1 in parent env to prove dream-headless.sh
	// explicitly overrides it to 0 for --agent-cmd.
	env := envWith(h3Env(home), "AGENT_MEMORY_CORPUS=1")

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(t.TempDir(), "atlas")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}

	a4WriteFile(t, bin, home, repo, env, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/atlas]] — Atlas\n")
	a4WriteFile(t, bin, home, repo, env, "notes/atlas.md", "# Atlas\n\n- baseline fact [source: agent://dev/claude/s0; added: "+h3Day(-2)+"]\n")

	logDir := t.TempDir()
	fakeAgent := writeFakeHeadlessAgent(t, logDir, "notes/atlas.md")

	// 1. Seed 4 unconsumed sessions (< 5) -> gate must skip cleanly.
	for i := 1; i <= 4; i++ {
		writeH3Digest(t, home, "claude-code", fmt.Sprintf("w4-s%d", i), project, 0, fmt.Sprintf("atlas check %d", i))
	}

	headBefore := gitOutput(t, env, repo, "rev-parse", "HEAD")
	countBefore := gitOutput(t, env, repo, "rev-list", "--count", "HEAD")

	skipped := runHeadlessScript(t, script, home, env,
		"--project", "atlas",
		"--memctl", bin,
		"--agent-cmd", fakeAgent,
	)
	if skipped.code != 0 {
		t.Fatalf("gate skip exited %d: stdout=%q stderr=%q", skipped.code, skipped.stdout, skipped.stderr)
	}
	if calls := readLines(t, filepath.Join(logDir, "calls.log")); len(calls) != 0 {
		t.Fatalf("fake agent was invoked when < 5 sessions: %v", calls)
	}
	if props := listW4Proposals(t, bin, repo, env); len(props) != 0 {
		t.Fatalf("unexpected proposals when skipped: %+v", props)
	}
	assertRepoUnchanged(t, env, repo, headBefore, countBefore)

	// 2. Seed 5th session (>= 5) -> runs, exports AGENT_MEMORY_CORPUS=0, creates ready proposal, no --apply.
	writeH3Digest(t, home, "claude-code", "w4-s5", project, 0, "atlas check 5")
	ran := runHeadlessScript(t, script, home, env,
		"--project", "atlas",
		"--memctl", bin,
		"--agent-cmd", fakeAgent,
	)
	if ran.code != 0 {
		t.Fatalf("headless run (>= 5 sessions) failed: code=%d stdout=%q stderr=%q", ran.code, ran.stdout, ran.stderr)
	}
	if calls := readLines(t, filepath.Join(logDir, "calls.log")); len(calls) != 1 {
		t.Fatalf("expected 1 agent call, got %v", calls)
	}
	if envs := readLines(t, filepath.Join(logDir, "env.log")); len(envs) != 1 || envs[0] != "AGENT_MEMORY_CORPUS=0" {
		t.Fatalf("expected AGENT_MEMORY_CORPUS=0 for --agent-cmd, got %v", envs)
	}

	props := listW4Proposals(t, bin, repo, env)
	if len(props) != 1 || props[0].Status != "ready" || props[0].Runner != "local-agent" || props[0].PatchHash == "" {
		t.Fatalf("expected 1 ready local-agent proposal, got %+v", props)
	}
	assertRepoUnchanged(t, env, repo, headBefore, countBefore)

	// 3. Apply proposal manually, seed 5 more sessions -> cooldown (< 24h) skips unless --force.
	applied := runMemctl(t, bin, repo, env, "dream", "--apply", props[0].ProposalID, "--patch-hash", props[0].PatchHash)
	if applied.code != 0 {
		t.Fatalf("manual dream --apply failed: code=%d stderr=%s", applied.code, applied.stderr)
	}
	for i := 6; i <= 10; i++ {
		writeH3Digest(t, home, "claude-code", fmt.Sprintf("w4-s%d", i), project, 0, fmt.Sprintf("atlas check %d", i))
	}

	headAfterApply := gitOutput(t, env, repo, "rev-parse", "HEAD")
	countAfterApply := gitOutput(t, env, repo, "rev-list", "--count", "HEAD")

	cooldownSkip := runHeadlessScript(t, script, home, env,
		"--project", "atlas",
		"--memctl", bin,
		"--agent-cmd", fakeAgent,
	)
	if cooldownSkip.code != 0 {
		t.Fatalf("cooldown skip failed: code=%d stderr=%s", cooldownSkip.code, cooldownSkip.stderr)
	}
	if calls := readLines(t, filepath.Join(logDir, "calls.log")); len(calls) != 1 {
		t.Fatalf("agent ran during 24h cooldown without --force: %v", calls)
	}
	assertRepoUnchanged(t, env, repo, headAfterApply, countAfterApply)

	// 4. --force bypasses cooldown and persists a new ready proposal without applying.
	forced := runHeadlessScript(t, script, home, env,
		"--project", "atlas",
		"--memctl", bin,
		"--agent-cmd", fakeAgent,
		"--force",
	)
	if forced.code != 0 {
		t.Fatalf("--force run failed: code=%d stdout=%q stderr=%q", forced.code, forced.stdout, forced.stderr)
	}
	if calls := readLines(t, filepath.Join(logDir, "calls.log")); len(calls) != 2 {
		t.Fatalf("expected 2 agent calls after --force, got %v", calls)
	}
	propsAfterForce := listW4Proposals(t, bin, repo, env)
	readyCount := 0
	for _, p := range propsAfterForce {
		if p.Status == "ready" {
			readyCount++
		}
	}
	if readyCount != 1 {
		t.Fatalf("expected 1 ready proposal after --force, got %+v", propsAfterForce)
	}
	assertRepoUnchanged(t, env, repo, headAfterApply, countAfterApply)
}

// TestW4DreamHeadlessStaleAnchorAndDryRun verifies that STALE_CODE_ANCHOR triggers
// headless dreaming even with < 5 sessions, supports --dry-run, and leaves the
// main repository untouched.
func TestW4DreamHeadlessStaleAnchorAndDryRun(t *testing.T) {
	bin := buildMemctlBinary(t)
	script := dreamHeadlessScript(t)
	home, repo := h3Home(t)
	env := h3Env(home)

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(t.TempDir(), "stale-ws")
	if err := os.MkdirAll(filepath.Join(ws, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "pkg", "svc.go"), []byte("package pkg\n\nfunc KeepSym() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, env, ws, "init", "-q", "-b", "main")
	gitOutput(t, env, ws, "add", "--", "pkg/svc.go")
	gitOutput(t, env, ws, "commit", "-q", "-m", "initial")

	a4WriteFile(t, bin, home, repo, env, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/stale-ws]] — StaleWS\n")
	a4WriteFile(t, bin, home, repo, env, "notes/stale-ws.md", "# StaleWS\n\n- deleted file rule [source: agent://dev/claude/s0; added: "+h3Day(-3)+"; anchors: pkg/missing.go]\n")

	headBefore := gitOutput(t, env, repo, "rev-parse", "HEAD")
	countBefore := gitOutput(t, env, repo, "rev-list", "--count", "HEAD")

	// Zero sessions (< 5), but STALE_CODE_ANCHOR is present -> --dry-run reports ready without invoking --propose.
	dry := runHeadlessScript(t, script, ws, env, "--memctl", bin, "--dry-run")
	if dry.code != 0 {
		t.Fatalf("--dry-run failed: code=%d stdout=%q stderr=%q", dry.code, dry.stdout, dry.stderr)
	}
	if !strings.Contains(dry.stdout, "dry-run ready") || !strings.Contains(dry.stdout, "STALE_CODE_ANCHOR") {
		t.Fatalf("unexpected --dry-run output: %q", dry.stdout)
	}
	if props := listW4Proposals(t, bin, repo, env); len(props) != 0 {
		t.Fatalf("--dry-run persisted proposals: %+v", props)
	}

	logDir := t.TempDir()
	fakeAgent := writeFakeHeadlessAgent(t, logDir, "notes/stale-ws.md")
	ran := runHeadlessScript(t, script, ws, env, "--memctl", bin, "--agent-cmd", fakeAgent)
	if ran.code != 0 {
		t.Fatalf("STALE_CODE_ANCHOR run failed: code=%d stdout=%q stderr=%q", ran.code, ran.stdout, ran.stderr)
	}
	if envs := readLines(t, filepath.Join(logDir, "env.log")); len(envs) != 1 || envs[0] != "AGENT_MEMORY_CORPUS=0" {
		t.Fatalf("expected AGENT_MEMORY_CORPUS=0, got %v", envs)
	}
	props := listW4Proposals(t, bin, repo, env)
	if len(props) != 1 || props[0].Status != "ready" {
		t.Fatalf("expected 1 ready proposal for STALE_CODE_ANCHOR, got %+v", props)
	}
	assertRepoUnchanged(t, env, repo, headBefore, countBefore)
}

// TestW4DreamHeadlessLockContentionAndStaleRecovery verifies:
//  1. Concurrent runs for the same project do not overlap; the contended run exits 0 cleanly.
//  2. A dead process lock directory is recovered by a subsequent run.
func TestW4DreamHeadlessLockContentionAndStaleRecovery(t *testing.T) {
	bin := buildMemctlBinary(t)
	script := dreamHeadlessScript(t)
	home, repo := h3Home(t)
	env := h3Env(home)

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(t.TempDir(), "lockproj")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	a4WriteFile(t, bin, home, repo, env, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/lockproj]] — LockProj\n")
	a4WriteFile(t, bin, home, repo, env, "notes/lockproj.md", "# LockProj\n\n- init [source: agent://dev/claude/s0; added: "+h3Day(-1)+"]\n")
	for i := 1; i <= 5; i++ {
		writeH3Digest(t, home, "claude-code", fmt.Sprintf("lock-s%d", i), project, 0, fmt.Sprintf("lock test %d", i))
	}

	logDir := t.TempDir()
	fakeAgent := writeFakeHeadlessAgent(t, logDir, "notes/lockproj.md")
	syncDir := t.TempDir()
	startedFile := filepath.Join(syncDir, "started.flag")
	releaseFile := filepath.Join(syncDir, "release.flag")

	// Start first run that holds the per-project lock while inside --agent-cmd.
	holderEnv := envWith(env,
		"FAKE_AGENT_STARTED_FILE="+startedFile,
		"FAKE_AGENT_RELEASE_FILE="+releaseFile,
	)
	holderCmd := exec.Command(script, "--project", "lockproj", "--memctl", bin, "--agent-cmd", fakeAgent)
	holderCmd.Dir = home
	holderCmd.Env = holderEnv
	var holderOut, holderErr bytes.Buffer
	holderCmd.Stdout = &holderOut
	holderCmd.Stderr = &holderErr
	if err := holderCmd.Start(); err != nil {
		t.Fatalf("start holder: %v", err)
	}

	// Wait until holder enters --agent-cmd (meaning lock is definitely held).
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(startedFile); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(startedFile); err != nil {
		_ = holderCmd.Process.Kill()
		_ = holderCmd.Wait()
		t.Fatalf("holder did not reach --agent-cmd in time: stdout=%q stderr=%q", holderOut.String(), holderErr.String())
	}

	// Concurrent run for the same project must exit 0 cleanly without invoking --agent-cmd.
	contender := runHeadlessScript(t, script, home, env,
		"--project", "lockproj",
		"--memctl", bin,
		"--agent-cmd", fakeAgent,
	)
	if contender.code != 0 {
		_ = os.WriteFile(releaseFile, []byte("go"), 0o644)
		_ = holderCmd.Wait()
		t.Fatalf("contender exited %d: stdout=%q stderr=%q", contender.code, contender.stdout, contender.stderr)
	}
	if !strings.Contains(contender.stderr, "lock busy") {
		_ = os.WriteFile(releaseFile, []byte("go"), 0o644)
		_ = holderCmd.Wait()
		t.Fatalf("expected 'lock busy' notice on stderr, got %q", contender.stderr)
	}
	if calls := readLines(t, filepath.Join(logDir, "calls.log")); len(calls) != 1 {
		_ = os.WriteFile(releaseFile, []byte("go"), 0o644)
		_ = holderCmd.Wait()
		t.Fatalf("contender overlapped with holder; calls=%v", calls)
	}

	// Release holder and wait for clean completion.
	if err := os.WriteFile(releaseFile, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := holderCmd.Wait(); err != nil {
		t.Fatalf("holder failed: %v (stdout=%q stderr=%q)", err, holderOut.String(), holderErr.String())
	}
	if props := listW4Proposals(t, bin, repo, env); len(props) != 1 || props[0].Status != "ready" {
		t.Fatalf("expected 1 ready proposal from holder, got %+v", props)
	}

	// Verify stale-PID recovery: start another holder and SIGKILL it while holding the lock.
	started2 := filepath.Join(syncDir, "started2.flag")
	release2 := filepath.Join(syncDir, "release2.flag")
	staleHolder := exec.Command(script, "--project", "lockproj", "--memctl", bin, "--agent-cmd", fakeAgent)
	staleHolder.Dir = home
	staleHolder.Env = envWith(env,
		"FAKE_AGENT_STARTED_FILE="+started2,
		"FAKE_AGENT_RELEASE_FILE="+release2,
	)
	if err := staleHolder.Start(); err != nil {
		t.Fatalf("start stale holder: %v", err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(started2); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(started2); err != nil {
		_ = staleHolder.Process.Kill()
		_ = staleHolder.Wait()
		t.Fatalf("stale holder did not enter --agent-cmd")
	}
	if err := staleHolder.Process.Kill(); err != nil {
		t.Fatalf("kill stale holder: %v", err)
	}
	_ = staleHolder.Wait()

	// Next run must recover the dead lockdir and succeed.
	recovered := runHeadlessScript(t, script, home, env,
		"--project", "lockproj",
		"--memctl", bin,
		"--agent-cmd", fakeAgent,
	)
	if recovered.code != 0 {
		t.Fatalf("stale-lock recovery failed: code=%d stdout=%q stderr=%q", recovered.code, recovered.stdout, recovered.stderr)
	}
	if props := listW4Proposals(t, bin, repo, env); len(props) != 2 {
		t.Fatalf("expected 2 proposals after stale recovery, got %+v", props)
	}
}
