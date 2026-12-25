package doctor_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/vault"
)

func TestWave3R07DoctorAntirotAndConditionAnchors(t *testing.T) {
	dir := newDoctorRepo(t)
	ws := t.TempDir()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	// Workspace has internal/live.go with LiveFn (GoneFn removed) and no internal/old.go.
	writeRepoFile(t, ws, "internal/live.go", "package internal\n\nfunc LiveFn() {}\n")

	mem := "# Memory\n\n" +
		"## Working preferences\n" +
		"- apiServer listenPort is :8080 in dev [source: s1; added: 2026-12-01]\n\n" +
		"## Index\n" +
		"- [[notes/app]] — app notes [project: myproj]\n" +
		"- [[notes/bare-link]]\n" +
		"- [[notes/tagged-bare]] [project: myproj]\n" +
		"- [[notes/dash-bare]] —\n" +
		"- [[notes/archive-myproj-p1]] — leaked archive link\n" +
		"- [[notes/history]] — generic history note\n" +
		"- [[notes/archive]] — generic archive note\n" +
		"- [[notes/myproj-archive]] — hot prefix archive trap\n" +
		"- [[notes/myproj-history-2026]] — hot prefix history trap\n"
	writeRepoFile(t, dir, "MEMORY.md", mem)

	longFact := strings.Repeat("x", 750)
	appNote := "# App\n\n" +
		"- apiServer listenPort uses :9090 in dev [source: s2; added: 2026-12-02]\n" +
		"- " + longFact + " [source: s2; added: 2026-12-02]\n" +
		"- old shim rule [source: s2; added: 2026-12-02; anchors: !internal/old.go]\n" +
		"- old sym rule [source: s2; added: 2026-12-02; anchors: !internal/live.go#GoneFn]\n" +
		"- active cond path [source: s2; added: 2026-12-02; anchors: !internal/live.go]\n" +
		"- active cond sym [source: s2; added: 2026-12-02; anchors: !internal/live.go#LiveFn]\n" +
		"- expired long " + longFact + " [source: s2; added: 2026-10-01; until: 2026-11-01]\n"
	writeRepoFile(t, dir, "notes/app.md", appNote)
	writeRepoFile(t, dir, "notes/bare-link.md", "# Bare\n")
	writeRepoFile(t, dir, "notes/tagged-bare.md", "# Tagged Bare\n")
	writeRepoFile(t, dir, "notes/dash-bare.md", "# Dash Bare\n")
	writeRepoFile(t, dir, "notes/history.md", "# History\n")
	writeRepoFile(t, dir, "notes/archive.md", "# Archive\n")
	writeRepoFile(t, dir, "notes/myproj-archive.md", "# Hot Archive Trap\n")
	writeRepoFile(t, dir, "notes/myproj-history-2026.md", "# Hot History Trap\n")
	// Cold archive containing a diverging apiServer listenPort value and an over-600B
	// historical fact must NOT trigger CONTRADICTION_CANDIDATE or ENTRY_LINE_BLOAT.
	writeRepoFile(t, dir, "notes/archive-myproj-p1.md", "# Archive\n\n"+
		"- apiServer listenPort was :7777 historically [source: s0; added: 2026-01-01; kind: event]\n"+
		"- apiServer listenPort was :6666 historically [source: s0; added: 2026-01-02]\n"+
		"- archived long "+longFact+" [source: s0; added: 2026-01-03; kind: event]\n")

	report, err := doctor.CheckWithOptions(context.Background(), dir, doctor.CheckOptions{
		Now:           func() time.Time { return now },
		WorkspacePath: ws,
		AllProjects:   true,
	})
	if err != nil {
		t.Fatalf("CheckWithOptions: %v", err)
	}

	if report.Counts.Error != 0 {
		t.Fatalf("expected 0 errors, got %+v", report.Issues)
	}

	// COLD_ARCHIVE_HOT_LEAK: MEMORY.md archive link + myproj-archive.md + myproj-history-2026.md.
	// Generic notes/history.md, notes/archive.md, and proper notes/archive-myproj-p1.md must NOT be flagged.
	leaks := issuesWithCode(report, doctor.CodeColdArchiveHotLeak)
	leakFiles := map[string]bool{}
	for _, iss := range leaks {
		leakFiles[iss.FilePath] = true
		if iss.Severity != doctor.SeverityWarning {
			t.Fatalf("leak severity = %s, want warning", iss.Severity)
		}
	}
	if !leakFiles["MEMORY.md"] || !leakFiles["notes/myproj-archive.md"] || !leakFiles["notes/myproj-history-2026.md"] {
		t.Fatalf("COLD_ARCHIVE_HOT_LEAK missing expected files: %+v", leaks)
	}
	for _, clean := range []string{"notes/history.md", "notes/archive.md", "notes/archive-myproj-p1.md"} {
		if leakFiles[clean] {
			t.Fatalf("COLD_ARCHIVE_HOT_LEAK falsely flagged %s: %+v", clean, leaks)
		}
	}

	// BARE_INDEX_LINK: bare-link, tagged-bare, dash-bare.
	bares := issuesWithCode(report, doctor.CodeBareIndexLink)
	if len(bares) != 3 {
		t.Fatalf("BARE_INDEX_LINK count = %d, want 3: %+v", len(bares), bares)
	}

	// ENTRY_LINE_BLOAT: only line 4 of notes/app.md (expired line 9 excluded).
	bloats := issuesWithCode(report, doctor.CodeEntryLineBloat)
	if len(bloats) != 1 || bloats[0].FilePath != "notes/app.md" || bloats[0].LineNumber != 4 {
		t.Fatalf("ENTRY_LINE_BLOAT = %+v, want notes/app.md:4", bloats)
	}

	// Cross-file CONTRADICTION_CANDIDATE: MEMORY.md vs notes/app.md only (archive excluded).
	contradictions := issuesWithCode(report, doctor.CodeContradictionCandidate)
	if len(contradictions) != 1 {
		t.Fatalf("CONTRADICTION_CANDIDATE = %+v, want exactly 1 (MEMORY.md vs notes/app.md)", contradictions)
	}
	if contradictions[0].FilePath != "MEMORY.md" || !strings.Contains(contradictions[0].Message, "notes/app.md:3") {
		t.Fatalf("unexpected contradiction: %+v", contradictions[0])
	}

	// RESOLVED_CONDITION_ANCHOR: lines 5 and 6 of notes/app.md; lines 7 and 8 stay silent.
	resolved := issuesWithCode(report, doctor.CodeResolvedConditionAnchor)
	if len(resolved) != 2 {
		t.Fatalf("RESOLVED_CONDITION_ANCHOR = %+v, want 2", resolved)
	}
	if !strings.Contains(resolved[0].Message, "condition target disappeared") ||
		!strings.Contains(resolved[1].Message, "condition symbol disappeared") {
		t.Fatalf("unexpected resolved messages: %+v", resolved)
	}
	if stale := issuesWithCode(report, doctor.CodeStaleCodeAnchor); len(stale) != 0 {
		t.Fatalf("existing negated anchors must not emit STALE_CODE_ANCHOR: %+v", stale)
	}

	// None of the new codes are auto-fixable.
	for _, code := range []string{
		doctor.CodeColdArchiveHotLeak,
		doctor.CodeBareIndexLink,
		doctor.CodeEntryLineBloat,
		doctor.CodeResolvedConditionAnchor,
	} {
		if doctor.AutoFixable(code) {
			t.Fatalf("%s must not be auto-fixable", code)
		}
	}

	// Verify ParseAnchorRelPath accepts `!` prefix and rejects `!!`.
	if rel, ok := doctor.ParseAnchorRelPath("!internal/old.go#Fn"); !ok || rel != "internal/old.go" {
		t.Fatalf("ParseAnchorRelPath(!internal/old.go#Fn) = (%q, %v)", rel, ok)
	}
	if _, ok := doctor.ParseAnchorRelPath("!!internal/old.go"); ok {
		t.Fatal("ParseAnchorRelPath must reject double bang")
	}
}

