package dream

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/vault"
)

// staticFinding is one deterministic candidate computed from the baseline. It
// is what makes the run "static rules identify candidates first, the model
// organizes second" rather than an unbounded agent loop.
type staticFinding struct {
	Code     string   `json:"code"`
	Path     string   `json:"path,omitempty"`
	Line     int      `json:"line,omitempty"`
	Message  string   `json:"message"`
	Subjects []string `json:"subjects,omitempty"`
}

// fileSet is an in-memory memory tree used by static diagnosis.
type fileSet struct {
	files map[string][]byte
}

func (f *fileSet) sortedPaths() []string {
	paths := make([]string, 0, len(f.files))
	for path := range f.files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

// problemSet collects every link problem of one file set as stable keys.
func problemSet(f *fileSet) map[string]bool {
	problems := map[string]bool{}
	index := vault.NewLinkIndex(f.sortedPaths())
	for _, path := range f.sortedPaths() {
		parsed := vault.ParseFile(path, "", f.files[path])
		_, diagnostics := parsed.ResolveLinks(index)
		for _, diagnostic := range diagnostics {
			problems[linkProblemKey(diagnostic)] = true
		}
	}
	return problems
}

func linkProblemKey(diagnostic vault.LinkDiagnostic) string {
	return fmt.Sprintf("%s|%s|%d|%s", diagnostic.Code, diagnostic.SourceFile, diagnostic.LineNumber, diagnostic.RawTarget)
}

// staticFindings computes the deterministic candidates: bloat, orphans,
// dangling links, missing metadata, expired `until` values, duplicates, and
// the review hints of docs/18 section 4.4 (unconfirmed hypotheses, topic bloat
// and near duplicates).
func staticFindings(files *fileSet, now time.Time) []staticFinding {
	findings, _ := staticFindingsWithWorkspaceConfig(context.Background(), "", files, now, doctor.StaleCodeAnchorOptions{})
	return findings
}

func staticFindingsWithWorkspace(ctx context.Context, workspaceRoot string, files *fileSet, now time.Time) ([]staticFinding, []doctor.StaleAnchorFinding) {
	return staticFindingsWithWorkspaceConfig(ctx, workspaceRoot, files, now, doctor.StaleCodeAnchorOptions{})
}

func staticFindingsWithWorkspaceConfig(ctx context.Context, workspaceRoot string, files *fileSet, now time.Time, anchorOpts doctor.StaleCodeAnchorOptions) ([]staticFinding, []doctor.StaleAnchorFinding) {
	var findings []staticFinding
	paths := files.sortedPaths()
	index := vault.NewLinkIndex(paths)
	parsed := make(map[string]*vault.ParsedFile, len(paths))
	for _, path := range paths {
		value := vault.ParseFile(path, "", files.files[path])
		parsed[path] = &value
	}

	entry := parsed[vault.EntryPointName]
	if entry != nil {
		if len(entry.Lines) > EntryBloatLines {
			findings = append(findings, staticFinding{
				Code:    "ENTRY_BLOAT",
				Path:    vault.EntryPointName,
				Message: "MEMORY.md has more lines than the index threshold; group topics into linked files",
			})
		}
	}

	reachable := reachablePaths(parsed, index)
	for _, path := range paths {
		if path == vault.EntryPointName {
			continue
		}
		if !reachable[path] {
			findings = append(findings, staticFinding{
				Code:    "ORPHAN_FILE",
				Path:    path,
				Message: "the file is not reachable from MEMORY.md",
			})
		}
	}

	today := now.UTC().Format("2006-01-02")
	seen := map[string][]string{}
	for _, path := range paths {
		_, diagnostics := parsed[path].ResolveLinks(index)
		for _, diagnostic := range diagnostics {
			findings = append(findings, staticFinding{
				Code:    string(diagnostic.Code),
				Path:    path,
				Line:    diagnostic.LineNumber,
				Message: diagnostic.RawTarget,
			})
		}
		for _, entry := range parsed[path].Entries {
			if !hasMetadata(entry, "source") || !hasMetadata(entry, "added") {
				findings = append(findings, staticFinding{
					Code:    "MISSING_RECOMMENDED_METADATA",
					Path:    path,
					Line:    entry.LineNumber,
					Message: "the entry has no source or added metadata",
				})
			}
			if until, ok := metadataValue(entry, "until"); ok && until < today {
				message := "until " + until + " has passed"
				// Deletion is a separate explicit action that only becomes
				// allowed after the 30-day hidden period. Naming the class keeps
				// the model from deleting a freshly expired entry. See
				// docs/10-memory-lifecycle.md section 3.3.
				if vault.DeletionDue(until, now) {
					message += "; the hidden period is over, deleting it is allowed"
				} else {
					message += "; still inside the hidden period, keep it"
				}
				findings = append(findings, staticFinding{
					Code:    "EXPIRED_ENTRY",
					Path:    path,
					Line:    entry.LineNumber,
					Message: message,
				})
			}
			if key := normalizeFact(entry.FactText); key != "" {
				seen[key] = append(seen[key], path)
			}
		}
	}
	for key, locations := range seen {
		if len(locations) < 2 {
			continue
		}
		unique := uniqueStrings(locations)
		if len(unique) < 2 {
			continue
		}
		findings = append(findings, staticFinding{
			Code:     "DUPLICATE_ENTRY",
			Message:  "the same normalized fact appears in several files",
			Subjects: unique,
		})
		_ = key
	}
	revFindings, staleAnchors := reviewFindingsWithWorkspaceConfig(ctx, workspaceRoot, parsed, paths, now, anchorOpts)
	findings = append(findings, revFindings...)
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].Code != findings[j].Code {
			return findings[i].Code < findings[j].Code
		}
		if findings[i].Path != findings[j].Path {
			return findings[i].Path < findings[j].Path
		}
		return findings[i].Line < findings[j].Line
	})
	return findings, staleAnchors
}

