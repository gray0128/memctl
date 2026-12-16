package corpus

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMergeExistingDigestRetainsUnconsumedTurnsOnCompactionShrink(t *testing.T) {
	existing := Digest{
		SchemaVersion: SchemaVersion,
		Agent:         "claude-code",
		SessionID:     "sess-compact",
		Date:          "2026-12-16",
		UpdatedAt:     "2026-12-16T01:00:00Z",
		CwdBase:       "memctl",
		CwdKey:        "sha256:repo",
		Turns: []Turn{
			{User: "investigate timeout", Tools: []string{"Bash(psql)"}, ToolOutcomes: []string{"psql -> failed: unrecognized parameter pool_timeout"}, Assistant: "checked db"},
			{User: "fix timeout", Tools: []string{"Bash(go test)"}, ToolOutcomes: []string{"go test ./... -> ok: ok"}, Assistant: "fixed"},
			{User: "verify build", Assistant: "built"},
			{User: "check status", Assistant: "clean"},
		},
	}

	// Case 1: Host compaction replaces earlier turns with a summary + new turn (len(next) < len(existing)).
	compacted := Digest{
		SchemaVersion: SchemaVersion,
		Agent:         "claude-code",
		SessionID:     "sess-compact",
		Date:          "2026-12-16",
		UpdatedAt:     "2026-12-16T02:00:00Z",
		CwdBase:       "memctl",
		CwdKey:        "sha256:repo",
		Turns: []Turn{
			{User: "compacted summary", Assistant: "resumed after compact"},
			{User: "post-compact follow-up", Assistant: "done"},
		},
	}

	merged := mergeExistingDigest(existing, compacted)
	if len(merged.Turns) != 6 {
		t.Fatalf("merged turns = %d, want 6: %+v", len(merged.Turns), merged.Turns)
	}
	if len(merged.Turns[0].ToolOutcomes) != 1 || !strings.Contains(merged.Turns[0].ToolOutcomes[0], "psql -> failed") {
		t.Fatalf("lost pre-compact failed ToolOutcome: %+v", merged.Turns[0])
	}
	if len(merged.Turns[1].ToolOutcomes) != 1 || !strings.Contains(merged.Turns[1].ToolOutcomes[0], "go test ./... -> ok") {
		t.Fatalf("lost pre-compact verify ToolOutcome: %+v", merged.Turns[1])
	}
	if merged.Turns[4].User != "compacted summary" || merged.Turns[5].User != "post-compact follow-up" {
		t.Fatalf("post-compact turns not appended in order: %+v", merged.Turns[4:])
	}

	// Re-syncing after a new post-compact turn must be idempotent without duplicating pre-compact turns.
	nextSync := compacted
	nextSync.Turns = append(append([]Turn(nil), compacted.Turns...), Turn{User: "another turn", Assistant: "ok"})
	mergedAgain := mergeExistingDigest(merged, nextSync)
	if len(mergedAgain.Turns) != 7 {
		t.Fatalf("re-sync turns = %d, want 7 (no duplicates): %+v", len(mergedAgain.Turns), mergedAgain.Turns)
	}

	// Case 2: Host rollover keeps only tail turns [T2, T3].
	tailOnly := compacted
	tailOnly.Turns = []Turn{existing.Turns[2], existing.Turns[3]}
	mergedTail := mergeExistingDigest(existing, tailOnly)
	if !turnsEqual(mergedTail.Turns, existing.Turns) {
		t.Fatalf("tail rollover turns = %+v, want %+v", mergedTail.Turns, existing.Turns)
	}
}

