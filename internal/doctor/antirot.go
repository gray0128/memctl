package doctor

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/vault"
)

const (
	// DefaultHypothesisStaleDays is the age threshold after which an unexpired
	// `status: hypothesis` entry escalates from UNCONFIRMED_HYPOTHESIS to
	// STALE_HYPOTHESIS.
	DefaultHypothesisStaleDays = 21

	// MaxContradictionPairs bounds the listed contradiction candidate pairs.
	MaxContradictionPairs = 50

	// MaxContradictionIdentifierFiles bounds how many distinct active files an
	// identifier may appear in before it is treated as a ubiquitous cross-cutting
	// term rather than a standalone contradiction pairing key.
	MaxContradictionIdentifierFiles = 4

	// MinValueContradictionJaccard and MinPolarityContradictionJaccard bound the
	// minimum whole-entry token Jaccard similarity required to report value
	// divergence or polarity opposition.
	MinValueContradictionJaccard    = 0.10
	MinPolarityContradictionJaccard = 0.18

	maxAnchorFileBytes = 2 << 20
)

// CheckOptions configures optional doctor checks such as an injectable clock,
// code workspace root for anchor drift detection, and hypothesis staleness age.
type CheckOptions struct {
	Now                 func() time.Time
	WorkspacePath       string
	AllProjects         bool
	HypothesisStaleDays int
}

// StaleAnchorFinding describes one stale code anchor or resolved negated
// condition anchor found on an unexpired non-index memory entry against a
// workspace root.
type StaleAnchorFinding struct {
	FilePath   string
	LineNumber int
	EntryID    string
	Anchor     string
	Reason     string
	Resolved   bool
}

// ContradictionPair describes two unexpired active-tier entries that share
// technical identifiers while diverging in values or polarity.
type ContradictionPair struct {
	Left        vault.MemoryEntry
	Right       vault.MemoryEntry
	Identifiers []string
	Reason      string
}

// StaleHypothesis reports whether entry is an unexpired `status: hypothesis`
// whose EffectiveRecencyDate is strictly older than staleDays at now.
func StaleHypothesis(entry vault.MemoryEntry, now time.Time, staleDays int) bool {
	if !UnconfirmedHypothesis(entry, now) {
		return false
	}
	if staleDays <= 0 {
		staleDays = DefaultHypothesisStaleDays
	}
	recency := entry.EffectiveRecencyDate()
	if recency == "" {
		return false
	}
	parsed, err := time.Parse(vault.DateLayout, recency)
	if err != nil {
		return false
	}
	utcNow := now.UTC()
	today := time.Date(utcNow.Year(), utcNow.Month(), utcNow.Day(), 0, 0, 0, 0, time.UTC)
	return today.After(parsed.AddDate(0, 0, staleDays))
}

type anchorCandidate struct {
	spec     anchorSpec
	explicit bool
}

type anchorSpec struct {
	raw     string
	relPath string
	symbol  string
	commit  string
	negated bool
}

// StaleCodeAnchors checks explicit `anchors:` metadata and safe backtick code
// anchors on unexpired non-index entries scoped to workspaceRoot's project
// without modifying either repository.
func StaleCodeAnchors(ctx context.Context, workspaceRoot string, files []vault.ParsedFile, now time.Time) []StaleAnchorFinding {
	return StaleCodeAnchorsWithOptions(ctx, workspaceRoot, files, now, false)
}

