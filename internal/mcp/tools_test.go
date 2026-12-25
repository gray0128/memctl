package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/app"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/vault"
)

// fakeService records calls and returns scripted results.
type fakeService struct {
	readResult    vault.FileRead
	readErr       error
	applyResult   app.MutationResult
	applyErrs     []error
	reads         []string
	writes        []app.MutationRequest
	appendResult  app.AppendEntryResult
	appendErrs    []error
	appends       []app.AppendEntryRequest
	replaceResult app.ReplaceEntryResult
	replaceErrs   []error
	replaces      []app.ReplaceEntryRequest
	removeResult  app.MutationResult
	removeErrs    []error
	removes       []app.RemoveEntryRequest
	entryPage     app.EntryPage
	entryErr      error
	entryQueries  []app.EntryQuery
	prepareResult dream.DreamPrepareBundle
	prepareErr    error
	prepareReqs   []dream.PrepareRequest
	proposeResult dream.ProposeResult
	proposeErr    error
	proposeInputs []dream.DreamProposeInput
}

func (f *fakeService) DreamPrepareLocal(_ context.Context, req dream.PrepareRequest) (dream.DreamPrepareBundle, error) {
	f.prepareReqs = append(f.prepareReqs, req)
	return f.prepareResult, f.prepareErr
}

func (f *fakeService) DreamProposeLocal(_ context.Context, input dream.DreamProposeInput) (dream.ProposeResult, error) {
	f.proposeInputs = append(f.proposeInputs, input)
	return f.proposeResult, f.proposeErr
}

func (f *fakeService) ListEntries(_ context.Context, query app.EntryQuery) (app.EntryPage, error) {
	f.entryQueries = append(f.entryQueries, query)
	return f.entryPage, f.entryErr
}

func (f *fakeService) ReadFile(_ context.Context, relPath string) (vault.FileRead, error) {
	f.reads = append(f.reads, relPath)
	return f.readResult, f.readErr
}

func (f *fakeService) Apply(_ context.Context, req app.MutationRequest) (app.MutationResult, error) {
	f.writes = append(f.writes, req)
	if len(f.applyErrs) > 0 {
		err := f.applyErrs[0]
		f.applyErrs = f.applyErrs[1:]
		return app.MutationResult{}, err
	}
	return f.applyResult, nil
}

func (f *fakeService) AppendEntry(_ context.Context, req app.AppendEntryRequest) (app.AppendEntryResult, error) {
	f.appends = append(f.appends, req)
	if len(f.appendErrs) > 0 {
		err := f.appendErrs[0]
		f.appendErrs = f.appendErrs[1:]
		return app.AppendEntryResult{}, err
	}
	return f.appendResult, nil
}

func (f *fakeService) ReplaceEntry(_ context.Context, req app.ReplaceEntryRequest) (app.ReplaceEntryResult, error) {
	f.replaces = append(f.replaces, req)
	if len(f.replaceErrs) > 0 {
		err := f.replaceErrs[0]
		f.replaceErrs = f.replaceErrs[1:]
		return app.ReplaceEntryResult{}, err
	}
	return f.replaceResult, nil
}

func (f *fakeService) RemoveEntry(_ context.Context, req app.RemoveEntryRequest) (app.MutationResult, error) {
	f.removes = append(f.removes, req)
	if len(f.removeErrs) > 0 {
		err := f.removeErrs[0]
		f.removeErrs = f.removeErrs[1:]
		return app.MutationResult{}, err
	}
	return f.removeResult, nil
}

func newTestServer(service Service) *Server {
	return NewServer(service, Session{Agent: "dsh", SessionID: "session-1", Device: "device-1"})
}

