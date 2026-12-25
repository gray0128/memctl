package dream

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/vault"
)

func TestWave2CrossProjectWorkspaceLookup(t *testing.T) {
	hermeticHome(t)
	env := gitEnv(t)

	projA := filepath.Join(t.TempDir(), "proj-a")
	projB := filepath.Join(t.TempDir(), "proj-b")
	writeFile(t, filepath.Join(projA, "pkg", "a.go"), "package pkg\nfunc Alpha() {}\n")
	writeFile(t, filepath.Join(projB, "pkg", "svc.go"), "package pkg\nfunc AliveFn() {}\n")

	repo := initLocalRepo(t)
	writeFile(t, filepath.Join(repo, "MEMORY.md"), "# Memory\n\n## Index\n- [[notes/proj-b]]\n")
	writeFile(t, filepath.Join(repo, "notes", "proj-b.md"), "# Proj B\n\n"+
		"- Old rule [source: agent://d/c/s0; added: 2026-10-01; anchors: pkg/svc.go#RemovedFn]\n")
	gitRun(t, env, repo, "add", "-A")
	gitRun(t, env, repo, "commit", "-q", "-m", "seed cross-project")

	stateDir := t.TempDir()
	service := newTestService(t, repo, stateDir)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }

	cache := service.corpusCache()
	cache.SaveProjectRoot(projB, now)
	if err := cache.Save(corpus.Digest{
		SchemaVersion: corpus.SchemaVersion,
		Agent:         "claude-code",
		SessionID:     "sess-b",
		SourceTag:     "agent://d/claude-code/sess-b",
		Date:          "2026-12-24",
		UpdatedAt:     now.Format(time.RFC3339),
		CwdBase:       corpus.CwdBase(projB),
		CwdKey:        corpus.CwdKey(projB),
		Turns:         []corpus.Turn{{User: "check proj-b", Assistant: "ok"}},
	}); err != nil {
		t.Fatalf("save digest: %v", err)
	}

	// Verify projects.json survives Prune past CorpusStateTTL.
	if removed := cache.Prune(now.Add(corpus.CorpusStateTTL+24*time.Hour), nil); len(removed) == 0 {
		t.Fatalf("expected aged digest to be pruned")
	}
	if got := corpus.LookupProjectRoot(cache, corpus.CwdKey(projB)); got == "" {
		t.Fatalf("projects.json must survive Prune()")
	}
	// Re-save digest and run PrepareLocal from projA targeting Project: proj-b.
	if err := cache.Save(corpus.Digest{
		SchemaVersion: corpus.SchemaVersion,
		Agent:         "claude-code",
		SessionID:     "sess-b",
		SourceTag:     "agent://d/claude-code/sess-b",
		Date:          "2026-12-24",
		UpdatedAt:     now.Format(time.RFC3339),
		CwdBase:       corpus.CwdBase(projB),
		CwdKey:        corpus.CwdKey(projB),
		Turns:         []corpus.Turn{{User: "check proj-b", Assistant: "ok"}},
	}); err != nil {
		t.Fatalf("re-save digest: %v", err)
	}

	// Ensure Digest JSON never exposes projectRoot.
	digestBytes, err := os.ReadFile(cache.Path("claude-code", "sess-b"))
	if err != nil {
		t.Fatalf("read digest: %v", err)
	}
	if strings.Contains(string(digestBytes), "projectRoot") || strings.Contains(string(digestBytes), projB) {
		t.Fatalf("Digest JSON leaked projectRoot:\n%s", digestBytes)
	}

	bundle, err := service.PrepareLocal(context.Background(), PrepareRequest{
		Project: "proj-b",
		Cwd:     projA,
	})
	if err != nil {
		t.Fatalf("PrepareLocal cross-project: %v", err)
	}
	bundleJSON, _ := json.Marshal(bundle.Sessions)
	if strings.Contains(string(bundleJSON), "projectRoot") || strings.Contains(string(bundleJSON), projB) {
		t.Fatalf("BundleSession JSON leaked projectRoot:\n%s", bundleJSON)
	}

	foundStale := false
	for _, f := range bundle.Findings {
		if f.Code == doctor.CodeStaleCodeAnchor && f.Path == "notes/proj-b.md" {
			foundStale = true
		}
	}
	if !foundStale {
		t.Fatalf("expected STALE_CODE_ANCHOR on notes/proj-b.md via projects.json lookup; findings=%+v", bundle.Findings)
	}
}