// EntryBloatLines is the documented MEMORY.md line threshold.
const EntryBloatLines = 100

// reviewFindings adds the docs/18 section 4.4 review candidates with the
// doctor's own predicates, so `doctor` and Dreaming report the same
// UNCONFIRMED_HYPOTHESIS, STALE_HYPOTHESIS, TOPIC_BLOAT, NEAR_DUPLICATE,
// CONTRADICTION_CANDIDATE and STALE_CODE_ANCHOR set.
func reviewFindings(parsed map[string]*vault.ParsedFile, paths []string, now time.Time) []staticFinding {
	findings, _ := reviewFindingsWithWorkspaceConfig(context.Background(), "", parsed, paths, now, doctor.StaleCodeAnchorOptions{})
	return findings
}

func reviewFindingsWithWorkspace(ctx context.Context, workspaceRoot string, parsed map[string]*vault.ParsedFile, paths []string, now time.Time) ([]staticFinding, []doctor.StaleAnchorFinding) {
	return reviewFindingsWithWorkspaceConfig(ctx, workspaceRoot, parsed, paths, now, doctor.StaleCodeAnchorOptions{})
}

func reviewFindingsWithWorkspaceConfig(ctx context.Context, workspaceRoot string, parsed map[string]*vault.ParsedFile, paths []string, now time.Time, anchorOpts doctor.StaleCodeAnchorOptions) ([]staticFinding, []doctor.StaleAnchorFinding) {
	var findings []staticFinding
	files := make([]vault.ParsedFile, 0, len(paths))
	for _, path := range paths {
		file := parsed[path]
		files = append(files, *file)
		if doctor.TopicBloat(path, len(file.Lines), len(file.Raw())) {
			findings = append(findings, staticFinding{
				Code: doctor.CodeTopicBloat,
				Path: path,
				Message: fmt.Sprintf("the topic file has %d lines and %d bytes, above the %d line or %d byte hint; condense or split it",
					len(file.Lines), len(file.Raw()), doctor.MaxTopicLines, doctor.MaxTopicBytes),
			})
		}
		kind := vault.ClassifyKind(path)
		if kind != vault.KindEntryPoint && kind != vault.KindMarkdown {
			continue
		}
		for _, entry := range file.Entries {
			if doctor.StaleHypothesis(entry, now, doctor.DefaultHypothesisStaleDays) {
				findings = append(findings, staticFinding{
					Code:    doctor.CodeStaleHypothesis,
					Path:    path,
					Line:    entry.LineNumber,
					Message: fmt.Sprintf("the hypothesis has remained unverified for more than %d days (since %s); verify it against session evidence or remove it", doctor.DefaultHypothesisStaleDays, entry.EffectiveRecencyDate()),
				})
			} else if doctor.UnconfirmedHypothesis(entry, now) {
				findings = append(findings, staticFinding{
					Code:    doctor.CodeUnconfirmedHypothesis,
					Path:    path,
					Line:    entry.LineNumber,
					Message: "the entry is marked status: hypothesis; verify it against session evidence, then mark it verified or remove it",
				})
			}
		}
	}
	pairs, total := doctor.NearDuplicates(files, now)
	for _, pair := range pairs {
		findings = append(findings, staticFinding{
			Code: doctor.CodeNearDuplicate,
			Path: pair.Left.FilePath,
			Line: pair.Left.LineNumber,
			Message: fmt.Sprintf("the entry is a near duplicate of %s:%d (token Jaccard %.2f); merge them, keeping the newer fact",
				pair.Right.FilePath, pair.Right.LineNumber, pair.Similarity),
			Subjects: []string{
				fmt.Sprintf("%s:%d", pair.Left.FilePath, pair.Left.LineNumber),
				fmt.Sprintf("%s:%d", pair.Right.FilePath, pair.Right.LineNumber),
			},
		})
	}
	if total > len(pairs) {
		findings = append(findings, staticFinding{
			Code:    doctor.CodeNearDuplicate,
			Message: fmt.Sprintf("%d more near-duplicate pairs are not listed (limit %d)", total-len(pairs), doctor.MaxNearDuplicatePairs),
		})
	}
	cPairs, cTotal := doctor.ContradictionCandidates(files, now)
	for _, pair := range cPairs {
		findings = append(findings, staticFinding{
			Code: doctor.CodeContradictionCandidate,
			Path: pair.Left.FilePath,
			Line: pair.Left.LineNumber,
			Message: fmt.Sprintf("possible contradiction with %s:%d on %s (%s); compare both entries and resolve the conflict",
				pair.Right.FilePath, pair.Right.LineNumber, strings.Join(pair.Identifiers, ", "), pair.Reason),
			Subjects: []string{
				fmt.Sprintf("%s:%d", pair.Left.FilePath, pair.Left.LineNumber),
				fmt.Sprintf("%s:%d", pair.Right.FilePath, pair.Right.LineNumber),
			},
		})
	}
	if cTotal > len(cPairs) {
		findings = append(findings, staticFinding{
			Code:    doctor.CodeContradictionCandidate,
			Message: fmt.Sprintf("%d more contradiction candidates are not listed (limit %d)", cTotal-len(cPairs), doctor.MaxContradictionPairs),
		})
	}
	for _, iss := range doctor.ColdArchiveHotLeaks(files) {
		findings = append(findings, staticFinding{
			Code:    iss.Code,
			Path:    iss.FilePath,
			Line:    iss.LineNumber,
			Message: iss.Message,
		})
	}
	for _, iss := range doctor.BareIndexLinks(files) {
		findings = append(findings, staticFinding{
			Code:    iss.Code,
			Path:    iss.FilePath,
			Line:    iss.LineNumber,
			Message: iss.Message,
		})
	}
	for _, iss := range doctor.EntryLineBloats(files, now) {
		findings = append(findings, staticFinding{
			Code:    iss.Code,
			Path:    iss.FilePath,
			Line:    iss.LineNumber,
			Message: iss.Message,
		})
	}
	var staleAnchors []doctor.StaleAnchorFinding
	if strings.TrimSpace(workspaceRoot) != "" || len(anchorOpts.ExtraWorkspaceRoots) > 0 {
		staleAnchors = doctor.StaleCodeAnchorsWithConfig(ctx, workspaceRoot, files, now, anchorOpts)
		for _, sa := range staleAnchors {
			if sa.Resolved {
				findings = append(findings, staticFinding{
					Code:    doctor.CodeResolvedConditionAnchor,
					Path:    sa.FilePath,
					Line:    sa.LineNumber,
					Message: fmt.Sprintf("condition anchor %q is resolved (%s); remove or update this temporary conditional entry", sa.Anchor, sa.Reason),
				})
				continue
			}
			findings = append(findings, staticFinding{
				Code:    doctor.CodeStaleCodeAnchor,
				Path:    sa.FilePath,
				Line:    sa.LineNumber,
				Message: fmt.Sprintf("code anchor %q is stale (%s); inspect the workspace and update or verify the entry", sa.Anchor, sa.Reason),
			})
		}
	}
	return findings, staleAnchors
}

