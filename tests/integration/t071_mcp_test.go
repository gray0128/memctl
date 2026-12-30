package integration_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// This file verifies T071: the `memctl mcp` subcommand and its two tools. It
// drives the real binary over stdin/stdout against a temporary memory
// repository, so the protocol, the managed write transaction and the error
// mapping are exercised together. See docs/09-mcp-memory-tools.md.

// mcpResponse is one decoded JSON-RPC response line.
type mcpResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// callToolResult is the decoded tools/call result.
type callToolResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// runMCPSession feeds request lines to one `memctl mcp` process and returns the
// decoded responses plus stderr.
func runMCPSession(t *testing.T, bin, dir string, env []string, lines ...string) ([]mcpResponse, string) {
	t.Helper()
	return runMCPSessionWithArgs(t, bin, dir, env, []string{"mcp", "--agent", "test-agent", "--sid", "test-session"}, lines...)
}

func runMCPSessionWithArgs(t *testing.T, bin, dir string, env, mcpArgs []string, lines ...string) ([]mcpResponse, string) {
	t.Helper()
	cmd := exec.Command(bin, mcpArgs...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("memctl mcp: %v\nstderr=%s", err, stderr.String())
	}

	var responses []mcpResponse
	for _, line := range strings.Split(stdout.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var response mcpResponse
		if err := json.Unmarshal([]byte(line), &response); err != nil {
			t.Fatalf("stdout line is not JSON-RPC: %v\n%s", err, line)
		}
		responses = append(responses, response)
	}
	return responses, stderr.String()
}

func decodeCallResult(t *testing.T, response mcpResponse) callToolResult {
	t.Helper()
	if response.Error != nil {
		t.Fatalf("protocol error: %d %s", response.Error.Code, response.Error.Message)
	}
	var result callToolResult
	if err := json.Unmarshal(response.Result, &result); err != nil {
		t.Fatalf("tools/call result: %v", err)
	}
	return result
}

// TestM01MCPHandshake proves the handshake and the tool list through the real
// binary.
func TestM01MCPHandshake(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, _, env := a5LocalRepo(t, bin, root, "home")

	responses, stderr := runMCPSession(t, bin, home, env,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	)
	if stderr != "" {
		t.Fatalf("unexpected stderr: %s", stderr)
	}
	if len(responses) != 2 {
		t.Fatalf("want 2 responses, got %d", len(responses))
	}
	var initResult struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(responses[0].Result, &initResult); err != nil {
		t.Fatalf("initialize result: %v", err)
	}
	if initResult.ProtocolVersion != "2025-06-18" || initResult.ServerInfo.Name != "memctl" {
		t.Fatalf("unexpected initialize result %+v", initResult)
	}
	var list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(responses[1].Result, &list); err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	// Stage H added the two local Dreaming tools; Stage I added memory_append;
	// Plan 21 added memory_replace and memory_delete.
	// Apply is never exposed over MCP: it must stay a user-initiated CLI or Web UI action.
	want := []string{"memory_read", "memory_entries", "memory_dream_prepare", "memory_dream_propose", "memory_write", "memory_append", "memory_replace", "memory_delete"}
	if len(list.Tools) != len(want) {
		t.Fatalf("unexpected tool list %+v", list.Tools)
	}
	for index, name := range want {
		if list.Tools[index].Name != name {
			t.Fatalf("tool %d = %q, want %q (all: %+v)", index, list.Tools[index].Name, name, list.Tools)
		}
	}
}

