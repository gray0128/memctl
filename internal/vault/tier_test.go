package vault

import (
	"testing"
	"time"
)

func TestIsArchiveNotePathAndFileTier(t *testing.T) {
	positives := []string{
		"notes/archive-memctl.md",
		"notes/archive-memctl-p1.md",
		"notes/ARCHIVE-Maint-HMI-P12.MARKDOWN",
		"./notes/archive-x.md",
		"notes/daily-work-log-2026-w51.md",
		"notes/daily-work-log-2026-w01a.md",
		"notes/DAILY-WORK-LOG-2026-W52Z.markdown",
	}
	for _, p := range positives {
		if !IsArchiveNotePath(p) {
			t.Errorf("IsArchiveNotePath(%q) = false, want true", p)
		}
		if got := FileTier(p); got != TierArchive {
			t.Errorf("FileTier(%q) = %q, want %q", p, got, TierArchive)
		}
		if IsProjectNotePath(p, "archive") || IsProjectNotePath(p, "daily") || IsProjectNotePath(p, "memctl") {
			t.Errorf("IsProjectNotePath(%q, ...) = true for archive path, want false", p)
		}
	}

	negatives := []string{
		"MEMORY.md",
		"archive-memctl.md",
		"notes/archive-.md",
		"notes/archive.md",
		"notes/my-archive-memctl.md",
		"notes/sub/archive-memctl.md",
		"notes/archive-memctl/nested.md",
		"notes/archive-memctl.txt",
		"notes/daily-work-log-2026-w5.md",
		"notes/daily-work-log-2026-w511.md",
		"notes/daily-work-log-2026-w51ab.md",
		"notes/daily-work-log-2026-m12.md",
	}
	for _, p := range negatives {
		if IsArchiveNotePath(p) {
			t.Errorf("IsArchiveNotePath(%q) = true, want false", p)
		}
		if got := FileTier(p); got != TierActive {
			t.Errorf("FileTier(%q) = %q, want %q", p, got, TierActive)
		}
	}
}

func TestArchiveMatchesProject(t *testing.T) {
	projectFiles := map[string]bool{
		"notes/custom-topic.md": true,
	}
	backlinks := map[string][]string{
		"notes/archive-opaque-p1.md":   {"notes/custom-topic.md"},
		"notes/archive-by-stem.md":     {"notes/my-svc.md"},
		"notes/archive-root-only.md":   {"MEMORY.md"},
		"notes/archive-chain-only.md":  {"notes/archive-opaque-p1.md"},
		"notes/archive-unrelated.md":   {"notes/other.md"},
		"notes/archive-my-svc-p2.md":   {},
		"notes/archive-my-svc-misc.md": {},
	}

	cases := []struct {
		arch    string
		project string
		want    bool
	}{
		{"notes/archive-opaque-p1.md", "my-svc", true},    // backlink from projectFiles
		{"notes/archive-by-stem.md", "my-svc", true},      // backlink from IsProjectNotePath
		{"notes/archive-root-only.md", "my-svc", false},   // MEMORY.md ignored
		{"notes/archive-chain-only.md", "my-svc", false},  // archive source ignored
		{"notes/archive-unrelated.md", "my-svc", false},   // unrelated source
		{"notes/archive-my-svc.md", "MY-SVC", true},       // stem fallback exact
		{"notes/archive-my-svc-p2.md", "my-svc", true},    // stem fallback -p<digits>
		{"notes/archive-my-svc-misc.md", "my-svc", false}, // non-numeric suffix not fallback
		{"notes/my-svc.md", "my-svc", false},              // not an archive path
	}
	for _, tc := range cases {
		if got := ArchiveMatchesProject(tc.arch, tc.project, projectFiles, backlinks); got != tc.want {
			t.Errorf("ArchiveMatchesProject(%q, %q) = %v, want %v", tc.arch, tc.project, got, tc.want)
		}
	}
}

func TestSearchTierMultipliersAndArchiveStemStripping(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	entries := []MemoryEntry{
		{
			FilePath:   "notes/archive-svc-p1.md",
			LineNumber: 1,
			Heading:    "Runtime",
			FactText:   "gateway timeout policy is 30 seconds",
			AddedDate:  "2026-12-20",
			Kind:       KindEvent,
		},
		{
			FilePath:   "notes/svc.md",
			LineNumber: 1,
			Heading:    "Runtime",
			FactText:   "gateway timeout policy is 30 seconds",
			AddedDate:  "2026-12-20",
			Status:     StatusHypothesis,
		},
		{
			FilePath:   "notes/svc.md",
			LineNumber: 2,
			Heading:    "Runtime",
			FactText:   "gateway timeout policy is 30 seconds",
			AddedDate:  "2026-12-20",
			Kind:       KindEvent,
		},
		{
			FilePath:   "notes/svc.md",
			LineNumber: 3,
			Heading:    "Runtime",
			FactText:   "gateway timeout policy is 30 seconds",
			AddedDate:  "2026-12-20",
			Kind:       KindState,
		},
		{
			FilePath:   "notes/archive-svc-p2.md",
			LineNumber: 1,
			Heading:    "Incidents",
			FactText:   "historical deadlock token zyxwvut99 occurred once",
			AddedDate:  "2026-10-01",
			Kind:       KindEvent,
		},
	}

	scored := RankEntries(entries, "gateway timeout policy", now)
	if len(scored) != 4 {
		t.Fatalf("scored len = %d, want 4", len(scored))
	}
	// Expected ordering: active state (1.00) > active event (0.85) > hypothesis (0.75) > archive (0.45).
	wantLines := []int{3, 2, 1, 1}
	wantFiles := []string{"notes/svc.md", "notes/svc.md", "notes/svc.md", "notes/archive-svc-p1.md"}
	for i := range scored {
		if scored[i].Entry.FilePath != wantFiles[i] || scored[i].Entry.LineNumber != wantLines[i] {
			t.Fatalf("rank %d = %s:%d (score=%.4f), want %s:%d",
				i, scored[i].Entry.FilePath, scored[i].Entry.LineNumber, scored[i].Score, wantFiles[i], wantLines[i])
		}
		if i > 0 && scored[i-1].Score <= scored[i].Score {
			t.Fatalf("scores not strictly decreasing: %v >= %v", scored[i].Score, scored[i-1].Score)
		}
	}

	// Searching "archive" must not match archive notes solely because of the "archive-" prefix.
	archiveQuery := RankEntries(entries, "archive", now)
	if len(archiveQuery) != 0 {
		t.Fatalf("query 'archive' matched %+v; expected archive- prefix to be stripped", archiveQuery)
	}

	// Unique historical term in cold archive still ranks FullMatch first.
	unique := RankEntries(entries, "zyxwvut99", now)
	if len(unique) != 1 || !unique[0].FullMatch || unique[0].Entry.FilePath != "notes/archive-svc-p2.md" {
		t.Fatalf("unique archive query = %+v", unique)
	}
}