func TestMergeExistingDigestRetainsOmittedToolOutcomes(t *testing.T) {
	existing := Digest{
		SchemaVersion: SchemaVersion,
		Agent:         "codex",
		SessionID:     "sess-outcomes",
		Date:          "2026-12-16",
		UpdatedAt:     "2026-12-16T01:00:00Z",
		CwdBase:       "memctl",
		CwdKey:        "sha256:repo",
		Turns: []Turn{
			{
				User:         "run migration",
				Tools:        []string{"Bash(psql)"},
				ToolOutcomes: []string{"psql -> failed: syntax error", "go test ./... -> ok: pass"},
				Assistant:    "repaired",
			},
			{
				User:         "re-run tests",
				Tools:        []string{"Bash(go test)"},
				ToolOutcomes: []string{"go test ./... -> ok: all green"},
				Assistant:    "passed",
			},
		},
	}

	// Same or larger turn count where earlier turns lost their ToolOutcomes.
	stripped := Digest{
		SchemaVersion: SchemaVersion,
		Agent:         "codex",
		SessionID:     "sess-outcomes",
		Date:          "2026-12-16",
		UpdatedAt:     "2026-12-16T02:00:00Z",
		Turns: []Turn{
			{User: "run migration", Assistant: "repaired"},
			{User: "re-run tests", Tools: []string{"Bash(go test)"}, Assistant: "passed"},
			{User: "wrap up", Assistant: "done"},
		},
	}

	merged := mergeExistingDigest(existing, stripped)
	if len(merged.Turns) != 3 {
		t.Fatalf("turns = %d, want 3: %+v", len(merged.Turns), merged.Turns)
	}
	if len(merged.Turns[0].ToolOutcomes) != 2 {
		t.Fatalf("turn 0 ToolOutcomes = %v, want 2 retained", merged.Turns[0].ToolOutcomes)
	}
	if len(merged.Turns[0].Tools) != 1 || merged.Turns[0].Tools[0] != "Bash(psql)" {
		t.Fatalf("turn 0 Tools = %v, want retained", merged.Turns[0].Tools)
	}
	if len(merged.Turns[1].ToolOutcomes) != 1 || merged.Turns[1].ToolOutcomes[0] != "go test ./... -> ok: all green" {
		t.Fatalf("turn 1 ToolOutcomes = %v, want retained verify outcome", merged.Turns[1].ToolOutcomes)
	}
	if merged.CwdKey != "sha256:repo" || merged.CwdBase != "memctl" {
		t.Fatalf("Cwd fallback lost: %+v", merged)
	}

	// Even if compaction replaced all turns and added >= len(existing) new turns, unconsumed turns/outcomes survive.
	replaced := Digest{
		SchemaVersion: SchemaVersion,
		Agent:         "codex",
		SessionID:     "sess-outcomes",
		Date:          "2026-12-16",
		UpdatedAt:     "2026-12-16T03:00:00Z",
		CwdBase:       "memctl",
		CwdKey:        "sha256:repo",
		Turns: []Turn{
			{User: "summary", Assistant: "compacted"},
			{User: "t3", Assistant: "a3"},
			{User: "t4", Assistant: "a4"},
		},
	}
	mergedReplaced := mergeExistingDigest(existing, replaced)
	if len(mergedReplaced.Turns) != 5 {
		t.Fatalf("replaced turns = %d, want 5: %+v", len(mergedReplaced.Turns), mergedReplaced.Turns)
	}
	if len(mergedReplaced.Turns[0].ToolOutcomes) != 2 {
		t.Fatalf("pre-compact outcomes wiped after replacement: %+v", mergedReplaced.Turns[0])
	}
}

func TestMergeExistingDigestPreservesNormalGrowthAndSlidingWindow(t *testing.T) {
	// In-progress last turn completing with a newer verification outcome should not duplicate outcomes.
	inProgress := Digest{
		SchemaVersion: SchemaVersion,
		Agent:         "pi",
		SessionID:     "sess-grow",
		Turns: []Turn{
			{User: "step 1", Assistant: "done 1"},
			{User: "step 2", Tools: []string{"Bash(go test)"}, ToolOutcomes: []string{"go test -> ok: 1 pass"}},
		},
	}
	completed := Digest{
		SchemaVersion: SchemaVersion,
		Agent:         "pi",
		SessionID:     "sess-grow",
		Turns: []Turn{
			{User: "step 1", Assistant: "done 1"},
			{User: "step 2", Tools: []string{"Bash(go test)"}, ToolOutcomes: []string{"go test -> ok: 2 pass"}, Assistant: "done 2"},
		},
	}
	merged := mergeExistingDigest(inProgress, completed)
	if !turnsEqual(merged.Turns, completed.Turns) {
		t.Fatalf("completed in-progress turn = %+v, want %+v", merged.Turns, completed.Turns)
	}

	// Sliding window at MaxTurnsPerSession with a correction turn at index 0 must match next.Turns.
	var full []Turn
	full = append(full, Turn{User: "记住：不要跳过测试", Assistant: "明白"})
	for i := 1; i <= MaxTurnsPerSession; i++ {
		full = append(full, Turn{User: fmt.Sprintf("u%d", i), Assistant: fmt.Sprintf("a%d", i)})
	}
	prevWindow := Digest{SchemaVersion: SchemaVersion, Agent: "pi", SessionID: "sess-win", Turns: boundTurns(full[:MaxTurnsPerSession])}
	nextWindow := Digest{SchemaVersion: SchemaVersion, Agent: "pi", SessionID: "sess-win", Turns: boundTurns(full)}
	mergedWindow := mergeExistingDigest(prevWindow, nextWindow)
	if !turnsEqual(mergedWindow.Turns, nextWindow.Turns) {
		t.Fatalf("sliding window mismatch:\ngot:  %+v\nwant: %+v", mergedWindow.Turns, nextWindow.Turns)
	}
}

