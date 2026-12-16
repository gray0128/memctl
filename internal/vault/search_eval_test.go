package vault

import (
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

type evalBucket string

const (
	bucketParaphrase   evalBucket = "paraphrase"
	bucketOneHop       evalBucket = "one_hop"
	bucketAbstention   evalBucket = "abstention"
	bucketStaleVsFresh evalBucket = "stale_vs_fresh"

	evalColdArchivePath = "notes/archive-legacy-p1.md"

	evalMaxInjectedLines       = 200
	evalMaxInjectedBytes       = 25 * 1024
	evalMaxUnrelatedIndexLines = 20
)

type evalTarget struct {
	filePath      string
	factSubstring string
}

type evalQueryCase struct {
	id                string
	bucket            evalBucket
	query             string
	forbiddenTokens   []string
	goldTargets       []evalTarget
	requiredHopFiles  []string
	staleTargets      []evalTarget
	expectExpiredGone []evalTarget
}

type evalCorpus struct {
	files          map[string][]byte
	parsed         map[string]ParsedFile
	linkIndex      *LinkIndex
	outgoing       map[string][]string
	backlinks      map[string][]string
	indexSummaries map[string]string
	activeEntries  []MemoryEntry
	allEntries     []MemoryEntry
}

func loadEvalCorpus(t *testing.T, rootDir string, now time.Time) *evalCorpus {
	t.Helper()
	files := make(map[string][]byte)
	var relPaths []string
	err := filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		rel, err := filepath.Rel(rootDir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[rel] = data
		relPaths = append(relPaths, rel)
		return nil
	})
	if err != nil {
		t.Fatalf("walk eval corpus %s: %v", rootDir, err)
	}
	sort.Strings(relPaths)

	linkIdx := NewLinkIndex(relPaths)
	parsed := make(map[string]ParsedFile, len(relPaths))
	outgoing := make(map[string][]string)
	backlinks := make(map[string][]string)
	var indexSummaries map[string]string
	var activeEntries []MemoryEntry
	var allEntries []MemoryEntry

	appendUnique := func(dst []string, val string) []string {
		for _, existing := range dst {
			if existing == val {
				return dst
			}
		}
		return append(dst, val)
	}

	for _, rel := range relPaths {
		raw := files[rel]
		rev := FileRevision("100644", raw)
		pf := ParseFile(rel, rev, raw)
		links, _ := pf.ResolveLinks(linkIdx)
		parsed[rel] = pf
		if IsEntryPoint(rel) {
			indexSummaries = ExtractIndexSummaries(pf, linkIdx)
		}
		for _, link := range links {
			if link.ResolvedPath != "" && link.Exists {
				outgoing[rel] = appendUnique(outgoing[rel], link.ResolvedPath)
				backlinks[link.ResolvedPath] = appendUnique(backlinks[link.ResolvedPath], rel)
			}
		}
		for _, entry := range pf.Entries {
			// Skip MEMORY.md ## Index navigation bullets during entry search.
			if IsEntryPoint(rel) && strings.EqualFold(strings.TrimSpace(entry.Heading), "Index") {
				continue
			}
			if strings.TrimSpace(entry.FactText) == "" {
				continue
			}
			allEntries = append(allEntries, entry)
			if entry.UntilDate != "" && EntryExpired(entry.UntilDate, now) {
				continue
			}
			if entry.FactText == ExpiredFactPlaceholder {
				continue
			}
			activeEntries = append(activeEntries, entry)
		}
	}

	return &evalCorpus{
		files:          files,
		parsed:         parsed,
		linkIndex:      linkIdx,
		outgoing:       outgoing,
		backlinks:      backlinks,
		indexSummaries: indexSummaries,
		activeEntries:  activeEntries,
		allEntries:     allEntries,
	}
}

func matchesTarget(entry MemoryEntry, target evalTarget) bool {
	if target.filePath != "" && entry.FilePath != target.filePath {
		return false
	}
	return strings.Contains(entry.FactText, target.factSubstring)
}

