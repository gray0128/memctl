package dream

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/vault"
)

func wave3Fixture(t *testing.T, extraFiles map[string]string, digests []corpus.Digest) (*Service, DreamPrepareBundle, string) {
	t.Helper()
	hermeticHome(t)
	repo := initLocalRepo(t)
	ws := filepath.Join(t.TempDir(), "atlas")
	writeFile(t, filepath.Join(ws, "internal", "live.go"), "package internal\nfunc LiveFn() {}\n")

	mem := "# Memory\n\n## Index\n- [[notes/atlas]] — atlas service [project: atlas]\n"
	if custom, ok := extraFiles["MEMORY.md"]; ok {
		mem = custom
		delete(extraFiles, "MEMORY.md")
	}
	writeFile(t, filepath.Join(repo, "MEMORY.md"), mem)
	writeFile(t, filepath.Join(repo, "notes", "atlas.md"), "# Atlas\n\n"+
		"- existing state [source: agent://d1/claude/s1; added: 2026-10-01; kind: state]\n")
	for rel, content := range extraFiles {
		writeFile(t, filepath.Join(repo, filepath.FromSlash(rel)), content)
	}
	env := gitEnv(t)
	gitRun(t, env, repo, "add", "-A")
	gitRun(t, env, repo, "commit", "-q", "-m", "seed wave3")

	service := newTestService(t, repo, t.TempDir())
	service.Now = func() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) }
	for _, d := range digests {
		if d.CwdBase == "" {
			d.CwdBase = corpus.CwdBase(ws)
			d.CwdKey = corpus.CwdKey(ws)
		}
		if err := service.corpusCache().Save(d); err != nil {
			t.Fatalf("save digest: %v", err)
		}
	}
	bundle, err := service.PrepareLocal(context.Background(), PrepareRequest{Cwd: ws})
	if err != nil {
		t.Fatalf("PrepareLocal: %v", err)
	}
	return service, bundle, ws
}

