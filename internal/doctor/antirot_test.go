package doctor_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/vault"
)

func runGitAt(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestStaleHypothesisEscalationAndVerifiedRenewal(t *testing.T) {
	dir := newDoctorRepo(t)
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

	writeRepoFile(t, dir, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/hyp]]\n")
	writeRepoFile(t, dir, "notes/hyp.md", "# Hypotheses\n\n"+
		"- 刚提出的猜测 [source: s; added: 2026-11-10; status: hypothesis]\n"+
		"- 刚好 21 天的猜测 [source: s; added: 2026-11-04; status: hypothesis]\n"+
		"- 超过 21 天的猜测 [source: s; added: 2026-11-03; status: hypothesis]\n"+
		"- 续期后的猜测 [source: s; added: 2026-10-01; verified: 2026-11-20; status: hypothesis]\n"+
		"- 已过期的旧猜测 [source: s; added: 2026-09-01; until: 2026-10-01; status: hypothesis]\n")

	report, err := doctor.CheckAt(context.Background(), dir, func() time.Time { return now })
	if err != nil {
		t.Fatalf("CheckAt: %v", err)
	}

	unconfirmed := issuesWithCode(report, doctor.CodeUnconfirmedHypothesis)
	if len(unconfirmed) != 3 || unconfirmed[0].LineNumber != 3 || unconfirmed[1].LineNumber != 4 || unconfirmed[2].LineNumber != 6 {
		t.Fatalf("UNCONFIRMED_HYPOTHESIS = %+v, want lines 3, 4, 6", unconfirmed)
	}
	stale := issuesWithCode(report, doctor.CodeStaleHypothesis)
	if len(stale) != 1 || stale[0].LineNumber != 5 || stale[0].Severity != doctor.SeverityWarning {
		t.Fatalf("STALE_HYPOTHESIS = %+v, want line 5 warning", stale)
	}
	if report.Counts.Error != 0 {
		t.Fatalf("unexpected error issues: %+v", report.Issues)
	}
}