// TestM15MCPToolAnnotations proves the read-only tools advertise readOnlyHint
// while the tools that can change the repository, the prepare snapshot or a
// proposal serialize without the member at all. It asserts on the raw JSON
// because an omitted member and an explicit null decode to the same zero value,
// and only the omission lets the host apply the MCP defaults (readOnlyHint
// false, destructiveHint true) and keep asking.
func TestM15MCPToolAnnotations(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, _, env := a5LocalRepo(t, bin, root, "home")

	responses, stderr := runMCPSession(t, bin, home, env,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	)
	if stderr != "" {
		t.Fatalf("unexpected stderr: %s", stderr)
	}
	if len(responses) != 2 {
		t.Fatalf("want 2 responses, got %d", len(responses))
	}
	if responses[1].Error != nil {
		t.Fatalf("tools/list: %d %s", responses[1].Error.Code, responses[1].Error.Message)
	}
	var list struct {
		Tools []map[string]json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(responses[1].Result, &list); err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	if len(list.Tools) != 8 {
		t.Fatalf("want 8 tools, got %d", len(list.Tools))
	}

	annotated := []string{}
	for _, tool := range list.Tools {
		var name string
		if err := json.Unmarshal(tool["name"], &name); err != nil {
			t.Fatalf("tool name: %v", err)
		}
		raw, present := tool["annotations"]
		if !present {
			continue
		}
		annotated = append(annotated, name)
		var annotations struct {
			ReadOnlyHint    *bool `json:"readOnlyHint"`
			DestructiveHint *bool `json:"destructiveHint"`
		}
		if err := json.Unmarshal(raw, &annotations); err != nil {
			t.Fatalf("%s annotations: %v", name, err)
		}
		if annotations.ReadOnlyHint == nil || !*annotations.ReadOnlyHint {
			t.Errorf("%s readOnlyHint = %s, want true", name, raw)
		}
		if annotations.DestructiveHint == nil || *annotations.DestructiveHint {
			t.Errorf("%s destructiveHint = %s, want false", name, raw)
		}
	}

	// Exactly the two pure reads carry annotations. Any other tool appearing here
	// means a host could skip a confirmation it must still ask for.
	if strings.Join(annotated, ",") != "memory_read,memory_entries" {
		t.Fatalf("annotated tools = %v, want exactly [memory_read memory_entries]", annotated)
	}
}

// TestM03MCPReadMatchesCLI proves default memory_read matches `read --json`
// (metadata-filtered content, omitting fileRevision) and `includeRaw: true`
// matches `read --raw --json` (lossless rawContent + fileRevision).
func TestM03MCPReadMatchesCLI(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, _, env := a5LocalRepo(t, bin, root, "home")

	// 1. Default filtered read matches between CLI and MCP and omits fileRevision.
	cliDefault := runMemctl(t, bin, home, env, "read", "MEMORY.md", "--json")
	if cliDefault.code != 0 {
		t.Fatalf("read --json: code=%d stderr=%s", cliDefault.code, cliDefault.stderr)
	}
	var cliDefaultMap map[string]any
	if err := json.Unmarshal([]byte(cliDefault.stdout), &cliDefaultMap); err != nil {
		t.Fatalf("cli default read payload: %v", err)
	}
	if _, hasRev := cliDefaultMap["fileRevision"]; hasRev {
		t.Fatalf("default cli read --json must omit fileRevision: %s", cliDefault.stdout)
	}

	responses, _ := runMCPSession(t, bin, home, env,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_read","arguments":{"path":"MEMORY.md"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_read","arguments":{"path":"MEMORY.md","includeRaw":true}}}`,
	)
	defaultResult := decodeCallResult(t, responses[0])
	if defaultResult.IsError {
		t.Fatalf("unexpected default memory_read error: %s", defaultResult.Content[0].Text)
	}
	var mcpDefaultMap map[string]any
	if err := json.Unmarshal([]byte(defaultResult.Content[0].Text), &mcpDefaultMap); err != nil {
		t.Fatalf("mcp default read payload: %v", err)
	}
	if _, hasRev := mcpDefaultMap["fileRevision"]; hasRev {
		t.Fatalf("default memory_read must omit fileRevision: %s", defaultResult.Content[0].Text)
	}
	if mcpDefaultMap["content"] != cliDefaultMap["content"] || mcpDefaultMap["metadataFiltered"] != true || cliDefaultMap["metadataFiltered"] != true {
		t.Fatalf("default MCP and CLI reads differ:\nMCP=%+v\nCLI=%+v", mcpDefaultMap, cliDefaultMap)
	}

	// 2. Explicit raw read matches lossless fileRevision + rawContent.
	cliRaw := runMemctl(t, bin, home, env, "read", "MEMORY.md", "--raw", "--json")
	if cliRaw.code != 0 {
		t.Fatalf("read --raw --json: code=%d stderr=%s", cliRaw.code, cliRaw.stderr)
	}
	var cliPayload struct {
		FileRevision string `json:"fileRevision"`
		RawContent   string `json:"rawContent"`
	}
	if err := json.Unmarshal([]byte(cliRaw.stdout), &cliPayload); err != nil {
		t.Fatalf("cli raw read payload: %v", err)
	}

	rawResult := decodeCallResult(t, responses[1])
	if rawResult.IsError {
		t.Fatalf("unexpected raw tool error: %s", rawResult.Content[0].Text)
	}
	var payload struct {
		FilePath     string `json:"filePath"`
		FileRevision string `json:"fileRevision"`
		RawContent   string `json:"rawContent"`
	}
	if err := json.Unmarshal([]byte(rawResult.Content[0].Text), &payload); err != nil {
		t.Fatalf("raw tool payload: %v", err)
	}
	if payload.FileRevision == "" || payload.FileRevision != cliPayload.FileRevision || payload.RawContent != cliPayload.RawContent {
		t.Fatalf("raw MCP and CLI reads differ:\n%+v\n%+v", payload, cliPayload)
	}

	// 3. Fenced code block preservation & read --raw -> write / memory_read(includeRaw: true) -> memory_write round-trips.
	t.Run("fenced_code_and_raw_write_roundtrip", func(t *testing.T) {
		uuid := "fb9061ef-4f60-4e5b-ac5c-cec50c25365f"
		initial := "# Fenced\n\n" +
			"- Active rule [source: agent://dev/test/" + uuid + "; added: 2026-12-20; kind: state; status: verified]\n" +
			"```markdown\n" +
			"- Fenced example [source: agent://dev/test/" + uuid + "; added: 2026-12-20]\n" +
			"```\n"
		create := runMemctlStdin(t, bin, home, env, initial, "write", "notes/fenced.md", "--base", "absent", "--stdin", "--agent", "test-agent", "--sid", "s0")
		if create.code != 0 {
			t.Fatalf("create notes/fenced.md: code=%d stderr=%s", create.code, create.stderr)
		}

		// Default CLI and MCP reads strip outside fence, preserve inside fence, and omit fileRevision.
		cliF := runMemctl(t, bin, home, env, "read", "notes/fenced.md", "--json")
		if cliF.code != 0 {
			t.Fatalf("cli default fenced read: code=%d stderr=%s", cliF.code, cliF.stderr)
		}
		var cliFPayload struct {
			FileRevision     string `json:"fileRevision"`
			Content          string `json:"content"`
			MetadataFiltered bool   `json:"metadataFiltered"`
		}
		if err := json.Unmarshal([]byte(cliF.stdout), &cliFPayload); err != nil {
			t.Fatalf("decode cliF: %v", err)
		}
		wantFiltered := "# Fenced\n\n- Active rule\n```markdown\n- Fenced example [source: agent://dev/test/" + uuid + "; added: 2026-12-20]\n```\n"
		if cliFPayload.FileRevision != "" || !cliFPayload.MetadataFiltered || cliFPayload.Content != wantFiltered {
			t.Fatalf("cli default fenced read mismatch: %+v", cliFPayload)
		}

		// CLI read --raw --json -> write round-trip.
		cliR := runMemctl(t, bin, home, env, "read", "notes/fenced.md", "--raw", "--json")
		if cliR.code != 0 {
			t.Fatalf("cli raw fenced read: code=%d stderr=%s", cliR.code, cliR.stderr)
		}
		var cliRPayload struct {
			FileRevision string `json:"fileRevision"`
			RawContent   string `json:"rawContent"`
		}
		if err := json.Unmarshal([]byte(cliR.stdout), &cliRPayload); err != nil {
			t.Fatalf("decode cliR: %v", err)
		}
		if cliRPayload.RawContent != initial || cliRPayload.FileRevision == "" {
			t.Fatalf("cli raw fenced read mismatch: %+v", cliRPayload)
		}
		step1Content := cliRPayload.RawContent + "- CLI raw follow-up [source: agent://dev/test/s1; added: 2026-12-21]\n"
		cliW := runMemctlStdin(t, bin, home, env, step1Content, "write", "notes/fenced.md", "--base", cliRPayload.FileRevision, "--stdin", "--agent", "test-agent", "--sid", "s1")
		if cliW.code != 0 {
			t.Fatalf("cli write after read --raw: code=%d stderr=%s", cliW.code, cliW.stderr)
		}

		// MCP memory_read(default) vs memory_read(includeRaw: true) -> memory_write round-trip.
		mcpReads, _ := runMCPSession(t, bin, home, env,
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_read","arguments":{"path":"notes/fenced.md"}}}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_read","arguments":{"path":"notes/fenced.md","includeRaw":true}}}`,
		)
		mcpDef := decodeCallResult(t, mcpReads[0])
		if mcpDef.IsError || strings.Contains(mcpDef.Content[0].Text, `"fileRevision"`) || !strings.Contains(mcpDef.Content[0].Text, "- Fenced example [source: agent://dev/test/"+uuid) {
			t.Fatalf("mcp default fenced read mismatch: %+v", mcpDef)
		}
		mcpRaw := decodeCallResult(t, mcpReads[1])
		if mcpRaw.IsError {
			t.Fatalf("mcp raw fenced read failed: %+v", mcpRaw)
		}
		var mcpRPayload struct {
			FileRevision string `json:"fileRevision"`
			RawContent   string `json:"rawContent"`
		}
		if err := json.Unmarshal([]byte(mcpRaw.Content[0].Text), &mcpRPayload); err != nil {
			t.Fatalf("decode mcpRaw: %v", err)
		}
		if mcpRPayload.RawContent != step1Content || mcpRPayload.FileRevision == "" {
			t.Fatalf("mcp raw fenced read mismatch: %+v", mcpRPayload)
		}
		step2Content := mcpRPayload.RawContent + "- MCP raw follow-up [source: agent://dev/test/s2; added: 2026-12-22]\n"
		writeArgs, _ := json.Marshal(map[string]any{
			"path":    "notes/fenced.md",
			"base":    mcpRPayload.FileRevision,
			"content": step2Content,
		})
		mcpWrites, _ := runMCPSession(t, bin, home, env,
			`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_write","arguments":`+string(writeArgs)+`}}`,
		)
		mcpW := decodeCallResult(t, mcpWrites[0])
		if mcpW.IsError {
			t.Fatalf("mcp memory_write after includeRaw read failed: %+v", mcpW)
		}
	})
}