func matchAnyTarget(entry MemoryEntry, targets []evalTarget) int {
	for i, tgt := range targets {
		if matchesTarget(entry, tgt) {
			return i
		}
	}
	return -1
}

type bucketMetrics struct {
	queries         int
	mrrSum          float64
	recallSum       float64
	ndcgSum         float64
	precisionSum    float64
	directFileHits  int
	oneHopFileHits  int
	abstentionFPAny int
	abstentionFP1   int
}

func (m bucketMetrics) meanMRR() float64 {
	if m.queries == 0 {
		return 0
	}
	return m.mrrSum / float64(m.queries)
}

func (m bucketMetrics) meanRecall() float64 {
	if m.queries == 0 {
		return 0
	}
	return m.recallSum / float64(m.queries)
}

func (m bucketMetrics) meanNDCG() float64 {
	if m.queries == 0 {
		return 0
	}
	return m.ndcgSum / float64(m.queries)
}

func (m bucketMetrics) meanPrecision() float64 {
	if m.queries == 0 {
		return 0
	}
	return m.precisionSum / float64(m.queries)
}

func evalStartupInjection(corpus *evalCorpus, project string, now time.Time) (body string, bytes int, truncatedLines int, coldLeaked bool) {
	memRaw := string(corpus.files[EntryPointName])
	rawLines := strings.Split(strings.TrimRight(memRaw, "\n"), "\n")

	var linkedProjectPaths []string
	var keptLines []string
	currentSection := ""
	unrelatedIndexCount := 0
	omittedUnrelatedCount := 0

	flushOmitted := func() {
		if omittedUnrelatedCount <= 0 {
			return
		}
		keptLines = append(keptLines, fmt.Sprintf("[+%d other project topics omitted]", omittedUnrelatedCount))
		truncatedLines += omittedUnrelatedCount
		omittedUnrelatedCount = 0
	}

	for _, line := range rawLines {
		clean := strings.TrimSpace(line)
		if strings.HasPrefix(clean, "# ") || strings.HasPrefix(clean, "## ") {
			if currentSection == "## index" {
				flushOmitted()
			}
			currentSection = strings.ToLower(clean)
			keptLines = append(keptLines, line)
			continue
		}
		if currentSection == "## index" && (strings.HasPrefix(clean, "- ") || strings.HasPrefix(clean, "* ")) {
			related, targets := MatchIndexLine(line, project, corpus.linkIndex)
			if related {
				linkedProjectPaths = append(linkedProjectPaths, targets...)
				keptLines = append(keptLines, line)
			} else {
				unrelatedIndexCount++
				if unrelatedIndexCount <= evalMaxUnrelatedIndexLines {
					keptLines = append(keptLines, line)
				} else {
					omittedUnrelatedCount++
				}
			}
			continue
		}
		keptLines = append(keptLines, line)
	}
	if currentSection == "## index" {
		flushOmitted()
	}

	if len(keptLines) > evalMaxInjectedLines {
		truncatedLines += len(keptLines) - evalMaxInjectedLines
		keptLines = keptLines[:evalMaxInjectedLines]
	}
	memRendered := strings.Join(keptLines, "\n")
	if len(memRendered) > evalMaxInjectedBytes {
		memRendered = memRendered[:evalMaxInjectedBytes]
	}

	seen := map[string]bool{}
	var projectFiles []string
	for rel := range corpus.files {
		if IsProjectNotePath(rel, project) && !seen[rel] {
			seen[rel] = true
			projectFiles = append(projectFiles, rel)
		}
	}
	for _, rel := range linkedProjectPaths {
		clean, err := ValidateRelPath(rel)
		if err == nil && !IsEntryPoint(clean) && !seen[clean] {
			seen[clean] = true
			projectFiles = append(projectFiles, clean)
		}
	}
	sort.Strings(projectFiles)

	type projItem struct {
		relPath     string
		lineNumber  int
		recencyDate string
		rawLine     string
	}
	var items []projItem
	for _, rel := range projectFiles {
		if rel == evalColdArchivePath {
			coldLeaked = true
		}
		pf, ok := corpus.parsed[rel]
		if !ok {
			continue
		}
		for _, entry := range pf.Entries {
			if entry.IsEvent() || EntryExpired(entry.UntilDate, now) || entry.FactText == ExpiredFactPlaceholder {
				continue
			}
			items = append(items, projItem{
				relPath:     rel,
				lineNumber:  entry.LineNumber,
				recencyDate: entry.EffectiveRecencyDate(),
				rawLine:     entry.RawLine,
			})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].recencyDate != items[j].recencyDate {
			return items[i].recencyDate > items[j].recencyDate
		}
		if items[i].relPath != items[j].relPath {
			return items[i].relPath < items[j].relPath
		}
		return items[i].lineNumber < items[j].lineNumber
	})

	var b strings.Builder
	b.WriteString(memRendered)
	b.WriteString("\n")
	remaining := evalMaxInjectedBytes - len(memRendered)
	if len(items) > 0 && remaining > 0 {
		header := fmt.Sprintf("----- CURRENT PROJECT MEMORY (%s) -----\n", project)
		if len(header) < remaining {
			b.WriteString(header)
			for _, item := range items {
				line := fmt.Sprintf("- [%s] %s\n", item.relPath, strings.TrimPrefix(strings.TrimSpace(item.rawLine), "- "))
				if b.Len()+len(line) > evalMaxInjectedBytes {
					truncatedLines++
					continue
				}
				b.WriteString(line)
			}
		}
	}
	out := b.String()
	if strings.Contains(out, evalColdArchivePath) || strings.Contains(out, "Deprecated V0 Systems") {
		coldLeaked = true
	}
	return out, len(out), truncatedLines, coldLeaked
}