func TestStaleCodeAnchorsChecksPathSymbolCommitDateAndSymlinkEscape(t *testing.T) {
	ctx := context.Background()
	memRepo := newDoctorRepo(t)
	ws := filepath.Join(t.TempDir(), "code")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatalf("mkdir code ws: %v", err)
	}
	if err := git.Init(ctx, ws); err != nil {
		t.Fatalf("git init code ws: %v", err)
	}
	outsideDir := t.TempDir()
	writeRepoFile(t, outsideDir, "secret.go", "package secret\nfunc SecretSym() {}\n")

	writeRepoFile(t, ws, "pkg/svc.go", "package pkg\n\nfunc KeepSym() {}\nfunc BeforeEdit() {}\n")
	writeRepoFile(t, ws, "pkg/old.go", "package pkg\nfunc OldFunc() {}\n")
	runGitAt(t, ws, "add", "--", "pkg/svc.go", "pkg/old.go")
	runGitAt(t, ws, "commit", "-m", "initial code")
	c1 := runGitAt(t, ws, "rev-parse", "HEAD")

	// Modify pkg/svc.go and delete pkg/old.go in a second commit dated 2026-11-20.
	writeRepoFile(t, ws, "pkg/svc.go", "package pkg\n\nfunc KeepSym() {}\n")
	if err := os.Remove(filepath.Join(ws, "pkg", "old.go")); err != nil {
		t.Fatalf("remove pkg/old.go: %v", err)
	}
	runGitAt(t, ws, "add", "-A")
	cmd := exec.Command("git", "commit", "-m", "drop BeforeEdit and old.go")
	cmd.Dir = ws
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
		"GIT_AUTHOR_DATE=2026-11-20T10:00:00Z",
		"GIT_COMMITTER_DATE=2026-11-20T10:00:00Z",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("commit 2: %v\n%s", err, string(out))
	}

	// Symlink escape inside ws pointing to outsideDir/secret.go must be rejected by os.OpenRoot.
	_ = os.Symlink(filepath.Join(outsideDir, "secret.go"), filepath.Join(ws, "pkg", "escape.go"))

	writeRepoFile(t, memRepo, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/code]]\n")
	writeRepoFile(t, memRepo, "notes/code.md", "# Code\n\n"+
		"- Missing explicit path [source: s; added: 2026-11-01; anchors: pkg/missing.go]\n"+
		"- Missing symbol [source: s; added: 2026-11-25; anchors: pkg/svc.go#BeforeEdit]\n"+
		"- Valid symbol with old commit [source: s; added: 2026-11-25; anchors: pkg/svc.go#KeepSym@"+c1+"]\n"+
		"- Explicit anchor modified after recency date [source: s; added: 2026-11-10; anchors: pkg/svc.go#KeepSym]\n"+
		"- Fresh verified explicit anchor [source: s; added: 2026-11-10; verified: 2026-11-21; anchors: pkg/svc.go#KeepSym]\n"+
		"- Symlink escape anchor [source: s; added: 2026-11-25; anchors: pkg/escape.go#SecretSym]\n"+
		"- Deleted bare backtick path `pkg/old.go` and prose `application/json` [source: s; added: 2026-11-01]\n"+
		"- Backtick with explicit missing symbol `pkg/svc.go#GoneSym` [source: s; added: 2026-11-25]\n")

	// Run CheckWithOptions from a subdirectory of ws to verify git top-level normalization.
	subWs := filepath.Join(ws, "pkg")
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	report, err := doctor.CheckWithOptions(ctx, memRepo, doctor.CheckOptions{
		Now:           func() time.Time { return now },
		WorkspacePath: subWs,
	})
	if err != nil {
		t.Fatalf("CheckWithOptions: %v", err)
	}

	stale := issuesWithCode(report, doctor.CodeStaleCodeAnchor)
	gotByLine := map[int]string{}
	for _, issue := range stale {
		gotByLine[issue.LineNumber] = issue.Message
	}
	if _, ok := gotByLine[3]; !ok || !strings.Contains(gotByLine[3], "missing path") {
		t.Fatalf("line 3 missing path not reported: %+v", stale)
	}
	if _, ok := gotByLine[4]; !ok || !strings.Contains(gotByLine[4], "missing symbol") {
		t.Fatalf("line 4 missing symbol not reported: %+v", stale)
	}
	if _, ok := gotByLine[5]; !ok || !strings.Contains(gotByLine[5], "changed since") {
		t.Fatalf("line 5 commit diff not reported: %+v", stale)
	}
	if _, ok := gotByLine[6]; !ok || !strings.Contains(gotByLine[6], "modified since 2026-11-10") {
		t.Fatalf("line 6 recency log not reported: %+v", stale)
	}
	if msg, ok := gotByLine[7]; ok {
		t.Fatalf("line 7 verified on 2026-11-21 should not be stale, got %q", msg)
	}
	if _, ok := gotByLine[8]; !ok {
		t.Fatalf("line 8 symlink escape should fail root stat/open: %+v", stale)
	}
	if msg, ok := gotByLine[9]; !ok || !strings.Contains(msg, "pkg/old.go") || strings.Contains(msg, "application/json") {
		t.Fatalf("line 9 deleted git backtick check unexpected: %q (all=%+v)", msg, stale)
	}
	if _, ok := gotByLine[10]; !ok || !strings.Contains(gotByLine[10], "missing symbol") {
		t.Fatalf("line 10 backtick explicit symbol not reported: %+v", stale)
	}
	if _, err := git.Head(ctx, memRepo); err == nil {
		t.Fatal("unborn memRepo unexpectedly got HEAD")
	}
}

