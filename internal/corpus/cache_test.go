package corpus

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/memerr"
)

func TestPruneFilteredSafetyGuardAndMissingDir(t *testing.T) {
	cache := OpenCache(t.TempDir(), "sha256:repo")
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	// Bare call with no filters must fail with INVALID_ARGUMENT.
	if _, err := cache.PruneFiltered(now, PruneOptions{}); err == nil {
		t.Fatal("expected error for empty PruneOptions")
	} else if code, ok := memerr.As(err); !ok || code.Code != memerr.InvalidArgument {
		t.Fatalf("empty PruneOptions err = %v, want INVALID_ARGUMENT", err)
	}

	// Negative OlderThan must fail with INVALID_ARGUMENT.
	if _, err := cache.PruneFiltered(now, PruneOptions{OlderThan: -time.Hour}); err == nil {
		t.Fatal("expected error for negative OlderThan")
	} else if code, ok := memerr.As(err); !ok || code.Code != memerr.InvalidArgument {
		t.Fatalf("negative OlderThan err = %v, want INVALID_ARGUMENT", err)
	}

	// Missing cache directory returns zero result without error.
	res, err := cache.PruneFiltered(now, PruneOptions{All: true})
	if err != nil {
		t.Fatalf("missing dir PruneFiltered error: %v", err)
	}
	if res.Scanned != 0 || res.Matched != 0 || res.Removed != 0 {
		t.Fatalf("missing dir result = %+v, want zeros", res)
	}
}