// TestM05MCPWriteCommits proves memory_write produces one local commit through
// the managed transaction and reports the same fields as `write`.
func TestM05MCPWriteCommits(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, _, env := a5LocalRepo(t, bin, root, "home")

	// A path whose parent directory does not exist is refused instead of
	// silently creating directories, matching the CLI contract. init creates
	// only notes/, so topics/ is such a parent, and the error names it.
	responses, _ := runMCPSession(t, bin, home, env,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_write","arguments":{"path":"topics/mcp-topic.md","base":"absent","content":"# MCP topic\n"}}}`,
	)
	result := decodeCallResult(t, responses[0])
	if !result.IsError || !strings.HasPrefix(result.Content[0].Text, "NOT_FOUND: ") || !strings.Contains(result.Content[0].Text, `parent directory "topics" does not exist`) {
		t.Fatalf("want NOT_FOUND for a missing parent, got %q", result.Content[0].Text)
	}

	// The entry file must commit and return the same fields as the CLI write
	// using fileRevision obtained from memory_read(includeRaw: true).
	readResponses, _ := runMCPSession(t, bin, home, env,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_read","arguments":{"includeRaw":true}}}`,
	)
	var readPayload struct {
		FileRevision string `json:"fileRevision"`
	}
	readResult := decodeCallResult(t, readResponses[0])
	if err := json.Unmarshal([]byte(readResult.Content[0].Text), &readPayload); err != nil {
		t.Fatalf("read payload: %v", err)
	}

	writeLine := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_write","arguments":{"path":"MEMORY.md","base":"` +
		readPayload.FileRevision + `","content":"# Memory\n\n## Index\n\n- mcp-written\n"}}}`
	writeResponses, _ := runMCPSession(t, bin, home, env, writeLine)
	writeResult := decodeCallResult(t, writeResponses[0])
	if writeResult.IsError {
		t.Fatalf("unexpected write error: %s", writeResult.Content[0].Text)
	}
	var payload struct {
		Transaction string `json:"transaction"`
		Commit      string `json:"commit"`
		Revision    string `json:"revision"`
		Sync        string `json:"sync"`
	}
	if err := json.Unmarshal([]byte(writeResult.Content[0].Text), &payload); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	if payload.Transaction == "" || payload.Commit == "" || payload.Revision == "" || payload.Sync == "" {
		t.Fatalf("incomplete write result %+v", payload)
	}

	after := runMemctl(t, bin, home, env, "read", "MEMORY.md", "--json")
	if after.code != 0 {
		t.Fatalf("read after write: %s", after.stderr)
	}
	if !strings.Contains(after.stdout, "mcp-written") {
		t.Fatalf("write did not reach the repository: %s", after.stdout)
	}
}

