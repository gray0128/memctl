package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestTelemetrySummaryHotResidency(t *testing.T) {
	t.Parallel()
	service, repo := newTestService(t)
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, service, ctx, "MEMORY.md", "# Memory\n\n## Index\n"+
		"- [[notes/hot-hit]] — hot hit [project: alpha]\n"+
		"- [[notes/hot-cold]] — never hit [project: alpha]\n"+
		"- [[notes/bare-high]]\n"+
		"- [[notes/no-proj-high]] — summary only\n")
	writeFile(t, service, ctx, "notes/hot-hit.md", "# Hot Hit\n\n- needle_alpha fact [source: agent://d/c/s1; added: 2026-12-24; kind: state]\n")
	writeFile(t, service, ctx, "notes/hot-cold.md", "# Hot Cold\n\n- unused fact [source: agent://d/c/s1; added: 2026-12-24; kind: state]\n")
	writeFile(t, service, ctx, "notes/bare-high.md", "# Bare High\n\n- bare fact [source: agent://d/c/s1; added: 2026-12-24; kind: state]\n")
	writeFile(t, service, ctx, "notes/no-proj-high.md", "# No Proj High\n\n- no proj fact [source: agent://d/c/s1; added: 2026-12-24; kind: state]\n")
	writeFile(t, service, ctx, "notes/unindexed-high.md", "# Unindexed High\n\n- unindexed fact [source: agent://d/c/s1; added: 2026-12-24; kind: state]\n")
	writeFile(t, service, ctx, "notes/archive-alpha-p1.md", "# Archive\n\n- old event [source: agent://d/c/s0; added: 2025-01-01; kind: event]\n")

	cliCtx := WithTelemetryContext(ctx, "cli", "sid-1")
	if _, err := service.ListEntries(cliCtx, EntryQuery{Q: "needle_alpha"}); err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	for _, p := range []string{
		"notes/bare-high.md", "notes/bare-high.md",
		"notes/no-proj-high.md", "notes/no-proj-high.md",
		"notes/unindexed-high.md", "notes/unindexed-high.md",
		// Cold archive reads must not be flagged as unindexed active files.
		"notes/archive-alpha-p1.md", "notes/archive-alpha-p1.md",
	} {
		if _, err := service.ReadFile(cliCtx, p); err != nil {
			t.Fatalf("ReadFile(%s): %v", p, err)
		}
	}

	summary := service.TelemetrySummary(7)
	wantZero := []string{"notes/hot-cold.md"}
	if !reflect.DeepEqual(summary.HotFilesZeroSearchHits, wantZero) {
		t.Fatalf("HotFilesZeroSearchHits = %v, want %v", summary.HotFilesZeroSearchHits, wantZero)
	}
	wantHigh := []string{"notes/bare-high.md", "notes/no-proj-high.md", "notes/unindexed-high.md"}
	if !reflect.DeepEqual(summary.HighReadUnindexedOrUntaggedFiles, wantHigh) {
		t.Fatalf("HighReadUnindexedOrUntaggedFiles = %v, want %v", summary.HighReadUnindexedOrUntaggedFiles, wantHigh)
	}
}