// TestM02ToolsList covers M02: exactly the documented memory tools, with
// schemas. Stage H adds the two local Dreaming tools and no apply tool; Stage I
// adds memory_append as an unannotated write tool.
func TestM02ToolsList(t *testing.T) {
	server := newTestServer(&fakeService{})
	tools := server.Tools()
	if len(tools) != 8 {
		t.Fatalf("want 8 tools, got %d", len(tools))
	}
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	want := []string{"memory_read", "memory_entries", "memory_dream_prepare", "memory_dream_propose", "memory_write", "memory_append", "memory_replace", "memory_delete"}
	for index, name := range want {
		if names[index] != name {
			t.Fatalf("tool %d = %q, want %q (all: %v)", index, names[index], name, names)
		}
	}
	for _, tool := range tools {
		if tool.Name == "memory_dream_apply" {
			t.Fatal("an apply tool must never be registered over MCP")
		}
	}
	for _, tool := range tools {
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
		if tool.Name == "memory_read" {
			if strings.Contains(tool.Description, "Read before every write") {
				t.Errorf("memory_read description still demands reading before every write: %s", tool.Description)
			}
			if !strings.Contains(tool.Description, "memory_append") || !strings.Contains(tool.Description, "memory_write") {
				t.Errorf("memory_read description must distinguish memory_write from memory_append: %s", tool.Description)
			}
		}
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Fatalf("%s schema is not an object", tool.Name)
		}
		if schema["type"] != "object" {
			t.Errorf("%s schema type = %v", tool.Name, schema["type"])
		}
	}

	// M15: the two pure reads declare readOnlyHint so a host that trusts
	// annotations stops asking before every call, and every tool that can
	// change the repository, the prepare snapshot or a proposal omits the
	// member entirely so the host falls back to the MCP defaults
	// (readOnlyHint false, destructiveHint true) and keeps asking.
	annotated := map[string]bool{"memory_read": true, "memory_entries": true}
	for _, tool := range tools {
		encoded, err := json.Marshal(tool)
		if err != nil {
			t.Fatalf("%s does not marshal: %v", tool.Name, err)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &raw); err != nil {
			t.Fatalf("%s is not a JSON object: %v", tool.Name, err)
		}
		annotations, present := raw["annotations"]
		if !annotated[tool.Name] {
			if present {
				t.Errorf("%s serializes annotations; a host would skip its confirmation", tool.Name)
			}
			if tool.Annotations != nil {
				t.Errorf("%s has a non-nil Annotations field", tool.Name)
			}
			continue
		}
		if !present {
			t.Fatalf("%s does not serialize annotations", tool.Name)
		}
		if tool.Annotations == nil {
			t.Fatalf("%s has a nil Annotations field", tool.Name)
		}
		if tool.Annotations.ReadOnlyHint == nil || !*tool.Annotations.ReadOnlyHint {
			t.Errorf("%s readOnlyHint = %v, want true", tool.Name, tool.Annotations.ReadOnlyHint)
		}
		if tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
			t.Errorf("%s destructiveHint = %v, want false", tool.Name, tool.Annotations.DestructiveHint)
		}
		var decoded struct {
			ReadOnlyHint    *bool `json:"readOnlyHint"`
			DestructiveHint *bool `json:"destructiveHint"`
		}
		if err := json.Unmarshal(annotations, &decoded); err != nil {
			t.Fatalf("%s annotations: %v", tool.Name, err)
		}
		if decoded.ReadOnlyHint == nil || !*decoded.ReadOnlyHint {
			t.Errorf("%s serialized readOnlyHint = %v, want true", tool.Name, decoded.ReadOnlyHint)
		}
		if decoded.DestructiveHint == nil || *decoded.DestructiveHint {
			t.Errorf("%s serialized destructiveHint = %v, want false", tool.Name, decoded.DestructiveHint)
		}
	}

	if got := ToolNames(); len(got) != 8 {
		t.Fatalf("ToolNames() = %v", got)
	}
}

// TestM03MemoryRead covers M03: default path and explicit path return the same
// fields as `read --json`.
func TestM03MemoryRead(t *testing.T) {
	service := &fakeService{readResult: vault.FileRead{
		RelPath:      "MEMORY.md",
		FileRevision: "sha256:abc",
		RawContent:   "# Memory\n",
	}}
	server := newTestServer(service)

	result, rpcErr := server.CallTool(context.Background(), "memory_read", nil)
	if rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %+v", result)
	}
	if service.reads[0] != DefaultEntryPoint {
		t.Fatalf("default path = %q", service.reads[0])
	}

	var payload struct {
		FilePath     string `json:"filePath"`
		FileRevision string `json:"fileRevision"`
		RawContent   string `json:"rawContent"`
	}
	if err := json.Unmarshal([]byte(result.Content[0].Text), &payload); err != nil {
		t.Fatalf("result is not JSON: %v", err)
	}
	if payload.FilePath != "MEMORY.md" || payload.FileRevision != "sha256:abc" || payload.RawContent != "# Memory\n" {
		t.Fatalf("unexpected payload %+v", payload)
	}

	if _, rpcErr := server.CallTool(context.Background(), "memory_read",
		json.RawMessage(`{"path":"notes/topic.md"}`)); rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if service.reads[1] != "notes/topic.md" {
		t.Fatalf("explicit path = %q", service.reads[1])
	}
}

// TestM04PathRejection covers M04: a path the vault rejects surfaces as an
// isError result carrying the contract code, never as repository content.
func TestM04PathRejection(t *testing.T) {
	service := &fakeService{readErr: memerr.New(memerr.InvalidPath, "path %q escapes the repository root", "../etc/passwd")}
	server := newTestServer(service)

	result, rpcErr := server.CallTool(context.Background(), "memory_read",
		json.RawMessage(`{"path":"../etc/passwd"}`))
	if rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if !result.IsError {
		t.Fatal("want isError for an invalid path")
	}
	if !strings.HasPrefix(result.Content[0].Text, "INVALID_PATH: ") {
		t.Fatalf("unexpected text %q", result.Content[0].Text)
	}
}

