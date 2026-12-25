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
)

// This file verifies the two local Dreaming tools of stage H-3 over the MCP
// protocol: memory_dream_prepare returns the bundle and passes the caller's
// session identity through, memory_dream_propose forwards the structured input
// and returns the persisted proposal, and no apply tool exists. The transport
// carries one JSON-RPC response per request, exactly like a host client would
// read it. See docs/09-mcp-memory-tools.md section 4.4.

// TestDreamToolsAreRegisteredAndHaveNoApply covers the documented tool set: the
// prepare and propose tools are listed, the apply tool never is.
func TestDreamToolsAreRegisteredAndHaveNoApply(t *testing.T) {
	server := newTestServer(&fakeService{})
	var names []string
	for _, tool := range server.Tools() {
		names = append(names, tool.Name)
		if tool.Name == "memory_dream_apply" {
			t.Fatal("an apply tool must never be registered over MCP")
		}
	}
	joined := strings.Join(names, ",")
	for _, want := range []string{"memory_dream_prepare", "memory_dream_propose"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("tool %s is missing from %v", want, names)
		}
	}
}

// TestDreamPrepareForwardsSessionIdentity checks that the host session identity
// reaches the application service, so the calling session's digest is refreshed
// before the sweep.
func TestDreamPrepareForwardsSessionIdentity(t *testing.T) {
	service := &fakeService{prepareResult: dream.DreamPrepareBundle{
		Today:               "2026-10-20",
		BaseHead:            "abc123",
		BaseRevision:        "sha256:def",
		RedactionNotice:     "notice",
		RemainingUnconsumed: 3,
		Sessions: []dream.BundleSession{{
			SessionIndex: 0,
			Agent:        "claude-code",
			SourceTag:    "agent://device/claude-code/sid",
			Date:         "2026-10-20",
		}},
	}}
	server := newTestServer(service)

	result, rpcErr := server.CallTool(context.Background(), "memory_dream_prepare",
		json.RawMessage(`{"project":"memctl","maxBytes":4096}`))
	if rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %+v", result)
	}
	if len(service.prepareReqs) != 1 {
		t.Fatalf("prepare calls = %d", len(service.prepareReqs))
	}
	req := service.prepareReqs[0]
	if req.Project != "memctl" || req.MaxBytes != 4096 {
		t.Fatalf("request = %+v", req)
	}
	if req.Agent != "dsh" || req.SID != "session-1" || req.Device != "device-1" {
		t.Fatalf("session identity not forwarded: %+v", req)
	}

	var bundle dream.DreamPrepareBundle
	if err := json.Unmarshal([]byte(result.Content[0].Text), &bundle); err != nil {
		t.Fatalf("result is not the bundle JSON: %v", err)
	}
	if bundle.BaseHead != "abc123" || bundle.RemainingUnconsumed != 3 || len(bundle.Sessions) != 1 {
		t.Fatalf("bundle = %+v", bundle)
	}
}

