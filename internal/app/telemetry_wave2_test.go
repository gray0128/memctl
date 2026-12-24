package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/hookio"
	"github.com/gray0128/memctl/internal/state"
)

func TestTelemetryNoInternalAppReadsAndExplicitChannelAttribution(t *testing.T) {
	service, repo := newTestService(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	service.SetClock(fixedClock(t, now))

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, service, ctx, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/alpha]] — Alpha service\n")
	writeFile(t, service, ctx, "notes/alpha.md", "# Alpha\n\n- telemetry_probe_fact uses WAL mode [source: agent://d/c/s1; added: 2026-12-24; kind: state]\n")

	ws := filepath.Join(t.TempDir(), "alpha")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := git.Init(ctx, ws); err != nil {
		t.Fatal(err)
	}

	// PrepareSession performs internal App.ReadFile calls; it must emit 0 read telemetry events.
	if _, err := service.PrepareSession(ctx, SessionOptions{
		Agent:     "antigravity",
		SessionID: "sess-internal",
		Cwd:       ws,
	}); err != nil {
		t.Fatalf("PrepareSession: %v", err)
	}
	afterSession := service.TelemetrySummary(7)
	if afterSession.TotalReads != 0 {
		t.Fatalf("PrepareSession emitted %d read telemetry events, want 0 (channels=%+v)", afterSession.TotalReads, afterSession.ChannelCounts)
	}

	// Explicit CLI search+read using ANTIGRAVITY_CONVERSATION_ID attributes sidHash and computes SearchToReadRate > 0.
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "agy-conv-telemetry-1")
	cliSID := hookio.ResolveSID("", os.Getenv, hookio.Input{})
	if cliSID != "agy-conv-telemetry-1" {
		t.Fatalf("ResolveSID = %q, want agy-conv-telemetry-1", cliSID)
	}
	cliCtx := WithTelemetryContext(ctx, "cli", cliSID)
	if _, err := service.ListEntries(cliCtx, EntryQuery{Q: "telemetry_probe_fact"}); err != nil {
		t.Fatalf("ListEntries cli: %v", err)
	}
	if _, err := service.ReadFile(cliCtx, "notes/alpha.md"); err != nil {
		t.Fatalf("ReadFile cli: %v", err)
	}

	// Explicit MCP search+read with sid.
	mcpCtx := WithTelemetryContext(ctx, "mcp", "mcp-sid-telemetry-2")
	if _, err := service.ListEntries(mcpCtx, EntryQuery{Q: "telemetry_probe_fact"}); err != nil {
		t.Fatalf("ListEntries mcp: %v", err)
	}
	if _, err := service.ReadFile(mcpCtx, "notes/alpha.md"); err != nil {
		t.Fatalf("ReadFile mcp: %v", err)
	}

	summary := state.SummarizeTelemetry(service.StateDir(), config.RepoID(service.RepoPath()), now.Add(time.Minute), 7)
	if summary.TotalSearches != 2 || summary.TotalReads != 2 {
		t.Fatalf("summary counts = searches:%d reads:%d, want 2/2", summary.TotalSearches, summary.TotalReads)
	}
	if summary.SearchToReadRate != 1.0 {
		t.Fatalf("SearchToReadRate = %v, want 1.0", summary.SearchToReadRate)
	}
	if summary.ChannelCounts["cli"] != 2 || summary.ChannelCounts["mcp"] != 2 {
		t.Fatalf("ChannelCounts = %+v, want cli=2 mcp=2", summary.ChannelCounts)
	}
	if summary.ChannelCounts["app"] != 0 {
		t.Fatalf("unexpected app channel noise: %+v", summary.ChannelCounts)
	}
}