func TestParseAnchorRelPathAndPathEscapeRejection(t *testing.T) {
	invalid := []string{
		"",
		"   ",
		"../outside.go",
		"pkg/../../secret.go",
		"/etc/passwd",
		"~/secret.go",
		`C:\repo\main.go`,
		`pkg\svc.go`,
		".git/config",
		"pkg/.git/HEAD",
		"https://example.com/pkg/svc.go",
		"--corpus-only",
		"pkg/svc.go#Sym@../bad",
		"pkg/svc.go#Sym@HEAD..main",
		"pkg/svc.go#Sym@-flag",
		"pkg/svc.go#",
	}
	for _, raw := range invalid {
		if rel, ok := doctor.ParseAnchorRelPath(raw); ok {
			t.Fatalf("ParseAnchorRelPath(%q) = (%q, true), want rejected", raw, rel)
		}
	}

	valid := map[string]string{
		"./pkg/svc.go#KeepSym@abc123": "pkg/svc.go",
		"internal/doctor/antirot.go":  "internal/doctor/antirot.go",
	}
	for raw, want := range valid {
		if rel, ok := doctor.ParseAnchorRelPath(raw); !ok || rel != want {
			t.Fatalf("ParseAnchorRelPath(%q) = (%q, %v), want (%q, true)", raw, rel, ok, want)
		}
	}

	// Even when an outside sibling file exists at ../outside.go, path-escape
	// anchors must be rejected by parseAnchorSpec rather than probing outside ws.
	parent := t.TempDir()
	ws := filepath.Join(parent, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, parent, "outside.go", "package outside\nfunc OutsideSym() {}\n")

	parsed := vault.ParseFile("notes/escape.md", "rev1", []byte("# Escape\n\n"+
		"- Parent traversal [source: s; added: 2026-11-25; anchors: ../outside.go#OutsideSym]\n"+
		"- Absolute path [source: s; added: 2026-11-25; anchors: /etc/passwd]\n"+
		"- Git internal [source: s; added: 2026-11-25; anchors: .git/HEAD]\n"))
	findings := doctor.StaleCodeAnchors(context.Background(), ws, []vault.ParsedFile{parsed}, time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC))
	if len(findings) != 0 {
		t.Fatalf("path-escape anchors should be ignored/rejected without probing outside files, got %+v", findings)
	}
}

func TestStaleHypothesisCustomThresholdAndNonFixableCodes(t *testing.T) {
	dir := newDoctorRepo(t)
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	writeRepoFile(t, dir, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/hyp]]\n")
	writeRepoFile(t, dir, "notes/hyp.md", "# Hypotheses\n\n"+
		"- 8天猜测 [source: s; added: 2026-11-17; status: hypothesis]\n"+
		"- 11天猜测 [source: s; added: 2026-11-14; status: hypothesis]\n")

	report, err := doctor.CheckWithOptions(context.Background(), dir, doctor.CheckOptions{
		Now:                 func() time.Time { return now },
		HypothesisStaleDays: 10,
	})
	if err != nil {
		t.Fatalf("CheckWithOptions: %v", err)
	}
	unconfirmed := issuesWithCode(report, doctor.CodeUnconfirmedHypothesis)
	stale := issuesWithCode(report, doctor.CodeStaleHypothesis)
	if len(unconfirmed) != 1 || unconfirmed[0].LineNumber != 3 {
		t.Fatalf("UNCONFIRMED_HYPOTHESIS = %+v, want line 3", unconfirmed)
	}
	if len(stale) != 1 || stale[0].LineNumber != 4 {
		t.Fatalf("STALE_HYPOTHESIS = %+v, want line 4", stale)
	}
	for _, code := range []string{doctor.CodeStaleCodeAnchor, doctor.CodeStaleHypothesis, doctor.CodeContradictionCandidate} {
		if doctor.AutoFixable(code) {
			t.Fatalf("%s must not be auto-fixable", code)
		}
	}
}