// TestM05MemoryWrite covers M05: a managed write records the session identity
// and reports transaction, commit, revision and sync state.
func TestM05MemoryWrite(t *testing.T) {
	service := &fakeService{applyResult: app.MutationResult{
		TransactionID: "tx-1",
		Commit:        "abc123",
		Revision:      "sha256:def",
		SyncState:     "pending",
	}}
	server := newTestServer(service)

	result, rpcErr := server.CallTool(context.Background(), "memory_write",
		json.RawMessage(`{"path":"MEMORY.md","base":"sha256:abc","content":"# Memory\n"}`))
	if rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %+v", result)
	}
	write := service.writes[0]
	if write.Agent != "dsh" || write.SessionID != "session-1" || write.Device != "device-1" {
		t.Fatalf("unexpected identity %+v", write)
	}
	if write.Changes[0].ExpectedRevision != "sha256:abc" || write.Changes[0].RawContent != "# Memory\n" {
		t.Fatalf("unexpected change %+v", write.Changes[0])
	}

	var payload struct {
		Transaction string `json:"transaction"`
		Commit      string `json:"commit"`
		Revision    string `json:"revision"`
		Sync        string `json:"sync"`
	}
	if err := json.Unmarshal([]byte(result.Content[0].Text), &payload); err != nil {
		t.Fatalf("result is not JSON: %v", err)
	}
	if payload.Transaction != "tx-1" || payload.Commit != "abc123" || payload.Sync != "pending" {
		t.Fatalf("unexpected payload %+v", payload)
	}
}

// TestM05SessionArgument covers the provenance fallback: a server started
// without --sid — the DSH profile — accepts the session id the caller read from
// the injected source tag, while a configured session always wins.
func TestM05SessionArgument(t *testing.T) {
	t.Run("call supplies the session", func(t *testing.T) {
		service := &fakeService{applyResult: app.MutationResult{Commit: "abc"}}
		server := NewServer(service, Session{Agent: "dsh", Device: "device-1"})
		result, rpcErr := server.CallTool(context.Background(), "memory_write",
			json.RawMessage(`{"path":"MEMORY.md","base":"sha256:abc","content":"x","sid":" session-4c79 "}`))
		if rpcErr != nil || result.IsError {
			t.Fatalf("unexpected failure: %v %+v", rpcErr, result)
		}
		if service.writes[0].SessionID != "session-4c79" || service.writes[0].SessionOrigin != "model" {
			t.Fatalf("session = (%q, %q), want (session-4c79, model)", service.writes[0].SessionID, service.writes[0].SessionOrigin)
		}
	})

	t.Run("configured session wins", func(t *testing.T) {
		service := &fakeService{applyResult: app.MutationResult{Commit: "abc"}}
		server := newTestServer(service)
		if _, rpcErr := server.CallTool(context.Background(), "memory_write",
			json.RawMessage(`{"path":"MEMORY.md","base":"sha256:abc","content":"x","sid":"other"}`)); rpcErr != nil {
			t.Fatalf("unexpected protocol error: %v", rpcErr)
		}
		if service.writes[0].SessionID != "session-1" || service.writes[0].SessionOrigin != "host-flag" {
			t.Fatalf("session = (%q, %q), want (session-1, host-flag)", service.writes[0].SessionID, service.writes[0].SessionOrigin)
		}
	})

	for name, sid := range map[string]string{
		"control character": "session-1\nAgent: evil",
		"oversized":         strings.Repeat("s", maxSessionArgumentBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			service := &fakeService{}
			server := NewServer(service, Session{Agent: "dsh", Device: "device-1"})
			args, _ := json.Marshal(map[string]string{
				"path": "MEMORY.md", "base": "sha256:abc", "content": "x", "sid": sid,
			})
			result, rpcErr := server.CallTool(context.Background(), "memory_write", args)
			if rpcErr != nil {
				t.Fatalf("unexpected protocol error: %v", rpcErr)
			}
			if !result.IsError || !strings.HasPrefix(result.Content[0].Text, "INVALID_ARGUMENT: ") {
				t.Fatalf("unexpected result %+v", result)
			}
			if len(service.writes) != 0 {
				t.Fatalf("an invalid sid must not reach the transaction, writes = %d", len(service.writes))
			}
		})
	}
}

// TestM06RevisionMismatch covers M06: a stale baseline is reported and not
// retried as if it were a busy lock.
func TestM06RevisionMismatch(t *testing.T) {
	service := &fakeService{applyErrs: []error{
		memerr.New(memerr.RevisionMismatch, "file changed since the baseline"),
	}}
	server := newTestServer(service)

	result, rpcErr := server.CallTool(context.Background(), "memory_write",
		json.RawMessage(`{"path":"MEMORY.md","base":"sha256:old","content":"x"}`))
	if rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if !result.IsError || !strings.HasPrefix(result.Content[0].Text, "REVISION_MISMATCH: ") {
		t.Fatalf("unexpected result %+v", result)
	}
	if len(service.writes) != 1 {
		t.Fatalf("stale baseline must not be retried, attempts = %d", len(service.writes))
	}
}