func TestWave2ConflictAndDuplicatePinning(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	base := &baseline{
		files: map[string]baselineFile{
			"MEMORY.md": {
				revision: "r1",
				content:  []byte("# Memory\n\n## Index\n- [[notes/svc]]\n"),
			},
			"notes/svc.md": {
				revision: "r2",
				content: []byte(strings.Join([]string{
					"# Service",
					"",
					"- Unconfirmed hypothesis note [source: s0; added: 2026-10-01; status: hypothesis]",
					"- api_server listens on :8080 [source: s1; added: 2026-10-02]",
					"- api_server listens on :9090 [source: s2; added: 2026-10-03]",
					"- regular unrelated cache fact [source: s3; added: 2026-10-04]",
					"",
				}, "\n")),
			},
		},
	}
	sessions := []BundleSession{{
		SessionIndex: 0,
		CwdBase:      "svc",
		Turns:        []corpus.Turn{{User: "regular unrelated cache fact", Assistant: "regular unrelated cache fact"}},
	}}

	related := relatedExistingEntriesWithStale(base, sessions, now, nil)
	if len(related) != 4 {
		t.Fatalf("len(related) = %d, want 4: %+v", len(related), related)
	}
	if related[0].Status != vault.StatusHypothesis {
		t.Fatalf("related[0] should be tier-0 hypothesis, got %+v", related[0])
	}
	if !strings.Contains(related[1].FactText, "api_server") || !strings.Contains(related[2].FactText, "api_server") {
		t.Fatalf("related[1:3] should be tier-1 contradiction pair, got %+v, %+v", related[1], related[2])
	}
	if !strings.Contains(related[3].FactText, "regular unrelated cache fact") {
		t.Fatalf("related[3] should be tier-2 BM25 match, got %+v", related[3])
	}
}

