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

type relatedEvalTarget struct {
	label         string
	filePath      string
	factSubstring string
	expectStale   bool
	expectHyp     bool
}

type relatedEvalScenario struct {
	name             string
	projectName      string
	setupWorkspace   func(t *testing.T, env []string, ws string) (commitRef string)
	memoryIndexExtra string
	topicPath        string
	topicContent     func(commitRef string) string
	shortTurn        corpus.Turn
	targets          []relatedEvalTarget
}

func buildNoiseCatalogContent(distractorCount int) string {
	var b strings.Builder
	b.WriteString("# Noise Catalog\n\n")
	for i := 0; i < distractorCount; i++ {
		sessIdx := i % 11
		fmt.Fprintf(&b, "- routine%02d calibration baseline entry for background module %02d [source: test; added: 2026-10-18]\n", sessIdx, i)
	}
	b.WriteString("- expired temporary noise rule [source: test; added: 2026-09-01; until: 2026-10-01]\n")
	return b.String()
}

func seedNoisyAndCorrectionSessions(t *testing.T, svc *Service, ws string, now time.Time, shortTurn corpus.Turn) {
	t.Helper()
	// 11 verbose 6-turn routine sessions, each repeating its own noisy vocabulary
	// across turns so raw unnormalized TF would drown a 1-turn correction session,
	// while per-session L2 normalization preserves the short session's terms.
	for i := 0; i < 11; i++ {
		verboseTurns := make([]corpus.Turn, 0, 6)
		for turnIdx := 0; turnIdx < 6; turnIdx++ {
			terms := make([]string, 0, 14)
			for k := 0; k < 14; k++ {
				terms = append(terms, fmt.Sprintf("routine%02d", i))
				if k < 12 {
					terms = append(terms, fmt.Sprintf("chatter%02d_%02d", i, k))
				}
			}
			verboseTurns = append(verboseTurns, corpus.Turn{
				User:      strings.Join(terms, " "),
				Assistant: strings.Join(terms, " "),
			})
		}
		ts := now.Add(-time.Duration(i+2) * time.Hour)
		sid := fmt.Sprintf("noise-%02d", i)
		if err := svc.corpusCache().Save(corpus.Digest{
			SchemaVersion: corpus.SchemaVersion,
			Agent:         "claude-code",
			SessionID:     sid,
			SourceTag:     "agent://d1/claude-code/" + sid,
			Date:          ts.UTC().Format("2006-01-02"),
			UpdatedAt:     ts.UTC().Format(time.RFC3339),
			CwdBase:       corpus.CwdBase(ws),
			CwdKey:        corpus.CwdKey(ws),
			Turns:         verboseTurns,
		}); err != nil {
			t.Fatalf("save noise digest %s: %v", sid, err)
		}
	}

	shortTS := now.Add(-15 * time.Minute)
	if err := svc.corpusCache().Save(corpus.Digest{
		SchemaVersion: corpus.SchemaVersion,
		Agent:         "codex",
		SessionID:     "short-correction",
		SourceTag:     "agent://d1/codex/short-correction",
		Date:          shortTS.UTC().Format("2006-01-02"),
		UpdatedAt:     shortTS.UTC().Format(time.RFC3339),
		CwdBase:       corpus.CwdBase(ws),
		CwdKey:        corpus.CwdKey(ws),
		Turns:         []corpus.Turn{shortTurn},
	}); err != nil {
		t.Fatalf("save short correction digest: %v", err)
	}
}

