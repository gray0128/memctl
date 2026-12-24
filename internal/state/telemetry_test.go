package state

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTelemetryAnonymizationPermissionsAndZeroRepoWrites(t *testing.T) {
	stateDir := t.TempDir()
	repoDir := t.TempDir()
	repoID := "sha256:abcdef0123456789"
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	// Hit search: must NOT include zeroHitTokens, and topFiles must cap at 5.
	RecordSearch(stateDir, repoID, SearchTelemetryInput{
		Channel:            "mcp",
		SessionID:          "raw-secret-session-id-42",
		Query:              "pgbouncer pool mode",
		QTokenCount:        3,
		ProjectFiltered:    true,
		IncludeTranscripts: true,
		Total:              7,
		ZeroHit:            false,
		TopFiles: []string{
			"notes/a.md", "notes/b.md", "notes/c.md",
			"notes/d.md", "notes/e.md", "notes/f.md",
		},
		LatencyMs: 12,
		Now:       now,
	})

	// Zero-hit search with sensitive material: must redact secrets/PII/paths.
	rawZeroQuery := "sk-proj-secret1234567890 api_key=mytopsecret99 alice@example.com https://internal.example.com/tok?a=1 /Users/alice/private.txt deadbeef12345678 987654321 kubernetes rollout"
	RecordSearch(stateDir, repoID, SearchTelemetryInput{
		Channel:   "cli",
		SessionID: "raw-secret-session-id-42",
		Query:     rawZeroQuery,
		Total:     0,
		ZeroHit:   true,
		LatencyMs: 5,
		Now:       now.Add(10 * time.Second),
	})

	// Read event.
	RecordRead(stateDir, repoID, ReadTelemetryInput{
		Channel:   "mcp",
		SessionID: "raw-secret-session-id-42",
		Path:      "notes/a.md",
		Now:       now.Add(20 * time.Second),
	})

	// Verify directory & file location + permissions strictly under stateDir.
	telDir := filepath.Join(stateDir, "repos", "abcdef0123456789", "telemetry")
	dirInfo, err := os.Stat(telDir)
	if err != nil {
		t.Fatalf("stat telemetry dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("telemetry dir perm = %o, want 0700", perm)
	}

	logPath := filepath.Join(telDir, "events-2026-12-16.jsonl")
	fileInfo, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat telemetry file: %v", err)
	}
	if perm := fileInfo.Mode().Perm(); perm != 0o600 {
		t.Fatalf("telemetry file perm = %o, want 0600", perm)
	}

	// Verify zero writes inside the Git repo directory.
	repoEntries, err := os.ReadDir(repoDir)
	if err != nil {
		t.Fatalf("readdir repoDir: %v", err)
	}
	if len(repoEntries) != 0 {
		t.Fatalf("expected zero writes in repoDir, found %d entries", len(repoEntries))
	}

	rawBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read telemetry file: %v", err)
	}
	content := string(rawBytes)
	for _, forbidden := range []string{
		"raw-secret-session-id-42",
		"pgbouncer pool mode",
		"sk-proj-secret1234567890",
		"mytopsecret99",
		"alice@example.com",
		"https://internal.example.com",
		"/Users/alice/private.txt",
		"deadbeef12345678",
		"987654321",
	} {
		if strings.Contains(content, forbidden) {
			t.Fatalf("telemetry log leaked sensitive value %q:\n%s", forbidden, content)
		}
	}

	lines := strings.Split(strings.TrimSpace(content), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d JSONL lines, want 3:\n%s", len(lines), content)
	}

	var hitMap map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &hitMap); err != nil {
		t.Fatalf("unmarshal line 0: %v", err)
	}
	if _, hasZeroTokens := hitMap["zeroHitTokens"]; hasZeroTokens {
		t.Fatalf("non-zero-hit event must not contain zeroHitTokens: %s", lines[0])
	}
	if hitMap["sidHash"] != HashTelemetryValue("raw-secret-session-id-42") {
		t.Fatalf("sidHash = %v, want sha256", hitMap["sidHash"])
	}
	if hitMap["qHash"] != HashTelemetryValue("pgbouncer pool mode") {
		t.Fatalf("qHash = %v, want sha256", hitMap["qHash"])
	}
	var hitEvent TelemetryEvent
	if err := json.Unmarshal([]byte(lines[0]), &hitEvent); err != nil {
		t.Fatalf("unmarshal hitEvent: %v", err)
	}
	if len(hitEvent.TopFiles) != 5 || hitEvent.TopFiles[4] != "notes/e.md" {
		t.Fatalf("topFiles = %v, want capped at 5", hitEvent.TopFiles)
	}

	var zeroEvent TelemetryEvent
	if err := json.Unmarshal([]byte(lines[1]), &zeroEvent); err != nil {
		t.Fatalf("unmarshal zeroEvent: %v", err)
	}
	if !zeroEvent.ZeroHit {
		t.Fatal("expected zeroHit=true")
	}
	gotTokens := strings.Join(zeroEvent.ZeroHitTokens, ",")
	if !strings.Contains(gotTokens, "kubernetes") || !strings.Contains(gotTokens, "rollout") {
		t.Fatalf("expected safe tokens kubernetes/rollout in zeroHitTokens, got %v", zeroEvent.ZeroHitTokens)
	}
}