// StaleCodeAnchorsWithOptions checks explicit `anchors:` metadata and safe
// backtick code anchors against workspaceRoot. When allProjects is false and
// files represents a multi-file repository or contains MEMORY.md, only entries
// belonging to workspaceRoot's project are checked.
func StaleCodeAnchorsWithOptions(ctx context.Context, workspaceRoot string, files []vault.ParsedFile, now time.Time, allProjects bool) []StaleAnchorFinding {
	ws := strings.TrimSpace(workspaceRoot)
	if ws == "" {
		return nil
	}
	ws, projectRoot, isGitRepo := normalizeAnchorWorkspace(ctx, ws)
	cwdBase := filepath.Base(projectRoot)
	root, err := os.OpenRoot(ws)
	if err != nil {
		return nil
	}
	defer root.Close()

	sorted := append([]vault.ParsedFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].RelPath < sorted[j].RelPath })

	var scopedFiles map[string]bool
	if !allProjects {
		hasMemory := false
		memoryRaw := ""
		paths := make([]string, 0, len(sorted))
		for _, f := range sorted {
			paths = append(paths, f.RelPath)
			if vault.IsEntryPoint(f.RelPath) {
				hasMemory = true
				memoryRaw = f.Raw()
			}
		}
		if hasMemory || len(sorted) > 1 {
			linkIdx := vault.NewLinkIndex(paths)
			scopedFiles = vault.ProjectIndexFiles(memoryRaw, cwdBase, linkIdx)
		}
	}

	type statResult struct {
		isDir bool
		err   error
	}
	statCache := make(map[string]statResult)
	statPath := func(relPath string) statResult {
		if cached, ok := statCache[relPath]; ok {
			return cached
		}
		info, err := root.Stat(relPath)
		res := statResult{err: err}
		if err == nil {
			res.isDir = info.IsDir()
		}
		statCache[relPath] = res
		return res
	}

	type fileContentResult struct {
		data string
		ok   bool
	}
	contentCache := make(map[string]fileContentResult)
	readBounded := func(relPath string) (string, bool) {
		if cached, ok := contentCache[relPath]; ok {
			return cached.data, cached.ok
		}
		f, err := root.Open(relPath)
		if err != nil {
			contentCache[relPath] = fileContentResult{}
			return "", false
		}
		defer f.Close()
		buf, err := io.ReadAll(io.LimitReader(f, maxAnchorFileBytes))
		if err != nil {
			contentCache[relPath] = fileContentResult{}
			return "", false
		}
		res := fileContentResult{data: string(buf), ok: true}
		contentCache[relPath] = res
		return res.data, true
	}

	gitPrevCache := make(map[string]bool)
	gitPreviouslyExisted := func(relPath string) bool {
		if !isGitRepo {
			return false
		}
		if cached, ok := gitPrevCache[relPath]; ok {
			return cached
		}
		out, err := git.Run(ctx, ws, "log", "-n", "1", "--format=%H", "--", relPath)
		existed := err == nil && strings.TrimSpace(out) != ""
		gitPrevCache[relPath] = existed
		return existed
	}

	diffCache := make(map[string]bool)
	gitChangedSinceCommit := func(commit, relPath string) bool {
		if !isGitRepo {
			return false
		}
		key := commit + "\x00" + relPath
		if cached, ok := diffCache[key]; ok {
			return cached
		}
		out, err := git.Run(ctx, ws, "diff", "--name-only", commit+"..HEAD", "--", relPath)
		changed := err == nil && strings.TrimSpace(out) != ""
		diffCache[key] = changed
		return changed
	}

	sinceCache := make(map[string]bool)
	gitChangedSinceDate := func(effectiveDate, relPath string) bool {
		if !isGitRepo {
			return false
		}
		key := effectiveDate + "\x00" + relPath
		if cached, ok := sinceCache[key]; ok {
			return cached
		}
		out, err := git.Run(ctx, ws, "log", "-n", "1", "--since="+effectiveDate+"T23:59:59Z", "--format=%H", "--", relPath)
		changed := err == nil && strings.TrimSpace(out) != ""
		sinceCache[key] = changed
		return changed
	}

	var findings []StaleAnchorFinding
	for _, file := range sorted {
		if !memoryText(file.RelPath) {
			continue
		}
		if scopedFiles != nil && !scopedFiles[file.RelPath] && !vault.IsProjectNotePath(file.RelPath, cwdBase) {
			continue
		}
		for _, entry := range file.Entries {
			if entry.UntilDate != "" && vault.EntryExpired(entry.UntilDate, now) {
				continue
			}
			if vault.IsEntryPoint(file.RelPath) && strings.EqualFold(entry.Heading, "Index") {
				continue
			}
			if entry.FactText == vault.ExpiredFactPlaceholder {
				continue
			}

			candidates := collectEntryAnchorCandidates(entry)
			for _, cand := range candidates {
				if cand.spec.negated {
					if !cand.explicit {
						continue
					}
					st := statPath(cand.spec.relPath)
					if st.err != nil {
						findings = append(findings, StaleAnchorFinding{
							FilePath:   file.RelPath,
							LineNumber: entry.LineNumber,
							EntryID:    entry.ID,
							Anchor:     cand.spec.raw,
							Reason:     "condition target disappeared",
							Resolved:   true,
						})
						continue
					}
					if cand.spec.symbol != "" {
						if st.isDir {
							findings = append(findings, StaleAnchorFinding{
								FilePath:   file.RelPath,
								LineNumber: entry.LineNumber,
								EntryID:    entry.ID,
								Anchor:     cand.spec.raw,
								Reason:     "condition symbol disappeared",
								Resolved:   true,
							})
							continue
						}
						content, ok := readBounded(cand.spec.relPath)
						if !ok || !containsSymbolIdentifier(content, cand.spec.symbol) {
							findings = append(findings, StaleAnchorFinding{
								FilePath:   file.RelPath,
								LineNumber: entry.LineNumber,
								EntryID:    entry.ID,
								Anchor:     cand.spec.raw,
								Reason:     "condition symbol disappeared",
								Resolved:   true,
							})
						}
					}
					continue
				}
				st := statPath(cand.spec.relPath)
				if st.err != nil {
					if cand.explicit || cand.spec.symbol != "" || cand.spec.commit != "" || gitPreviouslyExisted(cand.spec.relPath) {
						findings = append(findings, StaleAnchorFinding{
							FilePath:   file.RelPath,
							LineNumber: entry.LineNumber,
							EntryID:    entry.ID,
							Anchor:     cand.spec.raw,
							Reason:     "missing path",
						})
					}
					continue
				}
				if cand.spec.symbol != "" {
					if st.isDir {
						findings = append(findings, StaleAnchorFinding{
							FilePath:   file.RelPath,
							LineNumber: entry.LineNumber,
							EntryID:    entry.ID,
							Anchor:     cand.spec.raw,
							Reason:     "missing symbol",
						})
						continue
					}
					content, ok := readBounded(cand.spec.relPath)
					if !ok || !containsSymbolIdentifier(content, cand.spec.symbol) {
						findings = append(findings, StaleAnchorFinding{
							FilePath:   file.RelPath,
							LineNumber: entry.LineNumber,
							EntryID:    entry.ID,
							Anchor:     cand.spec.raw,
							Reason:     "missing symbol",
						})
						continue
					}
				}
				if cand.spec.commit != "" {
					if gitChangedSinceCommit(cand.spec.commit, cand.spec.relPath) {
						findings = append(findings, StaleAnchorFinding{
							FilePath:   file.RelPath,
							LineNumber: entry.LineNumber,
							EntryID:    entry.ID,
							Anchor:     cand.spec.raw,
							Reason:     "changed since " + cand.spec.commit,
						})
					}
					continue
				}
				if cand.explicit {
					if effectiveDate := entry.EffectiveRecencyDate(); effectiveDate != "" {
						if gitChangedSinceDate(effectiveDate, cand.spec.relPath) {
							findings = append(findings, StaleAnchorFinding{
								FilePath:   file.RelPath,
								LineNumber: entry.LineNumber,
								EntryID:    entry.ID,
								Anchor:     cand.spec.raw,
								Reason:     "modified since " + effectiveDate,
							})
						}
					}
				}
			}
		}
	}

	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].FilePath != findings[j].FilePath {
			return findings[i].FilePath < findings[j].FilePath
		}
		if findings[i].LineNumber != findings[j].LineNumber {
			return findings[i].LineNumber < findings[j].LineNumber
		}
		return findings[i].Anchor < findings[j].Anchor
	})
	return findings
}

