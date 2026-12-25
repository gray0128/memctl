package state

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	// EnvTelemetry disables local anonymized search/read telemetry when set to
	// 0, false, off, or no (case-insensitive).
	EnvTelemetry = "AGENT_MEMORY_TELEMETRY"

	// TelemetryRetentionDays is the maximum age of daily telemetry JSONL files
	// before opportunistic pruning removes them.
	TelemetryRetentionDays = 30

	// DefaultTelemetryDays is the default lookback window used by
	// SummarizeTelemetry and `memctl doctor --telemetry`.
	DefaultTelemetryDays = 7

	TelemetryEventSearch = "search"
	TelemetryEventRead   = "read"

	telemetryMaxTopFiles       = 5
	telemetryMaxZeroHitTokens  = 16
	telemetryTopSummaryTokens  = 10
	telemetryCorrelationWindow = 60 * time.Second
)

var telemetryWriteMu sync.Mutex

// TelemetryEnabled reports whether local telemetry is enabled for os.Getenv.
func TelemetryEnabled() bool {
	return TelemetryEnabledFrom(os.Getenv)
}

// TelemetryEnabledFrom reports whether local telemetry is enabled for the
// given environment lookup function. Everything except an explicit false-like
// value (0, false, off, no) keeps the default on.
func TelemetryEnabledFrom(getenv func(string) string) bool {
	if getenv == nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(getenv(EnvTelemetry))) {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

// TelemetryDir returns the per-repository telemetry directory under stateDir,
// strictly outside the Git memory repository. Returns empty when stateDir or
// repoID is empty.
func TelemetryDir(stateDir, repoID string) string {
	stateDir = strings.TrimSpace(stateDir)
	repoID = strings.TrimSpace(repoID)
	if stateDir == "" || repoID == "" {
		return ""
	}
	key := strings.TrimPrefix(repoID, "sha256:")
	if key == "" {
		return ""
	}
	return filepath.Join(stateDir, "repos", key, "telemetry")
}

func telemetryFilePath(dir string, now time.Time) string {
	return filepath.Join(dir, "events-"+now.UTC().Format("2006-01-02")+".jsonl")
}

// HashTelemetryValue returns the lowercase hex SHA-256 digest of a non-empty
// trimmed string, or "" when v is blank.
func HashTelemetryValue(v string) string {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:])
}

// SearchTelemetryInput carries the metadata recorded for one search query.
type SearchTelemetryInput struct {
	Channel            string
	SessionID          string
	Query              string
	QTokenCount        int
	ProjectFiltered    bool
	IncludeTranscripts bool
	Total              int
	ZeroHit            bool
	TopFiles           []string
	LatencyMs          int64
	Now                time.Time
}

// ReadTelemetryInput carries the metadata recorded for one file read.
type ReadTelemetryInput struct {
	Channel   string
	SessionID string
	Path      string
	Now       time.Time
}

// TelemetryEvent is the unified JSONL line model used when reading telemetry
// logs back for summarization.
type TelemetryEvent struct {
	TS                 string   `json:"ts"`
	Event              string   `json:"event"`
	Channel            string   `json:"channel,omitempty"`
	SIDHash            string   `json:"sidHash,omitempty"`
	QHash              string   `json:"qHash,omitempty"`
	QTokenCount        int      `json:"qTokenCount,omitempty"`
	ProjectFiltered    bool     `json:"projectFiltered,omitempty"`
	IncludeTranscripts bool     `json:"includeTranscripts,omitempty"`
	Total              int      `json:"total,omitempty"`
	ZeroHit            bool     `json:"zeroHit,omitempty"`
	TopFiles           []string `json:"topFiles,omitempty"`
	LatencyMs          int64    `json:"latencyMs,omitempty"`
	ZeroHitTokens      []string `json:"zeroHitTokens,omitempty"`
	Path               string   `json:"path,omitempty"`
}

type searchTelemetryRecord struct {
	TS                 string   `json:"ts"`
	Event              string   `json:"event"`
	Channel            string   `json:"channel,omitempty"`
	SIDHash            string   `json:"sidHash,omitempty"`
	QHash              string   `json:"qHash"`
	QTokenCount        int      `json:"qTokenCount"`
	ProjectFiltered    bool     `json:"projectFiltered"`
	IncludeTranscripts bool     `json:"includeTranscripts"`
	Total              int      `json:"total"`
	ZeroHit            bool     `json:"zeroHit"`
	TopFiles           []string `json:"topFiles,omitempty"`
	LatencyMs          int64    `json:"latencyMs"`
	ZeroHitTokens      []string `json:"zeroHitTokens,omitempty"`
}