// reachablePaths walks MEMORY.md links transitively over already-parsed files.
func reachablePaths(parsed map[string]*vault.ParsedFile, index *vault.LinkIndex) map[string]bool {
	reachable := map[string]bool{vault.EntryPointName: true}
	queue := []string{vault.EntryPointName}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, link := range parsed[current].Links {
			resolution := index.Resolve(link.RawTarget)
			if resolution.ResolvedPath == "" || reachable[resolution.ResolvedPath] {
				continue
			}
			if _, ok := parsed[resolution.ResolvedPath]; !ok {
				continue
			}
			reachable[resolution.ResolvedPath] = true
			queue = append(queue, resolution.ResolvedPath)
		}
	}
	return reachable
}

func hasMetadata(entry vault.MemoryEntry, key string) bool {
	_, ok := metadataValue(entry, key)
	return ok
}

func metadataValue(entry vault.MemoryEntry, key string) (string, bool) {
	for _, field := range entry.Metadata {
		if strings.EqualFold(field.Key, key) {
			return strings.TrimSpace(field.Value), true
		}
	}
	return "", false
}

// normalizeFact canonicalizes a fact for duplicate detection: case-folded,
// with whitespace and punctuation removed.
func normalizeFact(fact string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(fact) {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r > 127:
			if !strings.ContainsRune("，。、；：！？（）【】《》“”‘’—…", r) {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	var result []string
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}
