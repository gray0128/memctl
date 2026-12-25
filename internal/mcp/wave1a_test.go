package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/app"
)

func TestM16AppendDetailsReplaceAndDelete(t *testing.T) {
	service := &fakeService{
		appendResult: app.AppendEntryResult{
			Entry: app.MemoryEntryDTO{
				ID:          "sha256:new",
				FilePath:    "notes/a.md",
				LineNumber:  3,
				FactText:    "api uses :9090",
				DetailLines: []string{"  check port"},
			},
			Result:       app.MutationResult{TransactionID: "tx-1", Commit: "c-1", Revision: "r-1", SyncState: "local_only"},
			IndexUpdated: true,
			Warnings:     []string{"soft length warn"},
			ConflictCandidates: []app.ConflictCandidateDTO{{
				EntryID:    "sha256:old",
				FilePath:   "notes/a.md",
				LineNumber: 2,
				FactText:   "api uses :8080",
				Reason:     "port divergence",
			}},
		},
		replaceResult: app.ReplaceEntryResult{
			Entry:  app.MemoryEntryDTO{ID: "sha256:rep", FilePath: "notes/a.md", LineNumber: 2, FactText: "updated"},
			Result: app.MutationResult{TransactionID: "tx-2", Commit: "c-2", Revision: "r-2", SyncState: "local_only"},
		},
		removeResult: app.MutationResult{TransactionID: "tx-3", Commit: "c-3", Revision: "r-3", SyncState: "local_only"},
	}
	server := newTestServer(service)

	// 1. memory_append forwards detailLines and serializes warnings/conflictCandidates.
	res, rpcErr := server.CallTool(context.Background(), "memory_append", json.RawMessage(
		`{"path":"notes/a.md","fact":"api uses :9090","detailLines":["check port"]}`,
	))
	if rpcErr != nil || res.IsError {
		t.Fatalf("memory_append failed: rpcErr=%v res=%+v", rpcErr, res)
	}
	if len(service.appends) != 1 || len(service.appends[0].DetailLines) != 1 {
		t.Fatalf("unexpected AppendEntry request: %+v", service.appends)
	}
	if !strings.Contains(res.Content[0].Text, `"soft length warn"`) || !strings.Contains(res.Content[0].Text, `"port divergence"`) {
		t.Fatalf("memory_append response missing warnings/conflictCandidates: %s", res.Content[0].Text)
	}

	// 2. memory_replace preserves tri-state nil vs empty slice vs empty string.
	res, rpcErr = server.CallTool(context.Background(), "memory_replace", json.RawMessage(
		`{"path":"notes/a.md","entryId":"sha256:old","fact":"updated","detailLines":[],"until":"","verified":true}`,
	))
	if rpcErr != nil || res.IsError {
		t.Fatalf("memory_replace failed: rpcErr=%v res=%+v", rpcErr, res)
	}
	req := service.replaces[0]
	if req.DetailLines == nil || len(*req.DetailLines) != 0 {
		t.Fatalf("expected non-nil empty DetailLines slice, got %#v", req.DetailLines)
	}
	if req.Until == nil || *req.Until != "" {
		t.Fatalf("expected non-nil empty Until string, got %#v", req.Until)
	}
	if req.Anchors != nil {
		t.Fatalf("expected nil Anchors when omitted, got %#v", req.Anchors)
	}
	if !req.Verified {
		t.Fatal("expected Verified=true")
	}

	// 3. memory_delete strictly rejects unknown forceDeleteEvent field.
	_, rpcErr = server.CallTool(context.Background(), "memory_delete", json.RawMessage(
		`{"path":"notes/a.md","entryId":"sha256:old","forceDeleteEvent":true}`,
	))
	if rpcErr == nil {
		t.Fatal("expected JSON-RPC error when forceDeleteEvent is passed to memory_delete")
	}

	// 4. memory_delete succeeds without forceDeleteEvent.
	res, rpcErr = server.CallTool(context.Background(), "memory_delete", json.RawMessage(
		`{"path":"notes/a.md","entryId":"sha256:old","reason":"stale"}`,
	))
	if rpcErr != nil || res.IsError {
		t.Fatalf("memory_delete failed: rpcErr=%v res=%+v", rpcErr, res)
	}
	if len(service.removes) != 1 || service.removes[0].Reason != "stale" || service.removes[0].ForceDeleteEvent {
		t.Fatalf("unexpected RemoveEntry request: %+v", service.removes)
	}

	// 5. XOR check on entryId vs targetRawLine.
	res, rpcErr = server.CallTool(context.Background(), "memory_delete", json.RawMessage(
		`{"path":"notes/a.md"}`,
	))
	if rpcErr != nil || !res.IsError || !strings.Contains(res.Content[0].Text, "INVALID_ARGUMENT") {
		t.Fatalf("expected INVALID_ARGUMENT error for missing locator: rpcErr=%v res=%+v", rpcErr, res)
	}
}