type readTelemetryRecord struct {
	TS      string `json:"ts"`
	Event   string `json:"event"`
	Channel string `json:"channel,omitempty"`
	SIDHash string `json:"sidHash,omitempty"`
	Path    string `json:"path"`
}

// TelemetryTokenCount represents one redacted zero-hit vocabulary token and
// how many zero-hit searches included it.
type TelemetryTokenCount struct {
	Token string `json:"token"`
	Count int    `json:"count"`
}

// IndexEntryInfo describes one active file's MEMORY.md ## Index metadata
// for telemetry hot-residency diagnostics.
type IndexEntryInfo struct {
	HasSummary    bool
	HasProjectTag bool
}

// TelemetrySummary aggregates anonymized search and read metrics over a
// lookback window.
type TelemetrySummary struct {
	Days                             int                   `json:"days"`
	Since                            string                `json:"since"`
	Until                            string                `json:"until"`
	TotalSearches                    int                   `json:"totalSearches"`
	TotalReads                       int                   `json:"totalReads"`
	ZeroHitSearches                  int                   `json:"zeroHitSearches"`
	ZeroHitRate                      float64               `json:"zeroHitRate"`
	QueryReformulationRate           float64               `json:"queryReformulationRate"`
	SearchToReadRate                 float64               `json:"searchToReadRate"`
	TopZeroHitTokens                 []TelemetryTokenCount `json:"topZeroHitTokens"`
	ChannelCounts                    map[string]int        `json:"channelCounts"`
	HotFilesZeroSearchHits           []string              `json:"hotFilesZeroSearchHits,omitempty"`
	HighReadUnindexedOrUntaggedFiles []string              `json:"highReadUnindexedOrUntaggedFiles,omitempty"`
}

// RecordSearch appends one anonymized search event to the daily JSONL log
// under stateDir and opportunistically prunes logs older than 30 days.
// Errors are silently ignored so telemetry never blocks or fails callers.
func RecordSearch(stateDir, repoID string, input SearchTelemetryInput) {
	if !TelemetryEnabled() {
		return
	}
	dir := TelemetryDir(stateDir, repoID)
	if dir == "" || strings.TrimSpace(input.Query) == "" {
		return
	}
	now := input.Now
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()

	qTokenCount := input.QTokenCount
	if qTokenCount <= 0 {
		qTokenCount = len(tokenizeTelemetryText(input.Query, true))
	}
	latency := input.LatencyMs
	if latency < 0 {
		latency = 0
	}

	var topFiles []string
	if len(input.TopFiles) > 0 {
		seen := make(map[string]bool, len(input.TopFiles))
		for _, p := range input.TopFiles {
			p = strings.TrimSpace(p)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			topFiles = append(topFiles, p)
			if len(topFiles) >= telemetryMaxTopFiles {
				break
			}
		}
	}

	var zeroHitTokens []string
	if input.ZeroHit {
		zeroHitTokens = RedactZeroHitTokens(input.Query)
	}

	rec := searchTelemetryRecord{
		TS:                 nowUTC.Format(time.RFC3339Nano),
		Event:              TelemetryEventSearch,
		Channel:            strings.TrimSpace(input.Channel),
		SIDHash:            HashTelemetryValue(input.SessionID),
		QHash:              HashTelemetryValue(input.Query),
		QTokenCount:        qTokenCount,
		ProjectFiltered:    input.ProjectFiltered,
		IncludeTranscripts: input.IncludeTranscripts,
		Total:              input.Total,
		ZeroHit:            input.ZeroHit,
		TopFiles:           topFiles,
		LatencyMs:          latency,
		ZeroHitTokens:      zeroHitTokens,
	}
	appendTelemetryRecord(dir, nowUTC, rec)
}

// RecordRead appends one anonymized read event to the daily JSONL log under
// stateDir and opportunistically prunes logs older than 30 days. Errors are
// silently ignored.
func RecordRead(stateDir, repoID string, input ReadTelemetryInput) {
	if !TelemetryEnabled() {
		return
	}
	dir := TelemetryDir(stateDir, repoID)
	path := strings.TrimSpace(input.Path)
	if dir == "" || path == "" {
		return
	}
	now := input.Now
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()

	rec := readTelemetryRecord{
		TS:      nowUTC.Format(time.RFC3339Nano),
		Event:   TelemetryEventRead,
		Channel: strings.TrimSpace(input.Channel),
		SIDHash: HashTelemetryValue(input.SessionID),
		Path:    path,
	}
	appendTelemetryRecord(dir, nowUTC, rec)
}