func TestMergeExistingDigestPreservesConsumedMetadata(t *testing.T) {
	existing := Digest{
		SchemaVersion:    SchemaVersion,
		Agent:            "claude-code",
		SessionID:        "sess-consumed",
		Date:             "2026-12-15",
		UpdatedAt:        "2026-12-15T10:00:00Z",
		ConsumedBy:       "dp-1",
		ConsumedRevision: "sha256:abc",
		ConsumedTurns:    1,
		Turns: []Turn{
			{User: "old", Assistant: "ok"},
		},
	}
	next := Digest{
		SchemaVersion: SchemaVersion,
		Agent:         "claude-code",
		SessionID:     "sess-consumed",
		Date:          "2026-12-16",
		UpdatedAt:     "2026-12-16T10:00:00Z",
		Turns: []Turn{
			{User: "old", Assistant: "ok"},
		},
	}
	merged := mergeExistingDigest(existing, next)
	if merged.ConsumedBy != "dp-1" || merged.ConsumedRevision != "sha256:abc" || merged.ConsumedTurns != 1 {
		t.Fatalf("consumed metadata = %+v", merged)
	}
	if merged.UpdatedAt != existing.UpdatedAt || merged.Date != existing.Date {
		t.Fatalf("timestamps changed on identical consumed digest: %+v", merged)
	}
}

func TestRealTimeCompactionRetainsPreCompactEvidence(t *testing.T) {
	dir := t.TempDir()
	cache := OpenCache(filepath.Join(dir, "state"), "repo-1")
	logPath := filepath.Join(dir, "session.jsonl")
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	preCompact := strings.Join([]string{
		`{"type":"user","timestamp":"2026-12-16T11:00:00Z","sessionId":"s-pre","cwd":"/work/memctl","message":{"role":"user","content":"run failing test"}}`,
		`{"type":"assistant","timestamp":"2026-12-16T11:00:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test ./internal/db"}}]}}`,
		`{"type":"user","timestamp":"2026-12-16T11:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"FAIL: pool timeout"}]}}`,
		`{"type":"assistant","timestamp":"2026-12-16T11:00:03Z","message":{"role":"assistant","content":[{"type":"text","text":"test failed"}]}}`,
		`{"type":"user","timestamp":"2026-12-16T11:01:00Z","sessionId":"s-pre","cwd":"/work/memctl","message":{"role":"user","content":"second turn"}}`,
		`{"type":"assistant","timestamp":"2026-12-16T11:01:05Z","message":{"role":"assistant","content":[{"type":"text","text":"done"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(preCompact), 0o600); err != nil {
		t.Fatalf("write pre-compact log: %v", err)
	}

	req := RealTimeRequest{
		Agent:          "claude-code",
		SID:            "s-pre",
		TranscriptPath: logPath,
		Cwd:            "/work/memctl",
		Device:         "test-host",
		Now:            func() time.Time { return now },
	}
	first, ok, err := RealTime(context.Background(), cache, req)
	if err != nil || !ok || len(first.Turns) != 2 {
		t.Fatalf("first RealTime: ok=%v err=%v turns=%d", ok, err, len(first.Turns))
	}

	// Simulate host compacting the log down to 1 summary turn.
	postCompact := strings.Join([]string{
		`{"type":"user","timestamp":"2026-12-16T11:05:00Z","sessionId":"s-pre","cwd":"/work/memctl","message":{"role":"user","content":"compacted summary"}}`,
		`{"type":"assistant","timestamp":"2026-12-16T11:05:05Z","message":{"role":"assistant","content":[{"type":"text","text":"continuing"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(postCompact), 0o600); err != nil {
		t.Fatalf("write post-compact log: %v", err)
	}

	second, ok, err := RealTime(context.Background(), cache, req)
	if err != nil || !ok {
		t.Fatalf("second RealTime: ok=%v err=%v", ok, err)
	}
	if len(second.Turns) != 3 {
		t.Fatalf("post-compact cached turns = %d, want 3: %+v", len(second.Turns), second.Turns)
	}
	if len(second.Turns[0].ToolOutcomes) != 1 || !strings.Contains(second.Turns[0].ToolOutcomes[0], "FAIL: pool timeout") {
		t.Fatalf("pre-compact failed outcome was wiped: %+v", second.Turns[0])
	}
}