func TestCrossFileContradictionSameProjectAndExcludesArchive(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	files := []vault.ParsedFile{
		vault.ParseFile("MEMORY.md", "r1", []byte("# Memory\n\n## Index\n"+
			"- [[notes/alpha]] — alpha [project: atlas]\n"+
			"- [[notes/beta]] — beta [project: atlas]\n"+
			"- [[notes/other]] — other [project: zeus]\n")),
		vault.ParseFile("notes/alpha.md", "r1", []byte("# Alpha\n\n- cacheEngine timeout is 500ms [source: s1; added: 2026-12-01]\n")),
		vault.ParseFile("notes/beta.md", "r1", []byte("# Beta\n\n- cacheEngine timeout is 2000ms [source: s2; added: 2026-12-02]\n")),
		vault.ParseFile("notes/other.md", "r1", []byte("# Other\n\n- cacheEngine timeout is 9999ms [source: s3; added: 2026-12-03]\n")),
		vault.ParseFile("notes/svc.md", "r1", []byte("# Svc\n\n- workerQueue maxRetry is 3 [source: s1; added: 2026-12-01]\n")),
		vault.ParseFile("notes/svc-db.md", "r1", []byte("# Svc DB\n\n- workerQueue maxRetry is 8 [source: s2; added: 2026-12-02]\n")),
		vault.ParseFile("notes/archive-atlas-p1.md", "r1", []byte("# Archive Atlas\n\n- cacheEngine timeout is 123ms [source: s0; added: 2025-01-01]\n")),
	}
	pairs, total := doctor.ContradictionCandidates(files, now)
	if total != 2 || len(pairs) != 2 {
		t.Fatalf("ContradictionCandidates = %+v (total=%d), want 2 (alpha/beta and svc/svc-db)", pairs, total)
	}
	got := []string{
		pairs[0].Left.FilePath + "<->" + pairs[0].Right.FilePath,
		pairs[1].Left.FilePath + "<->" + pairs[1].Right.FilePath,
	}
	if got[0] != "notes/alpha.md<->notes/beta.md" || got[1] != "notes/svc-db.md<->notes/svc.md" {
		t.Fatalf("unexpected contradiction pairs: %v", got)
	}
}