// TestM06MCPStaleBaseline proves a stale base is rejected without a commit.
func TestM06MCPStaleBaseline(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, repo, env := a5LocalRepo(t, bin, root, "home")

	headBefore := runMemctl(t, bin, repo, env, "read", "MEMORY.md", "--json")
	if headBefore.code != 0 {
		t.Fatalf("read: %s", headBefore.stderr)
	}

	responses, _ := runMCPSession(t, bin, home, env,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_write","arguments":{"path":"MEMORY.md","base":"sha256:deadbeef","content":"stale"}}}`,
	)
	result := decodeCallResult(t, responses[0])
	if !result.IsError || !strings.HasPrefix(result.Content[0].Text, "REVISION_MISMATCH: ") {
		t.Fatalf("unexpected result %q", result.Content[0].Text)
	}

	after := runMemctl(t, bin, home, env, "read", "MEMORY.md", "--json")
	if after.code != 0 || strings.Contains(after.stdout, "stale") {
		t.Fatalf("stale write reached the repository: %s", after.stdout)
	}
}

// TestM04MCPPathEscape proves a path outside the repository is refused with
// the contract code and no file is created.
func TestM04MCPPathEscape(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, _, env := a5LocalRepo(t, bin, root, "home")

	outside := filepath.Join(root, "outside.md")
	responses, _ := runMCPSession(t, bin, home, env,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_read","arguments":{"path":"../../outside.md"}}}`,
	)
	result := decodeCallResult(t, responses[0])
	if !result.IsError || !strings.HasPrefix(result.Content[0].Text, "INVALID_PATH: ") {
		t.Fatalf("unexpected result %q", result.Content[0].Text)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("a file outside the repository was touched")
	}
}