func appendTelemetryRecord(dir string, nowUTC time.Time, rec any) {
	data, err := json.Marshal(rec)
	if err != nil {
		return
	}
	line := append(data, '\n')

	telemetryWriteMu.Lock()
	defer telemetryWriteMu.Unlock()

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(telemetryFilePath(dir, nowUTC), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(line)
	_ = f.Close()

	pruneTelemetryDir(dir, nowUTC)
}

// PruneTelemetry removes telemetry JSONL files older than 30 days under
// stateDir for repoID. Errors are silently ignored.
func PruneTelemetry(stateDir, repoID string, now time.Time) {
	dir := TelemetryDir(stateDir, repoID)
	if dir == "" {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	telemetryWriteMu.Lock()
	defer telemetryWriteMu.Unlock()
	pruneTelemetryDir(dir, now.UTC())
}

func pruneTelemetryDir(dir string, nowUTC time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoffDay := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC).
		AddDate(0, 0, -TelemetryRetentionDays)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		fileDate, ok := parseTelemetryFilenameDate(entry.Name())
		if !ok {
			continue
		}
		if fileDate.Before(cutoffDay) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

func parseTelemetryFilenameDate(name string) (time.Time, bool) {
	const prefix = "events-"
	const suffix = ".jsonl"
	if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
		return time.Time{}, false
	}
	dateStr := strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix)
	if len(dateStr) != len("2006-01-02") {
		return time.Time{}, false
	}
	parsed, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		return time.Time{}, false
	}
	return parsed.UTC(), true
}

// LoadTelemetryEvents reads all valid search and read telemetry events in
// [now - days, now] without mutating any files.
func LoadTelemetryEvents(stateDir, repoID string, now time.Time, days int) []TelemetryEvent {
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()
	if days <= 0 {
		days = DefaultTelemetryDays
	}
	windowStart := nowUTC.Add(-time.Duration(days) * 24 * time.Hour)
	sinceDate := windowStart.Format("2006-01-02")
	untilDate := nowUTC.Format("2006-01-02")

	dir := TelemetryDir(stateDir, repoID)
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var events []TelemetryEvent
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		fileDate, ok := parseTelemetryFilenameDate(entry.Name())
		if !ok {
			continue
		}
		dayStr := fileDate.Format("2006-01-02")
		if dayStr < sinceDate || dayStr > untilDate {
			continue
		}
		f, err := os.Open(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var ev TelemetryEvent
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				continue
			}
			ts, ok := parseTelemetryTimestamp(ev.TS)
			if !ok || ts.Before(windowStart) || ts.After(nowUTC) {
				continue
			}
			if ev.Event != TelemetryEventSearch && ev.Event != TelemetryEventRead {
				continue
			}
			events = append(events, ev)
		}
		_ = f.Close()
	}
	return events
}

// EnrichTelemetryHotResidency computes hot-residency diagnostics from the
// lookback window's events and the repository's current MEMORY.md ## Index
// metadata. It is a no-op when summary.TotalSearches + summary.TotalReads == 0.
func EnrichTelemetryHotResidency(summary *TelemetrySummary, events []TelemetryEvent, indexTop20 []string, activeIndexed map[string]IndexEntryInfo) {
	if summary == nil || summary.TotalSearches+summary.TotalReads == 0 {
		return
	}
	searchHits := make(map[string]int)
	readCounts := make(map[string]int)
	for _, ev := range events {
		switch ev.Event {
		case TelemetryEventSearch:
			for _, p := range ev.TopFiles {
				if p = strings.TrimSpace(p); p != "" {
					searchHits[p]++
				}
			}
		case TelemetryEventRead:
			if p := strings.TrimSpace(ev.Path); p != "" {
				readCounts[p]++
			}
		}
	}

	seenTop := make(map[string]bool, len(indexTop20))
	var zeroHits []string
	for _, rel := range indexTop20 {
		rel = strings.TrimSpace(rel)
		if rel == "" || seenTop[rel] {
			continue
		}
		seenTop[rel] = true
		if len(seenTop) > 20 {
			break
		}
		if searchHits[rel] == 0 && readCounts[rel] == 0 {
			zeroHits = append(zeroHits, rel)
		}
	}
	summary.HotFilesZeroSearchHits = zeroHits

	var highRead []string
	for rel, count := range readCounts {
		if count < 2 || rel == "MEMORY.md" {
			continue
		}
		info, indexed := activeIndexed[rel]
		if !indexed || !info.HasSummary || !info.HasProjectTag {
			highRead = append(highRead, rel)
		}
	}
	sort.Strings(highRead)
	summary.HighReadUnindexedOrUntaggedFiles = highRead
}