func TestContradictionCandidatesDetectsValueAndPolarityConflicts(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	content := "# Service\n\n" +
		"- server listenPort is :8080 in dev [source: s; added: 2026-11-01]\n" +
		"- server listenPort uses :9090 in dev [source: s; added: 2026-11-02]\n" +
		"- hook scripts pass --sync-timeout 5s during startup checks [source: s; added: 2026-11-01]\n" +
		"- background worker uses --sync-timeout 30s when pushing commits [source: s; added: 2026-11-02]\n" +
		"- always pass --corpus-only when PreCompact fires in hooks [source: s; added: 2026-11-01]\n" +
		"- never pass --corpus-only in normal sync calls [source: s; added: 2026-11-03]\n" +
		"- 2026-10-01 switched max_retries to 3 [source: s; added: 2026-10-01; kind: event]\n" +
		"- 2026-11-01 switched max_retries to 5 [source: s; added: 2026-11-01; kind: event]\n" +
		"- keep max_worker_pool_size set to 10 in prod config [source: s; added: 2026-11-01]\n" +
		"- keep max_worker_pool_size set to 20 in prod config [source: s; added: 2026-11-02]\n" +
		"- 禁止修改 WORKFLOW_GUARD 目录下配置 [source: s; added: 2026-11-01]\n" +
		"- 允许修改 WORKFLOW_GUARD 目录下配置 [source: s; added: 2026-11-05]\n"

	parsed := vault.ParseFile("notes/svc.md", "rev1", []byte(content))
	nearPairs, _ := doctor.NearDuplicates([]vault.ParsedFile{parsed}, now)
	if len(nearPairs) != 1 || nearPairs[0].Left.LineNumber != 11 || nearPairs[0].Right.LineNumber != 12 {
		t.Fatalf("expected lines 11/12 to be classified as NEAR_DUPLICATE, got %+v", nearPairs)
	}

	pairs, total := doctor.ContradictionCandidates([]vault.ParsedFile{parsed}, now)
	if total != len(pairs) {
		t.Fatalf("total=%d != len(pairs)=%d", total, len(pairs))
	}
	if len(pairs) != 4 {
		t.Fatalf("ContradictionCandidates = %+v (len=%d), want 4 (ports, flag value, EN polarity, CN polarity; skipping events & near-dup)", pairs, len(pairs))
	}
	if pairs[0].Left.LineNumber != 3 || pairs[0].Right.LineNumber != 4 || pairs[0].Reason != "port divergence" {
		t.Fatalf("pair 0 = %+v", pairs[0])
	}
	if pairs[1].Left.LineNumber != 5 || pairs[1].Right.LineNumber != 6 || pairs[1].Reason != "numeric value divergence" {
		t.Fatalf("pair 1 = %+v", pairs[1])
	}
	if pairs[2].Left.LineNumber != 7 || pairs[2].Right.LineNumber != 8 || pairs[2].Reason != "polarity opposition" {
		t.Fatalf("pair 2 = %+v", pairs[2])
	}
	if pairs[3].Left.LineNumber != 13 || pairs[3].Right.LineNumber != 14 || pairs[3].Reason != "polarity opposition" {
		t.Fatalf("pair 3 = %+v", pairs[3])
	}

	// Verify CheckWithOptions surfaces CONTRADICTION_CANDIDATE as a non-fixable warning.
	dir := newDoctorRepo(t)
	writeRepoFile(t, dir, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/svc]]\n")
	writeRepoFile(t, dir, "notes/svc.md", content)
	report, err := doctor.CheckWithOptions(context.Background(), dir, doctor.CheckOptions{
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("CheckWithOptions: %v", err)
	}
	cIssues := issuesWithCode(report, doctor.CodeContradictionCandidate)
	if len(cIssues) != 4 {
		t.Fatalf("doctor CONTRADICTION_CANDIDATE issues = %+v, want 4", cIssues)
	}
	for _, issue := range cIssues {
		if issue.Severity != doctor.SeverityWarning || issue.AutoFixable {
			t.Fatalf("unexpected CONTRADICTION_CANDIDATE issue metadata: %+v", issue)
		}
	}
}