func TestWave3ProposeDeltaGuardsAndAutoLinkWarning(t *testing.T) {
	digests := []corpus.Digest{{
		SchemaVersion: corpus.SchemaVersion,
		Agent:         "claude",
		SessionID:     "s2",
		SourceTag:     "agent://d1/claude/s2",
		Date:          "2026-12-24",
		UpdatedAt:     "2026-12-24T10:00:00Z",
		Turns:         []corpus.Turn{{User: "add note", Assistant: "done"}},
	}}
	service, bundle, _ := wave3Fixture(t, map[string]string{
		"MEMORY.md":                 "# Memory\n\n## Index\n- [[notes/atlas]] — atlas [project: atlas]\n- [[notes/preexisting-bare]]\n",
		"notes/preexisting-bare.md": "# Preexisting\n",
		"notes/archive-atlas-p1.md": "# Archive Atlas\n",
	}, digests)
	ctx := context.Background()

	// 1. Pre-existing BARE_INDEX_LINK does not block an unrelated proposal with a summary.
	okRes, err := service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:             OpAppendEntry,
			Path:           "notes/new-good.md",
			Fact:           "new good fact",
			IndexSummary:   "good note summary",
			SessionIndices: []int{0},
		}},
	})
	if err != nil {
		t.Fatalf("unrelated proposal blocked by pre-existing bare link: %v", err)
	}
	for _, w := range okRes.Warnings {
		if strings.Contains(w, doctor.CodeBareIndexLink) {
			t.Fatalf("unexpected BARE_INDEX_LINK warning when indexSummary supplied: %v", okRes.Warnings)
		}
	}

	// 2. operations[] append_entry to a new file WITHOUT indexSummary succeeds with BARE_INDEX_LINK warning.
	autoBare, err := service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:             OpAppendEntry,
			Path:           "notes/new-auto.md",
			Fact:           "auto linked fact",
			SessionIndices: []int{0},
		}},
	})
	if err != nil {
		t.Fatalf("operations[] auto-link without indexSummary must succeed: %v", err)
	}
	foundWarn := false
	for _, w := range autoBare.Warnings {
		if strings.Contains(w, doctor.CodeBareIndexLink) {
			foundWarn = true
		}
	}
	if !foundWarn {
		t.Fatalf("expected BARE_INDEX_LINK warning for auto-linked bare entry, got %v", autoBare.Warnings)
	}

	// 3. Explicit BARE_INDEX_LINK in operations[] writing directly to MEMORY.md ## Index is refused.
	_, err = service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:             OpAppendEntry,
			Path:           vault.EntryPointName,
			Heading:        "## Index",
			Fact:           "[[notes/atlas]]",
			SessionIndices: []int{0},
		}},
	})
	if !contractCode(err, "INVALID_ARGUMENT") || !strings.Contains(err.Error(), doctor.CodeBareIndexLink) {
		t.Fatalf("explicit bare link in operations[]: err = %v, want INVALID_ARGUMENT with BARE_INDEX_LINK", err)
	}

	// 4. Newly introduced COLD_ARCHIVE_HOT_LEAK in files[] is refused.
	fact := "leaked fact"
	line := assembledLine(bundle, []int{0}, fact)
	_, err = service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		NewMemories: []NewCandidate{{
			Kind:           "state",
			TargetPath:     "notes/atlas.md",
			Fact:           fact,
			SessionIndices: []int{0},
			Rationale:      "test leak",
		}},
		Files: []ProposeFile{
			{
				Path:    vault.EntryPointName,
				Action:  ChangeUpdate,
				Content: "# Memory\n\n## Index\n- [[notes/atlas]] — atlas [project: atlas]\n- [[notes/preexisting-bare]]\n- [[notes/archive-atlas-p1]] — leaked archive\n",
			},
			{
				Path:    "notes/atlas.md",
				Action:  ChangeUpdate,
				Content: "# Atlas\n\n- existing state [source: agent://d1/claude/s1; added: 2026-10-01; kind: state]\n" + line + "\n",
			},
		},
	})
	if !contractCode(err, "INVALID_ARGUMENT") || !strings.Contains(err.Error(), doctor.CodeColdArchiveHotLeak) {
		t.Fatalf("COLD_ARCHIVE_HOT_LEAK delta guard: err = %v, want INVALID_ARGUMENT", err)
	}

	// 5. Newly introduced BARE_INDEX_LINK in files[] is refused.
	_, err = service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		NewMemories: []NewCandidate{{
			Kind:           "state",
			TargetPath:     "notes/new-bare.md",
			Fact:           fact,
			SessionIndices: []int{0},
			Rationale:      "test bare",
		}},
		Files: []ProposeFile{
			{
				Path:    vault.EntryPointName,
				Action:  ChangeUpdate,
				Content: "# Memory\n\n## Index\n- [[notes/atlas]] — atlas [project: atlas]\n- [[notes/preexisting-bare]]\n- [[notes/new-bare]]\n",
			},
			{
				Path:    "notes/new-bare.md",
				Action:  ChangeCreate,
				Content: "# New Bare\n" + line + "\n",
			},
		},
	})
	if !contractCode(err, "INVALID_ARGUMENT") || !strings.Contains(err.Error(), doctor.CodeBareIndexLink) {
		t.Fatalf("files[] BARE_INDEX_LINK delta guard: err = %v, want INVALID_ARGUMENT", err)
	}

	// 6. files[] fact length guard: > 1200 B refused with LIMIT_EXCEEDED; 650 B warns.
	overFact := strings.Repeat("a", vault.MaxFactBytes+10)
	overLine := assembledLine(bundle, []int{0}, overFact)
	_, err = service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		NewMemories: []NewCandidate{{
			Kind:           "state",
			TargetPath:     "notes/atlas.md",
			Fact:           overFact,
			SessionIndices: []int{0},
			Rationale:      "too long",
		}},
		Files: []ProposeFile{{
			Path:    "notes/atlas.md",
			Action:  ChangeUpdate,
			Content: "# Atlas\n\n- existing state [source: agent://d1/claude/s1; added: 2026-10-01; kind: state]\n" + overLine + "\n",
		}},
	})
	if !contractCode(err, "LIMIT_EXCEEDED") {
		t.Fatalf("files[] > 1200 B fact: err = %v, want LIMIT_EXCEEDED", err)
	}

	eventOver := strings.Repeat("e", vault.MaxEventFactBytes+10)
	eventOverLine := assembledLine(bundle, []int{0}, eventOver)
	_, err = service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		NewMemories: []NewCandidate{{
			Kind:           "event",
			TargetPath:     "notes/atlas.md",
			Fact:           eventOver,
			SessionIndices: []int{0},
			Rationale:      "event too long",
		}},
		Files: []ProposeFile{{
			Path:    "notes/atlas.md",
			Action:  ChangeUpdate,
			Content: "# Atlas\n\n- existing state [source: agent://d1/claude/s1; added: 2026-10-01; kind: state]\n" + eventOverLine + "\n",
		}},
	})
	if !contractCode(err, "LIMIT_EXCEEDED") {
		t.Fatalf("files[] event > 600 B fact: err = %v, want LIMIT_EXCEEDED", err)
	}
}