// SummarizeTelemetry reads daily JSONL telemetry logs in [now - days, now]
// without mutating any files and computes the summary metrics.
func SummarizeTelemetry(stateDir, repoID string, now time.Time, days int) TelemetrySummary {
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()
	if days <= 0 {
		days = DefaultTelemetryDays
	}
	windowStart := nowUTC.Add(-time.Duration(days) * 24 * time.Hour)
	sinceDate := windowStart.Format("2006-01-02")
	untilDate := nowUTC.Format("2006-01-02")

	summary := TelemetrySummary{
		Days:             days,
		Since:            sinceDate,
		Until:            untilDate,
		TopZeroHitTokens: []TelemetryTokenCount{},
		ChannelCounts:    map[string]int{},
	}

	type timedEvent struct {
		ev TelemetryEvent
		ts time.Time
	}
	var searches []timedEvent
	var reads []timedEvent

	for _, ev := range LoadTelemetryEvents(stateDir, repoID, nowUTC, days) {
		ts, ok := parseTelemetryTimestamp(ev.TS)
		if !ok {
			continue
		}
		switch ev.Event {
		case TelemetryEventSearch:
			searches = append(searches, timedEvent{ev: ev, ts: ts})
		case TelemetryEventRead:
			reads = append(reads, timedEvent{ev: ev, ts: ts})
		default:
			continue
		}
		ch := strings.TrimSpace(ev.Channel)
		if ch == "" {
			ch = "unknown"
		}
		summary.ChannelCounts[ch]++
	}

	sort.SliceStable(searches, func(i, j int) bool {
		return searches[i].ts.Before(searches[j].ts)
	})
	sort.SliceStable(reads, func(i, j int) bool {
		return reads[i].ts.Before(reads[j].ts)
	})

	summary.TotalSearches = len(searches)
	summary.TotalReads = len(reads)
	if summary.TotalSearches == 0 {
		return summary
	}

	zeroHitTokenFreqs := make(map[string]int)
	reformulated := 0
	searchToReadHits := 0

	for i, s := range searches {
		if s.ev.ZeroHit {
			summary.ZeroHitSearches++
			seenTok := make(map[string]bool, len(s.ev.ZeroHitTokens))
			for _, tok := range s.ev.ZeroHitTokens {
				tok = strings.TrimSpace(tok)
				if tok == "" || seenTok[tok] {
					continue
				}
				seenTok[tok] = true
				zeroHitTokenFreqs[tok]++
			}
		}

		// Query reformulation: same non-empty sidHash, distinct non-empty qHash within 60s.
		if s.ev.SIDHash != "" && s.ev.QHash != "" {
			for j := i + 1; j < len(searches); j++ {
				delta := searches[j].ts.Sub(s.ts)
				if delta > telemetryCorrelationWindow {
					break
				}
				if searches[j].ev.SIDHash == s.ev.SIDHash &&
					searches[j].ev.QHash != "" &&
					searches[j].ev.QHash != s.ev.QHash {
					reformulated++
					break
				}
			}
		}

		// Search-to-read: a read of one of topFiles within 60s after search.
		if len(s.ev.TopFiles) > 0 {
			topSet := make(map[string]bool, len(s.ev.TopFiles))
			for _, p := range s.ev.TopFiles {
				if p != "" {
					topSet[p] = true
				}
			}
			if len(topSet) > 0 {
				// Find first read at or after s.ts via binary search.
				startIdx := sort.Search(len(reads), func(k int) bool {
					return !reads[k].ts.Before(s.ts)
				})
				for k := startIdx; k < len(reads); k++ {
					delta := reads[k].ts.Sub(s.ts)
					if delta > telemetryCorrelationWindow {
						break
					}
					if !topSet[reads[k].ev.Path] {
						continue
					}
					if s.ev.SIDHash == "" || s.ev.SIDHash != reads[k].ev.SIDHash {
						continue
					}
					searchToReadHits++
					break
				}
			}
		}
	}

	summary.ZeroHitRate = float64(summary.ZeroHitSearches) / float64(summary.TotalSearches)
	summary.QueryReformulationRate = float64(reformulated) / float64(summary.TotalSearches)
	summary.SearchToReadRate = float64(searchToReadHits) / float64(summary.TotalSearches)

	if len(zeroHitTokenFreqs) > 0 {
		top := make([]TelemetryTokenCount, 0, len(zeroHitTokenFreqs))
		for tok, count := range zeroHitTokenFreqs {
			top = append(top, TelemetryTokenCount{Token: tok, Count: count})
		}
		sort.Slice(top, func(i, j int) bool {
			if top[i].Count != top[j].Count {
				return top[i].Count > top[j].Count
			}
			return top[i].Token < top[j].Token
		})
		if len(top) > telemetryTopSummaryTokens {
			top = top[:telemetryTopSummaryTokens]
		}
		summary.TopZeroHitTokens = top
	}

	return summary
}

