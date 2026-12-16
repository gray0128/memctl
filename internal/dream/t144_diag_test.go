package dream

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
)

// This file covers the Dreaming side of the T144 review hints
// (docs/18-agent-memory-review-and-optimization.md sections 4.4.2 and 4.4.3):
// staticFindings reports TOPIC_BLOAT, NEAR_DUPLICATE and
// UNCONFIRMED_HYPOTHESIS with the doctor's predicates, and prepare recalls
// unexpired hypotheses first with a matching rules task.

var t144DiagNow = time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)

func findingsByCode(findings []staticFinding, code string) []staticFinding {
	var out []staticFinding
	for _, finding := range findings {
		if finding.Code == code {
			out = append(out, finding)
		}
	}
	return out
}

func TestStaticFindingsReportT144ReviewHints(t *testing.T) {
	var long strings.Builder
	long.WriteString("# Long\n\n")
	for index := 0; index < doctor.MaxTopicLines; index++ {
		fmt.Fprintf(&long, "line %d\n", index)
	}
	files := &fileSet{files: map[string][]byte{
		"MEMORY.md": []byte("# Memory\n\n## Index\n- [[notes/a]]\n- [[notes/b]]\n- [[notes/long]]\n"),
		"notes/a.md": []byte("# A\n\n" +
			"- the release pipeline publishes binaries from signed tags only [source: s; added: 2026-11-01]\n" +
			"- 根因疑似 MTU 过小 [source: s; added: 2026-11-01; status: hypothesis]\n" +
			"- 超过 21 天未验证猜测 [source: s; added: 2026-10-01; status: hypothesis]\n" +
			"- 过期猜测 [source: s; added: 2026-09-01; until: 2026-10-01; status: hypothesis]\n"),
		"notes/b.md":    []byte("# B\n\n- the release pipeline publishes binaries from signed tags [source: s; added: 2026-11-05]\n"),
		"notes/long.md": []byte(long.String()),
	}}
	findings := staticFindings(files, t144DiagNow)

	bloat := findingsByCode(findings, doctor.CodeTopicBloat)
	if len(bloat) != 1 || bloat[0].Path != "notes/long.md" {
		t.Fatalf("TOPIC_BLOAT = %+v", bloat)
	}
	near := findingsByCode(findings, doctor.CodeNearDuplicate)
	if len(near) != 1 || near[0].Path != "notes/a.md" || near[0].Line != 3 ||
		len(near[0].Subjects) != 2 || near[0].Subjects[0] != "notes/a.md:3" || near[0].Subjects[1] != "notes/b.md:3" {
		t.Fatalf("NEAR_DUPLICATE = %+v", near)
	}
	hypotheses := findingsByCode(findings, doctor.CodeUnconfirmedHypothesis)
	if len(hypotheses) != 1 || hypotheses[0].Path != "notes/a.md" || hypotheses[0].Line != 4 {
		t.Fatalf("UNCONFIRMED_HYPOTHESIS = %+v", hypotheses)
	}
	staleHypotheses := findingsByCode(findings, doctor.CodeStaleHypothesis)
	if len(staleHypotheses) != 1 || staleHypotheses[0].Path != "notes/a.md" || staleHypotheses[0].Line != 5 {
		t.Fatalf("STALE_HYPOTHESIS = %+v", staleHypotheses)
	}
	for _, code := range []string{doctor.CodeTopicBloat, doctor.CodeNearDuplicate, doctor.CodeUnconfirmedHypothesis, doctor.CodeStaleHypothesis} {
		if findingSeverity(code) != "warning" {
			t.Fatalf("%s severity = %q, want warning", code, findingSeverity(code))
		}
	}
}