// TestDreamPrepareSessionArgument covers the optional sid of
// memory_dream_prepare: it resolves exactly like memory_write, so a server
// started without --sid refreshes the session the caller names, a configured
// session always wins, and an invalid value never reaches the service.
func TestDreamPrepareSessionArgument(t *testing.T) {
	var schema map[string]any
	for _, tool := range newTestServer(&fakeService{}).Tools() {
		if tool.Name == "memory_dream_prepare" {
			schema, _ = tool.InputSchema.(map[string]any)
		}
	}
	properties, _ := schema["properties"].(map[string]any)
	if _, ok := properties["sid"]; !ok {
		t.Fatalf("memory_dream_prepare schema has no sid property: %+v", schema)
	}
	if required, ok := schema["required"].([]string); ok && len(required) > 0 {
		t.Fatalf("memory_dream_prepare must keep every argument optional: %v", required)
	}

	t.Run("call supplies the session", func(t *testing.T) {
		service := &fakeService{}
		server := NewServer(service, Session{Agent: "dsh", Device: "device-1"})
		result, rpcErr := server.CallTool(context.Background(), "memory_dream_prepare",
			json.RawMessage(`{"sid":" session-4c79 "}`))
		if rpcErr != nil || result.IsError {
			t.Fatalf("unexpected failure: %v %+v", rpcErr, result)
		}
		if service.prepareReqs[0].SID != "session-4c79" {
			t.Fatalf("session = %q, want the trimmed call value", service.prepareReqs[0].SID)
		}
	})

	t.Run("configured session wins", func(t *testing.T) {
		service := &fakeService{}
		if _, rpcErr := newTestServer(service).CallTool(context.Background(), "memory_dream_prepare",
			json.RawMessage(`{"sid":"other"}`)); rpcErr != nil {
			t.Fatalf("unexpected protocol error: %v", rpcErr)
		}
		if service.prepareReqs[0].SID != "session-1" {
			t.Fatalf("session = %q, want the configured session", service.prepareReqs[0].SID)
		}
	})

	t.Run("invalid session", func(t *testing.T) {
		service := &fakeService{}
		server := NewServer(service, Session{Agent: "dsh", Device: "device-1"})
		args, _ := json.Marshal(map[string]string{"sid": "session-1\nAgent: evil"})
		result, rpcErr := server.CallTool(context.Background(), "memory_dream_prepare", args)
		if rpcErr != nil {
			t.Fatalf("unexpected protocol error: %v", rpcErr)
		}
		if !result.IsError || !strings.HasPrefix(result.Content[0].Text, "INVALID_ARGUMENT: ") || len(service.prepareReqs) != 0 {
			t.Fatalf("an invalid sid must be refused before the service: %+v", result)
		}
	})
}

// TestDreamPrepareReportsContractErrors checks the documented error mapping: a
// contract failure is an isError result the model can read, not a protocol
// error.
func TestDreamPrepareReportsContractErrors(t *testing.T) {
	service := &fakeService{prepareErr: memerr.New(memerr.ExternalChanges, "the repository has changes")}
	server := newTestServer(service)
	result, rpcErr := server.CallTool(context.Background(), "memory_dream_prepare", nil)
	if rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if !result.IsError || !strings.Contains(result.Content[0].Text, "EXTERNAL_CHANGES") {
		t.Fatalf("result = %+v", result)
	}

	negative := &fakeService{}
	result, rpcErr = newTestServer(negative).CallTool(context.Background(), "memory_dream_prepare",
		json.RawMessage(`{"maxBytes":-1}`))
	if rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if !result.IsError || len(negative.prepareReqs) != 0 {
		t.Fatalf("negative maxBytes was forwarded: %+v", result)
	}
}

// TestDreamProposeForwardsStructuredInput checks that every documented member
// reaches the service and that the response is the persisted proposal.
func TestDreamProposeForwardsStructuredInput(t *testing.T) {
	service := &fakeService{proposeResult: dream.ProposeResult{
		ProposalID:           "dp-00000000000000000000000000000001",
		Status:               "ready",
		Runner:               "local-agent",
		PatchHash:            "sha256:patch",
		SessionsScanned:      2,
		NewMemoriesExtracted: 1,
	}}
	server := newTestServer(service)
	params := json.RawMessage(`{
		"baseHead": "abc123",
		"baseRevision": "sha256:def",
		"newMemories": [{
			"kind": "state",
			"targetPath": "notes/release.md",
			"fact": "release by tag",
			"sessionIndices": [0, 1],
			"rationale": "the user corrected the flow"
		}],
		"files": [{"path": "notes/release.md", "action": "create", "content": "# Release\n"}],
		"warnings": ["review the ordering"]
	}`)
	result, rpcErr := server.CallTool(context.Background(), "memory_dream_propose", params)
	if rpcErr != nil {
		t.Fatalf("unexpected protocol error: %v", rpcErr)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %+v", result)
	}
	if len(service.proposeInputs) != 1 {
		t.Fatalf("propose calls = %d", len(service.proposeInputs))
	}
	input := service.proposeInputs[0]
	if input.BaseHead != "abc123" || input.BaseRevision != "sha256:def" {
		t.Fatalf("baseline not forwarded: %+v", input)
	}
	if len(input.NewMemories) != 1 || len(input.NewMemories[0].SessionIndices) != 2 {
		t.Fatalf("candidates not forwarded: %+v", input.NewMemories)
	}
	if input.NewMemories[0].Fact != "release by tag" || input.NewMemories[0].TargetPath != "notes/release.md" {
		t.Fatalf("candidate = %+v", input.NewMemories[0])
	}
	if len(input.Files) != 1 || input.Files[0].Action != "create" {
		t.Fatalf("files not forwarded: %+v", input.Files)
	}
	if len(input.Warnings) != 1 {
		t.Fatalf("warnings not forwarded: %+v", input.Warnings)
	}

	var proposal dream.ProposeResult
	if err := json.Unmarshal([]byte(result.Content[0].Text), &proposal); err != nil {
		t.Fatalf("result is not the proposal JSON: %v", err)
	}
	if proposal.Runner != "local-agent" || proposal.PatchHash != "sha256:patch" {
		t.Fatalf("proposal = %+v", proposal)
	}
}