// TestM07MCPNoRepo proves a missing repository is reported as NO_REPO instead
// of creating one.
func TestM07MCPNoRepo(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home := a4Home(t, root, "home")
	repo := filepath.Join(home, "memory")
	env := a4Env(home, repo, "AGENT_MEMORY_DEVICE=test-device", "AGENT_MEMORY_AGENT=test-agent")

	responses, _ := runMCPSession(t, bin, home, env,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_read","arguments":{}}}`,
	)
	result := decodeCallResult(t, responses[0])
	if !result.IsError || !strings.HasPrefix(result.Content[0].Text, "NO_REPO: ") {
		t.Fatalf("unexpected result %q", result.Content[0].Text)
	}
	if _, err := os.Stat(repo); err == nil {
		t.Fatal("mcp created a repository instead of reporting NO_REPO")
	}
}

// TestM01MCPUsageErrors proves unknown arguments are usage errors.
func TestM01MCPUsageErrors(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, _, env := a5LocalRepo(t, bin, root, "home")

	result := runMemctl(t, bin, home, env, "mcp", "--bogus")
	if result.code != 2 {
		t.Fatalf("want exit 2, got %d (stderr=%s)", result.code, result.stderr)
	}
	result = runMemctl(t, bin, home, env, "mcp", "--agent")
	if result.code != 2 {
		t.Fatalf("want exit 2 for a missing value, got %d", result.code)
	}
}