// TestM07BusyRetryAndFailures covers M07: one BUSY retry, then the contract
// code; other failures are reported without retrying.
func TestM07BusyRetryAndFailures(t *testing.T) {
	busy := memerr.New(memerr.Busy, "lock is held")
	service := &fakeService{
		applyErrs:   []error{busy, busy},
		applyResult: app.MutationResult{Commit: "abc"},
	}
	server := newTestServer(service)
	result, _ := server.CallTool(context.Background(), "memory_write",
		json.RawMessage(`{"path":"MEMORY.md","base":"absent","content":"x"}`))
	if !result.IsError || !strings.HasPrefix(result.Content[0].Text, "BUSY: ") {
		t.Fatalf("unexpected result %+v", result)
	}
	if len(service.writes) != writeAttempts {
		t.Fatalf("want %d attempts, got %d", writeAttempts, len(service.writes))
	}

	noRepo := &fakeService{applyErrs: []error{memerr.New(memerr.NoRepo, "no repository at %s", "/tmp/memory")}}
	result, _ = newTestServer(noRepo).CallTool(context.Background(), "memory_write",
		json.RawMessage(`{"path":"MEMORY.md","base":"absent","content":"x"}`))
	if !result.IsError || !strings.HasPrefix(result.Content[0].Text, "NO_REPO: ") {
		t.Fatalf("unexpected result %+v", result)
	}
	if len(noRepo.writes) != 1 {
		t.Fatalf("NO_REPO must not be retried, attempts = %d", len(noRepo.writes))
	}

	limit := &fakeService{applyErrs: []error{memerr.New(memerr.LimitExceeded, "file exceeds the 2 MiB text limit")}}
	result, _ = newTestServer(limit).CallTool(context.Background(), "memory_write",
		json.RawMessage(`{"path":"MEMORY.md","base":"absent","content":"x"}`))
	if !result.IsError || !strings.HasPrefix(result.Content[0].Text, "LIMIT_EXCEEDED: ") {
		t.Fatalf("unexpected result %+v", result)
	}
}

// TestM05MissingWriteArguments covers the argument validation that keeps a
// call from reaching the application layer without a baseline.
func TestM05MissingWriteArguments(t *testing.T) {
	service := &fakeService{}
	server := newTestServer(service)
	for _, args := range []string{
		`{"base":"absent","content":"x"}`,
		`{"path":"MEMORY.md","content":"x"}`,
	} {
		result, rpcErr := server.CallTool(context.Background(), "memory_write", json.RawMessage(args))
		if rpcErr != nil {
			t.Fatalf("unexpected protocol error for %s: %v", args, rpcErr)
		}
		if !result.IsError || !strings.HasPrefix(result.Content[0].Text, "INVALID_ARGUMENT: ") {
			t.Fatalf("unexpected result for %s: %+v", args, result)
		}
	}
	if len(service.writes) != 0 {
		t.Fatalf("invalid arguments reached the service: %d writes", len(service.writes))
	}
}

// TestM05UnknownTool covers the protocol error for a tool name that is not in
// the list.
func TestM05UnknownTool(t *testing.T) {
	server := newTestServer(&fakeService{})
	_, rpcErr := server.CallTool(context.Background(), "memory_delete", nil)
	if rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Fatalf("unexpected protocol error %+v", rpcErr)
	}
}

// TestM13MemoryEntries covers M13: the read-only entry query is exposed as a
// tool so an agent behind a host sandbox can locate a fact without reading every
// file. It must forward every filter unchanged and report contract failures as
// tool errors instead of protocol errors.
func TestM13MemoryEntries(t *testing.T) {
	page := app.EntryPage{
		Revision: "sha256:rev",
		Total:    1,
		Items: []app.MemoryEntryDTO{{
			ID:         "sha256:entry",
			FilePath:   "notes/prefs.md",
			LineNumber: 3,
			FactText:   "editor preference is Vim",
			AddedDate:  "2026-10-19",
		}},
	}
	service := &fakeService{entryPage: page}
	server := newTestServer(service)

	result, rpcErr := server.CallTool(context.Background(), "memory_entries", json.RawMessage(
		`{"q":"vim","file":"notes/prefs.md","project":"atlas","scope":"active","includeTranscripts":true,"agent":"dsh","device":"mac","from":"2026-01-01","to":"2026-12-31","limit":5,"offset":2}`))
	if rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %+v", result)
	}
	want := app.EntryQuery{
		Q: "vim", File: "notes/prefs.md", Project: "atlas", Scope: "active", IncludeTranscripts: true,
		Agent: "dsh", Device: "mac", From: "2026-01-01", To: "2026-12-31", Limit: 5, Offset: 2,
	}
	if len(service.entryQueries) != 1 || service.entryQueries[0] != want {
		t.Fatalf("query = %+v, want %+v", service.entryQueries, want)
	}

	var decoded app.EntryPage
	if err := json.Unmarshal([]byte(result.Content[0].Text), &decoded); err != nil {
		t.Fatalf("result is not JSON: %v", err)
	}
	if decoded.Total != 1 || decoded.Revision != "sha256:rev" || decoded.Items[0].FactText != "editor preference is Vim" {
		t.Fatalf("unexpected payload %+v", decoded)
	}

	// An omitted payload defaults limit to DefaultMCPEntriesLimit (15).
	if _, rpcErr := server.CallTool(context.Background(), "memory_entries", nil); rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if service.entryQueries[1] != (app.EntryQuery{Limit: DefaultMCPEntriesLimit}) {
		t.Fatalf("bare call query = %+v, want Limit=%d", service.entryQueries[1], DefaultMCPEntriesLimit)
	}

	// A negative limit is rejected before the service is called.
	before := len(service.entryQueries)
	rejected, rpcErr := server.CallTool(context.Background(), "memory_entries", json.RawMessage(`{"limit":-1}`))
	if rpcErr != nil || !rejected.IsError {
		t.Fatalf("negative limit: rpcErr=%v result=%+v, want a tool error", rpcErr, rejected)
	}
	if len(service.entryQueries) != before {
		t.Fatalf("negative limit reached the service")
	}

	// A contract failure is reported to the model with its code, not as a
	// protocol error, so the agent can react.
	failing := &fakeService{entryErr: memerr.New(memerr.Busy, "repository lock is held")}
	if result, rpcErr := newTestServer(failing).CallTool(context.Background(), "memory_entries", nil); rpcErr != nil || !result.IsError {
		t.Fatalf("contract failure: rpcErr=%v result=%+v", rpcErr, result)
	} else if !strings.Contains(result.Content[0].Text, "BUSY") {
		t.Fatalf("tool error does not carry the contract code: %q", result.Content[0].Text)
	}
}