func TestRelatedExistingEntriesListHypothesesFirst(t *testing.T) {
	notes := "# Cache\n\n" +
		"- redis eviction policy is allkeys-lru [source: test; added: 2026-10-01]\n" +
		"- 花园浇水时间疑似影响番茄 [source: test; added: 2026-10-01; status: hypothesis]\n" +
		"- 过期的猜测 gardening [source: test; added: 2026-09-01; until: 2026-10-01; status: hypothesis]\n"
	base := &baseline{files: map[string]baselineFile{
		"MEMORY.md":      {content: []byte("# Memory\n\n## Index\n- [[notes/cache]]\n"), revision: "r1"},
		"notes/cache.md": {content: []byte(notes), revision: "r2"},
	}}
	sessions := []BundleSession{{CwdBase: "api", Turns: []corpus.Turn{{User: "redis eviction policy broke", Assistant: "set eviction policy to allkeys-lru"}}}}
	related := relatedExistingEntries(base, sessions, t144DiagNow)
	if len(related) != 2 || !strings.Contains(related[0].FactText, "番茄") || !strings.Contains(related[1].FactText, "redis") {
		t.Fatalf("related = %+v, want the unrelated hypothesis first and the expired one left out", related)
	}
	if got := relatedExistingEntries(base, nil, t144DiagNow); len(got) != 1 || !strings.Contains(got[0].FactText, "番茄") {
		t.Fatalf("a bundle without sessions should still recall unexpired hypotheses: %+v", got)
	}
	noHypotheses := &baseline{files: map[string]baselineFile{
		"MEMORY.md":      {content: []byte("# Memory\n\n## Index\n- [[notes/cache]]\n"), revision: "r1"},
		"notes/cache.md": {content: []byte("# Cache\n\n- redis eviction policy is allkeys-lru [source: test; added: 2026-10-01]\n"), revision: "r2"},
	}}
	if got := relatedExistingEntries(noHypotheses, nil, t144DiagNow); got != nil {
		t.Fatalf("a bundle without sessions and without hypotheses recalled %d entries", len(got))
	}

	var many strings.Builder
	many.WriteString("# Many\n\n- redis eviction policy is allkeys-lru [source: test; added: 2026-10-01]\n")
	for index := 0; index < MaxRelatedExistingEntries+5; index++ {
		fmt.Fprintf(&many, "- hypothesis number %d about cold storage [source: test; added: 2026-10-01; status: hypothesis]\n", index)
	}
	base.files["notes/cache.md"] = baselineFile{content: []byte(many.String()), revision: "r3"}
	related = relatedExistingEntries(base, sessions, t144DiagNow)
	if len(related) != MaxRelatedExistingEntries {
		t.Fatalf("related = %d, want the cap %d", len(related), MaxRelatedExistingEntries)
	}
	for _, entry := range related {
		if !strings.Contains(entry.RawLine, "status: hypothesis") {
			t.Fatalf("a non-hypothesis entry took a slot ahead of hypotheses: %+v", entry)
		}
	}
	if count := len(hypothesisEntries(base, t144DiagNow)); count != MaxRelatedExistingEntries+5 {
		t.Fatalf("hypothesisEntries = %d", count)
	}
}

func TestPrepareRecallsHypothesesAndAddsTask(t *testing.T) {
	hermeticHome(t)
	repo := initLocalRepo(t)
	writeFile(t, filepath.Join(repo, "MEMORY.md"), "# Memory\n\n## Index\n- [[notes/net]] — 网络排障\n")
	writeFile(t, filepath.Join(repo, "notes", "net.md"), "# Net\n\n"+
		"- 代理端口是 7890 [source: test; added: 2026-10-01]\n"+
		"- 丢包根因疑似 MTU 过小 [source: test; added: 2026-11-01; status: hypothesis]\n"+
		"- 丢包根因疑似 BBR 拥塞 [source: test; added: 2026-10-01; status: hypothesis]\n")
	env := gitEnv(t)
	gitRun(t, env, repo, "add", "--", "MEMORY.md", "notes/net.md")
	gitRun(t, env, repo, "commit", "-q", "-m", "add net notes")
	service := newTestService(t, repo, t.TempDir())
	service.Now = func() time.Time { return t144DiagNow }
	project := filepath.Join(t.TempDir(), "proxy")
	digest := corpus.Digest{
		SchemaVersion: corpus.SchemaVersion,
		Agent:         "claude-code",
		SessionID:     "sess-net",
		SourceTag:     "agent://device-1/claude-code/sess-net",
		Date:          "2026-11-11",
		UpdatedAt:     "2026-11-11T10:00:00Z",
		CwdBase:       corpus.CwdBase(project),
		CwdKey:        corpus.CwdKey(project),
		Turns:         []corpus.Turn{{User: "代理端口 7890 不通", Assistant: "改用 7891 后恢复"}},
	}
	if err := service.corpusCache().Save(digest); err != nil {
		t.Fatalf("save digest: %v", err)
	}
	bundle, err := service.PrepareLocal(context.Background(), PrepareRequest{Cwd: project})
	if err != nil {
		t.Fatalf("PrepareLocal: %v", err)
	}
	if len(bundle.RelatedExistingEntries) == 0 || !strings.Contains(bundle.RelatedExistingEntries[0].FactText, "MTU") {
		t.Fatalf("relatedExistingEntries = %+v, want the hypothesis first", bundle.RelatedExistingEntries)
	}
	joined := strings.Join(bundle.Rules.Tasks, "\n")
	if !strings.Contains(joined, doctor.CodeUnconfirmedHypothesis) || !strings.Contains(joined, "2 unexpired") {
		t.Fatalf("rules.tasks = %q", bundle.Rules.Tasks)
	}
	foundUnconfirmed := false
	foundStale := false
	for _, finding := range bundle.Findings {
		if finding.Code == doctor.CodeUnconfirmedHypothesis && finding.Path == "notes/net.md" && finding.Line == 4 && finding.Severity == "warning" {
			foundUnconfirmed = true
		}
		if finding.Code == doctor.CodeStaleHypothesis && finding.Path == "notes/net.md" && finding.Line == 5 && finding.Severity == "warning" {
			foundStale = true
		}
	}
	if !foundUnconfirmed || !foundStale {
		t.Fatalf("findings = %+v (want UNCONFIRMED_HYPOTHESIS@4 and STALE_HYPOTHESIS@5)", bundle.Findings)
	}
	if got := prepareRuleTasks(&baseline{files: map[string]baselineFile{}}, t144DiagNow); len(got) != len(prepareTasks) {
		t.Fatalf("a baseline without hypotheses got %d tasks", len(got))
	}
}

