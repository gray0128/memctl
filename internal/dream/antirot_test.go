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

func antirotFixture(t *testing.T, repoSetup func(repo string)) (*Service, DreamPrepareBundle, map[string]vault.MemoryEntry, string) {
	t.Helper()
	hermeticHome(t)
	repo := initLocalRepo(t)
	if repoSetup != nil {
		repoSetup(repo)
	}
	env := gitEnv(t)
	gitRun(t, env, repo, "add", "-A")
	gitRun(t, env, repo, "commit", "-q", "-m", "seed antirot fixture")

	service := newTestService(t, repo, t.TempDir())
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }

	project := filepath.Join(t.TempDir(), "svc-ws")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatalf("mkdir project: %v", err)
	}
	if err := service.corpusCache().Save(corpus.Digest{
		SchemaVersion: corpus.SchemaVersion,
		Agent:         "claude-code",
		SessionID:     "sess-w3",
		SourceTag:     "agent://d1/claude/sess-w3",
		Date:          "2026-10-20",
		UpdatedAt:     "2026-10-20T10:00:00Z",
		CwdBase:       corpus.CwdBase(project),
		CwdKey:        corpus.CwdKey(project),
		Turns:         []corpus.Turn{{User: "verify redis eviction policy", Assistant: "confirmed allkeys-lru"}},
	}); err != nil {
		t.Fatalf("save digest: %v", err)
	}

	bundle, err := service.PrepareLocal(context.Background(), PrepareRequest{Cwd: project, IncludeAllFiles: true})
	if err != nil {
		t.Fatalf("PrepareLocal: %v", err)
	}
	entries := map[string]vault.MemoryEntry{}
	for _, bf := range bundle.Files {
		if !markdownPath(bf.Path) {
			continue
		}
		for _, entry := range vault.ParseFile(bf.Path, bf.Revision, []byte(bf.Content)).Entries {
			entries[entry.FactText] = entry
		}
	}
	return service, bundle, entries, project
}

func TestProposeLocalRelativeTimeRejectionAndExemptions(t *testing.T) {
	service, bundle, entries, _ := antirotFixture(t, func(repo string) {
		writeFile(t, filepath.Join(repo, "MEMORY.md"), "# Memory\n\n## Index\n- [[notes/svc]]\n")
		writeFile(t, filepath.Join(repo, "notes", "svc.md"), "# Service\n\n"+
			"- baseline rule [source: agent://d1/claude/s0; added: 2026-10-01]\n")
	})
	ctx := context.Background()
	baselineEntry := entries["baseline rule"]

	// 1. operations[] append_entry, replace_entry, and newMemories[] must reject unanchored relative time.
	badInputs := []struct {
		name  string
		input DreamProposeInput
	}{
		{
			name: "append_entry EN relative time",
			input: DreamProposeInput{
				BundleID:     bundle.BundleID,
				BaseHead:     bundle.BaseHead,
				BaseRevision: bundle.BaseRevision,
				Operations: []DreamOperation{{
					Op:             OpAppendEntry,
					Path:           "notes/svc.md",
					Fact:           "Deployed hotfix yesterday",
					SessionIndices: []int{0},
				}},
			},
		},
		{
			name: "append_entry CN relative time",
			input: DreamProposeInput{
				BundleID:     bundle.BundleID,
				BaseHead:     bundle.BaseHead,
				BaseRevision: bundle.BaseRevision,
				Operations: []DreamOperation{{
					Op:             OpAppendEntry,
					Path:           "notes/svc.md",
					Fact:           "昨天切换到本地缓存",
					SessionIndices: []int{0},
				}},
			},
		},
		{
			name: "replace_entry relative time",
			input: DreamProposeInput{
				BundleID:     bundle.BundleID,
				BaseHead:     bundle.BaseHead,
				BaseRevision: bundle.BaseRevision,
				Operations: []DreamOperation{{
					Op:            OpReplaceEntry,
					Path:          "notes/svc.md",
					TargetEntryID: baselineEntry.ID,
					Fact:          "Updated pool timeout last week",
				}},
			},
		},
		{
			name: "newMemories whole-file relative time",
			input: DreamProposeInput{
				BundleID:     bundle.BundleID,
				BaseHead:     bundle.BaseHead,
				BaseRevision: bundle.BaseRevision,
				NewMemories: []NewCandidate{{
					Kind:           "state",
					TargetPath:     "notes/svc.md",
					Fact:           "Switched parser behavior this month",
					SessionIndices: []int{0},
					Rationale:      "test",
				}},
				Files: []ProposeFile{{
					Path:   "notes/svc.md",
					Action: ChangeUpdate,
					Content: "# Service\n\n" +
						"- baseline rule [source: agent://d1/claude/s0; added: 2026-10-01]\n" +
						"- Switched parser behavior this month [source: agent://d1/claude/sess-w3; added: 2026-10-20]\n",
				}},
			},
		},
	}
	for _, tc := range badInputs {
		if _, err := service.ProposeLocal(ctx, tc.input); !contractCode(err, "INVALID_ARGUMENT") {
			t.Fatalf("%s: err = %v, want INVALID_ARGUMENT", tc.name, err)
		}
	}

	// 2. Exemptions: until, explicit YYYY-MM-DD date, and inline backticks must pass.
	goodOps := []DreamOperation{
		{
			Op:             OpAppendEntry,
			Path:           "notes/svc.md",
			Fact:           "今天临时关闭告警",
			Until:          "2026-12-31",
			SessionIndices: []int{0},
		},
		{
			Op:             OpAppendEntry,
			Path:           "notes/svc.md",
			Fact:           "2026-10-20 修复了昨天的问题",
			SessionIndices: []int{0},
		},
		{
			Op:             OpAppendEntry,
			Path:           "notes/svc.md",
			Fact:           "CLI flag `--when yesterday` is validated",
			SessionIndices: []int{0},
		},
	}
	planned := t144Planned(t, service, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations:   goodOps,
	})
	svc := planned["notes/svc.md"]
	for _, want := range []string{"今天临时关闭告警", "2026-10-20 修复了昨天的问题", "`--when yesterday`"} {
		if !strings.Contains(svc, want) {
			t.Fatalf("notes/svc.md missing exempted entry %q:\n%s", want, svc)
		}
	}
}