// TestDreamProposeRequiresBaseline checks the documented required fields before
// any application call.
func TestDreamProposeRequiresBaseline(t *testing.T) {
	service := &fakeService{}
	server := newTestServer(service)
	for _, params := range []string{
		`{"newMemories":[],"files":[{"path":"topic.md","action":"update","content":"x"}]}`,
		`{"baseHead":"abc","files":[{"path":"topic.md","action":"update","content":"x"}]}`,
	} {
		result, rpcErr := server.CallTool(context.Background(), "memory_dream_propose", json.RawMessage(params))
		if rpcErr != nil {
			t.Fatalf("unexpected protocol error: %v", rpcErr)
		}
		if !result.IsError || !strings.Contains(result.Content[0].Text, "INVALID_ARGUMENT") {
			t.Fatalf("result = %+v", result)
		}
	}
	if len(service.proposeInputs) != 0 {
		t.Fatalf("an invalid proposal reached the service: %+v", service.proposeInputs)
	}

}

// TestDreamToolsRefuseWrongArgumentTypes checks that a wrong argument type is a
// protocol error instead of being guessed, matching the other tools.
func TestDreamToolsRefuseWrongArgumentTypes(t *testing.T) {
	service := &fakeService{}
	server := newTestServer(service)
	if _, rpcErr := server.CallTool(context.Background(), "memory_dream_prepare",
		json.RawMessage(`{"maxBytes":"a lot"}`)); rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Fatalf("a mistyped maxBytes was accepted: %+v", rpcErr)
	}
	if _, rpcErr := server.CallTool(context.Background(), "memory_dream_propose",
		json.RawMessage(`{"baseHead":1}`)); rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Fatalf("a mistyped baseHead was accepted: %+v", rpcErr)
	}
}