func TestPruneFilteredCombinationsDryRunAndConsumedPreservation(t *testing.T) {
	cache := OpenCache(t.TempDir(), "sha256:repo")
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	projKey := CwdKey("/work/memctl")

	seed := []Digest{
		{
			SchemaVersion:     SchemaVersion,
			Agent:             "antigravity",
			SessionID:         "consumed-old",
			UpdatedAt:         now.Add(-10 * 24 * time.Hour).Format(time.RFC3339),
			WroteMemoryInSess: true,
			ConsumedBy:        "dp-1",
			ConsumedTurns:     1,
			Turns:             []Turn{{User: "consumed turn", Assistant: "ok"}},
		},
		{
			SchemaVersion:     SchemaVersion,
			Agent:             "antigravity",
			SessionID:         "wrote-recent",
			UpdatedAt:         now.Add(-2 * 24 * time.Hour).Format(time.RFC3339),
			CwdBase:           "memctl",
			CwdKey:            projKey,
			WroteMemoryInSess: true,
			Turns:             []Turn{{User: "t1"}, {User: "t2"}},
		},
		{
			SchemaVersion:     SchemaVersion,
			Agent:             "pi",
			SessionID:         "wrote-old",
			UpdatedAt:         now.Add(-10 * 24 * time.Hour).Format(time.RFC3339),
			CwdBase:           "memctl",
			CwdKey:            projKey,
			WroteMemoryInSess: true,
			Turns:             []Turn{{User: "t1"}, {User: "t2"}},
		},
		{
			SchemaVersion: SchemaVersion,
			Agent:         "antigravity",
			SessionID:     "empty-proj",
			UpdatedAt:     now.Add(-5 * 24 * time.Hour).Format(time.RFC3339),
			Turns:         []Turn{{User: "cron 1", Tools: []string{"bash: ls"}}, {User: "cron 2"}},
		},
		{
			SchemaVersion: SchemaVersion,
			Agent:         "pi",
			SessionID:     "low-sig",
			UpdatedAt:     now.Add(-3 * 24 * time.Hour).Format(time.RFC3339),
			CwdBase:       "memctl",
			CwdKey:        projKey,
			Turns:         []Turn{{User: "short question", Assistant: "short answer"}},
		},
		{
			SchemaVersion: SchemaVersion,
			Agent:         "pi",
			SessionID:     "high-sig-1turn",
			UpdatedAt:     now.Add(-3 * 24 * time.Hour).Format(time.RFC3339),
			CwdBase:       "memctl",
			CwdKey:        projKey,
			Turns:         []Turn{{User: "investigate bug", Tools: []string{"bash: go test"}, ToolOutcomes: []string{"go test -> ok"}}},
		},
		{
			SchemaVersion: SchemaVersion,
			Agent:         "claude-code",
			SessionID:     "high-sig-multi-old",
			UpdatedAt:     now.Add(-10 * 24 * time.Hour).Format(time.RFC3339),
			CwdBase:       "memctl",
			CwdKey:        projKey,
			Turns:         []Turn{{User: "turn 1"}, {User: "turn 2"}, {User: "turn 3"}},
		},
	}
	for _, d := range seed {
		if err := cache.Save(d); err != nil {
			t.Fatalf("save %s: %v", d.SessionID, err)
		}
	}
	// Save a projects.json sidecar to verify PruneFiltered never deletes it.
	projDir := t.TempDir()
	cache.SaveProjectRoot(projDir, now)

	// 1. DryRun with union of WroteMemory | EmptyProject leaves all files untouched.
	dry, err := cache.PruneFiltered(now, PruneOptions{
		WroteMemory:  true,
		EmptyProject: true,
		DryRun:       true,
	})
	if err != nil {
		t.Fatalf("DryRun: %v", err)
	}
	wantDryIDs := []string{"antigravity/empty-proj", "antigravity/wrote-recent", "pi/wrote-old"}
	if !dry.DryRun || dry.Scanned != 7 || dry.Matched != 3 || dry.Removed != 0 || !reflect.DeepEqual(dry.RemovedIDs, wantDryIDs) {
		t.Fatalf("DryRun = %+v, want scanned=7 matched=3 removed=0 ids=%v", dry, wantDryIDs)
	}
	if len(cache.List()) != 7 {
		t.Fatalf("DryRun deleted files; remaining=%d", len(cache.List()))
	}

	// 2. Category AND OlderThan: WroteMemory && >= 7d removes ONLY pi/wrote-old.
	ageAndCat, err := cache.PruneFiltered(now, PruneOptions{
		WroteMemory: true,
		OlderThan:   7 * 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("WroteMemory+OlderThan: %v", err)
	}
	if ageAndCat.Matched != 1 || ageAndCat.Removed != 1 || !reflect.DeepEqual(ageAndCat.RemovedIDs, []string{"pi/wrote-old"}) {
		t.Fatalf("WroteMemory+OlderThan = %+v, want [pi/wrote-old]", ageAndCat)
	}
	if _, ok := cache.Load("pi", "wrote-old"); ok {
		t.Fatal("pi/wrote-old still exists after prune")
	}
	if _, ok := cache.Load("antigravity", "wrote-recent"); !ok {
		t.Fatal("antigravity/wrote-recent (<7d) was unexpectedly pruned")
	}

	// 3. Union of EmptyProject | LowSignal removes empty-proj and low-sig, keeping high-sig-1turn (has tools).
	unionRes, err := cache.PruneFiltered(now, PruneOptions{
		EmptyProject: true,
		LowSignal:    true,
	})
	if err != nil {
		t.Fatalf("EmptyProject|LowSignal: %v", err)
	}
	wantUnion := []string{"antigravity/empty-proj", "pi/low-sig"}
	if unionRes.Matched != 2 || unionRes.Removed != 2 || !reflect.DeepEqual(unionRes.RemovedIDs, wantUnion) {
		t.Fatalf("EmptyProject|LowSignal = %+v, want %v", unionRes, wantUnion)
	}
	if _, ok := cache.Load("pi", "high-sig-1turn"); !ok {
		t.Fatal("pi/high-sig-1turn (has tools) was wrongly classified as low-signal")
	}

	// 4. OlderThan alone (>= 7d) removes high-sig-multi-old while preserving consumed-old.
	olderOnly, err := cache.PruneFiltered(now, PruneOptions{OlderThan: 7 * 24 * time.Hour})
	if err != nil {
		t.Fatalf("OlderThan alone: %v", err)
	}
	if olderOnly.Matched != 1 || olderOnly.Removed != 1 || !reflect.DeepEqual(olderOnly.RemovedIDs, []string{"claude-code/high-sig-multi-old"}) {
		t.Fatalf("OlderThan alone = %+v, want [claude-code/high-sig-multi-old]", olderOnly)
	}
	if _, ok := cache.Load("antigravity", "consumed-old"); !ok {
		t.Fatal("consumed-old tombstone was pruned")
	}

	// 5. All removes remaining unconsumed digests while still preserving consumed-old and projects.json.
	allRes, err := cache.PruneFiltered(now, PruneOptions{All: true})
	if err != nil {
		t.Fatalf("All: %v", err)
	}
	wantAll := []string{"antigravity/wrote-recent", "pi/high-sig-1turn"}
	if allRes.Matched != 2 || allRes.Removed != 2 || !reflect.DeepEqual(allRes.RemovedIDs, wantAll) {
		t.Fatalf("All = %+v, want %v", allRes, wantAll)
	}
	if _, ok := cache.Load("antigravity", "consumed-old"); !ok {
		t.Fatal("All pruned consumed-old tombstone")
	}
	if _, err := os.Stat(filepath.Join(cache.Dir(), projectsFileName)); err != nil {
		t.Fatalf("projects.json was removed: %v", err)
	}
}
