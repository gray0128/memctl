package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/state"
)

func TestPrintDoctorTelemetryHotResidency(t *testing.T) {
	var buf bytes.Buffer
	printDoctorTelemetry(&buf, state.TelemetrySummary{
		Days:                             7,
		Since:                            "2026-12-17",
		Until:                            "2026-12-24",
		TotalSearches:                    2,
		TotalReads:                       4,
		ChannelCounts:                    map[string]int{"cli": 6},
		HotFilesZeroSearchHits:           []string{"notes/cold.md"},
		HighReadUnindexedOrUntaggedFiles: []string{"notes/unindexed.md"},
	})
	out := buf.String()
	if !strings.Contains(out, "hotFilesZeroSearchHits: notes/cold.md") {
		t.Fatalf("missing hotFilesZeroSearchHits in:\n%s", out)
	}
	if !strings.Contains(out, "highReadUnindexedOrUntaggedFiles: notes/unindexed.md") {
		t.Fatalf("missing highReadUnindexedOrUntaggedFiles in:\n%s", out)
	}
}
