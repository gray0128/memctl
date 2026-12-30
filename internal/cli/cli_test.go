package cli_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/cli"
)

func TestRunVersionAndHelp(t *testing.T) {
	t.Setenv("MEMCTL_LANG", "en")
	tests := []struct {
		name       string
		args       []string
		version    string
		wantCode   int
		wantStdout string
	}{
		{
			name:       "version subcommand",
			args:       []string{"version"},
			version:    "v2.0.0-dev",
			wantCode:   cli.ExitOK,
			wantStdout: "memctl v2.0.0-dev\n",
		},
		{
			name:       "version flag long",
			args:       []string{"--version"},
			version:    "v2.0.0-custom",
			wantCode:   cli.ExitOK,
			wantStdout: "memctl v2.0.0-custom\n",
		},
		{
			name:       "version flag short",
			args:       []string{"-v"},
			version:    "",
			wantCode:   cli.ExitOK,
			wantStdout: "memctl v2.0.0-dev\n",
		},
		{
			name:       "help subcommand",
			args:       []string{"help"},
			version:    "v2.0.0-dev",
			wantCode:   cli.ExitOK,
			wantStdout: "Usage:\n  memctl <subcommand> [flags] [-- command...]",
		},
		{
			name:       "help flag long",
			args:       []string{"--help"},
			version:    "v2.0.0-dev",
			wantCode:   cli.ExitOK,
			wantStdout: "Commands:",
		},
		{
			name:       "help flag short",
			args:       []string{"-h"},
			version:    "v2.0.0-dev",
			wantCode:   cli.ExitOK,
			wantStdout: "Commands:",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := cli.Run(tc.args, strings.NewReader(""), &stdout, &stderr, tc.version)
			if code != tc.wantCode {
				t.Fatalf("got exit code %d, want %d (stderr=%q)", code, tc.wantCode, stderr.String())
			}
			if !strings.Contains(stdout.String(), tc.wantStdout) {
				t.Fatalf("stdout %q does not contain %q", stdout.String(), tc.wantStdout)
			}
			if stderr.Len() != 0 {
				t.Fatalf("expected empty stderr, got %q", stderr.String())
			}
		})
	}
}