// TestDreamProposeForwardsOperationsCoversT143 checks the structured channel of
// docs/18 section 4.3.2: the schema lists operations[] with its three ops and
// no longer requires files[] or newMemories[], and every operation member
// reaches the service unchanged.
func TestDreamProposeForwardsOperationsCoversT143(t *testing.T) {
	var schema map[string]any
	for _, tool := range newTestServer(&fakeService{}).Tools() {
		if tool.Name == "memory_dream_propose" {
			schema, _ = tool.InputSchema.(map[string]any)
		}
	}
	properties, _ := schema["properties"].(map[string]any)
	operations, ok := properties["operations"].(map[string]any)
	if !ok {
		t.Fatalf("memory_dream_propose schema has no operations: %+v", schema)
	}
	items, _ := operations["items"].(map[string]any)
	itemProps, _ := items["properties"].(map[string]any)
	for _, field := range []string{"op", "path", "heading", "fact", "detailLines", "until", "indexSummary", "targetEntryId", "targetEntryIds", "targetRawLine", "reason", "sessionIndices", "anchors", "verified"} {
		if _, ok := itemProps[field]; !ok {
			t.Fatalf("operations items lack %q", field)
		}
	}
	op, _ := itemProps["op"].(map[string]any)
	if enum, _ := op["enum"].([]string); strings.Join(enum, ",") != "append_entry,replace_entry,delete_entry,archive_entries" {
		t.Fatalf("op enum = %v", op["enum"])
	}
	if required, _ := schema["required"].([]string); strings.Join(required, ",") != "baseHead,baseRevision" {
		t.Fatalf("required = %v, want only the baseline", required)
	}

	service := &fakeService{proposeResult: dream.ProposeResult{ProposalID: "dp-1", Status: "ready", Runner: "local-agent"}}
	params := json.RawMessage(`{
		"bundleId": "b1",
		"baseHead": "abc123",
		"baseRevision": "sha256:def",
		"operations": [
			{"op": "append_entry", "path": "notes/release.md", "heading": "Rules", "fact": "release by tag", "detailLines": ["step 1", "step 2"], "until": "2026-12-01", "indexSummary": "release", "sessionIndices": [0]},
			{"op": "replace_entry", "path": "notes/db.md", "targetEntryId": "sha256:e1", "fact": "statement_timeout", "detailLines": [], "sessionIndices": [0, 1]},
			{"op": "replace_entry", "path": "notes/db.md", "targetEntryIds": ["sha256:e2", "sha256:e3"], "fact": "merged db rule", "detailLines": ["check pool"]},
			{"op": "delete_entry", "path": "notes/db.md", "targetRawLine": "- old [source: x; added: 2026-01-01]", "reason": "moved"},
			{"op": "archive_entries", "path": "notes/archive-db-p1.md", "targetEntryIds": ["sha256:e4"]}
		]
	}`)
	result, rpcErr := newTestServer(service).CallTool(context.Background(), "memory_dream_propose", params)
	if rpcErr != nil || result.IsError {
		t.Fatalf("unexpected failure: %v %+v", rpcErr, result)
	}
	input := service.proposeInputs[0]
	if input.BundleID != "b1" || len(input.Operations) != 5 || len(input.Files) != 0 || len(input.NewMemories) != 0 {
		t.Fatalf("input = %+v", input)
	}
	if input.Operations[4].Op != dream.OpArchiveEntries || input.Operations[4].Path != "notes/archive-db-p1.md" || strings.Join(input.Operations[4].TargetEntryIDs, ",") != "sha256:e4" {
		t.Fatalf("archive_entries op = %+v", input.Operations[4])
	}
	if input.Operations[1].DetailLines == nil || len(input.Operations[1].DetailLines) != 0 {
		t.Fatalf("operations[1].DetailLines = %#v, want non-nil empty slice", input.Operations[1].DetailLines)
	}
	want := []dream.DreamOperation{
		{Op: "append_entry", Path: "notes/release.md", Heading: "Rules", Fact: "release by tag", DetailLines: []string{"step 1", "step 2"}, Until: "2026-12-01", IndexSummary: "release", SessionIndices: []int{0}},
		{Op: "replace_entry", Path: "notes/db.md", TargetEntryID: "sha256:e1", Fact: "statement_timeout", DetailLines: []string{}, SessionIndices: []int{0, 1}},
		{Op: "replace_entry", Path: "notes/db.md", TargetEntryIDs: []string{"sha256:e2", "sha256:e3"}, Fact: "merged db rule", DetailLines: []string{"check pool"}},
		{Op: "delete_entry", Path: "notes/db.md", TargetRawLine: "- old [source: x; added: 2026-01-01]", Reason: "moved"},
		{Op: "archive_entries", Path: "notes/archive-db-p1.md", TargetEntryIDs: []string{"sha256:e4"}},
	}
	for index, op := range input.Operations {
		got, _ := json.Marshal(op)
		expected, _ := json.Marshal(want[index])
		if string(got) != string(expected) {
			t.Fatalf("operations[%d] = %s, want %s", index, got, expected)
		}
	}
}