func TestContradictionCandidatesFiltersProperNounsClauseNoiseAndUbiquitousTerms(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	files := []vault.ParsedFile{
		vault.ParseFile("MEMORY.md", "r1", []byte("# Memory\n\n"+
			"## Index\n"+
			"- [[notes/a]] — service A [project: demo]\n"+
			"- [[notes/b]] — service B [project: demo]\n"+
			"- [[notes/c]] — service C [project: demo]\n"+
			"- [[notes/d]] — service D [project: demo]\n\n"+
			"## Working preferences\n"+
			"- MacMini 与 MacBookPro 将六处配置软链到统一文件 [source: s; added: 2026-11-01]\n"+
			"- MacMini 判定外部解析或端口存活严禁采信本机 dig 结果 [source: s; added: 2026-11-02]\n"+
			"- RustDesk 服务端在 txy-ruichi 运行版本 1.1.16 [source: s; added: 2026-11-30]\n"+
			"- macOS RustDesk 客户端版本 v1.5.3 不影响后台被控 [source: s; added: 2026-12-02]\n"+
			"- 发布入口见 GitHub Actions 文档第 6.1 节 [source: s; added: 2026-10-18]\n"+
			"- GitHub Releases 能力表指向规范 §6.2 且已同步 [source: s; added: 2026-10-21]\n"+
			"- 服务启动必配 AHUB_PUBLIC_URL=https://a.example 供 API 使用 [source: s; added: 2026-12-01]\n"+
			"- 仓库接入 AEL 与 AHUB_PUBLIC_URL 回归校验；未获授权禁止运行 ael lock [source: s; added: 2026-12-02]\n")),
		vault.ParseFile("notes/a.md", "r1", []byte("# A\n\n"+
			"- commonHelper runs in prod mode [source: s; added: 2026-12-01]\n"+
			"- apiServer listenPort is :8080 in dev [source: s; added: 2026-12-01]\n")),
		vault.ParseFile("notes/b.md", "r1", []byte("# B\n\n"+
			"- commonHelper never runs in prod mode [source: s; added: 2026-12-02]\n"+
			"- apiServer listenPort uses :9090 in dev [source: s; added: 2026-12-02]\n")),
		vault.ParseFile("notes/c.md", "r1", []byte("# C\n\n"+
			"- commonHelper logs metrics cleanly [source: s; added: 2026-12-03]\n")),
		vault.ParseFile("notes/d.md", "r1", []byte("# D\n\n"+
			"- commonHelper validates inputs cleanly [source: s; added: 2026-12-04]\n")),
	}
	pairs, total := doctor.ContradictionCandidates(files, now)
	if total != 1 || len(pairs) != 1 {
		t.Fatalf("ContradictionCandidates = %+v (total=%d), want exactly 1 (notes/a.md apiServer listenPort vs notes/b.md)", pairs, total)
	}
	p := pairs[0]
	if p.Left.FilePath != "notes/a.md" || p.Right.FilePath != "notes/b.md" || p.Reason != "port divergence" {
		t.Fatalf("unexpected contradiction pair: %+v", p)
	}
}