func TestWave2ReclassifyEventReason(t *testing.T) {
	service, bundle, entries, _ := antirotFixture(t, func(repo string) {
		writeFile(t, filepath.Join(repo, "MEMORY.md"), "# Memory\n\n## Index\n- [[notes/ev]]\n")
		writeFile(t, filepath.Join(repo, "notes", "ev.md"), strings.Join([]string{
			"# Events",
			"",
			"- Pool timeout is 5s [source: agent://d1/claude/s0; added: 2026-10-01; kind: event]",
			"- Released v2.0 part A [source: agent://d1/claude/s1; added: 2026-10-02; kind: event]",
			"- Released v2.0 part B [source: agent://d1/claude/s2; added: 2026-10-03; kind: event]",
			"- Active state note [source: agent://d1/claude/s0; added: 2026-10-01; kind: state]",
			"",
		}, "\n"))
	})
	ctx := context.Background()
	poolEntry := entries["Pool timeout is 5s"]
	partA := entries["Released v2.0 part A"]
	partB := entries["Released v2.0 part B"]
	stateEntry := entries["Active state note"]

	propose := func(op DreamOperation) (ProposeResult, error) {
		return service.ProposeLocal(ctx, DreamProposeInput{
			BundleID:     bundle.BundleID,
			BaseHead:     bundle.BaseHead,
			BaseRevision: bundle.BaseRevision,
			Operations:   []DreamOperation{op},
		})
	}

	// 1. Rejected without reclassifyEventReason.
	if _, err := propose(DreamOperation{
		Op:             OpReplaceEntry,
		Path:           "notes/ev.md",
		TargetEntryID:  poolEntry.ID,
		Fact:           "Pool timeout is 10s",
		Kind:           vault.KindState,
		SessionIndices: []int{0},
	}); !contractCode(err, "EVENT_PROTECTED") {
		t.Fatalf("missing reason: err=%v, want EVENT_PROTECTED", err)
	}

	// 2. Rejected when single event stays kind: event even with reason.
	if _, err := propose(DreamOperation{
		Op:                    OpReplaceEntry,
		Path:                  "notes/ev.md",
		TargetEntryID:         poolEntry.ID,
		Fact:                  "Pool timeout is 10s",
		Kind:                  vault.KindEvent,
		ReclassifyEventReason: "trying to rewrite single event",
		SessionIndices:        []int{0},
	}); !contractCode(err, "EVENT_PROTECTED") {
		t.Fatalf("single event rewrite: err=%v, want EVENT_PROTECTED", err)
	}

	// 2b. Rejected when pairing one event with a non-event target while keeping kind: event.
	if _, err := propose(DreamOperation{
		Op:                    OpReplaceEntry,
		Path:                  "notes/ev.md",
		TargetEntryIDs:        []string{poolEntry.ID, stateEntry.ID},
		Fact:                  "Rewritten single event via state decoy",
		Kind:                  vault.KindEvent,
		ReclassifyEventReason: "trying to bypass single-event guard",
		SessionIndices:        []int{0},
	}); !contractCode(err, "EVENT_PROTECTED") {
		t.Fatalf("event + state rewrite keeping kind: event: err=%v, want EVENT_PROTECTED", err)
	}

	// 3. Rejected on non-replace_entry ops and invalid reasons.
	if _, err := propose(DreamOperation{
		Op:                    OpDeleteEntry,
		Path:                  "notes/ev.md",
		TargetEntryID:         poolEntry.ID,
		ReclassifyEventReason: "bad op",
	}); !contractCode(err, "INVALID_ARGUMENT") {
		t.Fatalf("delete with reason: err=%v, want INVALID_ARGUMENT", err)
	}
	if _, err := propose(DreamOperation{
		Op:                    OpReplaceEntry,
		Path:                  "notes/ev.md",
		TargetEntryID:         poolEntry.ID,
		Fact:                  "Pool timeout is 10s",
		Kind:                  vault.KindState,
		ReclassifyEventReason: "line1\nline2",
	}); !contractCode(err, "INVALID_ARGUMENT") {
		t.Fatalf("multiline reason: err=%v, want INVALID_ARGUMENT", err)
	}
	if _, err := propose(DreamOperation{
		Op:                    OpReplaceEntry,
		Path:                  "notes/ev.md",
		TargetEntryID:         poolEntry.ID,
		Fact:                  "Pool timeout is 10s",
		Kind:                  vault.KindState,
		ReclassifyEventReason: "   ",
	}); !contractCode(err, "INVALID_ARGUMENT") {
		t.Fatalf("blank reason: err=%v, want INVALID_ARGUMENT", err)
	}

	// 4. Allowed: single event -> state with reason.
	res1, err := propose(DreamOperation{
		Op:                    OpReplaceEntry,
		Path:                  "notes/ev.md",
		TargetEntryID:         poolEntry.ID,
		Fact:                  "Pool timeout is 10s",
		Kind:                  vault.KindState,
		ReclassifyEventReason: "mutable config mislabeled as event",
		SessionIndices:        []int{0},
	})
	if err != nil {
		t.Fatalf("event -> state failed: %v", err)
	}
	if len(res1.Warnings) == 0 || !strings.Contains(res1.Warnings[0], "[EVENT_RECLASSIFY] notes/ev.md: mutable config mislabeled as event") {
		t.Fatalf("missing [EVENT_RECLASSIFY] warning: %v", res1.Warnings)
	}

	// 5. Allowed: consolidate 2 events into 1 event <= 600 B with reason.
	res2, err := propose(DreamOperation{
		Op:                    OpReplaceEntry,
		Path:                  "notes/ev.md",
		TargetEntryIDs:        []string{partA.ID, partB.ID},
		Fact:                  "Released v2.0 (parts A and B)",
		Kind:                  vault.KindEvent,
		ReclassifyEventReason: "consolidate split release notes",
		SessionIndices:        []int{0},
	})
	if err != nil {
		t.Fatalf("consolidate 2 events failed: %v", err)
	}
	rec, err := service.store.Load(res2.ProposalID)
	if err != nil {
		t.Fatalf("load record: %v", err)
	}
	if len(rec.AllowedEventRemovals) != 2 {
		t.Fatalf("AllowedEventRemovals len = %d, want 2: %v", len(rec.AllowedEventRemovals), rec.AllowedEventRemovals)
	}

	// 6. Rejected: consolidate 2 events with fact > 600 B.
	if _, err := propose(DreamOperation{
		Op:                    OpReplaceEntry,
		Path:                  "notes/ev.md",
		TargetEntryIDs:        []string{partA.ID, partB.ID},
		Fact:                  strings.Repeat("x", vault.MaxEventFactBytes+1),
		Kind:                  vault.KindEvent,
		ReclassifyEventReason: "too long event",
		SessionIndices:        []int{0},
	}); err == nil {
		t.Fatalf("expected error consolidating into oversized event")
	}
}