func TestSearchEvalBenchmark(t *testing.T) {
	evalNow := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	corpus := loadEvalCorpus(t, filepath.Join("testdata", "eval"), evalNow)

	if len(corpus.activeEntries) < 25 {
		t.Fatalf("eval corpus activeEntries = %d, expected >= 25", len(corpus.activeEntries))
	}
	if len(corpus.backlinks[evalColdArchivePath]) != 0 || len(corpus.outgoing[evalColdArchivePath]) != 0 {
		t.Fatalf("cold archive %s must remain unlinked: outgoing=%v backlinks=%v",
			evalColdArchivePath, corpus.outgoing[evalColdArchivePath], corpus.backlinks[evalColdArchivePath])
	}

	queries := []evalQueryCase{
		// Bucket 1: Symptom / intent paraphrases (12/30 = 40.0%, zero rare code identifiers/ports/error codes).
		{
			id:              "p01",
			bucket:          bucketParaphrase,
			query:           "large file upload fails with upstream disconnect",
			forbiddenTokens: []string{"502", "proxy_request_buffering", "client_max_body_size", "econnreset", "32m", "12mb"},
			goldTargets:     []evalTarget{{filePath: "notes/atlas-gateway.md", factSubstring: "bursty uploads"}},
		},
		{
			id:              "p02",
			bucket:          bucketParaphrase,
			query:           "为什么客户端总是提前断开连接而后端服务没有报错",
			forbiddenTokens: []string{"499", "3s", "postgres-migration-ops"},
			goldTargets:     []evalTarget{{filePath: "notes/atlas-gateway.md", factSubstring: "慢查询"}},
		},
		{
			id:              "p03",
			bucket:          bucketParaphrase,
			query:           "corporate single sign on login rejects callback cookie",
			forbiddenTokens: []string{"invalid_state", "samesite", "oauth_state", "oauth2"},
			goldTargets:     []evalTarget{{filePath: "notes/atlas-auth-tokens.md", factSubstring: "corporate SSO"}},
		},
		{
			id:              "p04",
			bucket:          bucketParaphrase,
			query:           "opening multiple browser tabs logs user out during session renewal",
			forbiddenTokens: []string{"10s", "redis", "beacon-redis-cache", "idempotency"},
			goldTargets:     []evalTarget{{filePath: "notes/atlas-auth-tokens.md", factSubstring: "parallel browser tabs"}},
		},
		{
			id:              "p05",
			bucket:          bucketParaphrase,
			query:           "为什么导出大报表任务会被重复执行多次",
			forbiddenTokens: []string{"visibility", "180s", "timeout"},
			goldTargets:     []evalTarget{{filePath: "notes/beacon-worker-queue.md", factSubstring: "重复投递"}},
		},
		{
			id:              "p06",
			bucket:          bucketParaphrase,
			query:           "background job queue failures right after schema rollout",
			forbiddenTokens: []string{"protobuf", "enum", "dead-letter"},
			goldTargets:     []evalTarget{{filePath: "notes/beacon-worker-queue.md", factSubstring: "schema deployment"}},
		},
		{
			id:              "p07",
			bucket:          bucketParaphrase,
			query:           "cache server refuses new session writes when memory is full",
			forbiddenTokens: []string{"oom", "maxmemory-policy", "allkeys-lru", "noeviction"},
			goldTargets:     []evalTarget{{filePath: "notes/beacon-redis-cache.md", factSubstring: "写入失败"}},
		},
		{
			id:              "p08",
			bucket:          bucketParaphrase,
			query:           "why do zombie child processes accumulate in daemon process table",
			forbiddenTokens: []string{"defunct", "setsid", "cmd.wait", "ps"},
			goldTargets:     []evalTarget{{filePath: "notes/cobalt-sync-engine.md", factSubstring: "僵尸子进程"}},
		},
		{
			id:              "p09",
			bucket:          bucketParaphrase,
			query:           "为什么在 mac 上直接覆盖正在运行的二进制程序会立刻被杀掉",
			forbiddenTokens: []string{"sigkill", "inode", "cp", "mv"},
			goldTargets:     []evalTarget{{filePath: "MEMORY.md", factSubstring: "active binary"}},
		},
		{
			id:              "p10",
			bucket:          bucketParaphrase,
			query:           "how to avoid breaking prompt prefix cache across agent turns",
			forbiddenTokens: []string{"kv-cache", "static-first", "volatile-last"},
			goldTargets:     []evalTarget{{filePath: "MEMORY.md", factSubstring: "startup context"}},
		},
		{
			id:              "p11",
			bucket:          bucketParaphrase,
			query:           "vpn tunnel freezes when downloading large http payloads",
			forbiddenTokens: []string{"wireguard", "mtu", "1420", "mss", "1280"},
			goldTargets:     []evalTarget{{filePath: "notes/network-probe-rules.md", factSubstring: "large HTTP responses"}},
		},
		{
			id:              "p12",
			bucket:          bucketParaphrase,
			query:           "certificate renewal fails behind cloudflare redirect",
			forbiddenTokens: []string{"cert-manager", "http-01", "acme-challenge", "always use https"},
			goldTargets:     []evalTarget{{filePath: "notes/k8s-ingress-tls.md", factSubstring: "Cloudflare proxy"}},
		},

		// Bucket 2: Cross-file 1-hop (6/30 = 20.0%, MEMORY.md + [[wikilink]] ComputeRelatedFiles gain).
		{
			id:               "h01",
			bucket:           bucketOneHop,
			query:            "atlas gateway 499 timeout",
			goldTargets:      []evalTarget{{filePath: "notes/atlas-gateway.md", factSubstring: "499"}},
			requiredHopFiles: []string{"notes/atlas-gateway.md", "notes/postgres-migration-ops.md"},
		},
		{
			id:               "h02",
			bucket:           bucketOneHop,
			query:            "oauth_state SameSite cookie",
			goldTargets:      []evalTarget{{filePath: "notes/atlas-auth-tokens.md", factSubstring: "SameSite=Lax"}},
			requiredHopFiles: []string{"notes/atlas-auth-tokens.md", "notes/beacon-redis-cache.md"},
		},
		{
			id:               "h03",
			bucket:           bucketOneHop,
			query:            "beacon worker SIGTERM drain",
			goldTargets:      []evalTarget{{filePath: "notes/beacon-worker-queue.md", factSubstring: "SIGTERM"}},
			requiredHopFiles: []string{"notes/beacon-worker-queue.md", "notes/beacon-redis-cache.md"},
		},
		{
			id:               "h04",
			bucket:           bucketOneHop,
			query:            "MacMini 旁路由 fake-IP dig nc",
			goldTargets:      []evalTarget{{filePath: "MEMORY.md", factSubstring: "fake-IP"}},
			requiredHopFiles: []string{"MEMORY.md", "notes/network-probe-rules.md"},
		},
		{
			id:               "h05",
			bucket:           bucketOneHop,
			query:            "Echo v0.6.0 publish actions/checkout",
			goldTargets:      []evalTarget{{filePath: "notes/incident-postmortems.md", factSubstring: "v0.6.0"}},
			requiredHopFiles: []string{"notes/incident-postmortems.md", "notes/echo-deploy-release.md"},
		},
		{
			id:               "h06",
			bucket:           bucketOneHop,
			query:            "Echo signed git tags release artifacts",
			goldTargets:      []evalTarget{{filePath: "notes/echo-deploy-release.md", factSubstring: "signed tags"}},
			requiredHopFiles: []string{"notes/echo-deploy-release.md", "notes/cobalt-sync-engine.md"},
		},

		// Bucket 3: Unanswerable abstention negatives (6/30 = 20.0%, domain-adjacent queries absent from corpus).
		{
			id:     "a01",
			bucket: bucketAbstention,
			query:  "atlas graphql federation apollo router",
		},
		{
			id:     "a02",
			bucket: bucketAbstention,
			query:  "beacon kafka consumer group rebalance",
		},
		{
			id:     "a03",
			bucket: bucketAbstention,
			query:  "postgres citus distributed sharding key",
		},
		{
			id:     "a04",
			bucket: bucketAbstention,
			query:  "cobalt kubernetes helm chart rollback",
		},
		{
			id:     "a05",
			bucket: bucketAbstention,
			query:  "delta saml single sign on xml metadata",
		},
		{
			id:     "a06",
			bucket: bucketAbstention,
			query:  "beacon redis cluster sentinel password",
		},

		// Bucket 4: Stale-vs-fresh conflict hard negatives (6/30 = 20.0%, VerifiedDate / AddedDate / UntilDate).
		{
			id:           "s01",
			bucket:       bucketStaleVsFresh,
			query:        "Beacon Redis session TTL",
			goldTargets:  []evalTarget{{filePath: "notes/beacon-redis-cache.md", factSubstring: "14400s"}},
			staleTargets: []evalTarget{{filePath: "notes/beacon-redis-cache.md", factSubstring: "3600s"}},
		},
		{
			id:           "s02",
			bucket:       bucketStaleVsFresh,
			query:        "Delta Web UI Origin",
			goldTargets:  []evalTarget{{filePath: "notes/delta-ui-console.md", factSubstring: "127.0.0.1 port 18420"}},
			staleTargets: []evalTarget{{filePath: "notes/delta-ui-console.md", factSubstring: "0.0.0.0 port 18420"}},
		},
		{
			id:           "s03",
			bucket:       bucketStaleVsFresh,
			query:        "Cobalt sync engine retry",
			goldTargets:  []evalTarget{{filePath: "notes/cobalt-sync-engine.md", factSubstring: "exponential backoff"}},
			staleTargets: []evalTarget{{filePath: "notes/cobalt-sync-engine.md", factSubstring: "fixed 1s"}},
		},
		{
			id:           "s04",
			bucket:       bucketStaleVsFresh,
			query:        "Echo release binaries make release",
			goldTargets:  []evalTarget{{filePath: "notes/echo-deploy-release.md", factSubstring: "signed tags"}},
			staleTargets: []evalTarget{{filePath: "notes/echo-deploy-release.md", factSubstring: "GitHub Releases"}},
		},
		{
			id:           "s05",
			bucket:       bucketStaleVsFresh,
			query:        "Postgres schema migrations lock_timeout",
			goldTargets:  []evalTarget{{filePath: "notes/postgres-migration-ops.md", factSubstring: "lock_timeout = '2s'"}},
			staleTargets: []evalTarget{{filePath: "notes/postgres-migration-ops.md", factSubstring: "without lock_timeout"}},
		},
		{
			id:                "s06",
			bucket:            bucketStaleVsFresh,
			query:             "atlas 网关 限流",
			goldTargets:       []evalTarget{{filePath: "notes/atlas-gateway.md", factSubstring: "120 req/s"}},
			expectExpiredGone: []evalTarget{{filePath: "notes/atlas-gateway.md", factSubstring: "临时关闭 atlas 网关限流"}},
		},
	}

	// Verify bucket ratio constraints and paraphrase leakage guardrails.
	counts := map[evalBucket]int{}
	for _, qc := range queries {
		counts[qc.bucket]++
		if qc.bucket == bucketParaphrase {
			lowerQ := strings.ToLower(qc.query)
			for _, bad := range qc.forbiddenTokens {
				if strings.Contains(lowerQ, strings.ToLower(bad)) {
					t.Fatalf("paraphrase query %s (%q) leaked forbidden rare identifier/code %q", qc.id, qc.query, bad)
				}
			}
		}
	}
	totalQ := len(queries)
	if totalQ < 25 {
		t.Fatalf("total queries = %d, want >= 25", totalQ)
	}
	if float64(counts[bucketParaphrase])/float64(totalQ) < 0.40 ||
		float64(counts[bucketOneHop])/float64(totalQ) < 0.20 ||
		float64(counts[bucketAbstention])/float64(totalQ) < 0.20 ||
		float64(counts[bucketStaleVsFresh])/float64(totalQ) < 0.20 {
		t.Fatalf("bucket split violates minimums: %+v (total=%d)", counts, totalQ)
	}

	byBucket := map[evalBucket]*bucketMetrics{
		bucketParaphrase:   {},
		bucketOneHop:       {},
		bucketAbstention:   {},
		bucketStaleVsFresh: {},
	}
	var overallAnswerable bucketMetrics
	coldArchiveLeaks := 0
	staleDominanceFailures := 0

	for _, qc := range queries {
		bm := byBucket[qc.bucket]
		bm.queries++

		scored := RankEntries(corpus.activeEntries, qc.query, evalNow)
		top5 := scored
		if len(top5) > 5 {
			top5 = top5[:5]
		}
		top10 := scored
		if len(top10) > 10 {
			top10 = top10[:10]
		}

		// Collect top-5 hit files and 1-hop ComputeRelatedFiles neighbors.
		hitFilesSet := map[string]bool{}
		var hitFiles []string
		for _, s := range top5 {
			if !hitFilesSet[s.Entry.FilePath] {
				hitFilesSet[s.Entry.FilePath] = true
				hitFiles = append(hitFiles, s.Entry.FilePath)
			}
		}
		related := ComputeRelatedFiles(hitFiles, corpus.outgoing, corpus.backlinks, corpus.indexSummaries, true)
		withHopFiles := map[string]bool{}
		for f := range hitFilesSet {
			withHopFiles[f] = true
		}
		for _, rf := range related {
			withHopFiles[rf.Path] = true
			if rf.Path == evalColdArchivePath {
				coldArchiveLeaks++
			}
		}

		if qc.bucket == bucketAbstention {
			if len(scored) > 0 {
				bm.abstentionFPAny++
			}
			for _, s := range scored {
				if s.FullMatch {
					bm.abstentionFP1++
					break
				}
			}
			continue
		}

		overallAnswerable.queries++

		// MRR@5, Recall@5, ContextPrecision@5.
		rr := 0.0
		foundGold5 := map[int]bool{}
		goldHitsInTop5 := 0
		for rankIdx, s := range top5 {
			if matchIdx := matchAnyTarget(s.Entry, qc.goldTargets); matchIdx >= 0 {
				if rr == 0 {
					rr = 1.0 / float64(rankIdx+1)
				}
				foundGold5[matchIdx] = true
				goldHitsInTop5++
			}
		}
		recall5 := float64(len(foundGold5)) / float64(len(qc.goldTargets))
		prec5 := 0.0
		if len(top5) > 0 {
			prec5 = float64(goldHitsInTop5) / float64(len(top5))
		}

		// nDCG@10.
		dcg10 := 0.0
		seenGold10 := map[int]bool{}
		for rankIdx, s := range top10 {
			if matchIdx := matchAnyTarget(s.Entry, qc.goldTargets); matchIdx >= 0 && !seenGold10[matchIdx] {
				seenGold10[matchIdx] = true
				dcg10 += 1.0 / math.Log2(float64(rankIdx+2))
			}
		}
		idcgLimit := len(qc.goldTargets)
		if idcgLimit > 10 {
			idcgLimit = 10
		}
		idcg10 := 0.0
		for i := 0; i < idcgLimit; i++ {
			idcg10 += 1.0 / math.Log2(float64(i+2))
		}
		ndcg10 := 0.0
		if idcg10 > 0 {
			ndcg10 = dcg10 / idcg10
		}

		bm.mrrSum += rr
		bm.recallSum += recall5
		bm.ndcgSum += ndcg10
		bm.precisionSum += prec5

		overallAnswerable.mrrSum += rr
		overallAnswerable.recallSum += recall5
		overallAnswerable.ndcgSum += ndcg10
		overallAnswerable.precisionSum += prec5

		if qc.bucket == bucketOneHop {
			directAll := true
			hopAll := true
			for _, reqFile := range qc.requiredHopFiles {
				if !hitFilesSet[reqFile] {
					directAll = false
				}
				if !withHopFiles[reqFile] {
					hopAll = false
				}
			}
			if directAll {
				bm.directFileHits++
			}
			if hopAll {
				bm.oneHopFileHits++
			}
		}

		if qc.bucket == bucketStaleVsFresh {
			freshRank := -1
			staleRank := -1
			for idx, s := range scored {
				if freshRank < 0 && matchAnyTarget(s.Entry, qc.goldTargets) >= 0 {
					freshRank = idx
				}
				if staleRank < 0 && matchAnyTarget(s.Entry, qc.staleTargets) >= 0 {
					staleRank = idx
				}
				if matchAnyTarget(s.Entry, qc.expectExpiredGone) >= 0 {
					t.Errorf("%s: expired entry leaked into RankEntries results: %+v", qc.id, s.Entry)
				}
			}
			if freshRank < 0 || (staleRank >= 0 && freshRank >= staleRank) {
				staleDominanceFailures++
				t.Errorf("%s: stale-vs-fresh dominance failed (freshRank=%d, staleRank=%d)", qc.id, freshRank, staleRank)
			}
		}
	}

	// Explicit expiry sanity check: expired ALLOW_INSECURE_TLS must never return hits at evalNow.
	if expiredHits := RankEntries(corpus.activeEntries, "ALLOW_INSECURE_TLS", evalNow); len(expiredHits) != 0 {
		t.Fatalf("expired ALLOW_INSECURE_TLS entry returned %d active hits", len(expiredHits))
	}

	// L2 Startup context assembly metrics across active projects.
	activeProjects := []string{"atlas", "atlas-gw", "beacon", "cobalt", "delta", "echo", "ledger", "pulsar"}
	var totalInjectedBytes, maxInjectedBytes, totalTruncatedLines int
	for _, proj := range activeProjects {
		_, bytes, truncated, leaked := evalStartupInjection(corpus, proj, evalNow)
		totalInjectedBytes += bytes
		if bytes > maxInjectedBytes {
			maxInjectedBytes = bytes
		}
		totalTruncatedLines += truncated
		if leaked {
			coldArchiveLeaks++
		}
		if bytes > evalMaxInjectedBytes {
			t.Fatalf("project %s startup injected bytes = %d > budget %d", proj, bytes, evalMaxInjectedBytes)
		}
	}
	// Also check 1-hop ComputeRelatedFiles starting from every non-archive file in the corpus.
	for rel := range corpus.files {
		if rel == evalColdArchivePath {
			continue
		}
		for _, rf := range ComputeRelatedFiles([]string{rel}, corpus.outgoing, corpus.backlinks, corpus.indexSummaries, true) {
			if rf.Path == evalColdArchivePath {
				coldArchiveLeaks++
			}
		}
	}

	oneHopDirectRate := float64(byBucket[bucketOneHop].directFileHits) / float64(byBucket[bucketOneHop].queries)
	oneHopWithGainRate := float64(byBucket[bucketOneHop].oneHopFileHits) / float64(byBucket[bucketOneHop].queries)
	oneHopGain := oneHopWithGainRate - oneHopDirectRate
	abstentionFPAnyRate := float64(byBucket[bucketAbstention].abstentionFPAny) / float64(byBucket[bucketAbstention].queries)
	abstentionFP1Rate := float64(byBucket[bucketAbstention].abstentionFP1) / float64(byBucket[bucketAbstention].queries)
	avgStartupBytes := float64(totalInjectedBytes) / float64(len(activeProjects))

	t.Logf("L1 Overall (answerable n=%d): MRR@5=%.3f Recall@5=%.3f nDCG@10=%.3f",
		overallAnswerable.queries, overallAnswerable.meanMRR(), overallAnswerable.meanRecall(), overallAnswerable.meanNDCG())
	for _, b := range []evalBucket{bucketParaphrase, bucketOneHop, bucketStaleVsFresh} {
		bm := byBucket[b]
		t.Logf("L1 Bucket[%s] (n=%d): MRR@5=%.3f Recall@5=%.3f nDCG@10=%.3f ContextPrecision@5=%.3f",
			b, bm.queries, bm.meanMRR(), bm.meanRecall(), bm.meanNDCG(), bm.meanPrecision())
	}
	t.Logf("L1 Bucket[one_hop] RelatedFiles: directFileRecall=%.3f with1HopFileRecall=%.3f hitGain=+%.3f",
		oneHopDirectRate, oneHopWithGainRate, oneHopGain)
	t.Logf("L1 Bucket[abstention] (n=%d): FP_any=%.3f (%d/%d) FP_fullMatch=%.3f (%d/%d)",
		byBucket[bucketAbstention].queries,
		abstentionFPAnyRate, byBucket[bucketAbstention].abstentionFPAny, byBucket[bucketAbstention].queries,
		abstentionFP1Rate, byBucket[bucketAbstention].abstentionFP1, byBucket[bucketAbstention].queries)
	t.Logf("L2 Metrics: ContextPrecision@5=%.3f StartupInjectedBytes(avg=%.0f,max=%d) TruncatedLines=%d ColdArchiveLeakage=%d",
		overallAnswerable.meanPrecision(), avgStartupBytes, maxInjectedBytes, totalTruncatedLines, coldArchiveLeaks)

	// Honest regression floors (without rigging paraphrase queries to hide lexical gaps).
	if staleDominanceFailures > 0 {
		t.Fatalf("stale-vs-fresh dominance failures = %d, want 0", staleDominanceFailures)
	}
	if coldArchiveLeaks != 0 {
		t.Fatalf("cold-archive leakage = %d, want 0", coldArchiveLeaks)
	}
	if oneHopGain <= 0 {
		t.Fatalf("expected positive 1-hop RelatedFiles hit gain, got %.3f", oneHopGain)
	}
	if abstentionFP1Rate > 0 {
		t.Fatalf("abstention FullMatch false-positive rate = %.3f, want 0.000", abstentionFP1Rate)
	}
	if overallAnswerable.meanMRR() < 0.55 {
		t.Fatalf("overall MRR@5 = %.3f < baseline floor 0.550", overallAnswerable.meanMRR())
	}
	if overallAnswerable.meanRecall() < 0.55 {
		t.Fatalf("overall Recall@5 = %.3f < baseline floor 0.550", overallAnswerable.meanRecall())
	}
}