func TestTelemetryOptOutAndEmptySkips(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	repoID := "sha256:optout123"

	for _, disabled := range []string{"0", "false", "FALSE", "off", "no", " No "} {
		t.Run("disabled_"+strings.TrimSpace(disabled), func(t *testing.T) {
			stateDir := t.TempDir()
			t.Setenv(EnvTelemetry, disabled)
			RecordSearch(stateDir, repoID, SearchTelemetryInput{
				Channel: "cli",
				Query:   "hello",
				ZeroHit: true,
				Now:     now,
			})
			RecordRead(stateDir, repoID, ReadTelemetryInput{
				Channel: "cli",
				Path:    "MEMORY.md",
				Now:     now,
			})
			entries, err := os.ReadDir(stateDir)
			if err != nil {
				t.Fatalf("readdir: %v", err)
			}
			if len(entries) != 0 {
				t.Fatalf("opt-out %q still wrote files to stateDir: %v", disabled, entries)
			}
		})
	}

	// Empty stateDir, empty query, and unwritable stateDir must never panic or create files.
	stateDir := t.TempDir()
	RecordSearch("", repoID, SearchTelemetryInput{Query: "hello", Now: now})
	RecordSearch(stateDir, repoID, SearchTelemetryInput{Query: "   ", Now: now})
	RecordRead("", repoID, ReadTelemetryInput{Path: "MEMORY.md", Now: now})
	RecordRead(stateDir, repoID, ReadTelemetryInput{Path: "   ", Now: now})
	if entries, err := os.ReadDir(stateDir); err != nil || len(entries) != 0 {
		t.Fatalf("empty query/path created unexpected files: %v (err=%v)", entries, err)
	}

	fileAsDir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(fileAsDir, []byte("x"), 0o600); err != nil {
		t.Fatalf("write sentinel file: %v", err)
	}
	RecordSearch(fileAsDir, repoID, SearchTelemetryInput{Query: "fail-safe", Now: now})
	RecordRead(fileAsDir, repoID, ReadTelemetryInput{Path: "MEMORY.md", Now: now})
}

