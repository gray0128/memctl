package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/memerr"
)

func TestAppendEntryRelativeTimeAndAnchors(t *testing.T) {
	t.Parallel()
	service, _ := newTestService(t)
	ctx := context.Background()
	service.SetClock(fixedClock(t, time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)))

	// Unanchored relative time must be rejected with INVALID_ARGUMENT.
	_, err := service.AppendEntry(ctx, AppendEntryRequest{
		FilePath: "notes/app.md",
		FactText: "Deployed hotfix yesterday",
	})
	if ce, ok := memerr.As(err); !ok || ce.Code != memerr.InvalidArgument {
		t.Fatalf("relative time error = %v, want INVALID_ARGUMENT", err)
	}

	// Anchors validation: newline, empty, '[', ';' must be rejected.
	for _, bad := range [][]string{
		{"a.go\nb.go"},
		{"   "},
		{"a.go[bad]"},
		{"a.go;b.go"},
	} {
		_, err := service.AppendEntry(ctx, AppendEntryRequest{
			FilePath: "notes/app.md",
			FactText: "2026-12-16 valid fact",
			Anchors:  bad,
		})
		if ce, ok := memerr.As(err); !ok || ce.Code != memerr.InvalidArgument {
			t.Fatalf("Anchors=%v error = %v, want INVALID_ARGUMENT", bad, err)
		}
	}

	if err := os.MkdirAll(filepath.Join(service.RepoPath(), "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := service.AppendEntry(ctx, AppendEntryRequest{
		FilePath: "notes/app.md",
		FactText: "2026-12-16 Fixed cache TTL",
		Kind:     "state",
		Status:   "verified",
		Anchors:  []string{"internal/app/entries.go#AppendEntry", "internal/vault/timeguard.go"},
		Agent:    "claude",
	})
	if err != nil {
		t.Fatalf("AppendEntry: %v", err)
	}
	if len(res.Entry.Anchors) != 2 || res.Entry.Anchors[0] != "internal/app/entries.go#AppendEntry" {
		t.Fatalf("Entry.Anchors = %v", res.Entry.Anchors)
	}
	if !strings.Contains(res.Entry.RawLine, "; anchors: internal/app/entries.go#AppendEntry, internal/vault/timeguard.go]") {
		t.Fatalf("RawLine = %q", res.Entry.RawLine)
	}

	// Exemptions: --until, explicit YYYY-MM-DD date, and inline backticks must succeed.
	for _, tc := range []AppendEntryRequest{
		{
			FilePath: "notes/app.md",
			FactText: "Temporarily paused check yesterday",
			Until:    "2026-12-31",
			Agent:    "claude",
		},
		{
			FilePath: "notes/app.md",
			FactText: "2026-12-16 Fixed issue found yesterday",
			Agent:    "claude",
		},
		{
			FilePath: "notes/app.md",
			FactText: "Flag `--when yesterday` stays valid",
			Agent:    "claude",
		},
	} {
		if _, err := service.AppendEntry(ctx, tc); err != nil {
			t.Fatalf("exempted AppendEntry(%q, until=%q): %v", tc.FactText, tc.Until, err)
		}
	}
}

func TestSessionSortsByEffectiveRecencyAndTriggersStaleAnchorDreamHint(t *testing.T) {
	t.Parallel()
	service, repo := newTestService(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	service.SetClock(fixedClock(t, t0))

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, service, ctx, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/alpha]] — Alpha service\n")
	writeFile(t, service, ctx, "notes/alpha.md", strings.Join([]string{
		"# Alpha",
		"",
		"- Older added but recently verified [source: agent://d/c/s1; added: 2026-01-01; verified: 2026-12-15]",
		"- Newer added unverified [source: agent://d/c/s2; added: 2026-11-01]",
		"- Entry with stale anchor [source: agent://d/c/s3; added: 2026-12-16; anchors: cmd/missing.go]",
		"",
	}, "\n"))

	ws := t.TempDir()
	alphaWs := filepath.Join(ws, "alpha")
	if err := os.MkdirAll(filepath.Join(alphaWs, "cmd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := git.Init(ctx, alphaWs); err != nil {
		t.Fatal(err)
	}

	// Zero sessions in corpus cache -> normally no dream hint, but missing cmd/missing.go triggers STALE_CODE_ANCHOR hint.
	out, err := service.PrepareSession(ctx, SessionOptions{
		Agent:     "claude",
		SessionID: "s-stale",
		Cwd:       alphaWs,
	})
	if err != nil {
		t.Fatalf("PrepareSession: %v", err)
	}
	olderIdx := strings.Index(out.Body, "Older added but recently verified")
	newerIdx := strings.Index(out.Body, "Newer added unverified")
	staleIdx := strings.Index(out.Body, "[STALE_ANCHOR: cmd/missing.go] [notes/alpha.md] Entry with stale anchor")
	if olderIdx < 0 || newerIdx < 0 || olderIdx > newerIdx {
		t.Fatalf("expected verified:2026-12-15 entry sorted ahead of added:2026-11-01:\n%s", out.Body)
	}
	if staleIdx < 0 || staleIdx < newerIdx {
		t.Fatalf("expected stale-anchor entry sorted after valid entries with [STALE_ANCHOR] prefix:\n%s", out.Body)
	}
	if !strings.Contains(out.Body, "[agent-memory] dream:") || !strings.Contains(out.Body, doctor.CodeStaleCodeAnchor) {
		t.Fatalf("expected STALE_CODE_ANCHOR dream hint in volatile tail:\n%s", out.Body)
	}

	// DoctorWithOptions with workspace detects STALE_CODE_ANCHOR too.
	rep, err := service.DoctorWithOptions(ctx, doctor.CheckOptions{WorkspacePath: alphaWs})
	if err != nil {
		t.Fatalf("DoctorWithOptions: %v", err)
	}
	found := false
	for _, issue := range rep.Issues {
		if issue.Code == doctor.CodeStaleCodeAnchor {
			found = true
		}
	}
	if !found {
		t.Fatalf("DoctorWithOptions did not report STALE_CODE_ANCHOR: %+v", rep.Issues)
	}
}