func TestDreamPrepareIncludeAllFilesAndProposeReviewedSessionIndices(t *testing.T) {
	server := newTestServer(&fakeService{})
	var prepareSchema, proposeSchema map[string]any
	for _, tool := range server.Tools() {
		switch tool.Name {
		case "memory_dream_prepare":
			prepareSchema, _ = tool.InputSchema.(map[string]any)
		case "memory_dream_propose":
			proposeSchema, _ = tool.InputSchema.(map[string]any)
		}
	}
	prepareProps, _ := prepareSchema["properties"].(map[string]any)
	if _, ok := prepareProps["includeAllFiles"]; !ok {
		t.Fatalf("memory_dream_prepare schema lacks includeAllFiles: %+v", prepareSchema)
	}
	proposeProps, _ := proposeSchema["properties"].(map[string]any)
	if _, ok := proposeProps["reviewedSessionIndices"]; !ok {
		t.Fatalf("memory_dream_propose schema lacks reviewedSessionIndices: %+v", proposeSchema)
	}

	service := &fakeService{
		prepareResult: dream.DreamPrepareBundle{BaseHead: "abc", BaseRevision: "sha256:def"},
		proposeResult: dream.ProposeResult{ProposalID: "dp-review", Status: dream.StatusReady, Runner: dream.RunnerLocal},
	}
	srv := newTestServer(service)

	res, rpcErr := srv.CallTool(context.Background(), "memory_dream_prepare", json.RawMessage(`{"includeAllFiles":true}`))
	if rpcErr != nil || res.IsError {
		t.Fatalf("prepare includeAllFiles failed: %v %+v", rpcErr, res)
	}
	if len(service.prepareReqs) != 1 || !service.prepareReqs[0].IncludeAllFiles {
		t.Fatalf("prepare IncludeAllFiles not forwarded: %+v", service.prepareReqs)
	}

	res, rpcErr = srv.CallTool(context.Background(), "memory_dream_propose", json.RawMessage(`{
		"bundleId": "pb-1",
		"baseHead": "abc",
		"baseRevision": "sha256:def",
		"reviewedSessionIndices": [0, 2]
	}`))
	if rpcErr != nil || res.IsError {
		t.Fatalf("propose review-only failed: %v %+v", rpcErr, res)
	}
	if len(service.proposeInputs) != 1 {
		t.Fatalf("propose calls = %d", len(service.proposeInputs))
	}
	gotIndices := service.proposeInputs[0].ReviewedSessionIndices
	if len(gotIndices) != 2 || gotIndices[0] != 0 || gotIndices[1] != 2 {
		t.Fatalf("reviewedSessionIndices = %v, want [0 2]", gotIndices)
	}

	if _, rpcErr := srv.CallTool(context.Background(), "memory_dream_propose", json.RawMessage(`{
		"baseHead": "abc",
		"baseRevision": "sha256:def",
		"reviewedSessionIndices": ["bad"]
	}`)); rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Fatalf("mistyped reviewedSessionIndices accepted: %+v", rpcErr)
	}
}