func TestStaleCodeAnchorsScopedToWorkspaceProjectAndAllProjects(t *testing.T) {
	ctx := context.Background()
	memRepo := newDoctorRepo(t)
	ws := filepath.Join(t.TempDir(), "alpha")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := git.Init(ctx, ws); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, memRepo, "MEMORY.md", "# Memory\n\n## Index\n"+
		"- [[notes/alpha]] — Alpha service\n"+
		"- [[notes/custom-domain]] — Custom topic [project: alpha]\n"+
		"- [[notes/beta]] — Beta service\n")
	writeRepoFile(t, memRepo, "notes/alpha.md", "# Alpha\n\n"+
		"- Alpha missing anchor [source: s; added: 2026-11-25; anchors: alpha/missing.go]\n")
	writeRepoFile(t, memRepo, "notes/custom-domain.md", "# Custom\n\n"+
		"- Custom missing anchor [source: s; added: 2026-11-25; anchors: alpha/custom.go]\n")
	writeRepoFile(t, memRepo, "notes/beta.md", "# Beta\n\n"+
		"- Beta missing anchor [source: s; added: 2026-11-25; anchors: beta/only.go]\n")

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	// Default scoped mode checks alpha.md and [project: alpha] custom-domain.md, skipping beta.md.
	scoped, err := doctor.CheckWithOptions(ctx, memRepo, doctor.CheckOptions{
		Now:           func() time.Time { return now },
		WorkspacePath: ws,
	})
	if err != nil {
		t.Fatalf("scoped CheckWithOptions: %v", err)
	}
	scopedStale := issuesWithCode(scoped, doctor.CodeStaleCodeAnchor)
	if len(scopedStale) != 2 {
		t.Fatalf("scoped STALE_CODE_ANCHOR = %+v, want 2 (alpha.md + custom-domain.md)", scopedStale)
	}
	for _, issue := range scopedStale {
		if issue.FilePath == "notes/beta.md" {
			t.Fatalf("scoped check must not flag notes/beta.md: %+v", scopedStale)
		}
	}

	// AllProjects: true checks beta.md too.
	all, err := doctor.CheckWithOptions(ctx, memRepo, doctor.CheckOptions{
		Now:           func() time.Time { return now },
		WorkspacePath: ws,
		AllProjects:   true,
	})
	if err != nil {
		t.Fatalf("all-projects CheckWithOptions: %v", err)
	}
	allStale := issuesWithCode(all, doctor.CodeStaleCodeAnchor)
	if len(allStale) != 3 {
		t.Fatalf("all-projects STALE_CODE_ANCHOR = %+v, want 3", allStale)
	}
}

func TestCheckEntryAnchorsFastMultiAndSharedNoteResolution(t *testing.T) {
	base := t.TempDir()
	agentHub := filepath.Join(base, "agent-hub")
	ahubAssistant := filepath.Join(base, "ahub-assistant")

	writeRepoFile(t, agentHub, ".ael/ael.lock", "lock\n")
	writeRepoFile(t, ahubAssistant, "src/providers/router.ts", "export function createModelRouter() {}\nexport function createRoutedModels() {}\n")
	writeRepoFile(t, ahubAssistant, "src/discord/proactive.ts", "export function createModelSwitchNotifier() {}\n")

	entry := vault.MemoryEntry{
		Anchors: []string{
			".ael/ael.lock",
			"src/providers/router.ts#createModelRouter@d91e8f0",
			"src/providers/router.ts#createRoutedModels@d91e8f0",
			"src/discord/proactive.ts#createModelSwitchNotifier@d91e8f0",
		},
		FactText: "shared multi-project note referencing `Swatinem/rust-cache@v2`",
	}

	// Single-root check against agent-hub flags the 3 ahub-assistant anchors.
	single := doctor.CheckEntryAnchorsFast(agentHub, entry)
	if len(single) != 3 {
		t.Fatalf("CheckEntryAnchorsFast(agent-hub) = %v, want 3 sibling-repo anchors", single)
	}

	// Multi-root check across both roots (including duplicate + empty + nonexistent) reports 0 stale.
	multi := doctor.CheckEntryAnchorsFastMulti([]string{agentHub, "", filepath.Join(base, "missing-dir"), ahubAssistant, agentHub}, entry)
	if len(multi) != 0 {
		t.Fatalf("CheckEntryAnchorsFastMulti(both roots) = %v, want 0 stale", multi)
	}

	// An anchor missing in ALL roots is still reported stale.
	entryWithMissing := entry
	entryWithMissing.Anchors = append(append([]string(nil), entry.Anchors...), "src/nonexistent.ts#GoneFn")
	multiMissing := doctor.CheckEntryAnchorsFastMulti([]string{agentHub, ahubAssistant}, entryWithMissing)
	if len(multiMissing) != 1 || multiMissing[0] != "src/nonexistent.ts#GoneFn" {
		t.Fatalf("CheckEntryAnchorsFastMulti(missing in all roots) = %v, want [src/nonexistent.ts#GoneFn]", multiMissing)
	}
}