// TestMemoryReadReportsHiddenExpired covers M03's expiry clause: the tool
// forwards the read result unchanged, so a projected file carries its
// hiddenExpired count in the same JSON the CLI prints.
func TestMemoryReadReportsHiddenExpired(t *testing.T) {
	service := &fakeService{readResult: vault.FileRead{
		RelPath:       "MEMORY.md",
		FileRevision:  "sha256:rev",
		RawContent:    "# Memory\n\n- active\n- " + vault.ExpiredFactPlaceholder + " [until: 2000-01-01]\n",
		HiddenExpired: 1,
	}}

	result, rpcErr := newTestServer(service).CallTool(context.Background(), "memory_read", nil)
	if rpcErr != nil {
		t.Fatalf("memory_read: %+v", rpcErr)
	}
	if result.IsError {
		t.Fatalf("memory_read failed: %+v", result)
	}
	var payload struct {
		FileRevision  string `json:"fileRevision"`
		RawContent    string `json:"rawContent"`
		HiddenExpired int    `json:"hiddenExpired"`
	}
	if err := json.Unmarshal([]byte(result.Content[0].Text), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.HiddenExpired != 1 || payload.FileRevision != "sha256:rev" {
		t.Fatalf("payload = %+v", payload)
	}
	if !strings.Contains(payload.RawContent, vault.ExpiredFactPlaceholder) {
		t.Fatalf("placeholder missing:\n%s", payload.RawContent)
	}
}

// TestMemoryAppend covers the memory_append MCP tool: argument forwarding,
// BUSY retry, Session-Origin resolution (host-flag, env, model), and JSON
// response shape.
func TestMemoryAppend(t *testing.T) {
	busy := memerr.New(memerr.Busy, "lock is held")
	service := &fakeService{
		appendErrs: []error{busy},
		appendResult: app.AppendEntryResult{
			Entry: app.MemoryEntryDTO{
				ID:           "sha256:entry-1",
				FilePath:     "notes/arch.md",
				FileRevision: "sha256:file-1",
				LineNumber:   3,
				FactText:     "use exclusive lock",
				Heading:      "Decisions",
			},
			Result: app.MutationResult{
				TransactionID: "tx-append-1",
				Commit:        "deadbeef",
				Revision:      "sha256:repo-1",
				SyncState:     "local-only",
			},
			IndexUpdated: true,
		},
	}
	server := NewServer(service, Session{Agent: "dsh", Device: "laptop"})

	result, rpcErr := server.CallTool(context.Background(), "memory_append", json.RawMessage(
		`{"path":"notes/arch.md","fact":"use exclusive lock","heading":"Decisions","until":"2026-12-31","indexSummary":"architecture decisions","sid":"sid-model-1"}`))
	if rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %+v", result)
	}
	if len(service.appends) != 2 {
		t.Fatalf("expected 2 attempts after one BUSY error, got %d", len(service.appends))
	}
	gotReq := service.appends[1]
	wantReq := app.AppendEntryRequest{
		FilePath:      "notes/arch.md",
		Heading:       "Decisions",
		FactText:      "use exclusive lock",
		Until:         "2026-12-31",
		IndexSummary:  "architecture decisions",
		Agent:         "dsh",
		SessionID:     "sid-model-1",
		SessionOrigin: "model",
		Device:        "laptop",
	}
	if !reflect.DeepEqual(gotReq, wantReq) {
		t.Fatalf("AppendEntryRequest = %+v, want %+v", gotReq, wantReq)
	}

	var payload struct {
		Transaction  string             `json:"transaction"`
		Commit       string             `json:"commit"`
		Revision     string             `json:"revision"`
		Sync         string             `json:"sync"`
		IndexUpdated bool               `json:"indexUpdated"`
		Entry        app.MemoryEntryDTO `json:"entry"`
	}
	if err := json.Unmarshal([]byte(result.Content[0].Text), &payload); err != nil {
		t.Fatalf("decode memory_append result: %v", err)
	}
	if payload.Transaction != "tx-append-1" || payload.Commit != "deadbeef" || !payload.IndexUpdated || payload.Entry.LineNumber != 3 {
		t.Fatalf("unexpected payload: %+v", payload)
	}

	// Required arguments check.
	missingFact, rpcErr := server.CallTool(context.Background(), "memory_append", json.RawMessage(`{"path":"MEMORY.md","fact":"   "}`))
	if rpcErr != nil || !missingFact.IsError || !strings.HasPrefix(missingFact.Content[0].Text, "INVALID_ARGUMENT: ") {
		t.Fatalf("missing fact should fail with INVALID_ARGUMENT, got rpcErr=%v result=%+v", rpcErr, missingFact)
	}
}