func TestProposeLocalReplaceEntryVerifiedAndAnchors(t *testing.T) {
	service, bundle, entries, _ := antirotFixture(t, func(repo string) {
		writeFile(t, filepath.Join(repo, "MEMORY.md"), "# Memory\n\n## Index\n- [[notes/cache]]\n")
		writeFile(t, filepath.Join(repo, "notes", "cache.md"), "# Cache\n\n"+
			"- redis eviction policy is allkeys-lru [source: agent://d1/claude/s0; added: 2026-01-01; status: hypothesis; anchors: pkg/old.go#OldFn]\n"+
			"- redis eviction policy is allkeys-lru backup [source: agent://d1/claude/s1; added: 2026-10-15]\n")
	})
	ctx := context.Background()
	oldEntry := entries["redis eviction policy is allkeys-lru"]

	t.Run("verified true with sessionIndices preserves original added and updates verified from session date", func(t *testing.T) {
		planned := t144Planned(t, service, DreamProposeInput{
			BundleID:     bundle.BundleID,
			BaseHead:     bundle.BaseHead,
			BaseRevision: bundle.BaseRevision,
			Operations: []DreamOperation{{
				Op:             OpReplaceEntry,
				Path:           "notes/cache.md",
				TargetEntryID:  oldEntry.ID,
				Fact:           "redis eviction policy is allkeys-lru",
				Status:         vault.StatusVerified,
				Verified:       true,
				Anchors:        []string{"pkg/new.go#NewFn"},
				SessionIndices: []int{0},
			}},
		})
		got := planned["notes/cache.md"]
		want := "- redis eviction policy is allkeys-lru [source: agent://d1/claude/s0; source: agent://d1/claude/sess-w3; added: 2026-01-01; status: verified; verified: 2026-10-20; anchors: pkg/new.go#NewFn]"
		if !strings.Contains(got, want) {
			t.Fatalf("planned notes/cache.md =\n%s\nwant substring:\n%s", got, want)
		}

		// Re-verified entry (added 2026-01-01, verified 2026-10-20) must have higher
		// RecencyBoost and rank ahead of the 2026-10-15 entry with identical search terms.
		parsed := vault.ParseFile("notes/cache.md", "r1", []byte(got))
		now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
		boostReverified := vault.RecencyBoost("2026-10-20", now)
		boostAdded := vault.RecencyBoost("2026-10-15", now)
		if boostReverified <= boostAdded {
			t.Fatalf("RecencyBoost(2026-10-20)=%f <= RecencyBoost(2026-10-15)=%f", boostReverified, boostAdded)
		}
		ranked := vault.RankEntries(parsed.Entries, "redis eviction policy allkeys-lru", now)
		if len(ranked) < 2 || ranked[0].Entry.VerifiedDate != "2026-10-20" || ranked[0].Entry.AddedDate != "2026-01-01" {
			t.Fatalf("expected re-verified entry to rank first: %+v", ranked)
		}
	})

	t.Run("verified true without sessionIndices uses today and omitted anchors preserves baseline", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{
			"bundleId":     bundle.BundleID,
			"baseHead":     bundle.BaseHead,
			"baseRevision": bundle.BaseRevision,
			"operations": []map[string]any{{
				"op":            OpReplaceEntry,
				"path":          "notes/cache.md",
				"targetEntryId": oldEntry.ID,
				"fact":          "redis eviction policy is allkeys-lru",
				"verified":      true,
			}},
		})
		var input DreamProposeInput
		if err := json.Unmarshal(raw, &input); err != nil {
			t.Fatal(err)
		}
		planned := t144Planned(t, service, input)
		want := "- redis eviction policy is allkeys-lru [source: agent://d1/claude/s0; added: 2026-01-01; status: hypothesis; verified: 2026-10-25; anchors: pkg/old.go#OldFn]"
		if !strings.Contains(planned["notes/cache.md"], want) {
			t.Fatalf("planned notes/cache.md =\n%s\nwant substring:\n%s", planned["notes/cache.md"], want)
		}
	})

	t.Run("replace_entry with empty anchors slice clears baseline anchors", func(t *testing.T) {
		planned := t144Planned(t, service, DreamProposeInput{
			BundleID:     bundle.BundleID,
			BaseHead:     bundle.BaseHead,
			BaseRevision: bundle.BaseRevision,
			Operations: []DreamOperation{{
				Op:            OpReplaceEntry,
				Path:          "notes/cache.md",
				TargetEntryID: oldEntry.ID,
				Fact:          "redis eviction policy is allkeys-lru",
				Anchors:       []string{},
				Verified:      true,
			}},
		})
		got := planned["notes/cache.md"]
		if strings.Contains(got, "anchors:") {
			t.Fatalf("expected empty anchors slice to clear baseline anchors:\n%s", got)
		}
	})

	t.Run("invalid verified/anchors combinations are rejected", func(t *testing.T) {
		for _, op := range []DreamOperation{
			{Op: OpAppendEntry, Path: "notes/cache.md", Fact: "x", Verified: true, SessionIndices: []int{0}},
			{Op: OpDeleteEntry, Path: "notes/cache.md", TargetEntryID: oldEntry.ID, Verified: true},
			{Op: OpDeleteEntry, Path: "notes/cache.md", TargetEntryID: oldEntry.ID, Anchors: []string{"pkg/a.go"}},
			{Op: OpAppendEntry, Path: "notes/cache.md", Fact: "x", Anchors: []string{"bad;anchor"}, SessionIndices: []int{0}},
		} {
			if _, err := service.ProposeLocal(ctx, DreamProposeInput{
				BundleID:     bundle.BundleID,
				BaseHead:     bundle.BaseHead,
				BaseRevision: bundle.BaseRevision,
				Operations:   []DreamOperation{op},
			}); !contractCode(err, "INVALID_ARGUMENT") {
				t.Fatalf("op %+v: err = %v, want INVALID_ARGUMENT", op, err)
			}
		}
	})
}