func TestStaleCodeAnchorsWithConfigMultiRootAndVersionTagRejection(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	agentHub := filepath.Join(base, "agent-hub")
	ahubAssistant := filepath.Join(base, "ahub-assistant")

	for _, dir := range []string{agentHub, ahubAssistant} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := git.Init(ctx, dir); err != nil {
			t.Fatal(err)
		}
	}

	runGitAtDated := func(dir, isoDate string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Tester",
			"GIT_AUTHOR_EMAIL=tester@example.com",
			"GIT_COMMITTER_NAME=Tester",
			"GIT_COMMITTER_EMAIL=tester@example.com",
			"GIT_AUTHOR_DATE="+isoDate,
			"GIT_COMMITTER_DATE="+isoDate,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}

	writeRepoFile(t, agentHub, ".ael/ael.lock", "lock\n")
	runGitAt(t, agentHub, "add", ".ael/ael.lock")
	runGitAtDated(agentHub, "2026-12-27T10:00:00Z", "commit", "-m", "init agent-hub")

	writeRepoFile(t, ahubAssistant, "src/providers/router.ts", "export function createModelRouter() {}\n")
	writeRepoFile(t, ahubAssistant, "src/discord/proactive.ts", "export function createModelSwitchNotifier() {}\n")
	writeRepoFile(t, ahubAssistant, "src/legacy.ts", "export const oldFlag = true\n")
	runGitAt(t, ahubAssistant, "add", ".")
	runGitAtDated(ahubAssistant, "2026-12-27T10:00:00Z", "commit", "-m", "init ahub-assistant")
	c1 := runGitAt(t, ahubAssistant, "rev-parse", "HEAD")

	// Modify proactive.ts in a second commit while leaving router.ts untouched.
	writeRepoFile(t, ahubAssistant, "src/discord/proactive.ts", "export function createModelSwitchNotifier() { return 2 }\n")
	runGitAt(t, ahubAssistant, "add", "src/discord/proactive.ts")
	runGitAtDated(ahubAssistant, "2026-12-29T10:00:00Z", "commit", "-m", "update proactive")

	memIndex := vault.ParseFile("MEMORY.md", "r1", []byte("# Memory\n\n## Index\n"+
		"- [[notes/agent-hub]] — Hub and assistant [project: agent-hub; project: ahub-assistant]\n"+
		"- [[notes/ci-cache]] — CI cache [project: ahub-assistant]\n"))
	sharedNote := vault.ParseFile("notes/agent-hub.md", "r2", []byte("# Agent Hub\n\n"+
		"- Hub lock [source: s; added: 2026-12-28; anchors: .ael/ael.lock]\n"+
		"- Assistant router unchanged [source: s; added: 2026-12-28; anchors: src/providers/router.ts#createModelRouter@"+c1+"]\n"+
		"- Assistant proactive modified [source: s; added: 2026-12-28; anchors: src/discord/proactive.ts#createModelSwitchNotifier@"+c1+"]\n"+
		"- Missing everywhere [source: s; added: 2026-12-28; anchors: src/missing.ts#NoWhere]\n"+
		"- Still-present condition in sibling [source: s; added: 2026-12-28; anchors: !src/legacy.ts]\n"+
		"- Disappeared condition everywhere [source: s; added: 2026-12-28; anchors: !src/removed.ts]\n"+
		"- GitHub action backtick `Swatinem/rust-cache@v2` and `actions/checkout@v4` [source: s; added: 2026-12-28]\n"))
	ciNote := vault.ParseFile("notes/ci-cache.md", "r3", []byte("# CI Cache\n\n"+
		"- Uses `Swatinem/rust-cache@v2` in workflow [source: s; added: 2026-12-28]\n"+
		"- Missing sibling note anchor [source: s; added: 2026-12-28; anchors: src/ci-gone.ts]\n"))

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	// 1. ResolveExtraRoots resolves shared notes/agent-hub.md against ahub-assistant.
	findings := doctor.StaleCodeAnchorsWithConfig(ctx, agentHub, []vault.ParsedFile{memIndex, sharedNote, ciNote}, now, doctor.StaleCodeAnchorOptions{
		ResolveExtraRoots: func(relPath string) []string {
			if relPath == "notes/agent-hub.md" {
				return []string{ahubAssistant, agentHub}
			}
			return nil
		},
	})

	byLine := make(map[int]doctor.StaleAnchorFinding)
	for _, f := range findings {
		if f.FilePath != "notes/agent-hub.md" {
			t.Fatalf("unexpected finding outside agent-hub scope: %+v", f)
		}
		byLine[f.LineNumber] = f
	}
	if _, ok := byLine[3]; ok {
		t.Fatalf("line 3 (.ael/ael.lock) should be valid in agent-hub: %+v", byLine[3])
	}
	if _, ok := byLine[4]; ok {
		t.Fatalf("line 4 (router.ts@c1) should be valid in sibling ahub-assistant: %+v", byLine[4])
	}
	if f, ok := byLine[5]; !ok || !strings.Contains(f.Reason, "changed since") {
		t.Fatalf("line 5 (proactive.ts@c1 modified in ahub-assistant) = %+v, want changed since", byLine[5])
	}
	if f, ok := byLine[6]; !ok || f.Reason != "missing path" {
		t.Fatalf("line 6 (missing everywhere) = %+v, want missing path", byLine[6])
	}
	if _, ok := byLine[7]; ok {
		t.Fatalf("line 7 (!src/legacy.ts still exists in ahub-assistant) must not be resolved: %+v", byLine[7])
	}
	if f, ok := byLine[8]; !ok || !f.Resolved {
		t.Fatalf("line 8 (!src/removed.ts missing everywhere) = %+v, want resolved", byLine[8])
	}
	if _, ok := byLine[9]; ok {
		t.Fatalf("line 9 (Swatinem/rust-cache@v2) must not be flagged as stale code anchor: %+v", byLine[9])
	}

	// 2. ExtraWorkspaceRoots includes ahub-assistant in multi-root project scope too.
	multiScope := doctor.StaleCodeAnchorsWithConfig(ctx, agentHub, []vault.ParsedFile{memIndex, sharedNote, ciNote}, now, doctor.StaleCodeAnchorOptions{
		ExtraWorkspaceRoots: []string{ahubAssistant},
	})
	sawCI := false
	for _, f := range multiScope {
		if f.FilePath == "notes/ci-cache.md" && f.Anchor == "src/ci-gone.ts" {
			sawCI = true
		}
		if strings.Contains(f.Anchor, "rust-cache") {
			t.Fatalf("version tag anchor leaked in multiScope: %+v", f)
		}
	}
	if !sawCI {
		t.Fatalf("ExtraWorkspaceRoots did not bring notes/ci-cache.md into scope: %+v", multiScope)
	}

	// 3. ParseAnchorRelPath rejects non-hex version tags and accepts 6..40 hex SHAs.
	for _, bad := range []string{
		"Swatinem/rust-cache@v2",
		"actions/checkout@v4",
		"pkg/a.go@latest",
		"pkg/a.go@main",
		"pkg/a.go@1.2.3",
		"pkg/a.go@abc12",
		"pkg/a.go@" + strings.Repeat("a", 41),
	} {
		if rel, ok := doctor.ParseAnchorRelPath(bad); ok {
			t.Fatalf("ParseAnchorRelPath(%q) = (%q, true), want rejected", bad, rel)
		}
	}
	for _, good := range []string{
		"pkg/a.go#Fn@abc123",
		"src/providers/router.ts#createModelRouter@d91e8f0",
		"pkg/a.go@" + c1,
	} {
		if _, ok := doctor.ParseAnchorRelPath(good); !ok {
			t.Fatalf("ParseAnchorRelPath(%q) = false, want accepted", good)
		}
	}
}