func TestMemoryEntriesCompactProjectionAndBudget(t *testing.T) {
	items := make([]app.MemoryEntryDTO, 0, DefaultMCPEntriesLimit)
	for i := 0; i < DefaultMCPEntriesLimit; i++ {
		fact := "Use managed write lock before updating repository state and verify commit SHA."
		rawLine := "- " + fact + " [source: agent://mac/antigravity/session-1234567890; added: 2026-12-24; kind: state; status: verified]"
		items = append(items, app.MemoryEntryDTO{
			ID:           "sha256:0123456789abcdef0123456789abcdef",
			FilePath:     "notes/memctl.md",
			FileRevision: "sha256:rev0123456789abcdef",
			LineNumber:   i + 3,
			RawLine:      rawLine,
			FactText:     fact,
			Heading:      "Decisions",
			AddedDate:    "2026-12-24",
			Kind:         "state",
			Status:       "verified",
			Sources: []app.SourceRefDTO{{
				Raw:       "agent://mac/antigravity/session-1234567890",
				Scheme:    "agent",
				Device:    "mac",
				Agent:     "antigravity",
				SessionID: "session-1234567890",
			}},
			Metadata: []app.MetadataFieldDTO{
				{Key: "source", Value: "agent://mac/antigravity/session-1234567890", Raw: "source: agent://mac/antigravity/session-1234567890"},
				{Key: "added", Value: "2026-12-24", Raw: "added: 2026-12-24"},
				{Key: "kind", Value: "state", Raw: "kind: state"},
				{Key: "status", Value: "verified", Raw: "status: verified"},
			},
		})
	}
	service := &fakeService{entryPage: app.EntryPage{
		Revision: "sha256:repo-rev",
		Total:    len(items),
		Items:    items,
	}}
	server := newTestServer(service)

	// Default compact projection omits rawLine and metadata and stays < 16 KiB.
	compactRes, rpcErr := server.CallTool(context.Background(), "memory_entries", nil)
	if rpcErr != nil || compactRes.IsError {
		t.Fatalf("compact memory_entries failed: rpcErr=%v result=%+v", rpcErr, compactRes)
	}
	compactText := compactRes.Content[0].Text
	if len(compactText) >= 16*1024 {
		t.Fatalf("compact 15-entry response = %d bytes, want < 16384", len(compactText))
	}
	var compactRaw struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(compactText), &compactRaw); err != nil {
		t.Fatalf("decode compact JSON: %v", err)
	}
	if len(compactRaw.Items) != DefaultMCPEntriesLimit {
		t.Fatalf("got %d items, want %d", len(compactRaw.Items), DefaultMCPEntriesLimit)
	}
	if _, ok := compactRaw.Items[0]["rawLine"]; ok {
		t.Fatalf("compact projection must omit rawLine: %s", compactText)
	}
	if _, ok := compactRaw.Items[0]["metadata"]; ok {
		t.Fatalf("compact projection must omit metadata: %s", compactText)
	}

	// includeRaw: true preserves rawLine and metadata.
	rawRes, rpcErr := server.CallTool(context.Background(), "memory_entries", json.RawMessage(`{"includeRaw":true}`))
	if rpcErr != nil || rawRes.IsError {
		t.Fatalf("includeRaw memory_entries failed: rpcErr=%v result=%+v", rpcErr, rawRes)
	}
	var fullRaw struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(rawRes.Content[0].Text), &fullRaw); err != nil {
		t.Fatalf("decode full JSON: %v", err)
	}
	if _, ok := fullRaw.Items[0]["rawLine"]; !ok {
		t.Fatalf("includeRaw=true must include rawLine")
	}
	if _, ok := fullRaw.Items[0]["metadata"]; !ok {
		t.Fatalf("includeRaw=true must include metadata")
	}

	// Limit schema description reflects 15 default.
	for _, tool := range server.Tools() {
		if tool.Name != "memory_entries" {
			continue
		}
		props := tool.InputSchema.(map[string]any)["properties"].(map[string]any)
		limitDesc := props["limit"].(map[string]any)["description"].(string)
		if !strings.Contains(limitDesc, "15") {
			t.Fatalf("limit description = %q, want mention of 15", limitDesc)
		}
	}
}

