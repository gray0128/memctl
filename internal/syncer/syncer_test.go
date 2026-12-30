package syncer

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/memerr"
)

// TestClassify covers the evidence-based failure classification from
// docs/03-workflows-and-dataflows.md section 4.3.
func TestClassify(t *testing.T) {
	cases := []struct {
		name   string
		stderr string
		want   memerr.Code
	}{
		{"publickey", "git@example.invalid: Permission denied (publickey).", memerr.AuthFailed},
		{"authentication", "fatal: Authentication failed for 'https://example.invalid/repo.git/'", memerr.AuthFailed},
		{"host key", "Host key verification failed.", memerr.AuthFailed},
		{"no username", "fatal: could not read Username for 'https://example.invalid': terminal prompts disabled", memerr.AuthFailed},
		{"dns", "ssh: Could not resolve hostname example.invalid: Name or service not known", memerr.NetworkUnavailable},
		{"refused", "fatal: unable to access 'https://example.invalid/': Failed to connect: Connection refused", memerr.NetworkUnavailable},
		{"non fast forward", "! [rejected]        main -> main (non-fast-forward)", memerr.NonFastForward},
		{"fetch first", "! [rejected] main -> main (fetch first)", memerr.NonFastForward},
		{"unknown", "remote: error: cannot lock ref 'refs/heads/main'", memerr.GitFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := &git.Error{Code: memerr.GitFailed, Stderr: tc.stderr}
			if got := Classify(err); got != tc.want {
				t.Fatalf("Classify(%q) = %s, want %s", tc.stderr, got, tc.want)
			}
		})
	}

	// A deadline always wins over prompt-looking stderr because the exchange
	// cannot be proven complete.
	timedOut := &git.Error{Code: memerr.Timeout, TimedOut: true, Stderr: "Permission denied (publickey)."}
	if got := Classify(timedOut); got != memerr.Timeout {
		t.Fatalf("Classify(timeout) = %s, want TIMEOUT", got)
	}
	if got := Classify(errors.New("plain")); got != memerr.GitFailed {
		t.Fatalf("Classify(plain) = %s, want GIT_FAILED", got)
	}
}

func runSyncerGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func runSyncerBareGit(t *testing.T, bare string, args ...string) string {
	t.Helper()
	full := append([]string{"--git-dir", bare}, args...)
	return runSyncerGit(t, filepath.Dir(bare), full...)
}