// TestM13MCPEntriesFindsFactThenReads proves the read path an agent actually
// needs behind a host sandbox: locate a fact with memory_entries, then read the
// file it names with memory_read. It also proves the tool is read-only and that
// the CLI returns the same match.
func TestM13MCPEntriesFindsFactThenReads(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, repo, env := a5LocalRepo(t, bin, root, "home")

	topic := filepath.Join(repo, "notes", "prefs.md")
	if err := os.MkdirAll(filepath.Dir(topic), 0o755); err != nil {
		t.Fatalf("create notes: %v", err)
	}
	if err := os.WriteFile(topic, []byte(
		"# Preferences\n\n- 编辑器偏好是 Vim [source: test; added: 2026-01-05]\n"+
			"- 终端使用 Ghostty [source: test; added: 2026-06-01]\n"), 0o644); err != nil {
		t.Fatalf("write topic: %v", err)
	}
	gitOutput(t, env, repo, "add", "-A")
	gitOutput(t, env, repo, "commit", "-q", "-m", "seed topic")
	before := gitOutput(t, env, repo, "rev-parse", "HEAD")

	responses, stderr := runMCPSession(t, bin, home, env,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_entries","arguments":{"q":"vim"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_read","arguments":{"path":"notes/prefs.md"}}}`,
	)
	if stderr != "" {
		t.Fatalf("unexpected stderr: %s", stderr)
	}
	if len(responses) != 3 {
		t.Fatalf("want 3 responses, got %d", len(responses))
	}

	entries := decodeCallResult(t, responses[1])
	if entries.IsError {
		t.Fatalf("memory_entries failed: %+v", entries)
	}
	var page struct {
		Revision         string `json:"revision"`
		Total            int    `json:"total"`
		MetadataFiltered bool   `json:"metadataFiltered"`
		Items            []struct {
			FilePath string `json:"filePath"`
			FactText string `json:"factText"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(entries.Content[0].Text), &page); err != nil {
		t.Fatalf("decode entry page: %v\n%s", err, entries.Content[0].Text)
	}
	if !page.MetadataFiltered || page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("entry page = %+v, want the single compact Vim entry", page)
	}
	if strings.Contains(entries.Content[0].Text, `"sources"`) || strings.Contains(entries.Content[0].Text, `"rawLine"`) {
		t.Fatalf("default memory_entries leaked raw metadata: %s", entries.Content[0].Text)
	}
	if page.Items[0].FilePath != "notes/prefs.md" || !strings.Contains(page.Items[0].FactText, "Vim") {
		t.Fatalf("entry page returned %+v", page.Items[0])
	}

	// The path the query returned is directly readable; default memory_read strips trailing provenance and omits fileRevision.
	read := decodeCallResult(t, responses[2])
	if read.IsError {
		t.Fatalf("memory_read failed: %+v", read)
	}
	var file struct {
		FilePath         string `json:"filePath"`
		FileRevision     string `json:"fileRevision"`
		Content          string `json:"content"`
		MetadataFiltered bool   `json:"metadataFiltered"`
	}
	if err := json.Unmarshal([]byte(read.Content[0].Text), &file); err != nil {
		t.Fatalf("decode file: %v", err)
	}
	if file.FilePath != page.Items[0].FilePath || !file.MetadataFiltered || file.FileRevision != "" || !strings.Contains(file.Content, "Ghostty") {
		t.Fatalf("read returned %+v", file)
	}
	if strings.Contains(file.Content, "[source:") {
		t.Fatalf("default memory_read leaked source metadata:\n%s", file.Content)
	}

	// Read-only: neither the query nor the read changed the repository.
	if after := gitOutput(t, env, repo, "rev-parse", "HEAD"); after != before {
		t.Fatalf("a read path created a commit: %s -> %s", before, after)
	}
	if status := gitOutput(t, env, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("a read path changed the worktree: %s", status)
	}

	// The CLI reports the same match, so scripts and agents see one answer.
	cli := runMemctl(t, bin, home, env, "entries", "--q", "vim", "--json")
	if cli.code != 0 {
		t.Fatalf("entries: code=%d stderr=%q", cli.code, cli.stderr)
	}
	var cliPage struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal([]byte(cli.stdout), &cliPage); err != nil {
		t.Fatalf("decode CLI page: %v\n%s", err, cli.stdout)
	}
	if cliPage.Total != page.Total {
		t.Fatalf("CLI total = %d, MCP total = %d", cliPage.Total, page.Total)
	}
}