func TestDreamReplaceVerifiedRefreshesRecencyAndPreparePinsStaleAnchors(t *testing.T) {
	service, repo := newTestService(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	service.SetClock(fixedClock(t, t0))

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, service, ctx, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/alpha]] — Alpha service\n")
	writeFile(t, service, ctx, "notes/alpha.md", strings.Join([]string{
		"# Alpha",
		"",
		"- sentinel_cache_rule uses shared lock [source: agent://d/c/s1; added: 2026-01-01; kind: state; status: hypothesis; anchors: pkg/svc.go#OldSym]",
		"- sentinel_cache_rule uses local pool [source: agent://d/c/s2; added: 2026-11-01; kind: state]",
		"",
	}, "\n"))

	ws := filepath.Join(t.TempDir(), "alpha")
	if err := os.MkdirAll(filepath.Join(ws, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "pkg", "svc.go"), []byte("package pkg\n\nfunc KeepSym() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := git.Init(ctx, ws); err != nil {
		t.Fatal(err)
	}

	// Initially, added: 2026-11-01 outranks added: 2026-01-01.
	beforePage, err := service.ListEntries(ctx, EntryQuery{Q: "sentinel_cache_rule"})
	if err != nil {
		t.Fatalf("ListEntries before: %v", err)
	}
	if len(beforePage.Items) != 2 || beforePage.Items[0].AddedDate != "2026-11-01" {
		t.Fatalf("expected 2026-11-01 entry first before verify, got %+v", beforePage.Items)
	}
	targetID := beforePage.Items[1].ID

	// Seed a session digest and inject fixed-clock dream service.
	t.Setenv("HOME", t.TempDir())
	dreamSvc := dream.NewService(dream.Source{
		RepoPath: config.Canonical(service.cfg.RepoPath),
		RepoID:   config.RepoID(service.cfg.RepoPath),
		StateDir: service.cfg.StateDir,
	})
	dreamSvc.Now = func() time.Time { return t0 }
	service.SetDreamService(dreamSvc)

	cache := corpus.OpenCache(service.StateDir(), config.RepoID(service.RepoPath()))
	if err := cache.Save(corpus.Digest{
		SchemaVersion: corpus.SchemaVersion,
		Agent:         "claude-code",
		SessionID:     "sess-verify",
		SourceTag:     "agent://d/claude/sess-verify",
		Date:          "2026-12-16",
		UpdatedAt:     "2026-12-16T10:00:00Z",
		CwdBase:       corpus.CwdBase(ws),
		CwdKey:        corpus.CwdKey(ws),
		Turns:         []corpus.Turn{{User: "check sentinel_cache_rule", Assistant: "verified KeepSym"}},
	}); err != nil {
		t.Fatalf("save digest: %v", err)
	}

	bundle, err := service.DreamPrepareLocal(ctx, dream.PrepareRequest{Cwd: ws})
	if err != nil {
		t.Fatalf("DreamPrepareLocal: %v", err)
	}
	if len(bundle.RelatedExistingEntries) == 0 || len(bundle.RelatedExistingEntries[0].StaleAnchors) == 0 {
		t.Fatalf("expected stale anchor entry pinned first, got %+v", bundle.RelatedExistingEntries)
	}

	proposeRes, err := service.DreamProposeLocal(ctx, dream.DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []dream.DreamOperation{{
			Op:             dream.OpReplaceEntry,
			Path:           "notes/alpha.md",
			TargetEntryID:  targetID,
			Fact:           "sentinel_cache_rule uses shared lock",
			Status:         "verified",
			Verified:       true,
			Anchors:        []string{"pkg/svc.go#KeepSym"},
			SessionIndices: []int{0},
		}},
	})
	if err != nil {
		t.Fatalf("DreamProposeLocal: %v", err)
	}
	if _, err := service.ApplyDream(ctx, proposeRes.ProposalID, proposeRes.PatchHash); err != nil {
		t.Fatalf("ApplyDream: %v", err)
	}

	afterPage, err := service.ListEntries(ctx, EntryQuery{Q: "sentinel_cache_rule"})
	if err != nil {
		t.Fatalf("ListEntries after: %v", err)
	}
	if len(afterPage.Items) != 2 {
		t.Fatalf("afterPage items = %+v", afterPage.Items)
	}
	top := afterPage.Items[0]
	if top.AddedDate != "2026-01-01" || top.VerifiedDate != "2026-12-16" {
		t.Fatalf("top entry after verified=true: added=%q verified=%q, want 2026-01-01 / 2026-12-16", top.AddedDate, top.VerifiedDate)
	}
	if len(top.Anchors) != 1 || top.Anchors[0] != "pkg/svc.go#KeepSym" {
		t.Fatalf("top entry anchors = %v", top.Anchors)
	}
}