func TestMemoryReadSliceAndValidation(t *testing.T) {
	content := strings.Join([]string{
		"# Topic",
		"",
		"## Alpha",
		"- line four",
		"```bash",
		"## Not a heading",
		"```",
		"### Sub",
		"- sub item",
		"",
		"## Beta",
		"- beta item",
		"",
	}, "\n")
	related := []vault.RelatedFile{{Path: "notes/other.md", Relation: "outgoing"}}
	service := &fakeService{readResult: vault.FileRead{
		RelPath:      "notes/topic.md",
		FileRevision: "sha256:full-rev",
		RawContent:   content,
		RelatedFiles: related,
	}}
	server := NewServer(service, Session{Agent: "dsh", Device: "device-1"})

	// Heading slice includes subsection and ignores heading inside code fence.
	res, rpcErr := server.CallTool(context.Background(), "memory_read",
		json.RawMessage(`{"path":"notes/topic.md","heading":"Alpha","sid":"sid-read-1"}`))
	if rpcErr != nil || res.IsError {
		t.Fatalf("heading read failed: rpcErr=%v result=%+v", rpcErr, res)
	}
	var sliced struct {
		FilePath     string              `json:"filePath"`
		FileRevision string              `json:"fileRevision"`
		RawContent   string              `json:"rawContent"`
		RelatedFiles []vault.RelatedFile `json:"relatedFiles"`
		Partial      bool                `json:"partial"`
		StartLine    int                 `json:"startLine"`
		EndLine      int                 `json:"endLine"`
		TotalLines   int                 `json:"totalLines"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &sliced); err != nil {
		t.Fatalf("decode sliced JSON: %v", err)
	}
	if !sliced.Partial || sliced.FileRevision != "sha256:full-rev" || len(sliced.RelatedFiles) != 1 {
		t.Fatalf("unexpected slice metadata: %+v", sliced)
	}
	if sliced.StartLine != 3 || sliced.EndLine != 10 || sliced.TotalLines != 12 {
		t.Fatalf("slice range = %d..%d/%d, want 3..10/12", sliced.StartLine, sliced.EndLine, sliced.TotalLines)
	}
	if !strings.Contains(sliced.RawContent, "### Sub") || strings.Contains(sliced.RawContent, "## Beta") {
		t.Fatalf("unexpected heading slice content:\n%s", sliced.RawContent)
	}

	// Missing heading returns NOT_FOUND.
	missing, rpcErr := server.CallTool(context.Background(), "memory_read",
		json.RawMessage(`{"path":"notes/topic.md","heading":"Missing"}`))
	if rpcErr != nil || !missing.IsError || !strings.HasPrefix(missing.Content[0].Text, "NOT_FOUND: ") {
		t.Fatalf("missing heading = rpcErr:%v result:%+v, want NOT_FOUND", rpcErr, missing)
	}

	// Line range slice.
	rangeRes, rpcErr := server.CallTool(context.Background(), "memory_read",
		json.RawMessage(`{"path":"notes/topic.md","startLine":11,"endLine":99}`))
	if rpcErr != nil || rangeRes.IsError {
		t.Fatalf("range read failed: rpcErr=%v result=%+v", rpcErr, rangeRes)
	}
	sliced = struct {
		FilePath     string              `json:"filePath"`
		FileRevision string              `json:"fileRevision"`
		RawContent   string              `json:"rawContent"`
		RelatedFiles []vault.RelatedFile `json:"relatedFiles"`
		Partial      bool                `json:"partial"`
		StartLine    int                 `json:"startLine"`
		EndLine      int                 `json:"endLine"`
		TotalLines   int                 `json:"totalLines"`
	}{}
	if err := json.Unmarshal([]byte(rangeRes.Content[0].Text), &sliced); err != nil {
		t.Fatalf("decode range JSON: %v", err)
	}
	if !sliced.Partial || sliced.StartLine != 11 || sliced.EndLine != 12 || sliced.TotalLines != 12 || !strings.Contains(sliced.RawContent, "## Beta") {
		t.Fatalf("unexpected range slice: %+v", sliced)
	}

	// Invalid slice combinations.
	for _, raw := range []string{
		`{"path":"notes/topic.md","heading":"Alpha","startLine":1}`,
		`{"path":"notes/topic.md","heading":"Alpha","endLine":3}`,
		`{"path":"notes/topic.md","startLine":0}`,
		`{"path":"notes/topic.md","startLine":-1}`,
		`{"path":"notes/topic.md","endLine":-2}`,
		`{"path":"notes/topic.md","startLine":5,"endLine":2}`,
	} {
		bad, rpcErr := server.CallTool(context.Background(), "memory_read", json.RawMessage(raw))
		if rpcErr != nil || !bad.IsError || !strings.HasPrefix(bad.Content[0].Text, "INVALID_ARGUMENT: ") {
			t.Fatalf("args %s = rpcErr:%v result:%+v, want INVALID_ARGUMENT", raw, rpcErr, bad)
		}
	}

	// Invalid sid rejected before service call.
	beforeReads := len(service.reads)
	badSID, rpcErr := server.CallTool(context.Background(), "memory_read",
		json.RawMessage(`{"path":"notes/topic.md","sid":"bad\nsid"}`))
	if rpcErr != nil || !badSID.IsError || !strings.HasPrefix(badSID.Content[0].Text, "INVALID_ARGUMENT: ") {
		t.Fatalf("bad sid = rpcErr:%v result:%+v, want INVALID_ARGUMENT", rpcErr, badSID)
	}
	if len(service.reads) != beforeReads {
		t.Fatalf("invalid sid must not call ReadFile")
	}
}

func TestSessionForNormalizesAgentURI(t *testing.T) {
	t.Run("matching agent unwraps plain and escaped sid", func(t *testing.T) {
		for _, tc := range []struct {
			raw  string
			want string
		}{
			{"agent://MacMini.local/antigravity/c6048251-uuid", "c6048251-uuid"},
			{"agent://MacMini.local/antigravity/c6048251%20uuid%2Fv1", "c6048251 uuid/v1"},
		} {
			service := &fakeService{applyResult: app.MutationResult{Commit: "abc"}}
			server := NewServer(service, Session{Agent: "antigravity", Device: "MacMini.local"})
			args, _ := json.Marshal(map[string]string{
				"path": "MEMORY.md", "base": "sha256:abc", "content": "x", "sid": tc.raw,
			})
			result, rpcErr := server.CallTool(context.Background(), "memory_write", args)
			if rpcErr != nil || result.IsError {
				t.Fatalf("raw=%q failed: rpcErr=%v result=%+v", tc.raw, rpcErr, result)
			}
			if service.writes[0].SessionID != tc.want || service.writes[0].SessionOrigin != "model" {
				t.Fatalf("raw=%q session = (%q, %q), want (%q, model)", tc.raw, service.writes[0].SessionID, service.writes[0].SessionOrigin, tc.want)
			}
		}
	})

	t.Run("mismatched agent is not unwrapped", func(t *testing.T) {
		service := &fakeService{applyResult: app.MutationResult{Commit: "abc"}}
		server := NewServer(service, Session{Agent: "antigravity", Device: "MacMini.local"})
		args, _ := json.Marshal(map[string]string{
			"path": "MEMORY.md", "base": "sha256:abc", "content": "x", "sid": "agent://dev/codex/123",
		})
		result, rpcErr := server.CallTool(context.Background(), "memory_write", args)
		if rpcErr != nil || result.IsError {
			t.Fatalf("unexpected failure: rpcErr=%v result=%+v", rpcErr, result)
		}
		if service.writes[0].SessionID != "agent://dev/codex/123" || service.writes[0].SessionOrigin != "model" {
			t.Fatalf("session = (%q, %q), want (agent://dev/codex/123, model)", service.writes[0].SessionID, service.writes[0].SessionOrigin)
		}
	})

	t.Run("percent-encoded newline is rejected as control char", func(t *testing.T) {
		service := &fakeService{}
		server := NewServer(service, Session{Agent: "antigravity", Device: "MacMini.local"})
		args, _ := json.Marshal(map[string]string{
			"path": "MEMORY.md", "base": "sha256:abc", "content": "x", "sid": "agent://MacMini.local/antigravity/c6048251%0AAgent:evil",
		})
		result, rpcErr := server.CallTool(context.Background(), "memory_write", args)
		if rpcErr != nil {
			t.Fatalf("unexpected protocol error: %v", rpcErr)
		}
		if !result.IsError || !strings.HasPrefix(result.Content[0].Text, "INVALID_ARGUMENT: ") {
			t.Fatalf("expected INVALID_ARGUMENT error, got %+v", result)
		}
		if len(service.writes) != 0 {
			t.Fatalf("invalid escaped sid must not reach transaction, writes=%d", len(service.writes))
		}
	})
}

func TestMemoryEntriesInvalidSIDAndAppendProject(t *testing.T) {
	service := &fakeService{}
	server := NewServer(service, Session{Agent: "antigravity", Device: "MacMini.local"})

	entriesArgs, _ := json.Marshal(map[string]string{
		"q":   "test",
		"sid": "agent://MacMini.local/antigravity/c6048251%0AAgent:evil",
	})
	entriesRes, rpcErr := server.CallTool(context.Background(), "memory_entries", entriesArgs)
	if rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if !entriesRes.IsError || !strings.HasPrefix(entriesRes.Content[0].Text, "INVALID_ARGUMENT: ") {
		t.Fatalf("expected INVALID_ARGUMENT from memory_entries, got %+v", entriesRes)
	}
	if len(service.entryQueries) != 0 {
		t.Fatalf("invalid sid must not reach ListEntries, got %d queries", len(service.entryQueries))
	}

	appendArgs, _ := json.Marshal(map[string]any{
		"path":    "notes/config-tool.md",
		"fact":    "Uses strict JSON schema",
		"project": "ConfigurationTool",
	})
	appendRes, rpcErr := server.CallTool(context.Background(), "memory_append", appendArgs)
	if rpcErr != nil || appendRes.IsError {
		t.Fatalf("memory_append unexpected failure: rpcErr=%v res=%+v", rpcErr, appendRes)
	}
	if len(service.appends) != 1 || service.appends[0].Project != "ConfigurationTool" {
		t.Fatalf("memory_append Project = %+v, want ConfigurationTool", service.appends)
	}
}