// TestT140AddAndMemoryAppend covers CLI `memctl add` and MCP `memory_append`:
// in-lock baseline-free append, existing-file heading section insertion,
// same-transaction idempotent MEMORY.md ## Index maintenance, and
// Session-Origin commit trailers (host-flag, env, model).
func TestT140AddAndMemoryAppend(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, repo, env := a5LocalRepo(t, bin, root, "home")

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o755); err != nil {
		t.Fatalf("create notes: %v", err)
	}

	// 1. CLI `memctl add` creates notes/arch.md with --heading "Decisions",
	// updates MEMORY.md ## Index in the same transaction, and records
	// Session-Origin: host-flag.
	cliAdd := runMemctl(t, bin, home, env,
		"add", "notes/arch.md",
		"--heading", "Decisions",
		"--fact", "Use exclusive lock for append",
		"--index-summary", "Architecture decisions",
		"--agent", "claude-code",
		"--sid", "sid-cli-flag",
		"--json",
	)
	if cliAdd.code != 0 {
		t.Fatalf("memctl add --json failed: code=%d stderr=%s", cliAdd.code, cliAdd.stderr)
	}
	var addOut struct {
		Transaction  string `json:"transaction"`
		Commit       string `json:"commit"`
		IndexUpdated bool   `json:"indexUpdated"`
		Entry        struct {
			FilePath   string `json:"filePath"`
			LineNumber int    `json:"lineNumber"`
			Heading    string `json:"heading"`
			RawLine    string `json:"rawLine"`
		} `json:"entry"`
	}
	if err := json.Unmarshal([]byte(cliAdd.stdout), &addOut); err != nil {
		t.Fatalf("decode cli add json: %v\n%s", err, cliAdd.stdout)
	}
	if !addOut.IndexUpdated || addOut.Entry.Heading != "Decisions" {
		t.Fatalf("unexpected cli add result: %+v", addOut)
	}
	log1 := gitOutput(t, env, repo, "log", "-1", "--format=%B")
	for _, want := range []string{"memctl add", "Session: sid-cli-flag", "Session-Origin: host-flag"} {
		if !strings.Contains(log1, want) {
			t.Fatalf("commit log %q missing %q", log1, want)
		}
	}

	// 2. MCP `memory_append` (server started without --sid or AGENT_MEMORY_SID)
	// uses arguments.sid and records Session-Origin: model, creating a second
	// section "Open Questions" without duplicating [[notes/arch]] in MEMORY.md.
	responses, stderr := runMCPSessionWithArgs(t, bin, home, env,
		[]string{"mcp", "--agent", "test-agent"},
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_append","arguments":{"path":"notes/arch.md","heading":"Open Questions","fact":"Evaluate shard count","sid":"sid-mcp-model"}}}`,
	)
	if stderr != "" {
		t.Fatalf("unexpected mcp stderr: %s", stderr)
	}
	appendRes1 := decodeCallResult(t, responses[0])
	if appendRes1.IsError {
		t.Fatalf("memory_append failed: %s", appendRes1.Content[0].Text)
	}
	var mcpOut1 struct {
		IndexUpdated bool `json:"indexUpdated"`
	}
	if err := json.Unmarshal([]byte(appendRes1.Content[0].Text), &mcpOut1); err != nil {
		t.Fatalf("decode mcp append: %v", err)
	}
	if mcpOut1.IndexUpdated {
		t.Fatal("expected indexUpdated=false on already-indexed notes/arch.md")
	}
	log2 := gitOutput(t, env, repo, "log", "-1", "--format=%B")
	for _, want := range []string{"memctl add", "Session: sid-mcp-model", "Session-Origin: model"} {
		if !strings.Contains(log2, want) {
			t.Fatalf("commit log %q missing %q", log2, want)
		}
	}

	// 3. CLI `memctl add` with AGENT_MEMORY_SID in env records Session-Origin: env
	// and inserts into the middle section "## Decisions" before "## Open Questions".
	envWithSID := append(append([]string(nil), env...), "AGENT_MEMORY_SID=sid-from-env")
	cliMid := runMemctl(t, bin, home, envWithSID,
		"add", "notes/arch.md",
		"--heading", "## Decisions",
		"--fact", "Keep WAL enabled",
	)
	if cliMid.code != 0 {
		t.Fatalf("memctl add middle section failed: code=%d stderr=%s", cliMid.code, cliMid.stderr)
	}
	log3 := gitOutput(t, env, repo, "log", "-1", "--format=%B")
	for _, want := range []string{"Session: sid-from-env", "Session-Origin: env"} {
		if !strings.Contains(log3, want) {
			t.Fatalf("commit log %q missing %q", log3, want)
		}
	}

	archBytes, err := os.ReadFile(filepath.Join(repo, "notes", "arch.md"))
	if err != nil {
		t.Fatalf("read notes/arch.md: %v", err)
	}
	archText := string(archBytes)
	if strings.Index(archText, "Keep WAL enabled") > strings.Index(archText, "## Open Questions") {
		t.Fatalf("Keep WAL enabled was not inserted before ## Open Questions:\n%s", archText)
	}

	// 4. `memctl doctor` reports 0 issues (no ORPHAN_FILE).
	doc := runMemctl(t, bin, home, env, "doctor", "--json")
	if doc.code != 0 {
		t.Fatalf("doctor failed: code=%d stderr=%s stdout=%s", doc.code, doc.stderr, doc.stdout)
	}
}
