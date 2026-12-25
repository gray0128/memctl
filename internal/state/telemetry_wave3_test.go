package state

import (
	"reflect"
	"testing"
)

func TestEnrichTelemetryHotResidency(t *testing.T) {
	// No-op when totalSearches + totalReads == 0.
	empty := TelemetrySummary{TotalSearches: 0, TotalReads: 0}
	EnrichTelemetryHotResidency(&empty, []TelemetryEvent{}, []string{"notes/a.md"}, map[string]IndexEntryInfo{})
	if len(empty.HotFilesZeroSearchHits) != 0 || len(empty.HighReadUnindexedOrUntaggedFiles) != 0 {
		t.Fatalf("expected no-op on zero activity, got %+v", empty)
	}

	summary := TelemetrySummary{TotalSearches: 1, TotalReads: 7}
	events := []TelemetryEvent{
		{Event: TelemetryEventSearch, TopFiles: []string{"notes/searched.md"}},
		{Event: TelemetryEventRead, Path: "notes/read-once-hot.md"},
		{Event: TelemetryEventRead, Path: "notes/unindexed.md"},
		{Event: TelemetryEventRead, Path: "notes/unindexed.md"},
		{Event: TelemetryEventRead, Path: "notes/no-summary.md"},
		{Event: TelemetryEventRead, Path: "notes/no-summary.md"},
		{Event: TelemetryEventRead, Path: "notes/no-project.md"},
		{Event: TelemetryEventRead, Path: "notes/no-project.md"},
		{Event: TelemetryEventRead, Path: "notes/good.md"},
		{Event: TelemetryEventRead, Path: "notes/good.md"},
		{Event: TelemetryEventRead, Path: "MEMORY.md"},
		{Event: TelemetryEventRead, Path: "MEMORY.md"},
	}
	top20 := []string{
		"notes/searched.md",
		"notes/read-once-hot.md",
		"notes/cold-1.md",
		"notes/cold-2.md",
	}
	indexed := map[string]IndexEntryInfo{
		"notes/searched.md":      {HasSummary: true, HasProjectTag: true},
		"notes/read-once-hot.md": {HasSummary: true, HasProjectTag: true},
		"notes/cold-1.md":        {HasSummary: true, HasProjectTag: true},
		"notes/cold-2.md":        {HasSummary: true, HasProjectTag: true},
		"notes/no-summary.md":    {HasSummary: false, HasProjectTag: true},
		"notes/no-project.md":    {HasSummary: true, HasProjectTag: false},
		"notes/good.md":          {HasSummary: true, HasProjectTag: true},
	}

	EnrichTelemetryHotResidency(&summary, events, top20, indexed)

	wantZero := []string{"notes/cold-1.md", "notes/cold-2.md"}
	if !reflect.DeepEqual(summary.HotFilesZeroSearchHits, wantZero) {
		t.Fatalf("HotFilesZeroSearchHits = %v, want %v", summary.HotFilesZeroSearchHits, wantZero)
	}
	wantHigh := []string{"notes/no-project.md", "notes/no-summary.md", "notes/unindexed.md"}
	if !reflect.DeepEqual(summary.HighReadUnindexedOrUntaggedFiles, wantHigh) {
		t.Fatalf("HighReadUnindexedOrUntaggedFiles = %v, want %v", summary.HighReadUnindexedOrUntaggedFiles, wantHigh)
	}
}