func TestWave3HypothesisPromotionGate(t *testing.T) {
	digests := []corpus.Digest{
		{
			SchemaVersion: corpus.SchemaVersion,
			Agent:         "claude",
			SessionID:     "s1",
			SourceTag:     "agent://other-device/claude/s1", // same sid s1 as baseline!
			Date:          "2026-12-24",
			UpdatedAt:     "2026-12-24T10:00:00Z",
			Turns:         []corpus.Turn{{User: "recheck", Assistant: "ok"}},
		},
		{
			SchemaVersion: corpus.SchemaVersion,
			Agent:         "claude",
			SessionID:     "s2",
			SourceTag:     "agent://d1/claude/s2",
			Date:          "2026-12-24", // same date as personal baseline!
			UpdatedAt:     "2026-12-24T09:00:00Z",
			Turns:         []corpus.Turn{{User: "second session same day", Assistant: "ok"}},
		},
		{
			SchemaVersion: corpus.SchemaVersion,
			Agent:         "claude",
			SessionID:     "s3",
			SourceTag:     "agent://d1/claude/s3",
			Date:          "2026-12-25", // different date!
			UpdatedAt:     "2026-12-25T09:00:00Z",
			Turns:         []corpus.Turn{{User: "third session next day", Assistant: "ok"}},
		},
	}
	hypLine := "- atlas retries timeout [source: agent://d1/claude/s1; added: 2026-12-24; status: hypothesis]"
	personalHyp := "- user prefers terse diffs [source: agent://d1/claude/s1; added: 2026-12-24; status: hypothesis]"
	service, bundle, _ := wave3Fixture(t, map[string]string{
		"MEMORY.md":               "# Memory\n\n## Index\n- [[notes/atlas]] — atlas [project: atlas]\n- [[notes/personal-prefs]] — personal preferences\n",
		"notes/atlas.md":          "# Atlas\n\n" + hypLine + "\n",
		"notes/personal-prefs.md": "# Personal Prefs\n\n" + personalHyp + "\n",
	}, digests)
	ctx := context.Background()

	indexOf := func(sid string) int {
		for _, s := range bundle.Sessions {
			if s.SessionID == sid {
				return s.SessionIndex
			}
		}
		t.Fatalf("missing session %s", sid)
		return -1
	}
	idxS1, idxS2, idxS3 := indexOf("s1"), indexOf("s2"), indexOf("s3")

	// 1. Promoting with only 1 distinct session ID (s1 on another device) is rejected.
	_, err := service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:             OpReplaceEntry,
			Path:           "notes/atlas.md",
			TargetRawLine:  hypLine,
			Fact:           "atlas retries timeout confirmed",
			Status:         vault.StatusVerified,
			SessionIndices: []int{idxS1},
		}},
	})
	if !contractCode(err, "INVALID_ARGUMENT") {
		t.Fatalf("1-session promotion: err = %v, want INVALID_ARGUMENT", err)
	}

	// 2. Promoting with 2 distinct session IDs succeeds for regular project note.
	if _, err := service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:             OpReplaceEntry,
			Path:           "notes/atlas.md",
			TargetRawLine:  hypLine,
			Fact:           "atlas retries timeout confirmed",
			Status:         vault.StatusVerified,
			SessionIndices: []int{idxS2},
		}},
	}); err != nil {
		t.Fatalf("2-session promotion failed: %v", err)
	}

	// 3. Promoting with userExplicitDirective: true succeeds even with 1 session.
	if _, err := service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:                    OpReplaceEntry,
			Path:                  "notes/atlas.md",
			TargetRawLine:         hypLine,
			Fact:                  "atlas retries timeout explicitly confirmed",
			Status:                vault.StatusVerified,
			SessionIndices:        []int{idxS1},
			UserExplicitDirective: true,
		}},
	}); err != nil {
		t.Fatalf("userExplicitDirective promotion failed: %v", err)
	}

	// 4. Personal note with 2 distinct sessions on the SAME date is rejected.
	_, err = service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:             OpReplaceEntry,
			Path:           "notes/personal-prefs.md",
			TargetRawLine:  personalHyp,
			Fact:           "user prefers terse diffs",
			Status:         vault.StatusVerified,
			SessionIndices: []int{idxS2},
		}},
	})
	if !contractCode(err, "INVALID_ARGUMENT") || !strings.Contains(err.Error(), "date") {
		t.Fatalf("personal same-day promotion: err = %v, want INVALID_ARGUMENT mentioning date", err)
	}

	// 5. Personal note with 2 distinct sessions across 2 distinct dates succeeds.
	if _, err := service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:             OpReplaceEntry,
			Path:           "notes/personal-prefs.md",
			TargetRawLine:  personalHyp,
			Fact:           "user prefers terse diffs",
			Status:         vault.StatusVerified,
			SessionIndices: []int{idxS3},
		}},
	}); err != nil {
		t.Fatalf("personal multi-day promotion failed: %v", err)
	}

	// 6. userExplicitDirective rejected on non-replace_entry ops.
	_, err = service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:                    OpAppendEntry,
			Path:                  "notes/atlas.md",
			Fact:                  "bad flag",
			SessionIndices:        []int{idxS1},
			UserExplicitDirective: true,
		}},
	})
	if !contractCode(err, "INVALID_ARGUMENT") {
		t.Fatalf("userExplicitDirective on append_entry: err = %v, want INVALID_ARGUMENT", err)
	}
}