func parseTelemetryTimestamp(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return parsed.UTC(), true
	}
	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		return parsed.UTC(), true
	}
	return time.Time{}, false
}

var (
	reTelemetryURL       = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://\S+`)
	reTelemetryEmail     = regexp.MustCompile(`\S+@\S+\.\S+`)
	reTelemetryKVSecret  = regexp.MustCompile(`(?i)\b(?:api[-_]?key|token|secret|password|passwd|pwd|auth|bearer|credential|cookie|session)\s*[:=]\s*\S+`)
	reTelemetryKnownKey  = regexp.MustCompile(`\b(?:sk|pk|rk|ghp|gho|ghu|ghs|github_pat|xox[abp]|AKIA|AIza|eyJ)[-_A-Za-z0-9]{6,}\b`)
	reTelemetryAbsPath   = regexp.MustCompile(`(?:^|\s)(?:/|~/|\./|\.\./|[A-Za-z]:\\)\S*`)
	reTelemetryHexString = regexp.MustCompile(`^[0-9a-f]{8,}$`)
)

// RedactZeroHitTokens extracts up to 16 anonymized, lowercase query tokens
// from a zero-hit query while stripping URLs, emails, filesystem paths,
// key=value secrets, secret prefixes, long numbers, and opaque hex/alphanumeric
// strings.
func RedactZeroHitTokens(query string) []string {
	scrubbed := reTelemetryURL.ReplaceAllString(query, " ")
	scrubbed = reTelemetryEmail.ReplaceAllString(scrubbed, " ")
	scrubbed = reTelemetryKVSecret.ReplaceAllString(scrubbed, " ")
	scrubbed = reTelemetryKnownKey.ReplaceAllString(scrubbed, " ")
	scrubbed = reTelemetryAbsPath.ReplaceAllString(scrubbed, " ")

	rawTokens := tokenizeTelemetryText(scrubbed, false)
	if len(rawTokens) == 0 {
		return nil
	}

	out := make([]string, 0, len(rawTokens))
	seen := make(map[string]bool, len(rawTokens))
	for _, tok := range rawTokens {
		if !isSafeZeroHitToken(tok) || seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
		if len(out) >= telemetryMaxZeroHitTokens {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isSafeZeroHitToken(tok string) bool {
	if tok == "" {
		return false
	}
	hasCJK := false
	hasLetter := false
	hasDigit := false
	asciiLen := 0
	for _, r := range tok {
		if unicode.Is(unicode.Han, r) {
			hasCJK = true
			continue
		}
		asciiLen++
		if unicode.IsLetter(r) {
			hasLetter = true
		} else if unicode.IsDigit(r) {
			hasDigit = true
		}
	}
	if hasCJK {
		return true
	}
	if asciiLen < 2 || asciiLen > 32 {
		return false
	}
	if !hasLetter && hasDigit && asciiLen >= 5 {
		return false
	}
	if reTelemetryHexString.MatchString(tok) {
		return false
	}
	if hasLetter && hasDigit && asciiLen >= 12 {
		return false
	}
	return true
}

func tokenizeTelemetryText(text string, includeCJKUnigramsWithRun bool) []string {
	if text == "" {
		return nil
	}
	var tokens []string
	var wordBuf []rune
	var cjkBuf []rune

	flushWord := func() {
		if len(wordBuf) == 0 {
			return
		}
		tokens = append(tokens, string(wordBuf))
		wordBuf = wordBuf[:0]
	}
	flushCJK := func() {
		if len(cjkBuf) == 0 {
			return
		}
		if includeCJKUnigramsWithRun || len(cjkBuf) == 1 {
			for _, r := range cjkBuf {
				tokens = append(tokens, string(r))
			}
		}
		for i := 0; i+1 < len(cjkBuf); i++ {
			tokens = append(tokens, string(cjkBuf[i:i+2]))
		}
		cjkBuf = cjkBuf[:0]
	}

	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			flushWord()
			cjkBuf = append(cjkBuf, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			wordBuf = append(wordBuf, unicode.ToLower(r))
		default:
			flushWord()
			flushCJK()
		}
	}
	flushWord()
	flushCJK()
	return tokens
}