func collectEntryAnchorCandidates(entry vault.MemoryEntry) []anchorCandidate {
	var out []anchorCandidate
	seen := make(map[string]bool)
	add := func(raw string, explicit bool) {
		spec, ok := parseAnchorSpec(raw)
		if !ok || seen[spec.raw] {
			return
		}
		seen[spec.raw] = true
		out = append(out, anchorCandidate{spec: spec, explicit: explicit})
	}
	for _, raw := range entry.Anchors {
		add(raw, true)
	}
	backticks := vault.ExtractCodeAnchors(vault.MemoryEntry{
		FactText:    entry.FactText,
		DetailLines: entry.DetailLines,
	})
	for _, raw := range backticks {
		add(raw, false)
	}
	return out
}

// ParseAnchorRelPath parses `<relPath>[#<symbol>][@<commit>]` and returns its
// validated relative path when safe inside a workspace root.
func ParseAnchorRelPath(raw string) (string, bool) {
	spec, ok := parseAnchorSpec(raw)
	if !ok {
		return "", false
	}
	return spec.relPath, true
}

// CheckEntryAnchorsFast checks an entry's explicit `anchors:` (ignoring any
// `!`-prefixed condition anchors reserved for Wave 3) and backtick code
// anchors that either include `#Symbol` or whose first path segment exists in
// workspaceRoot. It uses only os.OpenRoot Stat and bounded symbol scanning,
// with zero git subprocesses.
func CheckEntryAnchorsFast(workspaceRoot string, entry vault.MemoryEntry) []string {
	ws := strings.TrimSpace(workspaceRoot)
	if ws == "" {
		return nil
	}
	root, err := os.OpenRoot(ws)
	if err != nil {
		return nil
	}
	defer root.Close()

	type statResult struct {
		isDir bool
		err   error
	}
	statCache := make(map[string]statResult)
	statPath := func(relPath string) statResult {
		if cached, ok := statCache[relPath]; ok {
			return cached
		}
		info, err := root.Stat(relPath)
		res := statResult{err: err}
		if err == nil {
			res.isDir = info.IsDir()
		}
		statCache[relPath] = res
		return res
	}

	readBounded := func(relPath string) (string, bool) {
		f, err := root.Open(relPath)
		if err != nil {
			return "", false
		}
		defer f.Close()
		buf, err := io.ReadAll(io.LimitReader(f, maxAnchorFileBytes))
		if err != nil {
			return "", false
		}
		return string(buf), true
	}

	var stale []string
	seen := make(map[string]bool)
	check := func(raw string, explicit bool) {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "!") {
			return
		}
		spec, ok := parseAnchorSpec(trimmed)
		if !ok || seen[spec.raw] {
			return
		}
		seen[spec.raw] = true

		if !explicit && spec.symbol == "" {
			firstSeg := spec.relPath
			if idx := strings.IndexByte(firstSeg, '/'); idx >= 0 {
				firstSeg = firstSeg[:idx]
			}
			if statPath(firstSeg).err != nil {
				return
			}
		}

		st := statPath(spec.relPath)
		if st.err != nil {
			stale = append(stale, spec.raw)
			return
		}
		if spec.symbol != "" {
			if st.isDir {
				stale = append(stale, spec.raw)
				return
			}
			content, ok := readBounded(spec.relPath)
			if !ok || !containsSymbolIdentifier(content, spec.symbol) {
				stale = append(stale, spec.raw)
			}
		}
	}

	for _, raw := range entry.Anchors {
		check(raw, true)
	}
	backticks := vault.ExtractCodeAnchors(vault.MemoryEntry{
		FactText:    entry.FactText,
		DetailLines: entry.DetailLines,
	})
	for _, raw := range backticks {
		check(raw, false)
	}
	return stale
}

func parseAnchorSpec(raw string) (anchorSpec, bool) {
	s := strings.TrimSpace(raw)
	negated := false
	if strings.HasPrefix(s, "!") {
		negated = true
		s = strings.TrimSpace(s[1:])
	}
	if s == "" || strings.HasPrefix(s, "!") || strings.ContainsAny(s, " \t\r\n") {
		return anchorSpec{}, false
	}
	lower := strings.ToLower(s)
	if strings.Contains(s, "://") || strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "data:") {
		return anchorSpec{}, false
	}
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~") {
		return anchorSpec{}, false
	}
	if strings.ContainsRune(s, '\\') || isDriveQualifiedAnchor(s) {
		return anchorSpec{}, false
	}
	for strings.HasPrefix(s, "./") {
		s = s[2:]
	}
	if s == "" || s == "." {
		return anchorSpec{}, false
	}

	left := s
	commit := ""
	if at := strings.LastIndexByte(s, '@'); at >= 0 {
		commit = s[at+1:]
		left = s[:at]
		if !isSafeCommitRef(commit) {
			return anchorSpec{}, false
		}
	}

	pathPart, symPart, hasHash := strings.Cut(left, "#")
	if !hasHash {
		pathPart = strings.TrimSuffix(pathPart, "/")
	}
	if pathPart == "" || strings.ContainsAny(pathPart, ":?*<>|\"'`[](){};,=") {
		return anchorSpec{}, false
	}
	if hasHash && (symPart == "" || strings.ContainsAny(symPart, "# \t\r\n/\\@")) {
		return anchorSpec{}, false
	}

	segments := strings.Split(pathPart, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." || strings.EqualFold(seg, ".git") {
			return anchorSpec{}, false
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return anchorSpec{}, false
		}
	}
	cleanPath := path.Clean(pathPart)
	if cleanPath == "." || cleanPath == ".." || strings.HasPrefix(cleanPath, "../") || strings.HasPrefix(cleanPath, "/") {
		return anchorSpec{}, false
	}

	norm := cleanPath
	if hasHash {
		norm += "#" + symPart
	}
	if commit != "" {
		norm += "@" + commit
	}
	if negated {
		norm = "!" + norm
	}
	return anchorSpec{
		raw:     norm,
		relPath: cleanPath,
		symbol:  symPart,
		commit:  commit,
		negated: negated,
	}, true
}