func TestPrepareLocalDetectsStaleAnchorsAndPinsToTop(t *testing.T) {
	hermeticHome(t)
	env := gitEnv(t)

	// Workspace repo with commit c1 -> c2 removing OldSym.
	ws := filepath.Join(t.TempDir(), "atlas-ws")
	writeFile(t, filepath.Join(ws, "pkg", "svc.go"), "package pkg\n\nfunc KeepSym() {}\nfunc OldSym() {}\n")
	gitRun(t, env, ws, "init", "-q", "-b", "main")
	gitRun(t, env, ws, "add", "--", "pkg/svc.go")
	gitRun(t, env, ws, "commit", "-q", "-m", "initial")
	c1 := gitRun(t, env, ws, "rev-parse", "HEAD")

	writeFile(t, filepath.Join(ws, "pkg", "svc.go"), "package pkg\n\nfunc KeepSym() {}\n")
	gitRun(t, env, ws, "add", "--", "pkg/svc.go")
	gitRun(t, env, ws, "commit", "-q", "-m", "drop OldSym")

	repo := initLocalRepo(t)
	writeFile(t, filepath.Join(repo, "MEMORY.md"), "# Memory\n\n## Index\n- [[notes/atlas-ws]]\n- [[notes/unrelated]]\n")
	writeFile(t, filepath.Join(repo, "notes", "unrelated.md"), "# Unrelated\n\n"+
		"- gardening tomatoes soil moisture rule [source: test; added: 2026-10-01; anchors: pkg/missing.go]\n")
	writeFile(t, filepath.Join(repo, "notes", "atlas-ws.md"), "# Atlas\n\n"+
		"- redis eviction policy is allkeys-lru in atlas-ws [source: test; added: 2026-10-20]\n"+
		"- old symbol handler rule [source: test; added: 2026-10-20; anchors: pkg/svc.go#OldSym]\n"+
		"- commit pinned rule [source: test; added: 2026-10-20; anchors: pkg/svc.go#KeepSym@"+c1+"]\n")
	gitRun(t, env, repo, "add", "-A")
	gitRun(t, env, repo, "commit", "-q", "-m", "seed anchor fixture")

	service := newTestService(t, repo, t.TempDir())
	service.Now = func() time.Time { return time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC) }
	if err := service.corpusCache().Save(corpus.Digest{
		SchemaVersion: corpus.SchemaVersion,
		Agent:         "claude-code",
		SessionID:     "sess-ws",
		SourceTag:     "agent://d1/claude/sess-ws",
		Date:          "2026-10-25",
		UpdatedAt:     "2026-10-25T10:00:00Z",
		CwdBase:       corpus.CwdBase(ws),
		CwdKey:        corpus.CwdKey(ws),
		Turns:         []corpus.Turn{{User: "check redis eviction policy allkeys-lru", Assistant: "ok"}},
	}); err != nil {
		t.Fatalf("save digest: %v", err)
	}

	bundle, err := service.PrepareLocal(context.Background(), PrepareRequest{Cwd: ws})
	if err != nil {
		t.Fatalf("PrepareLocal: %v", err)
	}

	staleFindings := 0
	for _, f := range bundle.Findings {
		if f.Code == doctor.CodeStaleCodeAnchor {
			staleFindings++
			if f.Severity != "warning" {
				t.Fatalf("STALE_CODE_ANCHOR severity = %q, want warning", f.Severity)
			}
			if f.Path == "notes/unrelated.md" {
				t.Fatalf("unrelated project note must not be flagged against atlas-ws: %+v", f)
			}
		}
	}
	if staleFindings != 2 {
		t.Fatalf("STALE_CODE_ANCHOR findings = %d, want 2 (notes/atlas-ws.md only): %+v", staleFindings, bundle.Findings)
	}
	if !strings.Contains(strings.Join(bundle.Rules.Tasks, "\n"), doctor.CodeStaleCodeAnchor) {
		t.Fatalf("rules.tasks missing STALE_CODE_ANCHOR: %v", bundle.Rules.Tasks)
	}
	if len(bundle.RelatedExistingEntries) != 3 {
		t.Fatalf("relatedExistingEntries len = %d, want 3: %+v", len(bundle.RelatedExistingEntries), bundle.RelatedExistingEntries)
	}
	// First 2 entries must be the stale-anchor entries pinned ahead of the non-stale BM25 match.
	for i := 0; i < 2; i++ {
		if len(bundle.RelatedExistingEntries[i].StaleAnchors) == 0 {
			t.Fatalf("relatedExistingEntries[%d] should be a pinned stale-anchor entry: %+v", i, bundle.RelatedExistingEntries[i])
		}
	}
	if len(bundle.RelatedExistingEntries[2].StaleAnchors) != 0 || !strings.Contains(bundle.RelatedExistingEntries[2].FactText, "redis eviction policy") {
		t.Fatalf("expected non-stale BM25 match last: %+v", bundle.RelatedExistingEntries[2])
	}
}