func TestRelatedEvalContradictionRecall(t *testing.T) {
	evalNow := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)

	scenarios := []relatedEvalScenario{
		{
			name:        "noise_drowning_tools_project_index_and_stale_symbol",
			projectName: "atlas-edge",
			setupWorkspace: func(t *testing.T, env []string, ws string) string {
				writeFile(t, filepath.Join(ws, "pkg", "router.go"), "package pkg\n\nfunc KeepHealth() {}\nfunc LegacyRoute() {}\n")
				gitRun(t, env, ws, "init", "-q", "-b", "main")
				gitRun(t, env, ws, "add", "--", "pkg/router.go")
				gitRun(t, env, ws, "commit", "-q", "-m", "init router")
				writeFile(t, filepath.Join(ws, "pkg", "router.go"), "package pkg\n\nfunc KeepHealth() {}\n")
				gitRun(t, env, ws, "add", "--", "pkg/router.go")
				gitRun(t, env, ws, "commit", "-q", "-m", "remove LegacyRoute")
				return ""
			},
			memoryIndexExtra: "- [[notes/gateway-topology]] — Edge routing rules [project: atlas-edge]\n",
			topicPath:        "notes/gateway-topology.md",
			topicContent: func(_ string) string {
				return "# Gateway Topology\n\n" +
					"- gateway upload buffering must stay disabled for multipart streaming [source: test; added: 2026-10-01]\n" +
					"- envoy-admin drain endpoint listens on localhost port 9901 [source: test; added: 2026-10-02]\n" +
					"- legacy route middleware normalizes trailing slashes [source: test; added: 2026-10-03; anchors: pkg/router.go#LegacyRoute]\n" +
					"- upstream reset occurs only during TLS 1.3 handshake [source: test; added: 2026-10-15; status: hypothesis]\n"
			},
			shortTurn: corpus.Turn{
				User:         "multipart buffering fix",
				Assistant:    "keep multipart buffering enabled",
				Tools:        []string{"envoy-admin"},
				ToolOutcomes: []string{"envoy-admin drain check ok"},
			},
			targets: []relatedEvalTarget{
				{label: "short-turn contradiction", filePath: "notes/gateway-topology.md", factSubstring: "multipart"},
				{label: "turn.Tools entry", filePath: "notes/gateway-topology.md", factSubstring: "envoy-admin"},
				{label: "STALE_CODE_ANCHOR entry", filePath: "notes/gateway-topology.md", factSubstring: "legacy route middleware", expectStale: true},
				{label: "hypothesis entry", filePath: "notes/gateway-topology.md", factSubstring: "TLS 1.3", expectHyp: true},
			},
		},
		{
			name:        "tool_outcomes_and_commit_pinned_anchor",
			projectName: "delta-console",
			setupWorkspace: func(t *testing.T, env []string, ws string) string {
				writeFile(t, filepath.Join(ws, "web", "server.go"), "package web\n\nfunc BindLoopback() int { return 18420 }\n")
				gitRun(t, env, ws, "init", "-q", "-b", "main")
				gitRun(t, env, ws, "add", "--", "web/server.go")
				gitRun(t, env, ws, "commit", "-q", "-m", "initial web server")
				c1 := gitRun(t, env, ws, "rev-parse", "HEAD")
				writeFile(t, filepath.Join(ws, "web", "server.go"), "package web\n\nfunc BindLoopback() int { return 18421 }\n")
				gitRun(t, env, ws, "add", "--", "web/server.go")
				gitRun(t, env, ws, "commit", "-q", "-m", "bump loopback port")
				return c1
			},
			memoryIndexExtra: "- [[notes/console-ops]] — Console runtime rules [project: delta-console]\n",
			topicPath:        "notes/console-ops.md",
			topicContent: func(commitRef string) string {
				return "# Console Ops\n\n" +
					"- 本地控制台固定监听 18420 端口且支持自动复用旧进程 [source: test; added: 2026-10-01]\n" +
					"- netstat 监听检查显示控制台只绑定回环网卡 [source: test; added: 2026-10-02]\n" +
					"- 控制台路由初始化入口在 BindLoopback 函数中 [source: test; added: 2026-10-03; anchors: web/server.go#BindLoopback@" + commitRef + "]\n"
			},
			shortTurn: corpus.Turn{
				User:         "控制台端口冲突报错",
				Assistant:    "端口占用时禁止复用旧服务，直接报错退出",
				Tools:        []string{"netstat"},
				ToolOutcomes: []string{"exit=1: EADDRINUSE 18420 端口占用"},
			},
			targets: []relatedEvalTarget{
				{label: "toolOutcomes port contradiction", filePath: "notes/console-ops.md", factSubstring: "18420"},
				{label: "turn.Tools netstat entry", filePath: "notes/console-ops.md", factSubstring: "netstat"},
				{label: "commit-pinned STALE_CODE_ANCHOR", filePath: "notes/console-ops.md", factSubstring: "BindLoopback", expectStale: true},
			},
		},
		{
			name:        "ddl_lock_timeout_and_pg_repack_tool",
			projectName: "ledger-db",
			setupWorkspace: func(t *testing.T, env []string, ws string) string {
				writeFile(t, filepath.Join(ws, "db", "migrate.go"), "package db\n\nfunc RunLegacyDDL() {}\n")
				gitRun(t, env, ws, "init", "-q", "-b", "main")
				gitRun(t, env, ws, "add", "--", "db/migrate.go")
				gitRun(t, env, ws, "commit", "-q", "-m", "add RunLegacyDDL")
				writeFile(t, filepath.Join(ws, "db", "migrate.go"), "package db\n\nfunc RunSafeDDL() {}\n")
				gitRun(t, env, ws, "add", "--", "db/migrate.go")
				gitRun(t, env, ws, "commit", "-q", "-m", "replace RunLegacyDDL")
				return ""
			},
			memoryIndexExtra: "- [[notes/ddl-runbook]] — Database DDL rules [project: ledger-db]\n",
			topicPath:        "notes/ddl-runbook.md",
			topicContent: func(_ string) string {
				return "# DDL Runbook\n\n" +
					"- ledger migrations run without lock_timeout in midnight window [source: test; added: 2026-10-01]\n" +
					"- pg_repack requires double free disk space during table rebuild [source: test; added: 2026-10-02]\n" +
					"- legacy DDL wrapper runs outside transaction [source: test; added: 2026-10-03; anchors: db/migrate.go#RunLegacyDDL]\n"
			},
			shortTurn: corpus.Turn{
				User:         "lock_timeout migration blocked",
				Assistant:    "always set lock_timeout before migrations",
				Tools:        []string{"pg_repack", "psql"},
				ToolOutcomes: []string{"ERROR: canceling statement due to lock_timeout"},
			},
			targets: []relatedEvalTarget{
				{label: "DDL lock_timeout contradiction", filePath: "notes/ddl-runbook.md", factSubstring: "lock_timeout"},
				{label: "turn.Tools pg_repack entry", filePath: "notes/ddl-runbook.md", factSubstring: "pg_repack"},
				{label: "STALE_CODE_ANCHOR DDL entry", filePath: "notes/ddl-runbook.md", factSubstring: "legacy DDL wrapper", expectStale: true},
			},
		},
		{
			name:        "chinese_fakeip_correction_and_mihomo_tool",
			projectName: "edge-net",
			setupWorkspace: func(t *testing.T, env []string, ws string) string {
				writeFile(t, filepath.Join(ws, "net", "probe.go"), "package net\n\nfunc CheckLocalDig() {}\n")
				gitRun(t, env, ws, "init", "-q", "-b", "main")
				gitRun(t, env, ws, "add", "--", "net/probe.go")
				gitRun(t, env, ws, "commit", "-q", "-m", "add CheckLocalDig")
				writeFile(t, filepath.Join(ws, "net", "probe.go"), "package net\n\nfunc CheckRemoteProbe() {}\n")
				gitRun(t, env, ws, "add", "--", "net/probe.go")
				gitRun(t, env, ws, "commit", "-q", "-m", "drop CheckLocalDig")
				return ""
			},
			memoryIndexExtra: "- [[notes/proxy-probe]] — Edge probe rules [project: edge-net]\n",
			topicPath:        "notes/proxy-probe.md",
			topicContent: func(_ string) string {
				return "# Proxy Probe\n\n" +
					"- 本机可以直接用 dig 验证外网域名解析真实地址 [source: test; added: 2026-10-01]\n" +
					"- mihomo 控制面板运行在 9090 端口用于查看 fake-IP 映射 [source: test; added: 2026-10-02]\n" +
					"- 本地探针脚本调用 CheckLocalDig 检查解析 [source: test; added: 2026-10-03; anchors: net/probe.go#CheckLocalDig]\n"
			},
			shortTurn: corpus.Turn{
				User:         "本机 dig 解析结果是 fake-IP",
				Assistant:    "禁止采信本机 dig，改从远端节点探测",
				Tools:        []string{"mihomo"},
				ToolOutcomes: []string{"dig returned 198.18.0.12 fake-IP"},
			},
			targets: []relatedEvalTarget{
				{label: "Chinese dig contradiction", filePath: "notes/proxy-probe.md", factSubstring: "dig"},
				{label: "turn.Tools mihomo entry", filePath: "notes/proxy-probe.md", factSubstring: "mihomo"},
				{label: "STALE_CODE_ANCHOR probe entry", filePath: "notes/proxy-probe.md", factSubstring: "CheckLocalDig", expectStale: true},
			},
		},
	}

	totalTargets := 0
	recalledTargets := 0

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			hermeticHome(t)
			env := gitEnv(t)

			ws := filepath.Join(t.TempDir(), sc.projectName)
			commitRef := sc.setupWorkspace(t, env, ws)

			repo := initLocalRepo(t)
			writeFile(t, filepath.Join(repo, "MEMORY.md"), "# Memory\n\n## Index\n"+
				sc.memoryIndexExtra+
				"- [[notes/noise-catalog]] — Background distractor catalog\n")
			writeFile(t, filepath.Join(repo, sc.topicPath), sc.topicContent(commitRef))
			writeFile(t, filepath.Join(repo, "notes", "noise-catalog.md"), buildNoiseCatalogContent(25))
			gitRun(t, env, repo, "add", "-A")
			gitRun(t, env, repo, "commit", "-q", "-m", "seed eval scenario "+sc.name)

			svc := newTestService(t, repo, t.TempDir())
			svc.Now = func() time.Time { return evalNow }
			seedNoisyAndCorrectionSessions(t, svc, ws, evalNow, sc.shortTurn)

			bundle, err := svc.PrepareLocal(context.Background(), PrepareRequest{Cwd: ws})
			if err != nil {
				t.Fatalf("PrepareLocal: %v", err)
			}
			if len(bundle.Sessions) != MaxCorpusSessions {
				t.Fatalf("len(bundle.Sessions) = %d, want %d (11 noise + 1 short correction)", len(bundle.Sessions), MaxCorpusSessions)
			}
			if len(bundle.RelatedExistingEntries) > MaxRelatedExistingEntries {
				t.Fatalf("len(RelatedExistingEntries) = %d > MaxRelatedExistingEntries (%d)", len(bundle.RelatedExistingEntries), MaxRelatedExistingEntries)
			}

			staleFindingCount := 0
			for _, f := range bundle.Findings {
				if f.Code == doctor.CodeStaleCodeAnchor {
					staleFindingCount++
				}
			}
			if staleFindingCount == 0 {
				t.Fatalf("expected STALE_CODE_ANCHOR finding in bundle.Findings, got %+v", bundle.Findings)
			}

			for _, entry := range bundle.RelatedExistingEntries {
				if strings.Contains(entry.FactText, "expired temporary noise rule") {
					t.Fatalf("expired entry leaked into RelatedExistingEntries: %+v", entry)
				}
			}

			scHits := 0
			for _, tgt := range sc.targets {
				totalTargets++
				matched := false
				for _, entry := range bundle.RelatedExistingEntries {
					if entry.FilePath != tgt.filePath || !strings.Contains(entry.FactText, tgt.factSubstring) {
						continue
					}
					if tgt.expectStale && len(entry.StaleAnchors) == 0 {
						t.Errorf("%s: matched entry missing StaleAnchors: %+v", tgt.label, entry)
						continue
					}
					if tgt.expectHyp && entry.Status != "hypothesis" {
						t.Errorf("%s: matched entry missing Status=hypothesis: %+v", tgt.label, entry)
						continue
					}
					matched = true
					break
				}
				if matched {
					scHits++
					recalledTargets++
				} else if tgt.expectStale {
					t.Errorf("%s: missed pinned STALE_CODE_ANCHOR target %q (%s) in top-%d RelatedExistingEntries",
						tgt.label, tgt.factSubstring, tgt.filePath, MaxRelatedExistingEntries)
				} else {
					t.Logf("%s: missed target %q (%s) in top-%d RelatedExistingEntries",
						tgt.label, tgt.factSubstring, tgt.filePath, MaxRelatedExistingEntries)
				}
			}
			scRecall := float64(scHits) / float64(len(sc.targets))
			t.Logf("Scenario[%s]: ContradictionRecall@20=%.3f (%d/%d), RelatedCount=%d, StaleFindings=%d",
				sc.name, scRecall, scHits, len(sc.targets), len(bundle.RelatedExistingEntries), staleFindingCount)
		})
	}

	overallRecall := float64(recalledTargets) / float64(totalTargets)
	t.Logf("Overall ContradictionRecall@20=%.3f (%d/%d)", overallRecall, recalledTargets, totalTargets)
	if overallRecall < 0.90 {
		t.Fatalf("ContradictionRecall@20 = %.3f < floor 0.900", overallRecall)
	}
}