func writeSyncerFile(t *testing.T, repo, rel, content string) {
	t.Helper()
	full := filepath.Join(repo, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func TestRunSkipsPushWhenAheadZeroAndPushesWhenAheadPositive(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	bare := filepath.Join(root, "remote.git")
	repoA := filepath.Join(root, "repo-a")
	repoB := filepath.Join(root, "repo-b")

	// Pin the bare remote's HEAD to main so clones check out main even on hosts
	// where init.defaultBranch defaults to master.
	runSyncerGit(t, root, "init", "--bare", "-b", "main", bare)
	if err := os.MkdirAll(repoA, 0o755); err != nil {
		t.Fatal(err)
	}
	runSyncerGit(t, repoA, "init", "-b", "main")
	runSyncerGit(t, repoA, "config", "user.name", "Tester")
	runSyncerGit(t, repoA, "config", "user.email", "tester@example.com")
	writeSyncerFile(t, repoA, "MEMORY.md", "# Memory\n\n## Index\n")
	runSyncerGit(t, repoA, "add", "MEMORY.md")
	runSyncerGit(t, repoA, "commit", "-m", "initial commit")
	runSyncerGit(t, repoA, "remote", "add", "origin", bare)

	// 1. Empty remote bootstrap (!hasUpstream): establishes upstream with first push.
	bootRes, err := Run(ctx, Request{RepoPath: repoA, RepoID: "sha256:a", NonInteractive: true})
	if err != nil {
		t.Fatalf("bootstrap Run: %v (res=%+v)", err, bootRes)
	}
	if bootRes.RemoteState != StateSynced || !bootRes.HasUpstream || bootRes.Ahead != 0 || bootRes.Behind != 0 {
		t.Fatalf("bootstrap res = %+v, want synced/hasUpstream/0/0", bootRes)
	}
	bareHead := runSyncerBareGit(t, bare, "rev-parse", "refs/heads/main")
	if bareHead != bootRes.Head {
		t.Fatalf("bare HEAD = %q, want %q", bareHead, bootRes.Head)
	}

	// Point pushurl at a nonexistent path so any unintended git push fails immediately.
	brokenPushURL := filepath.Join(root, "must-not-invoke-push.git")
	runSyncerGit(t, repoA, "config", "remote.origin.pushurl", brokenPushURL)

	// 2. ahead == 0 && behind == 0: must skip git push and report synced.
	upToDateRes, err := Run(ctx, Request{RepoPath: repoA, RepoID: "sha256:a", NonInteractive: true})
	if err != nil {
		t.Fatalf("up-to-date Run unexpectedly failed (git push likely invoked): %v (res=%+v)", err, upToDateRes)
	}
	if upToDateRes.RemoteState != StateSynced || upToDateRes.Ahead != 0 || upToDateRes.Behind != 0 {
		t.Fatalf("up-to-date res = %+v, want synced/0/0", upToDateRes)
	}

	// 3. behind > 0 && ahead == 0 (fast-forward): advance remote from clone B,
	// verify A fast-forwards without invoking push.
	runSyncerGit(t, root, "clone", bare, repoB)
	runSyncerGit(t, repoB, "config", "user.name", "Tester")
	runSyncerGit(t, repoB, "config", "user.email", "tester@example.com")
	writeSyncerFile(t, repoB, "notes/remote.md", "# Remote\n\n- from B\n")
	runSyncerGit(t, repoB, "add", "notes/remote.md")
	runSyncerGit(t, repoB, "commit", "-m", "remote commit from B")
	runSyncerGit(t, repoB, "push", "origin", "main")
	headB := runSyncerGit(t, repoB, "rev-parse", "HEAD")

	ffRes, err := Run(ctx, Request{RepoPath: repoA, RepoID: "sha256:a", NonInteractive: true})
	if err != nil {
		t.Fatalf("fast-forward Run unexpectedly failed (git push likely invoked): %v (res=%+v)", err, ffRes)
	}
	if ffRes.RemoteState != StateSynced || ffRes.Head != headB || ffRes.Ahead != 0 || ffRes.Behind != 0 {
		t.Fatalf("fast-forward res = %+v, want head=%s synced/0/0", ffRes, headB)
	}

	// 4. ahead > 0 && behind == 0: local commit must trigger push; first prove
	// broken pushurl fails when ahead > 0 (falsifiability control), then unset
	// pushurl and verify push succeeds.
	writeSyncerFile(t, repoA, "notes/local-a.md", "# Local A\n\n- from A\n")
	runSyncerGit(t, repoA, "add", "notes/local-a.md")
	runSyncerGit(t, repoA, "commit", "-m", "local commit from A")
	if _, err := Run(ctx, Request{RepoPath: repoA, RepoID: "sha256:a", NonInteractive: true}); err == nil {
		t.Fatal("expected ahead > 0 Run with broken pushurl to fail")
	}

	runSyncerGit(t, repoA, "config", "--unset", "remote.origin.pushurl")
	pushRes, err := Run(ctx, Request{RepoPath: repoA, RepoID: "sha256:a", NonInteractive: true})
	if err != nil {
		t.Fatalf("ahead > 0 Run: %v (res=%+v)", err, pushRes)
	}
	if pushRes.RemoteState != StateSynced || pushRes.Ahead != 0 || pushRes.Behind != 0 {
		t.Fatalf("pushRes = %+v, want synced/0/0", pushRes)
	}
	if got := runSyncerBareGit(t, bare, "rev-parse", "refs/heads/main"); got != pushRes.Head {
		t.Fatalf("bare HEAD after push = %q, want %q", got, pushRes.Head)
	}

	// 5. ahead > 0 && behind > 0 (replay/rebase + push): diverge A and B on
	// separate files, verify A replays and pushes cleanly.
	runSyncerGit(t, repoB, "pull", "--ff-only", "origin", "main")
	writeSyncerFile(t, repoB, "notes/b-diverge.md", "# B Diverge\n")
	runSyncerGit(t, repoB, "add", "notes/b-diverge.md")
	runSyncerGit(t, repoB, "commit", "-m", "diverge B")
	runSyncerGit(t, repoB, "push", "origin", "main")

	writeSyncerFile(t, repoA, "notes/a-diverge.md", "# A Diverge\n")
	runSyncerGit(t, repoA, "add", "notes/a-diverge.md")
	runSyncerGit(t, repoA, "commit", "-m", "diverge A")

	replayRes, err := Run(ctx, Request{RepoPath: repoA, RepoID: "sha256:a", NonInteractive: true})
	if err != nil {
		t.Fatalf("replay+push Run: %v (res=%+v)", err, replayRes)
	}
	if replayRes.RemoteState != StateSynced || replayRes.Ahead != 0 || replayRes.Behind != 0 {
		t.Fatalf("replayRes = %+v, want synced/0/0", replayRes)
	}
	if got := runSyncerBareGit(t, bare, "rev-parse", "refs/heads/main"); got != replayRes.Head {
		t.Fatalf("bare HEAD after replay = %q, want %q", got, replayRes.Head)
	}
	if _, err := os.Stat(filepath.Join(repoA, "notes", "b-diverge.md")); err != nil {
		t.Fatalf("replayed repoA missing B's file: %v", err)
	}
}