func TestTelemetryCorrelationWithin60Seconds(t *testing.T) {
	stateDir := t.TempDir()
	repoID := "sha256:corr123"
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	// S1 (sessA): hit notes/a.md, followed at +30s by S2 (distinct query) and read of notes/a.md at +20s.
	RecordSearch(stateDir, repoID, SearchTelemetryInput{
		Channel:   "mcp",
		SessionID: "sessA",
		Query:     "first query",
		Total:     1,
		TopFiles:  []string{"notes/a.md"},
		Now:       base,
	})
	RecordRead(stateDir, repoID, ReadTelemetryInput{
		Channel:   "mcp",
		SessionID: "sessA",
		Path:      "notes/a.md",
		Now:       base.Add(20 * time.Second),
	})
	// Duplicate read for same search must not double-count searchToRead.
	RecordRead(stateDir, repoID, ReadTelemetryInput{
		Channel:   "mcp",
		SessionID: "sessA",
		Path:      "notes/a.md",
		Now:       base.Add(25 * time.Second),
	})

	// S2 (sessA at +30s): reformulation of S1, zero-hit. Also followed at +60s (+90s total) by S3 (boundary inclusive).
	RecordSearch(stateDir, repoID, SearchTelemetryInput{
		Channel:   "mcp",
		SessionID: "sessA",
		Query:     "second query alpha",
		Total:     0,
		ZeroHit:   true,
		Now:       base.Add(30 * time.Second),
	})

	// S3 (sessA at +90s, i.e. +60s after S2): exact 60s boundary from S2 -> S2 counts as reformulated.
	// S3 has topFiles=["notes/b.md"], read happens at +61s after S3 (outside 60s) AND by sessB at +10s (wrong session).
	RecordSearch(stateDir, repoID, SearchTelemetryInput{
		Channel:   "cli",
		SessionID: "sessA",
		Query:     "third query alpha",
		Total:     1,
		TopFiles:  []string{"notes/b.md"},
		Now:       base.Add(90 * time.Second),
	})
	RecordRead(stateDir, repoID, ReadTelemetryInput{
		Channel:   "cli",
		SessionID: "sessB",
		Path:      "notes/b.md",
		Now:       base.Add(100 * time.Second),
	})
	RecordRead(stateDir, repoID, ReadTelemetryInput{
		Channel:   "cli",
		SessionID: "sessA",
		Path:      "notes/b.md",
		Now:       base.Add(151 * time.Second),
	})

	// S4 (sessA at +151s, i.e. +61s after S3): outside 60s from S3 -> S3 NOT reformulated.
	// Identical query repeated at +160s -> S4 NOT reformulated.
	RecordSearch(stateDir, repoID, SearchTelemetryInput{
		Channel:   "cli",
		SessionID: "sessA",
		Query:     "fourth zero query alpha",
		Total:     0,
		ZeroHit:   true,
		Now:       base.Add(151 * time.Second),
	})
	RecordSearch(stateDir, repoID, SearchTelemetryInput{
		Channel:   "cli",
		SessionID: "sessA",
		Query:     "fourth zero query alpha",
		Total:     0,
		ZeroHit:   true,
		Now:       base.Add(160 * time.Second),
	})

	// S5 (empty sid at +165s) + S6 (empty sid at +170s): empty sidHash must NOT correlate for reformulation.
	RecordSearch(stateDir, repoID, SearchTelemetryInput{
		Channel: "cli",
		Query:   "anon one",
		Total:   1,
		Now:     base.Add(165 * time.Second),
	})
	RecordSearch(stateDir, repoID, SearchTelemetryInput{
		Channel: "cli",
		Query:   "anon two",
		Total:   1,
		Now:     base.Add(170 * time.Second),
	})

	// Old event 8 days ago: excluded from 7-day summary.
	RecordSearch(stateDir, repoID, SearchTelemetryInput{
		Channel: "cli",
		Query:   "stale event",
		ZeroHit: true,
		Now:     base.Add(-8 * 24 * time.Hour),
	})

	summary := SummarizeTelemetry(stateDir, repoID, base.Add(10*time.Minute), 7)
	if summary.TotalSearches != 7 {
		t.Fatalf("TotalSearches = %d, want 7", summary.TotalSearches)
	}
	if summary.TotalReads != 4 {
		t.Fatalf("TotalReads = %d, want 4", summary.TotalReads)
	}
	if summary.ZeroHitSearches != 3 {
		t.Fatalf("ZeroHitSearches = %d, want 3", summary.ZeroHitSearches)
	}
	assertClose(t, "ZeroHitRate", summary.ZeroHitRate, 3.0/7.0)
	// S1 and S2 were reformulated -> 2 / 7.
	assertClose(t, "QueryReformulationRate", summary.QueryReformulationRate, 2.0/7.0)
	// Only S1 had a matching read of topFiles within 60s -> 1 / 7.
	assertClose(t, "SearchToReadRate", summary.SearchToReadRate, 1.0/7.0)

	if len(summary.TopZeroHitTokens) == 0 || summary.TopZeroHitTokens[0].Token != "alpha" || summary.TopZeroHitTokens[0].Count != 3 {
		t.Fatalf("TopZeroHitTokens = %+v, want alpha:3 first", summary.TopZeroHitTokens)
	}
	if summary.ChannelCounts["mcp"] != 4 || summary.ChannelCounts["cli"] != 7 {
		t.Fatalf("ChannelCounts = %+v, want mcp=4 cli=7", summary.ChannelCounts)
	}
}

