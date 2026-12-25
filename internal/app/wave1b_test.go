package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/vault"
)

func TestF05ArchiveTierIsolationScopeAndBacklinkRecall(t *testing.T) {
	t.Parallel()
	service, repo := newTestService(t)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	service.SetClock(func() time.Time { return now })
	ctx := context.Background()

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Seed active project note linking to an archive whose stem does not contain project name.
	svcRes, err := service.AppendEntry(ctx, AppendEntryRequest{
		FilePath:     "notes/svc.md",
		Heading:      "Runtime",
		FactText:     "my-svc timeout policy is 30 seconds",
		IndexSummary: "my-svc runtime rules",
		Project:      "my-svc",
		Agent:        "codex",
		SessionID:    "f05-1",
		Device:       "mac",
	})
	if err != nil {
		t.Fatalf("AppendEntry active note: %v", err)
	}
	if !svcRes.IndexUpdated {
		t.Fatal("active note append should update MEMORY.md ## Index")
	}

	// Append to a cold archive file: must NOT update MEMORY.md ## Index.
	archRes, err := service.AppendEntry(ctx, AppendEntryRequest{
		FilePath:  "notes/archive-legacy-p1.md",
		Heading:   "History",
		FactText:  "my-svc timeout policy was 10 seconds in v0",
		Kind:      vault.KindEvent,
		Agent:     "codex",
		SessionID: "f05-2",
		Device:    "mac",
	})
	if err != nil {
		t.Fatalf("AppendEntry archive note: %v", err)
	}
	if archRes.IndexUpdated {
		t.Fatal("archive note append must NOT update MEMORY.md ## Index")
	}

	// Add 1-way archive link on notes/svc.md and deliberately add a leaking [project: my-svc] archive link to MEMORY.md
	// to verify SessionStart hot-panel double isolation.
	svcFile, err := service.ReadFile(ctx, "notes/svc.md")
	if err != nil {
		t.Fatal(err)
	}
	svcUpdated := strings.Replace(svcFile.RawContent, "# Runtime\n", "# Runtime\n历史归档：[[notes/archive-legacy-p1]]\n", 1)
	if svcUpdated == svcFile.RawContent {
		t.Fatalf("failed to inject archive backlink into notes/svc.md:\n%s", svcFile.RawContent)
	}
	if _, err := service.PutFile(ctx, "notes/svc.md", svcFile.FileRevision, svcUpdated, "codex", "f05-3", "mac"); err != nil {
		t.Fatal(err)
	}
	memFile, err := service.ReadFile(ctx, vault.EntryPointName)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(memFile.RawContent, "archive-legacy-p1") {
		t.Fatalf("MEMORY.md must not contain archive link after add: %s", memFile.RawContent)
	}
	// Inject a manual [project: my-svc] link to verify buildProjectMemorySectionWithAnchors still isolates it.
	memLeaked := memFile.RawContent + "- [[notes/archive-legacy-p1]] [project: my-svc]\n"
	if _, err := service.PutFile(ctx, vault.EntryPointName, memFile.FileRevision, memLeaked, "codex", "f05-4", "mac"); err != nil {
		t.Fatal(err)
	}

	// 1. SessionStart hot panel must have zero entries from archive-legacy-p1.
	managedPaths, err := service.listManagedPaths(ctx)
	if err != nil {
		t.Fatal(err)
	}
	panel, _ := service.buildProjectMemorySectionWithAnchors(ctx, "my-svc", "", managedPaths, []string{"notes/svc.md", "notes/archive-legacy-p1.md"}, 16*1024)
	if strings.Contains(panel, "was 10 seconds in v0") || strings.Contains(panel, "archive-legacy-p1") {
		t.Fatalf("cold archive leaked into SessionStart project hot panel:\n%s", panel)
	}
	if !strings.Contains(panel, "timeout policy is 30 seconds") {
		t.Fatalf("active project entry missing from hot panel:\n%s", panel)
	}

	// 2. Snapshot populates tier on Files and Graph.Nodes.
	snap, err := service.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundFileTier := map[string]string{}
	for _, f := range snap.Files {
		foundFileTier[f.RelPath] = f.Tier
	}
	if foundFileTier["MEMORY.md"] != vault.TierActive || foundFileTier["notes/svc.md"] != vault.TierActive || foundFileTier["notes/archive-legacy-p1.md"] != vault.TierArchive {
		t.Fatalf("unexpected file tiers: %+v", foundFileTier)
	}
	foundNodeTier := map[string]string{}
	for _, n := range snap.Graph.Nodes {
		foundNodeTier[n.Path] = n.Tier
	}
	if foundNodeTier["notes/archive-legacy-p1.md"] != vault.TierArchive || foundNodeTier["notes/svc.md"] != vault.TierActive {
		t.Fatalf("unexpected graph node tiers: %+v", foundNodeTier)
	}

	// 3. ListEntries --scope all|active|archive + invalid scope.
	allPage, err := service.ListEntries(ctx, EntryQuery{Q: "timeout policy", Scope: EntryScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	if len(allPage.Items) != 2 || allPage.Items[0].FilePath != "notes/svc.md" || allPage.Items[1].FilePath != "notes/archive-legacy-p1.md" {
		t.Fatalf("scope=all ranked items = %+v", allPage.Items)
	}

	activePage, err := service.ListEntries(ctx, EntryQuery{Q: "timeout policy", Scope: EntryScopeActive})
	if err != nil {
		t.Fatal(err)
	}
	if len(activePage.Items) != 1 || activePage.Items[0].FilePath != "notes/svc.md" {
		t.Fatalf("scope=active items = %+v", activePage.Items)
	}

	archPage, err := service.ListEntries(ctx, EntryQuery{Q: "timeout policy", Scope: EntryScopeArchive})
	if err != nil {
		t.Fatal(err)
	}
	if len(archPage.Items) != 1 || archPage.Items[0].FilePath != "notes/archive-legacy-p1.md" {
		t.Fatalf("scope=archive items = %+v", archPage.Items)
	}

	if _, err := service.ListEntries(ctx, EntryQuery{Scope: "bogus"}); err == nil {
		t.Fatal("invalid scope should fail")
	} else if ce, ok := memerr.As(err); !ok || ce.Code != memerr.InvalidArgument {
		t.Fatalf("invalid scope error = %v, want INVALID_ARGUMENT", err)
	}

	// 4. --project my-svc recalls notes/archive-legacy-p1.md via 1-hop backlink from notes/svc.md.
	projPage, err := service.ListEntries(ctx, EntryQuery{Q: "timeout policy", Project: "my-svc", Scope: EntryScopeArchive})
	if err != nil {
		t.Fatal(err)
	}
	if len(projPage.Items) != 1 || projPage.Items[0].FilePath != "notes/archive-legacy-p1.md" {
		t.Fatalf("project backlink archive recall failed: %+v", projPage.Items)
	}
}