func isDriveQualifiedAnchor(s string) bool {
	if len(s) < 2 || s[1] != ':' {
		return false
	}
	c := s[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isSafeCommitRef(commit string) bool {
	if commit == "" || strings.HasPrefix(commit, "-") || strings.Contains(commit, "..") {
		return false
	}
	if strings.ContainsAny(commit, " \t\r\n/\\~^:?*[]@{}<>\"';") {
		return false
	}
	for _, r := range commit {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func containsSymbolIdentifier(content, symbol string) bool {
	if symbol == "" {
		return true
	}
	prefix := ""
	if isWordByte(symbol[0]) {
		prefix = `\b`
	}
	suffix := ""
	if isWordByte(symbol[len(symbol)-1]) {
		suffix = `\b`
	}
	re, err := regexp.Compile(prefix + regexp.QuoteMeta(symbol) + suffix)
	if err != nil {
		return false
	}
	return re.MatchString(content)
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func normalizeAnchorWorkspace(ctx context.Context, ws string) (worktreeRoot, projectRoot string, isGitRepo bool) {
	resolved := evalSymlinksSafe(ws)
	worktreeRoot = resolved
	projectRoot = resolved

	if out, err := git.Run(ctx, ws, "rev-parse", "--path-format=absolute", "--git-common-dir", "--show-toplevel"); err == nil {
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if len(lines) == 2 {
			common := strings.TrimSpace(lines[0])
			top := strings.TrimSpace(lines[1])
			if filepath.IsAbs(top) && top != "" {
				worktreeRoot = evalSymlinksSafe(top)
				projectRoot = worktreeRoot
				isGitRepo = true
			}
			if filepath.IsAbs(common) && filepath.Base(common) == ".git" {
				projectRoot = evalSymlinksSafe(filepath.Dir(common))
				isGitRepo = true
			}
			if isGitRepo {
				return worktreeRoot, projectRoot, true
			}
		}
	}
	if top, err := git.Run(ctx, ws, "rev-parse", "--show-toplevel"); err == nil && strings.TrimSpace(top) != "" {
		worktreeRoot = evalSymlinksSafe(strings.TrimSpace(top))
		projectRoot = worktreeRoot
		isGitRepo = true
	}
	return worktreeRoot, projectRoot, isGitRepo
}

func evalSymlinksSafe(p string) string {
	if p == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil && resolved != "" {
		return resolved
	}
	return p
}

func checkStaleCodeAnchors(ctx context.Context, workspaceRoot string, parsed map[string]vault.ParsedFile, now time.Time, allProjects bool) []Issue {
	files := make([]vault.ParsedFile, 0, len(parsed))
	for _, file := range parsed {
		files = append(files, file)
	}
	findings := StaleCodeAnchorsWithOptions(ctx, workspaceRoot, files, now, allProjects)
	issues := make([]Issue, 0, len(findings))
	for _, f := range findings {
		if f.Resolved {
			issues = append(issues, Issue{
				Code:       CodeResolvedConditionAnchor,
				Severity:   SeverityWarning,
				FilePath:   f.FilePath,
				LineNumber: f.LineNumber,
				Message:    fmt.Sprintf("condition anchor %q is resolved (%s)", f.Anchor, f.Reason),
				Suggestion: "remove or update this temporary conditional entry now that its target is gone",
			})
			continue
		}
		issues = append(issues, Issue{
			Code:       CodeStaleCodeAnchor,
			Severity:   SeverityWarning,
			FilePath:   f.FilePath,
			LineNumber: f.LineNumber,
			Message:    fmt.Sprintf("code anchor %q is stale (%s)", f.Anchor, f.Reason),
			Suggestion: "inspect the referenced workspace file and update or re-verify the entry",
		})
	}
	return issues
}

var (
	identFlagRe           = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(--[a-z0-9][a-z0-9-]*)\b`)
	identUpperSnakeRe     = regexp.MustCompile(`\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b`)
	identPathSegRe        = regexp.MustCompile(`(?:^|[\s(\[` + "`" + `'"=:])(/[A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)+)`)
	identSnakeRe          = regexp.MustCompile(`\b[a-z][a-z0-9]*(?:_[a-z0-9]+)+\b`)
	identLowerCamelRe     = regexp.MustCompile(`\b[a-z]{2,}[A-Z][A-Za-z0-9]*\b`)
	identBacktickPascalRe = regexp.MustCompile("`([A-Z][a-z0-9]+[A-Z][A-Za-z0-9]*)`")
	identAnyCamelRe       = regexp.MustCompile(`\b(?:[a-z]+[A-Z][A-Za-z0-9]*|[A-Z][a-z0-9]+[A-Z][A-Za-z0-9]*)\b`)

	clauseSplitRe     = regexp.MustCompile(`[；;。！]+|\.\s+`)
	dateStripRe       = regexp.MustCompile(`(?:20\d{2}-\d{2}-\d{2}|20\d{2}年\d{1,2}月\d{1,2}日)`)
	timeStripRe       = regexp.MustCompile(`\b\d{1,2}:\d{2}(?::\d{2})?\b`)
	urlStripRe        = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://\S+`)
	ipv4StripRe       = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	uuidHexStripRe    = regexp.MustCompile(`\b[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}\b|\b[0-9a-fA-F]{12,64}\b`)
	sectionRefStripRe = regexp.MustCompile(`(?:§\s*\d+(?:\.\d+)*|第\s*\d+(?:\.\d+)*\s*节)`)
	valPortRe         = regexp.MustCompile(`(?:^|[^:\d]):([0-9]{2,5})\b|\bport\s+([0-9]{2,5})\b|端口\s*(?:为|是|:|：)?\s*([0-9]{2,5})`)
	valVersionRe      = regexp.MustCompile(`\bv?(\d+\.\d+(?:\.\d+)?(?:-[a-z0-9.]+)?)\b`)
	valNumberUnitRe   = regexp.MustCompile(`\b(\d+(?:\.\d+)?(?:ms|s|m|h|d|kb|mb|gb|kib|mib|gib|%)?)\b`)

	codeSpanStripRe = regexp.MustCompile("`[^`]*`")
	enNegativeRe    = regexp.MustCompile(`(?i)\b(?:not|never|no|don't|doesn't|didn't|won't|can't|cannot|disable|disabled|forbid|forbidden|prohibit|prohibited|avoid|ban|banned|skip|omit|disallow|disallowed|false|deprecated|removed|dropped)\b`)
	cnNegativeRe    = regexp.MustCompile(`不要|不能|不得|禁止|严禁|禁用|关闭|停用|不可|切勿|勿|并非|不是|没有|未|取消|移除|废弃|不再|否|不`)
)

// ContradictionCandidates scans unexpired non-index entries across active
// memory files (skipping TierArchive cold archives) for pairs sharing at least
// one high-IDF technical identifier while showing clause-local
// numeric/port/version/path divergence or CN/EN polarity opposition and meeting
// minimum whole-entry token overlap. It checks:
//   - intra-file pairs in every active file;
//   - cross-file pairs between MEMORY.md non-index entries and every active topic file;
//   - cross-file pairs between active topic files belonging to the same project
//     (via MEMORY.md `## Index` `[project: <repo>]` tags or vault.IsProjectNotePath).
//
// Two `kind: event` entries and pairs already flagged as NEAR_DUPLICATE are
// excluded.
func ContradictionCandidates(files []vault.ParsedFile, now time.Time) ([]ContradictionPair, int) {
	type entryFeatures struct {
		entry  vault.MemoryEntry
		tokens map[string]struct{}
		idents map[string]struct{}
	}

	sorted := append([]vault.ParsedFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].RelPath < sorted[j].RelPath })

	allPaths := make([]string, 0, len(sorted))
	memoryRaw := ""
	var memoryFile *vault.ParsedFile
	for i := range sorted {
		allPaths = append(allPaths, sorted[i].RelPath)
		if vault.IsEntryPoint(sorted[i].RelPath) {
			memoryRaw = sorted[i].Raw()
			memoryFile = &sorted[i]
		}
	}

	activeEntriesByFile := make(map[string][]entryFeatures, len(sorted))
	identFileFreq := make(map[string]int)
	var activeTopicPaths []string
	var activePaths []string
	for _, file := range sorted {
		if !memoryText(file.RelPath) || vault.IsArchiveNotePath(file.RelPath) {
			continue
		}
		var entries []entryFeatures
		fileIdents := make(map[string]struct{})
		for _, entry := range file.Entries {
			if entry.UntilDate != "" && vault.EntryExpired(entry.UntilDate, now) {
				continue
			}
			if vault.IsEntryPoint(file.RelPath) && strings.EqualFold(entry.Heading, "Index") {
				continue
			}
			if entry.FactText == vault.ExpiredFactPlaceholder || strings.TrimSpace(entry.FactText) == "" {
				continue
			}
			idents := extractTechnicalIdentifiers(entry.FactText)
			for id := range idents {
				fileIdents[id] = struct{}{}
			}
			entries = append(entries, entryFeatures{
				entry:  entry,
				tokens: vault.TokenSet(entry.FactText),
				idents: idents,
			})
		}
		for id := range fileIdents {
			identFileFreq[id]++
		}
		activeEntriesByFile[file.RelPath] = entries
		activePaths = append(activePaths, file.RelPath)
		if !vault.IsEntryPoint(file.RelPath) {
			activeTopicPaths = append(activeTopicPaths, file.RelPath)
		}
	}

	// Build project membership for cross-file topic-to-topic comparisons.
	fileProjects := make(map[string]map[string]bool, len(activeTopicPaths))
	candidateProjects := make(map[string]bool)
	if memoryFile != nil {
		for _, p := range indexProjectNames(*memoryFile) {
			candidateProjects[p] = true
		}
	}
	for _, rel := range activeTopicPaths {
		if stem, ok := noteStem(rel); ok {
			candidateProjects[strings.ToLower(stem)] = true
		}
	}
	if len(candidateProjects) > 0 {
		linkIdx := vault.NewLinkIndex(allPaths)
		for proj := range candidateProjects {
			projFiles := vault.ProjectIndexFiles(memoryRaw, proj, linkIdx)
			for _, rel := range activeTopicPaths {
				if projFiles[rel] || vault.IsProjectNotePath(rel, proj) {
					if fileProjects[rel] == nil {
						fileProjects[rel] = make(map[string]bool)
					}
					fileProjects[rel][proj] = true
				}
			}
		}
	}
	sameProject := func(a, b string) bool {
		pa, pb := fileProjects[a], fileProjects[b]
		if len(pa) == 0 || len(pb) == 0 {
			return false
		}
		for proj := range pa {
			if pb[proj] {
				return true
			}
		}
		return false
	}

	type pairKey struct {
		leftPath  string
		leftLine  int
		rightPath string
		rightLine int
	}
	seenPairs := make(map[pairKey]bool)
	var pairs []ContradictionPair

	compareEntries := func(a, b entryFeatures) {
		if len(a.idents) == 0 || len(b.idents) == 0 {
			return
		}
		if a.entry.IsEvent() && b.entry.IsEvent() {
			return
		}
		shared := highIDFSharedIdentifiers(a.idents, b.idents, identFileFreq, len(activePaths))
		if len(shared) == 0 {
			return
		}
		jaccard := vault.JaccardSimilarity(a.tokens, b.tokens)
		if len(a.tokens) >= NearDuplicateMinTokens && len(b.tokens) >= NearDuplicateMinTokens &&
			jaccard >= NearDuplicateThreshold {
			return
		}
		if jaccard < MinValueContradictionJaccard {
			return
		}
		subA := clausesContainingIdentifiers(a.entry.FactText, shared)
		subB := clausesContainingIdentifiers(b.entry.FactText, shared)
		portsA, versionsA, pathsA, numbersA := extractComparableValues(subA)
		portsB, versionsB, pathsB, numbersB := extractComparableValues(subB)
		reason := contradictionReason(
			portsA, portsB,
			versionsA, versionsB,
			pathsA, pathsB,
			numbersA, numbersB,
			hasNegativePolarity(subA), hasNegativePolarity(subB),
		)
		if reason == "" || (reason == "polarity opposition" && jaccard < MinPolarityContradictionJaccard) {
			return
		}
		left, right := a.entry, b.entry
		if left.FilePath > right.FilePath || (left.FilePath == right.FilePath && left.LineNumber > right.LineNumber) {
			left, right = right, left
		}
		key := pairKey{
			leftPath:  left.FilePath,
			leftLine:  left.LineNumber,
			rightPath: right.FilePath,
			rightLine: right.LineNumber,
		}
		if seenPairs[key] {
			return
		}
		seenPairs[key] = true
		pairs = append(pairs, ContradictionPair{
			Left:        left,
			Right:       right,
			Identifiers: shared,
			Reason:      reason,
		})
	}

	// Intra-file comparisons for every active file.
	for _, rel := range activePaths {
		entries := activeEntriesByFile[rel]
		for i := 0; i < len(entries); i++ {
			for j := i + 1; j < len(entries); j++ {
				compareEntries(entries[i], entries[j])
			}
		}
	}

	// Cross-file comparisons: MEMORY.md non-index vs active topic files.
	if memEntries := activeEntriesByFile[vault.EntryPointName]; len(memEntries) > 0 {
		for _, rel := range activeTopicPaths {
			topicEntries := activeEntriesByFile[rel]
			for _, a := range memEntries {
				for _, b := range topicEntries {
					compareEntries(a, b)
				}
			}
		}
	}

	// Cross-file comparisons: active topic files sharing a project.
	for i := 0; i < len(activeTopicPaths); i++ {
		relA := activeTopicPaths[i]
		entriesA := activeEntriesByFile[relA]
		if len(entriesA) == 0 {
			continue
		}
		for j := i + 1; j < len(activeTopicPaths); j++ {
			relB := activeTopicPaths[j]
			if !sameProject(relA, relB) {
				continue
			}
			entriesB := activeEntriesByFile[relB]
			for _, a := range entriesA {
				for _, b := range entriesB {
					compareEntries(a, b)
				}
			}
		}
	}

	sort.Slice(pairs, func(i, j int) bool {
		x, y := pairs[i], pairs[j]
		if x.Left.FilePath != y.Left.FilePath {
			return x.Left.FilePath < y.Left.FilePath
		}
		if x.Left.LineNumber != y.Left.LineNumber {
			return x.Left.LineNumber < y.Left.LineNumber
		}
		if x.Right.FilePath != y.Right.FilePath {
			return x.Right.FilePath < y.Right.FilePath
		}
		return x.Right.LineNumber < y.Right.LineNumber
	})
	total := len(pairs)
	if total > MaxContradictionPairs {
		pairs = pairs[:MaxContradictionPairs]
	}
	return pairs, total
}

func isStopIdentifier(tok string) bool {
	switch strings.ToLower(tok) {
	case "macos", "kib", "mib", "gib", "tib":
		return true
	default:
		return false
	}
}

func extractTechnicalIdentifiers(text string) map[string]struct{} {
	out := make(map[string]struct{})
	cleaned := urlStripRe.ReplaceAllString(text, " ")
	for _, m := range identFlagRe.FindAllStringSubmatch(cleaned, -1) {
		out[m[1]] = struct{}{}
	}
	for _, m := range identUpperSnakeRe.FindAllString(cleaned, -1) {
		out[m] = struct{}{}
	}
	for _, m := range identPathSegRe.FindAllStringSubmatch(cleaned, -1) {
		out[m[1]] = struct{}{}
	}
	for _, m := range identSnakeRe.FindAllString(cleaned, -1) {
		out[m] = struct{}{}
	}
	for _, m := range identLowerCamelRe.FindAllString(cleaned, -1) {
		if !isStopIdentifier(m) {
			out[m] = struct{}{}
		}
	}
	for _, m := range identBacktickPascalRe.FindAllStringSubmatch(cleaned, -1) {
		if !isStopIdentifier(m[1]) {
			out[m[1]] = struct{}{}
		}
	}
	return out
}

func clausesContainingIdentifiers(text string, idents []string) string {
	parts := clauseSplitRe.Split(text, -1)
	var matched []string
	for _, raw := range parts {
		part := strings.TrimSpace(raw)
		if part == "" {
			continue
		}
		for _, id := range idents {
			if strings.Contains(part, id) {
				matched = append(matched, part)
				break
			}
		}
	}
	if len(matched) == 0 {
		return text
	}
	return strings.Join(matched, " ; ")
}

func extractComparableValues(text string) (ports, versions, paths, numbers map[string]struct{}) {
	ports = make(map[string]struct{})
	versions = make(map[string]struct{})
	paths = make(map[string]struct{})
	numbers = make(map[string]struct{})

	stripped := urlStripRe.ReplaceAllString(text, " ")
	stripped = dateStripRe.ReplaceAllString(stripped, " ")
	stripped = timeStripRe.ReplaceAllString(stripped, " ")
	stripped = uuidHexStripRe.ReplaceAllString(stripped, " ")
	stripped = sectionRefStripRe.ReplaceAllString(stripped, " ")

	for _, m := range identPathSegRe.FindAllStringSubmatch(stripped, -1) {
		paths[m[1]] = struct{}{}
	}
	for _, m := range valPortRe.FindAllStringSubmatch(stripped, -1) {
		for _, g := range m[1:] {
			if g != "" {
				ports[g] = struct{}{}
			}
		}
	}
	noIP := ipv4StripRe.ReplaceAllString(stripped, " ")
	for _, m := range valVersionRe.FindAllStringSubmatch(noIP, -1) {
		versions[strings.ToLower(m[1])] = struct{}{}
	}
	noVersions := valVersionRe.ReplaceAllString(noIP, " ")
	for _, m := range valNumberUnitRe.FindAllStringSubmatch(strings.ToLower(noVersions), -1) {
		val := m[1]
		if _, isPort := ports[val]; isPort {
			continue
		}
		numbers[val] = struct{}{}
	}
	return ports, versions, paths, numbers
}

func hasNegativePolarity(text string) bool {
	s := codeSpanStripRe.ReplaceAllString(text, " ")
	s = urlStripRe.ReplaceAllString(s, " ")
	s = identFlagRe.ReplaceAllString(s, " ")
	s = identUpperSnakeRe.ReplaceAllString(s, " ")
	s = identPathSegRe.ReplaceAllString(s, " ")
	s = identSnakeRe.ReplaceAllString(s, " ")
	s = identAnyCamelRe.ReplaceAllString(s, " ")
	if enNegativeRe.MatchString(s) || cnNegativeRe.MatchString(s) {
		return true
	}
	// Check standalone English "off" when paired with common toggle verbs or delimiters.
	for _, word := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if word == "off" {
			return true
		}
	}
	return false
}

func highIDFSharedIdentifiers(a, b map[string]struct{}, fileFreq map[string]int, totalActiveFiles int) []string {
	filterUbiquitous := totalActiveFiles >= MaxContradictionIdentifierFiles
	var shared []string
	for k := range a {
		if _, ok := b[k]; !ok {
			continue
		}
		if filterUbiquitous && fileFreq[k] >= MaxContradictionIdentifierFiles {
			continue
		}
		shared = append(shared, k)
	}
	sort.Strings(shared)
	return shared
}

func setsDiverge(a, b map[string]struct{}) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	return !isSubset(a, b) && !isSubset(b, a)
}

func isSubset(sub, super map[string]struct{}) bool {
	for k := range sub {
		if _, ok := super[k]; !ok {
			return false
		}
	}
	return true
}

func contradictionReason(
	portsA, portsB map[string]struct{},
	versionsA, versionsB map[string]struct{},
	pathsA, pathsB map[string]struct{},
	numbersA, numbersB map[string]struct{},
	negA, negB bool,
) string {
	switch {
	case setsDiverge(portsA, portsB):
		return "port divergence"
	case setsDiverge(versionsA, versionsB):
		return "version divergence"
	case setsDiverge(pathsA, pathsB):
		return "path divergence"
	case setsDiverge(numbersA, numbersB):
		return "numeric value divergence"
	case negA != negB:
		return "polarity opposition"
	default:
		return ""
	}
}

func checkContradictions(parsed map[string]vault.ParsedFile, now time.Time) []Issue {
	files := make([]vault.ParsedFile, 0, len(parsed))
	for _, file := range parsed {
		files = append(files, file)
	}
	pairs, total := ContradictionCandidates(files, now)
	issues := make([]Issue, 0, len(pairs)+1)
	for _, pair := range pairs {
		issues = append(issues, Issue{
			Code:       CodeContradictionCandidate,
			Severity:   SeverityWarning,
			FilePath:   pair.Left.FilePath,
			LineNumber: pair.Left.LineNumber,
			Message: fmt.Sprintf("possible contradiction with %s:%d on %s (%s)",
				pair.Right.FilePath, pair.Right.LineNumber, strings.Join(pair.Identifiers, ", "), pair.Reason),
			Suggestion: "compare both entries and update or remove the outdated one",
		})
	}
	if total > len(pairs) {
		issues = append(issues, Issue{
			Code:       CodeContradictionCandidate,
			Severity:   SeverityWarning,
			Message:    fmt.Sprintf("%d more contradiction candidates are not listed (limit %d)", total-len(pairs), MaxContradictionPairs),
			Suggestion: "resolve the listed contradiction candidates first, then run doctor again",
		})
	}
	return issues
}

func checkHygiene(parsed map[string]vault.ParsedFile, now time.Time) []Issue {
	files := make([]vault.ParsedFile, 0, len(parsed))
	for _, file := range parsed {
		files = append(files, file)
	}
	var issues []Issue
	issues = append(issues, ColdArchiveHotLeaks(files)...)
	issues = append(issues, BareIndexLinks(files)...)
	issues = append(issues, EntryLineBloats(files, now)...)
	return issues
}

// ColdArchiveHotLeaks reports MEMORY.md `## Index` bullets that link to or name
// a cold archive note, and active topic files whose stem matches
// `<known-project>-*archive*` or `<known-project>-*history*` (or a hyphenated
// `<prefix>-.*(archive|history)` stem without flagging bare `history.md` or
// `archive.md`).
func ColdArchiveHotLeaks(files []vault.ParsedFile) []Issue {
	sorted := append([]vault.ParsedFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].RelPath < sorted[j].RelPath })

	paths := make([]string, 0, len(sorted))
	var memoryFile *vault.ParsedFile
	for i := range sorted {
		paths = append(paths, sorted[i].RelPath)
		if vault.IsEntryPoint(sorted[i].RelPath) {
			memoryFile = &sorted[i]
		}
	}
	linkIdx := vault.NewLinkIndex(paths)

	knownProjects := map[string]bool{}
	var issues []Issue
	if memoryFile != nil {
		for _, proj := range indexProjectNames(*memoryFile) {
			knownProjects[proj] = true
		}
		for _, entry := range memoryFile.Entries {
			if !strings.EqualFold(strings.TrimSpace(entry.Heading), "Index") {
				continue
			}
			for _, rawTarget := range extractWikiLinkTargets(entry.FactText) {
				res := linkIdx.Resolve(rawTarget)
				if isArchiveHotLeakTarget(rawTarget, res.ResolvedPath) {
					issues = append(issues, Issue{
						Code:       CodeColdArchiveHotLeak,
						Severity:   SeverityWarning,
						FilePath:   memoryFile.RelPath,
						LineNumber: entry.LineNumber,
						Message:    fmt.Sprintf("root index links to cold archive %q", rawTarget),
						Suggestion: "remove the archive link from MEMORY.md ## Index and link it from its active project note instead",
					})
					break
				}
			}
		}
	}

	for _, file := range sorted {
		if vault.ClassifyKind(file.RelPath) != vault.KindMarkdown || vault.IsArchiveNotePath(file.RelPath) {
			continue
		}
		stem, ok := noteStem(file.RelPath)
		if !ok {
			continue
		}
		lowerStem := strings.ToLower(stem)
		if matchedProject, hit := matchesHotArchiveTrap(lowerStem, knownProjects); hit {
			reason := fmt.Sprintf("active topic file %q uses a hot-prefix archive/history name", file.RelPath)
			if matchedProject != "" {
				reason = fmt.Sprintf("active topic file %q matches project hot-prefix trap for %q", file.RelPath, matchedProject)
			}
			issues = append(issues, Issue{
				Code:       CodeColdArchiveHotLeak,
				Severity:   SeverityWarning,
				FilePath:   file.RelPath,
				Message:    reason,
				Suggestion: "rename cold history to notes/archive-<slug>[-p<N>].md and keep it out of MEMORY.md ## Index",
			})
		}
	}
	return issues
}