func TestWave3ResolvedConditionAnchorInDreamPrepare(t *testing.T) {
	_, bundle, _ := wave3Fixture(t, map[string]string{
		"notes/atlas.md": "# Atlas\n\n" +
			"- remove old shim after migration [source: agent://d1/claude/s1; added: 2026-10-01; anchors: !internal/old.go]\n" +
			"- keep live shim rule [source: agent://d1/claude/s1; added: 2026-10-01; anchors: !internal/live.go]\n",
	}, nil)

	foundFinding := false
	for _, f := range bundle.Findings {
		if f.Code == doctor.CodeResolvedConditionAnchor && f.Path == "notes/atlas.md" && f.Line == 3 && f.Severity == "warning" {
			foundFinding = true
		}
		if f.Code == doctor.CodeStaleCodeAnchor && f.Line == 4 {
			t.Fatalf("existing negated anchor emitted STALE_CODE_ANCHOR: %+v", f)
		}
	}
	if !foundFinding {
		t.Fatalf("expected RESOLVED_CONDITION_ANCHOR finding in prepare bundle, got %+v", bundle.Findings)
	}

	foundPinned := false
	for _, rel := range bundle.RelatedExistingEntries {
		if rel.FilePath == "notes/atlas.md" && rel.LineNumber == 3 && len(rel.StaleAnchors) > 0 && rel.StaleAnchors[0] == "!internal/old.go" {
			foundPinned = true
		}
	}
	if !foundPinned {
		t.Fatalf("expected resolved condition anchor entry pinned in relatedExistingEntries, got %+v", bundle.RelatedExistingEntries)
	}

	tasks := strings.Join(bundle.Rules.Tasks, "\n")
	if !strings.Contains(tasks, doctor.CodeResolvedConditionAnchor) {
		t.Fatalf("expected RESOLVED_CONDITION_ANCHOR task in Rules.Tasks, got %v", bundle.Rules.Tasks)
	}
}