func TestTelemetryPrunesFilesOlderThan30Days(t *testing.T) {
	stateDir := t.TempDir()
	repoID := "sha256:prune123"
	telDir := TelemetryDir(stateDir, repoID)
	if err := os.MkdirAll(telDir, 0o700); err != nil {
		t.Fatalf("mkdir telemetry: %v", err)
	}

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	expired31 := filepath.Join(telDir, "events-2026-11-15.jsonl")
	expired45 := filepath.Join(telDir, "events-2026-11-01.jsonl")
	boundary30 := filepath.Join(telDir, "events-2026-11-16.jsonl")
	recent1 := filepath.Join(telDir, "events-2026-12-15.jsonl")
	unrelated := filepath.Join(telDir, "keep.txt")

	for _, p := range []string{expired31, expired45, boundary30, recent1, unrelated} {
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatalf("seed %s: %v", p, err)
		}
	}

	// SummarizeTelemetry must stay read-only and NOT prune.
	_ = SummarizeTelemetry(stateDir, repoID, now, 7)
	if _, err := os.Stat(expired31); err != nil {
		t.Fatalf("SummarizeTelemetry must not delete files: %v", err)
	}

	// Recording a new event opportunistically prunes files > 30 days old.
	RecordSearch(stateDir, repoID, SearchTelemetryInput{
		Channel: "cli",
		Query:   "trigger prune",
		Total:   1,
		Now:     now,
	})

	for _, gone := range []string{expired31, expired45} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be pruned, stat err = %v", gone, err)
		}
	}
	for _, kept := range []string{boundary30, recent1, unrelated, filepath.Join(telDir, "events-2026-12-16.jsonl")} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected %s to be kept, stat err = %v", kept, err)
		}
	}
}

func assertClose(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s = %.6f, want %.6f", name, got, want)
	}
}

func TestTelemetryEmptySessionDoesNotMatchSearchToRead(t *testing.T) {
	stateDir := t.TempDir()
	repoID := "sha256:emptysid123"
	base := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)

	RecordSearch(stateDir, repoID, SearchTelemetryInput{
		Channel:  "web",
		Query:    "alpha",
		Total:    1,
		TopFiles: []string{"notes/alpha.md"},
		Now:      base,
	})
	RecordRead(stateDir, repoID, ReadTelemetryInput{
		Channel: "web",
		Path:    "notes/alpha.md",
		Now:     base.Add(10 * time.Second),
	})

	summary := SummarizeTelemetry(stateDir, repoID, base.Add(time.Minute), 7)
	if summary.TotalSearches != 1 || summary.TotalReads != 1 {
		t.Fatalf("counts = %d/%d, want 1/1", summary.TotalSearches, summary.TotalReads)
	}
	assertClose(t, "SearchToReadRate", summary.SearchToReadRate, 0)
}