// BareIndexLinks reports every MEMORY.md `## Index` bullet containing `[[...]]`
// with an empty summary after stripping trailing metadata and leading
// `—`/`–`/`-`/`:` separators.
func BareIndexLinks(files []vault.ParsedFile) []Issue {
	var issues []Issue
	for _, file := range files {
		if !vault.IsEntryPoint(file.RelPath) {
			continue
		}
		for _, entry := range file.Entries {
			if !strings.EqualFold(strings.TrimSpace(entry.Heading), "Index") {
				continue
			}
			if !strings.Contains(entry.FactText, "[[") || !strings.Contains(entry.FactText, "]]") {
				continue
			}
			if vault.ExtractEntryIndexSummary(entry.FactText) == "" {
				issues = append(issues, Issue{
					Code:       CodeBareIndexLink,
					Severity:   SeverityWarning,
					FilePath:   file.RelPath,
					LineNumber: entry.LineNumber,
					Message:    "index link is missing a brief summary after [[target]]",
					Suggestion: "append ' — <short summary>' after the link to aid 1-hop routing",
				})
			}
		}
	}
	return issues
}

// EntryLineBloats reports every unexpired non-index active-tier business entry
// whose FactText exceeds vault.MaxRecommendedFactBytes (600 bytes). Cold
// archive files (vault.IsArchiveNotePath) are excluded.
func EntryLineBloats(files []vault.ParsedFile, now time.Time) []Issue {
	sorted := append([]vault.ParsedFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].RelPath < sorted[j].RelPath })

	var issues []Issue
	for _, file := range sorted {
		if !memoryText(file.RelPath) || vault.IsArchiveNotePath(file.RelPath) {
			continue
		}
		for _, entry := range file.Entries {
			if entry.UntilDate != "" && vault.EntryExpired(entry.UntilDate, now) {
				continue
			}
			if vault.IsEntryPoint(file.RelPath) && strings.EqualFold(entry.Heading, "Index") {
				continue
			}
			if entry.FactText == vault.ExpiredFactPlaceholder {
				continue
			}
			if n := len(entry.FactText); n > vault.MaxRecommendedFactBytes {
				issues = append(issues, Issue{
					Code:       CodeEntryLineBloat,
					Severity:   SeverityWarning,
					FilePath:   file.RelPath,
					LineNumber: entry.LineNumber,
					Message:    fmt.Sprintf("entry fact is %d bytes, above the %d byte recommended limit", n, vault.MaxRecommendedFactBytes),
					Suggestion: "distill the top-level conclusion and move multi-step commands or details into indented detail lines",
				})
			}
		}
	}
	return issues
}