func TestRelatedExistingEntriesProjectIndexBonusAndFields(t *testing.T) {
	base := &baseline{files: map[string]baselineFile{
		"MEMORY.md": {
			content:  []byte("# Memory\n\n## Index\n- [[notes/custom-guide]] — Atlas custom topic [project: atlas]\n- [[notes/other]] — Other topic\n"),
			revision: "r1",
		},
		"notes/custom-guide.md": {
			content:  []byte("# Guide\n\n## Rules\n- always set keepalive [source: test; added: 2026-11-01; kind: procedural; status: verified]\n  step one\n  step two\n"),
			revision: "r2",
		},
		"notes/other.md": {
			content:  []byte("# Other\n\n- unrelated note [source: test; added: 2026-11-01]\n"),
			revision: "r3",
		},
	}}
	sessions := []BundleSession{{
		CwdBase: "atlas",
		Turns:   []corpus.Turn{{User: "check atlas", Assistant: "ok"}},
	}}
	related := relatedExistingEntries(base, sessions, t144DiagNow)
	if len(related) == 0 || related[0].FilePath != "notes/custom-guide.md" {
		t.Fatalf("related = %+v, want notes/custom-guide.md recalled first via MEMORY.md [project: atlas]", related)
	}
	got := related[0]
	if got.Kind != "procedural" || got.Status != "verified" || len(got.DetailLines) != 2 || got.DetailLines[0] != "  step one" {
		t.Fatalf("related metadata/detailLines = %+v", got)
	}
}

func TestRelatedExistingEntriesPerSessionTFPoolingAndTools(t *testing.T) {
	var notes strings.Builder
	notes.WriteString("# Notes\n\n")
	// Add 15 unrelated filler entries while the verbose session repeats 25
	// filler terms, so raw-count pooling would fill all 24 query slots and
	// drop both brief-session entries.
	for i := 0; i < 15; i++ {
		fmt.Fprintf(&notes, "- fillerterm%02d calibration record [source: test; added: 2026-11-01]\n", i)
	}
	notes.WriteString("- grpc deadline must be 5s [source: test; added: 2026-11-01]\n")
	notes.WriteString("- kubectx prod warning [source: test; added: 2026-11-01]\n")
	base := &baseline{files: map[string]baselineFile{
		"MEMORY.md":    {content: []byte("# Memory\n\n## Index\n- [[notes/ops]]\n"), revision: "r1"},
		"notes/ops.md": {content: []byte(notes.String()), revision: "r2"},
	}}

	// Session 0: verbose 20-turn session repeating 25 distinct filler terms many times.
	verboseTurns := make([]corpus.Turn, 0, 20)
	for turnIdx := 0; turnIdx < 20; turnIdx++ {
		var words []string
		for i := 0; i < 25; i++ {
			words = append(words, fmt.Sprintf("fillerterm%02d", i))
		}
		verboseTurns = append(verboseTurns, corpus.Turn{
			User:      strings.Join(words, " "),
			Assistant: strings.Join(words, " "),
		})
	}
	// Session 1: brief 1-turn correction session + tool name only in turn.Tools.
	briefSession := BundleSession{
		CwdBase: "ops",
		Turns: []corpus.Turn{{
			User:      "grpc deadline",
			Assistant: "set 5s",
			Tools:     []string{"kubectx"},
		}},
	}
	sessions := []BundleSession{
		{CwdBase: "ops", Turns: verboseTurns},
		briefSession,
	}

	related := relatedExistingEntries(base, sessions, t144DiagNow)
	var sawGRPC, sawKubectx bool
	for _, entry := range related {
		if strings.Contains(entry.FactText, "grpc deadline") {
			sawGRPC = true
		}
		if strings.Contains(entry.FactText, "kubectx") {
			sawKubectx = true
		}
	}
	if !sawGRPC {
		t.Fatalf("1-turn correction entry was drowned by verbose 20-turn session: %+v", related)
	}
	if !sawKubectx {
		t.Fatalf("turn.Tools token 'kubectx' did not recall matching entry: %+v", related)
	}
}