func TestRunUsageErrors(t *testing.T) {
	t.Setenv("MEMCTL_LANG", "en")
	tests := []struct {
		name       string
		args       []string
		wantStderr string
	}{
		{
			name:       "missing subcommand",
			args:       nil,
			wantStderr: "missing subcommand",
		},
		{
			name:       "unknown subcommand",
			args:       []string{"nonexistent-cmd"},
			wantStderr: `unknown command "nonexistent-cmd"`,
		},
		{
			name:       "unknown top-level flag",
			args:       []string{"--unknown"},
			wantStderr: `unknown flag "--unknown"`,
		},
		{
			name:       "version with extra argument",
			args:       []string{"version", "--json"},
			wantStderr: "unexpected arguments",
		},
		{
			name:       "help with extra argument",
			args:       []string{"help", "extra"},
			wantStderr: "unknown command",
		},
		{
			name:       "read without path",
			args:       []string{"read"},
			wantStderr: "missing required <path> argument",
		},
		{
			name:       "read with extra path",
			args:       []string{"read", "A.md", "B.md"},
			wantStderr: "unexpected argument",
		},
		{
			name:       "read with unknown flag",
			args:       []string{"read", "--unknown"},
			wantStderr: `unknown flag "--unknown"`,
		},
		{
			name:       "write without path",
			args:       []string{"write"},
			wantStderr: "missing required <path> argument",
		},
		{
			name:       "write without base",
			args:       []string{"write", "A.md", "--stdin"},
			wantStderr: "missing required --base revision",
		},
		{
			name:       "write without stdin flag",
			args:       []string{"write", "A.md", "--base", "absent"},
			wantStderr: "missing required --stdin flag",
		},
		{
			name:       "write base without value",
			args:       []string{"write", "A.md", "--base"},
			wantStderr: "--base requires a value",
		},
		{
			name:       "recover without a mode",
			args:       []string{"recover"},
			wantStderr: "exactly one of --status or --rollback is required",
		},
		{
			name:       "recover with both modes",
			args:       []string{"recover", "--status", "--rollback"},
			wantStderr: "exactly one of --status or --rollback is required",
		},
		{
			name:       "sync unknown flag",
			args:       []string{"sync", "--force"},
			wantStderr: `unknown argument "--force"`,
		},
		{
			name:       "init with confirmation but no URL",
			args:       []string{"init", "--confirm-private"},
			wantStderr: "--confirm-private requires a remote URL",
		},
		{
			name:       "init with unknown flag",
			args:       []string{"init", "--force"},
			wantStderr: `unknown flag "--force"`,
		},
		{
			name:       "init with two positionals",
			args:       []string{"init", "git@example.com:a/b.git", "extra"},
			wantStderr: "unexpected argument",
		},
		{
			name:       "update with unknown flag",
			args:       []string{"update", "--force"},
			wantStderr: `unknown flag "--force"`,
		},
		{
			name:       "update with extra argument",
			args:       []string{"update", "extra"},
			wantStderr: "unexpected argument",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := cli.Run(tc.args, strings.NewReader(""), &stdout, &stderr, "v2.0.0-dev")
			if code != cli.ExitUsageError {
				t.Fatalf("got exit code %d, want %d", code, cli.ExitUsageError)
			}
			if stdout.Len() != 0 {
				t.Fatalf("expected empty stdout on usage error, got %q", stdout.String())
			}
			if !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Fatalf("stderr %q does not contain %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}

// TestDreamApplyRejectsUnknownProposal verifies that `dream --apply` never
// returns a placeholder success: an unknown proposal is a targeted error, and
// `dream` without a mode is a usage error.
func TestDreamApplyRejectsUnknownProposal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"dream", "--apply", "dp-00000000000000000000000000000000", "--patch-hash", "sha256:deadbeef"},
		strings.NewReader(""), &stdout, &stderr, "v2.0.0-dev")
	if code == cli.ExitOK {
		t.Fatalf("applying an unknown proposal must not return success (0)")
	}
	if code != cli.ExitError {
		t.Fatalf("apply returned %d, want %d", code, cli.ExitError)
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout for a rejected apply, got %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND reason in stderr, got %q", stderr.String())
	}

	var usageOut, usageErr bytes.Buffer
	if code := cli.Run([]string{"dream"}, strings.NewReader(""), &usageOut, &usageErr, "v2.0.0-dev"); code != cli.ExitUsageError {
		t.Fatalf("dream without a mode returned %d, want %d (stderr=%q)", code, cli.ExitUsageError, usageErr.String())
	}
}

// TestUIRejectsInvalidFlags verifies that `ui` reports a usage error before it
// touches the repository or binds a port.
func TestUIRejectsInvalidFlags(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, args := range [][]string{
		{"ui", "--port"},
		{"ui", "--port", "abc"},
		{"ui", "--port", "70000"},
		{"ui", "--unknown"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := cli.Run(args, strings.NewReader(""), &stdout, &stderr, "v2.0.0-dev")
			if code != cli.ExitUsageError {
				t.Fatalf("%v returned %d, want %d (stderr=%q)", args, code, cli.ExitUsageError, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("%v stdout = %q, want empty", args, stdout.String())
			}
		})
	}
}

// TestDoctorFixRequiresRepository verifies that `doctor --fix` runs the managed
// repair path instead of the former stage placeholder, and that it reports the
// missing repository before touching anything.
func TestDoctorFixRequiresRepository(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AGENT_MEMORY_DIR", filepath.Join(home, "memory"))
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"doctor", "--fix"}, strings.NewReader(""), &stdout, &stderr, "v2.0.0-dev")
	if code != cli.ExitError {
		t.Fatalf("doctor --fix exit code = %d, want %d (stderr=%q)", code, cli.ExitError, stderr.String())
	}
	if !strings.Contains(stderr.String(), "NO_REPO") {
		t.Fatalf("doctor --fix stderr = %q, want NO_REPO", stderr.String())
	}
	if strings.Contains(stderr.String(), "stage C-1") {
		t.Fatalf("doctor --fix still reports the stage placeholder: %q", stderr.String())
	}
}

// TestInitRemoteRequiresConfirmation verifies that connecting a remote needs
// the explicit private-ownership confirmation.
func TestInitRemoteRequiresConfirmation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AGENT_MEMORY_DIR", filepath.Join(t.TempDir(), "memory"))

	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"init", "file:///nonexistent/memory.git"}, strings.NewReader(""), &stdout, &stderr, "v2.0.0-dev")
	if code != cli.ExitUsageError {
		t.Fatalf("init without --confirm-private returned %d, want %d (stderr=%q)", code, cli.ExitUsageError, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout, got %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "--confirm-private") {
		t.Fatalf("expected a --confirm-private hint, got %q", stderr.String())
	}
}