func TestMemoryAppendForwardsAnchors(t *testing.T) {
	server := newTestServer(&fakeService{})
	var appendSchema map[string]any
	for _, tool := range server.Tools() {
		if tool.Name == "memory_append" {
			appendSchema, _ = tool.InputSchema.(map[string]any)
		}
	}
	props, _ := appendSchema["properties"].(map[string]any)
	anchorsProp, ok := props["anchors"].(map[string]any)
	if !ok || anchorsProp["type"] != "array" {
		t.Fatalf("memory_append schema lacks anchors array property: %+v", props["anchors"])
	}

	service := &fakeService{
		appendResult: app.AppendEntryResult{
			Entry: app.MemoryEntryDTO{
				ID:       "sha256:e1",
				FilePath: "notes/arch.md",
				Anchors:  []string{"internal/app/entries.go#AppendEntry", "internal/vault/timeguard.go"},
			},
			Result: app.MutationResult{TransactionID: "tx-1", Commit: "deadbeef", Revision: "sha256:r1", SyncState: "local-only"},
		},
	}
	srv := newTestServer(service)
	res, rpcErr := srv.CallTool(context.Background(), "memory_append", json.RawMessage(`{
		"path": "notes/arch.md",
		"fact": "2026-12-16 Pin anchor on append",
		"anchors": ["internal/app/entries.go#AppendEntry", "internal/vault/timeguard.go"]
	}`))
	if rpcErr != nil || res.IsError {
		t.Fatalf("memory_append with anchors failed: rpcErr=%v res=%+v", rpcErr, res)
	}
	if len(service.appends) != 1 {
		t.Fatalf("appends = %d, want 1", len(service.appends))
	}
	wantAnchors := []string{"internal/app/entries.go#AppendEntry", "internal/vault/timeguard.go"}
	if !reflect.DeepEqual(service.appends[0].Anchors, wantAnchors) {
		t.Fatalf("forwarded Anchors = %v, want %v", service.appends[0].Anchors, wantAnchors)
	}

	var payload struct {
		Entry app.MemoryEntryDTO `json:"entry"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &payload); err != nil {
		t.Fatalf("decode memory_append result: %v", err)
	}
	if !reflect.DeepEqual(payload.Entry.Anchors, wantAnchors) {
		t.Fatalf("returned entry.anchors = %v, want %v", payload.Entry.Anchors, wantAnchors)
	}

	if _, rpcErr := srv.CallTool(context.Background(), "memory_append", json.RawMessage(`{
		"path": "notes/arch.md",
		"fact": "bad anchors type",
		"anchors": "pkg/a.go"
	}`)); rpcErr == nil || rpcErr.Code != codeInvalidParams {
		t.Fatalf("mistyped anchors accepted: %+v", rpcErr)
	}
}

func TestDreamProposeForwardsAnchorsAndVerified(t *testing.T) {
	service := &fakeService{
		proposeResult: dream.ProposeResult{ProposalID: "dp-anchors", Status: dream.StatusReady, Runner: dream.RunnerLocal},
	}
	srv := newTestServer(service)
	params := json.RawMessage(`{
		"bundleId": "pb-anchors",
		"baseHead": "abc123",
		"baseRevision": "sha256:def",
		"operations": [
			{
				"op": "append_entry",
				"path": "notes/arch.md",
				"fact": "2026-12-16 New anchored fact",
				"anchors": ["internal/doctor/antirot.go#StaleCodeAnchors"],
				"sessionIndices": [0]
			},
			{
				"op": "replace_entry",
				"path": "notes/arch.md",
				"targetEntryId": "sha256:old",
				"fact": "2026-12-16 Re-verified anchored fact",
				"anchors": ["internal/doctor/antirot.go#StaleHypothesis"],
				"verified": true,
				"sessionIndices": [0]
			},
			{
				"op": "replace_entry",
				"path": "notes/arch.md",
				"targetEntryId": "sha256:clear",
				"fact": "2026-12-16 Clear anchors",
				"anchors": [],
				"verified": true
			}
		]
	}`)
	res, rpcErr := srv.CallTool(context.Background(), "memory_dream_propose", params)
	if rpcErr != nil || res.IsError {
		t.Fatalf("memory_dream_propose with anchors/verified failed: rpcErr=%v res=%+v", rpcErr, res)
	}
	if len(service.proposeInputs) != 1 || len(service.proposeInputs[0].Operations) != 3 {
		t.Fatalf("propose inputs = %+v", service.proposeInputs)
	}
	ops := service.proposeInputs[0].Operations
	if !reflect.DeepEqual(ops[0].Anchors, []string{"internal/doctor/antirot.go#StaleCodeAnchors"}) || ops[0].Verified {
		t.Fatalf("op[0] = %+v", ops[0])
	}
	if !reflect.DeepEqual(ops[1].Anchors, []string{"internal/doctor/antirot.go#StaleHypothesis"}) || !ops[1].Verified {
		t.Fatalf("op[1] = %+v", ops[1])
	}
	if ops[2].Anchors == nil || len(ops[2].Anchors) != 0 || !ops[2].Verified {
		t.Fatalf("op[2] = %+v, want non-nil empty anchors and verified=true", ops[2])
	}

	for _, bad := range []string{
		`{"baseHead":"abc","baseRevision":"sha256:def","operations":[{"op":"replace_entry","path":"notes/a.md","targetEntryId":"e1","fact":"x","anchors":"bad"}]}`,
		`{"baseHead":"abc","baseRevision":"sha256:def","operations":[{"op":"replace_entry","path":"notes/a.md","targetEntryId":"e1","fact":"x","verified":"yes"}]}`,
	} {
		if _, rpcErr := srv.CallTool(context.Background(), "memory_dream_propose", json.RawMessage(bad)); rpcErr == nil || rpcErr.Code != codeInvalidParams {
			t.Fatalf("mistyped anchors/verified accepted for %s: %+v", bad, rpcErr)
		}
	}
}
