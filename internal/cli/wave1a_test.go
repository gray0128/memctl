package cli

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/app"
)

func TestW08W09CLIAddDetailReplaceRm(t *testing.T) {
	repo := entriesRepo(t)
	t.Setenv("AGENT_MEMORY_BACKGROUND", "0")

	// 1. add --detail with JSON output.
	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"add", "notes/prefs.md",
		"--fact", "cache_srv listens on port :6379",
		"--detail", "redis-cli ping",
		"--detail", "check maxmemory",
		"--kind", "state",
		"--agent", "codex",
		"--sid", "cli-1",
		"--json",
	}, strings.NewReader(""), &stdout, &stderr, "v-test")
	if code != ExitOK {
		t.Fatalf("add --detail failed: code=%d stderr=%s", code, stderr.String())
	}
	var added struct {
		Entry              app.MemoryEntryDTO         `json:"entry"`
		Warnings           []string                   `json:"warnings"`
		ConflictCandidates []app.ConflictCandidateDTO `json:"conflictCandidates"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &added); err != nil {
		t.Fatalf("decode add JSON: %v\n%s", err, stdout.String())
	}
	if len(added.Entry.DetailLines) != 2 || added.Entry.DetailLines[0] != "  redis-cli ping" {
		t.Fatalf("unexpected DetailLines: %#v", added.Entry.DetailLines)
	}

	// 2. add conflicting port in text mode prints warning line after indexUpdated:.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"add", "notes/prefs.md",
		"--fact", "cache_srv listens on port :6380",
		"--kind", "state",
		"--agent", "codex",
		"--sid", "cli-2",
	}, strings.NewReader(""), &stdout, &stderr, "v-test")
	if code != ExitOK {
		t.Fatalf("add conflict failed: code=%d stderr=%s", code, stderr.String())
	}
	addOut := stdout.String()
	if !strings.Contains(addOut, "warning: potential conflict with "+added.Entry.ID+" (notes/prefs.md:") {
		t.Fatalf("missing conflict warning in text output:\n%s", addOut)
	}
	if strings.Index(addOut, "indexUpdated:") > strings.Index(addOut, "warning: potential conflict") {
		t.Fatalf("warning should appear after indexUpdated:\n%s", addOut)
	}

	// 3. replace mutually exclusive flags -> ExitUsageError.
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"replace", "notes/prefs.md", "--id", added.Entry.ID, "--fact", "x", "--detail", "d", "--clear-details"}, strings.NewReader(""), &stdout, &stderr, "v-test"); code != ExitUsageError {
		t.Fatalf("expected ExitUsageError, got %d", code)
	}

	// 4. replace text mode prints 7 header lines and updates entry.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"replace", "notes/prefs.md",
		"--id", added.Entry.ID,
		"--fact", "cache_srv listens on port :6380",
		"--clear-details",
		"--verified",
		"--agent", "codex",
		"--sid", "cli-3",
	}, strings.NewReader(""), &stdout, &stderr, "v-test")
	if code != ExitOK {
		t.Fatalf("replace failed: code=%d stderr=%s", code, stderr.String())
	}
	repOut := stdout.String()
	for _, key := range []string{"transaction:", "commit:", "revision:", "sync:", "file:", "line:", "id:"} {
		if !strings.Contains(repOut, key) {
			t.Fatalf("replace output missing %q:\n%s", key, repOut)
		}
	}

	// Extract new entry id from text output.
	var newID string
	for _, line := range strings.Split(repOut, "\n") {
		if strings.HasPrefix(line, "id: ") {
			newID = strings.TrimPrefix(line, "id: ")
			break
		}
	}
	if newID == "" {
		t.Fatalf("could not parse new id from:\n%s", repOut)
	}

	// 5. rm with --reason records Reason trailer in commit.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{
		"rm", "notes/prefs.md",
		"--id", newID,
		"--reason", "merged duplicate",
		"--agent", "codex",
		"--sid", "cli-4",
	}, strings.NewReader(""), &stdout, &stderr, "v-test")
	if code != ExitOK {
		t.Fatalf("rm failed: code=%d stderr=%s", code, stderr.String())
	}
	rmOut := stdout.String()
	for _, key := range []string{"transaction:", "commit:", "revision:", "sync:"} {
		if !strings.Contains(rmOut, key) {
			t.Fatalf("rm output missing %q:\n%s", key, rmOut)
		}
	}
	cmd := exec.Command("git", "log", "-1", "--format=%B")
	cmd.Dir = repo
	logBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git log: %v\n%s", err, logBytes)
	}
	if !strings.Contains(string(logBytes), "Reason: merged duplicate") {
		t.Fatalf("commit message missing Reason trailer:\n%s", string(logBytes))
	}
}