func indexProjectNames(memoryFile vault.ParsedFile) []string {
	seen := map[string]bool{}
	var out []string
	for _, entry := range memoryFile.Entries {
		if !strings.EqualFold(strings.TrimSpace(entry.Heading), "Index") {
			continue
		}
		for _, meta := range entry.Metadata {
			if !strings.EqualFold(strings.TrimSpace(meta.Key), "project") {
				continue
			}
			name := strings.ToLower(strings.TrimSpace(meta.Value))
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func noteStem(rel string) (string, bool) {
	clean := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rel)), "./")
	lower := strings.ToLower(clean)
	if !strings.HasPrefix(lower, "notes/") {
		return "", false
	}
	rest := clean[len("notes/"):]
	switch {
	case strings.HasSuffix(lower, ".md"):
		return rest[:len(rest)-len(".md")], true
	case strings.HasSuffix(lower, ".markdown"):
		return rest[:len(rest)-len(".markdown")], true
	default:
		return "", false
	}
}

func matchesHotArchiveTrap(lowerStem string, knownProjects map[string]bool) (string, bool) {
	hasArchiveOrHistory := func(tail string) bool {
		return strings.Contains(tail, "archive") || strings.Contains(tail, "history")
	}
	projects := make([]string, 0, len(knownProjects))
	for proj := range knownProjects {
		projects = append(projects, proj)
	}
	sort.Slice(projects, func(i, j int) bool {
		if len(projects[i]) != len(projects[j]) {
			return len(projects[i]) > len(projects[j])
		}
		return projects[i] < projects[j]
	})
	for _, proj := range projects {
		prefix := proj + "-"
		if strings.HasPrefix(lowerStem, prefix) && hasArchiveOrHistory(lowerStem[len(prefix):]) {
			return proj, true
		}
	}
	if idx := strings.IndexByte(lowerStem, '-'); idx > 0 {
		if hasArchiveOrHistory(lowerStem[idx+1:]) {
			return "", true
		}
	}
	return "", false
}

func isArchiveHotLeakTarget(rawTarget, resolvedPath string) bool {
	if resolvedPath != "" && vault.IsArchiveNotePath(resolvedPath) {
		return true
	}
	clean := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rawTarget)), "./")
	if vault.IsArchiveNotePath(clean) {
		return true
	}
	lower := strings.ToLower(clean)
	hasExt := strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown")
	if !strings.Contains(clean, "/") {
		cand := "notes/" + clean
		if !hasExt {
			cand += ".md"
		}
		return vault.IsArchiveNotePath(cand)
	}
	if strings.HasPrefix(lower, "notes/") && !hasExt {
		return vault.IsArchiveNotePath(clean + ".md")
	}
	return false
}

func extractWikiLinkTargets(text string) []string {
	var targets []string
	rest := text
	for {
		start := strings.Index(rest, "[[")
		if start < 0 {
			break
		}
		rest = rest[start+2:]
		end := strings.Index(rest, "]]")
		if end < 0 {
			break
		}
		if target := strings.TrimSpace(rest[:end]); target != "" {
			targets = append(targets, target)
		}
		rest = rest[end+2:]
	}
	return targets
}
