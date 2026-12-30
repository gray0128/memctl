package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIReadAndEntriesDefaultMetadataFiltering(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "memory")
	stateDir := filepath.Join(home, ".agent-memory")
	t.Setenv("HOME", home)
	t.Setenv("AGENT_MEMORY_DIR", repo)
	t.Setenv("AGENT_MEMORY_STATE", stateDir)
	t.Setenv("AGENT_MEMORY_BACKGROUND", "0")
	t.Setenv("GIT_AUTHOR_NAME", "test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	gitRun := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
			"GIT_CONFIG_NOSYSTEM=1",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "queries"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun("init", "-q", "-b", "main")

	uuid := "fb9061ef-4f60-4e5b-ac5c-cec50c25365f"
	memContent := "# Memory\n\n## Index\n" +
		"- [[notes/service]] — Service notes [project: svc; source: agent://mac/agy/" + uuid + "; added: 2026-12-20; kind: state; status: verified]\n"
	svcContent := "# Service\n\n" +
		"- Keep WAL enabled [source: agent://mac/agy/" + uuid + "; added: 2026-12-20; verified: 2026-12-28; anchors: pkg/db.go#Open; kind: state; status: verified]\n" +
		"- Freeze window active [source: agent://mac/agy/" + uuid + "; added: 2026-12-21; until: 2099-05-01; owner: ops; kind: procedural; status: verified]\n" +
		"- Maybe pool leak [source: agent://mac/agy/" + uuid + "; added: 2026-12-22; status: hypothesis]\n" +
		"- Released v1.0 [source: agent://mac/agy/" + uuid + "; added: 2026-12-23; kind: event]\n" +
		"```markdown\n" +
		"- Example inside fence [source: agent://mac/agy/" + uuid + "; added: 2026-12-20]\n" +
		"```\n"
	sqlContent := "-- report query\n- literal bullet [source: agent://mac/agy/" + uuid + "; added: 2026-12-20]\n"

	if err := os.WriteFile(filepath.Join(repo, "MEMORY.md"), []byte(memContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes", "service.md"), []byte(svcContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "queries", "report.sql"), []byte(sqlContent), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun("add", "-A")
	gitRun("commit", "-q", "-m", "seed")

	// 1. Default `memctl read MEMORY.md` keeps [project: svc], strips source/added/default kind/status.
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"read", "MEMORY.md"}, strings.NewReader(""), &stdout, &stderr, "v-test"); code != ExitOK {
		t.Fatalf("read MEMORY.md: code=%d stderr=%q", code, stderr.String())
	}
	if strings.Contains(stdout.String(), uuid) || strings.Contains(stdout.String(), "[source:") {
		t.Fatalf("default read MEMORY.md leaked provenance:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "- [[notes/service]] — Service notes [project: svc]\n") {
		t.Fatalf("default read MEMORY.md altered [project:] tag:\n%s", stdout.String())
	}

	// 2. Default `memctl read notes/service.md` filters outside fences and preserves fenced blocks & high-signal tags.
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"read", "notes/service.md"}, strings.NewReader(""), &stdout, &stderr, "v-test"); code != ExitOK {
		t.Fatalf("read notes/service.md: code=%d stderr=%q", code, stderr.String())
	}
	filteredText := stdout.String()
	for _, want := range []string{
		"- Keep WAL enabled\n",
		"- Freeze window active [until: 2099-05-01; owner: ops]\n",
		"- Maybe pool leak [status: hypothesis]\n",
		"- Released v1.0 [kind: event]\n",
		"- Example inside fence [source: agent://mac/agy/" + uuid + "; added: 2026-12-20]\n",
	} {
		if !strings.Contains(filteredText, want) {
			t.Fatalf("default read notes/service.md missing %q:\n%s", want, filteredText)
		}
	}

	// 3. Default `memctl read notes/service.md --json` returns content + metadataFiltered=true and omits fileRevision & rawContent.
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"read", "notes/service.md", "--json"}, strings.NewReader(""), &stdout, &stderr, "v-test"); code != ExitOK {
		t.Fatalf("read --json: code=%d stderr=%q", code, stderr.String())
	}
	var jsonMap map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &jsonMap); err != nil {
		t.Fatalf("decode read --json: %v\n%s", err, stdout.String())
	}
	if _, ok := jsonMap["fileRevision"]; ok {
		t.Fatalf("default read --json must omit fileRevision: %s", stdout.String())
	}
	if _, ok := jsonMap["rawContent"]; ok {
		t.Fatalf("default read --json must omit rawContent: %s", stdout.String())
	}
	if jsonMap["metadataFiltered"] != true || jsonMap["content"] != filteredText {
		t.Fatalf("unexpected default read --json payload: %+v", jsonMap)
	}

	// 4. Non-Markdown file leaves content untouched and sets metadataFiltered=false while still omitting fileRevision by default.
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"read", "queries/report.sql", "--json"}, strings.NewReader(""), &stdout, &stderr, "v-test"); code != ExitOK {
		t.Fatalf("read sql --json: code=%d stderr=%q", code, stderr.String())
	}
	jsonMap = nil
	if err := json.Unmarshal(stdout.Bytes(), &jsonMap); err != nil {
		t.Fatalf("decode sql read --json: %v\n%s", err, stdout.String())
	}
	if _, ok := jsonMap["fileRevision"]; ok {
		t.Fatalf("default non-md read --json must omit fileRevision: %s", stdout.String())
	}
	if jsonMap["metadataFiltered"] != false || jsonMap["content"] != sqlContent {
		t.Fatalf("unexpected non-md read --json payload: %+v", jsonMap)
	}

	// 5. Explicit `--raw` and `--include-raw` restore lossless text & JSON + fileRevision, enabling read --raw -> write.
	var fileRev string
	for _, flag := range []string{"--raw", "--include-raw"} {
		stdout.Reset()
		stderr.Reset()
		if code := Run([]string{"read", "notes/service.md", flag}, strings.NewReader(""), &stdout, &stderr, "v-test"); code != ExitOK {
			t.Fatalf("read %s: code=%d stderr=%q", flag, code, stderr.String())
		}
		if stdout.String() != svcContent {
			t.Fatalf("read %s did not return lossless bytes", flag)
		}

		stdout.Reset()
		stderr.Reset()
		if code := Run([]string{"read", "notes/service.md", "--json", flag}, strings.NewReader(""), &stdout, &stderr, "v-test"); code != ExitOK {
			t.Fatalf("read --json %s: code=%d stderr=%q", flag, code, stderr.String())
		}
		var rawPayload struct {
			FilePath     string `json:"filePath"`
			FileRevision string `json:"fileRevision"`
			RawContent   string `json:"rawContent"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &rawPayload); err != nil {
			t.Fatalf("decode raw read (%s): %v", flag, err)
		}
		if rawPayload.FileRevision == "" || rawPayload.RawContent != svcContent {
			t.Fatalf("raw read (%s) mismatch: %+v", flag, rawPayload)
		}
		fileRev = rawPayload.FileRevision
	}

	// Complete read --raw --json -> write round-trip preserving existing metadata.
	updatedContent := svcContent + "- Added after raw read [source: agent://mac/agy/s2; added: 2026-12-29]\n"
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"write", "notes/service.md", "--base", fileRev, "--stdin", "--agent", "agy", "--sid", "s2"},
		strings.NewReader(updatedContent), &stdout, &stderr, "v-test"); code != ExitOK {
		t.Fatalf("write after read --raw: code=%d stderr=%q", code, stderr.String())
	}

	// 6. Default `memctl entries --file notes/service.md --json` emits 0 UUIDs and keeps only until / event / hypothesis.
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"entries", "--file", "notes/service.md", "--json"}, strings.NewReader(""), &stdout, &stderr, "v-test"); code != ExitOK {
		t.Fatalf("entries --json: code=%d stderr=%q", code, stderr.String())
	}
	if strings.Contains(stdout.String(), uuid) || strings.Contains(stdout.String(), "[source:") {
		t.Fatalf("default entries --json leaked provenance:\n%s", stdout.String())
	}
	var compactPage struct {
		MetadataFiltered bool             `json:"metadataFiltered"`
		Total            int              `json:"total"`
		Items            []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &compactPage); err != nil {
		t.Fatalf("decode compact entries: %v", err)
	}
	if !compactPage.MetadataFiltered || compactPage.Total != 5 {
		t.Fatalf("unexpected compact entries page: %+v", compactPage)
	}
	if compactPage.Items[1]["until"] != "2099-05-01" {
		t.Fatalf("compact entry missing until: %+v", compactPage.Items[1])
	}
	if _, hasKind := compactPage.Items[1]["kind"]; hasKind {
		t.Fatalf("compact entry leaked default procedural kind: %+v", compactPage.Items[1])
	}
	if compactPage.Items[2]["status"] != "hypothesis" || compactPage.Items[3]["kind"] != "event" {
		t.Fatalf("compact entries lost hypothesis/event: %+v %+v", compactPage.Items[2], compactPage.Items[3])
	}
}