// TestInitRemoteFailureIsNotReportedAsSuccess verifies that an unreachable
// remote fails instead of being treated as an empty remote, and leaves no
// initialized repository behind.
func TestInitRemoteFailureIsNotReportedAsSuccess(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "memory")
	t.Setenv("HOME", home)
	t.Setenv("AGENT_MEMORY_DIR", repo)
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")

	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"init", "file:///nonexistent/memory.git", "--confirm-private"}, strings.NewReader(""), &stdout, &stderr, "v2.0.0-dev")
	if code != cli.ExitError {
		t.Fatalf("init with an unreachable remote returned %d, want %d (stdout=%q stderr=%q)", code, cli.ExitError, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "GIT_FAILED") && !strings.Contains(stderr.String(), "NETWORK_UNAVAILABLE") && !strings.Contains(stderr.String(), "AUTH_FAILED") {
		t.Fatalf("expected a classified remote failure, got %q", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(repo, ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed remote init created a repository, stat err = %v", err)
	}
}

func TestSyncAgyEdgePathsEmitStopDecision(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "memory")
	t.Setenv("HOME", home)
	t.Setenv("AGENT_MEMORY_DIR", repo)
	t.Setenv("AGENT_MEMORY_BACKGROUND", "0")
	t.Setenv("AGENT_MEMORY_CORPUS", "0")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Memctl Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "memctl-test@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "Memctl Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "memctl-test@example.invalid")

	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"init"}, strings.NewReader(""), &stdout, &stderr, "v-test")
	if code != cli.ExitOK {
		t.Fatalf("init: code=%d stderr=%q", code, stderr.String())
	}

	// (a) Invalid JSON on stdin with --agy still emits {"decision":""}.
	stdout.Reset()
	stderr.Reset()
	code = cli.Run([]string{"sync", "--agent", "antigravity", "--stdin", "--agy"}, strings.NewReader("{bad-json"), &stdout, &stderr, "v-test")
	if code != cli.ExitUsageError {
		t.Fatalf("sync invalid json: code=%d, want %d", code, cli.ExitUsageError)
	}
	if stdout.String() != "{\"decision\":\"\"}\n" {
		t.Fatalf("sync invalid json --agy stdout = %q, want {\"decision\":\"\"}\\n", stdout.String())
	}

	// (b) --capture --agy emits {"decision":""} without plain-text stdout.
	stdout.Reset()
	stderr.Reset()
	code = cli.Run([]string{"sync", "--capture", "--agent", "antigravity", "--agy"}, strings.NewReader(""), &stdout, &stderr, "v-test")
	if code != cli.ExitOK {
		t.Fatalf("sync --capture --agy: code=%d stderr=%q", code, stderr.String())
	}
	if stdout.String() != "{\"decision\":\"\"}\n" {
		t.Fatalf("sync --capture --agy stdout = %q, want {\"decision\":\"\"}\\n", stdout.String())
	}

	// (c) --capture --agy with bad %0A SID rejects with INVALID_ARGUMENT and still emits {"decision":""}.
	stdout.Reset()
	stderr.Reset()
	code = cli.Run([]string{"sync", "--capture", "--agent", "antigravity", "--sid", "agent://d/antigravity/a%0Ab", "--agy"}, strings.NewReader(""), &stdout, &stderr, "v-test")
	if code != cli.ExitError {
		t.Fatalf("sync --capture bad sid: code=%d, want %d", code, cli.ExitError)
	}
	if stdout.String() != "{\"decision\":\"\"}\n" {
		t.Fatalf("sync --capture bad sid --agy stdout = %q, want {\"decision\":\"\"}\\n", stdout.String())
	}
	if !strings.Contains(stderr.String(), "INVALID_ARGUMENT") {
		t.Fatalf("sync --capture bad sid stderr = %q, want INVALID_ARGUMENT", stderr.String())
	}

	// (d) --wait --agy with MEMCTL_SYNC_BACKGROUND=1 emits {"decision":""}.
	t.Setenv("MEMCTL_SYNC_BACKGROUND", "1")
	stdout.Reset()
	stderr.Reset()
	code = cli.Run([]string{"sync", "--wait", "--agent", "antigravity", "--agy"}, strings.NewReader(""), &stdout, &stderr, "v-test")
	if code != cli.ExitOK {
		t.Fatalf("sync --wait --agy bg: code=%d stderr=%q", code, stderr.String())
	}
	if stdout.String() != "{\"decision\":\"\"}\n" {
		t.Fatalf("sync --wait --agy bg stdout = %q, want {\"decision\":\"\"}\\n", stdout.String())
	}
}
