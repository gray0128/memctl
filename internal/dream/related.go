package dream

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/vault"
)

// This file recalls the existing entries a prepare bundle hands to the current
// agent for checking, from docs/18-agent-memory-review-and-optimization.md
// section 4.3.2: the agent distils new memories from the session digests and
// also compares the digests' troubleshooting path and tool outcomes against
// the old entries most related to them, so a wrong or outdated fact can be
// corrected with replace_entry or delete_entry. Recall reuses the in-memory
// tokenizer and BM25 scorer of internal/vault/search.go; nothing is indexed or
// persisted.

const (
	// MaxRelatedExistingEntries bounds the entries one bundle recalls.
	MaxRelatedExistingEntries = 20
	// relatedQueryTerms bounds the frequent digest terms used as queries.
	relatedQueryTerms = 24
	// relatedProjectTermWeight weights a project name above content terms.
	relatedProjectTermWeight = 3.0
	// relatedProjectFileBonus is added to every entry of a project-associated
	// topic file, so the project's own notes are recalled first.
	relatedProjectFileBonus = 2.0
)

// RelatedExistingEntry is one unexpired baseline entry recalled for checking.
// id is the entry ID of the baseline file revision, so a replace_entry or
// delete_entry operation can target it by targetEntryId or targetRawLine.
type RelatedExistingEntry struct {
	ID           string   `json:"id"`
	FilePath     string   `json:"filePath"`
	LineNumber   int      `json:"lineNumber"`
	Heading      string   `json:"heading,omitempty"`
	FactText     string   `json:"factText"`
	DetailLines  []string `json:"detailLines,omitempty"`
	RawLine      string   `json:"rawLine"`
	AddedDate    string   `json:"addedDate,omitempty"`
	VerifiedDate string   `json:"verifiedDate,omitempty"`
	UntilDate    string   `json:"untilDate,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	Status       string   `json:"status,omitempty"`
	Anchors      []string `json:"anchors,omitempty"`
	StaleAnchors []string `json:"staleAnchors,omitempty"`
}

// relatedStopwords are frequent English function words that say nothing about
// a topic. CJK unigrams are skipped by construction; only bigrams are used.
var relatedStopwords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "this": true, "that": true,
	"from": true, "are": true, "was": true, "were": true, "you": true, "your": true,
	"have": true, "has": true, "not": true, "but": true, "can": true, "will": true,
	"all": true, "any": true, "use": true, "using": true, "into": true, "then": true,
	"than": true, "there": true, "their": true, "what": true, "when": true, "which": true,
	"should": true, "would": true, "could": true, "been": true, "also": true, "only": true,
	"just": true, "now": true, "out": true, "our": true, "its": true, "via": true,
	"failed": true, "tool": true, "true": true, "false": true, "null": true,
}

// relatedExistingEntries recalls at most MaxRelatedExistingEntries unexpired
// baseline entries related to the bundle's sessions. The queries are the
// sessions' project names and their most frequent user, assistant and tool
// outcome terms; each query is scored with the vault BM25 scorer and the
// scores are summed. Entries of a project-associated topic file get a bonus,
// and unexpired `status: hypothesis` and stale-anchor entries are listed first.
func relatedExistingEntries(base *baseline, sessions []BundleSession, now time.Time) []RelatedExistingEntry {
	return relatedExistingEntriesWithStale(base, sessions, now, nil)
}

func relatedExistingEntriesWithStale(base *baseline, sessions []BundleSession, now time.Time, staleFindings []doctor.StaleAnchorFinding) []RelatedExistingEntry {
	if base == nil {
		return nil
	}
	projects := map[string]bool{}
	for _, session := range sessions {
		if session.CwdBase != "" {
			projects[strings.ToLower(session.CwdBase)] = true
		}
	}
	terms := frequentSessionTerms(sessions, relatedQueryTerms)

	entries := recallableEntries(base, now)
	if len(entries) == 0 {
		return nil
	}
	docs := make([][]vault.SearchField, len(entries))
	dates := make([]string, len(entries))
	for index, entry := range entries {
		docs[index] = []vault.SearchField{
			{Text: entry.FilePath, Weight: vault.WeightFilePath},
			{Text: entry.Heading, Weight: vault.WeightHeading},
			{Text: entry.FactText, Weight: vault.WeightFactText},
			{Text: strings.Join(entry.DetailLines, "\n"), Weight: vault.WeightDetailLines},
		}
		dates[index] = entry.EffectiveRecencyDate()
	}
	scores := make([]float64, len(entries))
	addQuery := func(query string, weight float64) {
		for index, result := range vault.ScoreMultiFieldDocs(docs, dates, query, now) {
			if result.Matched {
				scores[index] += weight * result.Score
			}
		}
	}
	projectNames := make([]string, 0, len(projects))
	for name := range projects {
		projectNames = append(projectNames, name)
	}
	sort.Strings(projectNames)
	for _, name := range projectNames {
		addQuery(name, relatedProjectTermWeight)
	}
	for _, term := range terms {
		addQuery(term, 1.0)
	}
	var projectFiles map[string]map[string]bool
	if len(projectNames) > 0 {
		paths := make([]string, 0, len(base.files))
		for rel := range base.files {
			paths = append(paths, rel)
		}
		sort.Strings(paths)
		linkIdx := vault.NewLinkIndex(paths)
		memoryRaw := string(base.files[vault.EntryPointName].content)
		projectFiles = make(map[string]map[string]bool, len(projectNames))
		for _, name := range projectNames {
			projectFiles[name] = vault.ProjectIndexFiles(memoryRaw, name, linkIdx)
		}
	}
	for index, entry := range entries {
		for _, name := range projectNames {
			if entryInProject(entry, name, projectFiles[name]) {
				scores[index] += relatedProjectFileBonus
				break
			}
		}
	}

	staleByEntry := mapStaleAnchorsByEntry(staleFindings)
	conflictKeys := collectConflictAndDuplicateKeys(base, projectNames, projectFiles, now)

	// Priority order:
	//   tier 0: unexpired `status: hypothesis` and stale-anchor entries
	//   tier 1: CONTRADICTION_CANDIDATE and NEAR_DUPLICATE entries
	//   tier 2: regular BM25 session-term recall
	pinTier := make([]int, len(entries))
	order := make([]int, 0, len(entries))
	for index, entry := range entries {
		key := staleEntryKey(entry.FilePath, entry.LineNumber)
		isHyp := doctor.UnconfirmedHypothesis(entry, now)
		hasStale := len(staleByEntry[key]) > 0
		switch {
		case isHyp || hasStale:
			pinTier[index] = 0
		case conflictKeys[key]:
			pinTier[index] = 1
		default:
			pinTier[index] = 2
		}
		if scores[index] > 0 || pinTier[index] < 2 {
			order = append(order, index)
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if pinTier[a] != pinTier[b] {
			return pinTier[a] < pinTier[b]
		}
		if scores[a] != scores[b] {
			return scores[a] > scores[b]
		}
		if entries[a].FilePath != entries[b].FilePath {
			return entries[a].FilePath < entries[b].FilePath
		}
		return entries[a].LineNumber < entries[b].LineNumber
	})
	if len(order) > MaxRelatedExistingEntries {
		order = order[:MaxRelatedExistingEntries]
	}
	if len(order) == 0 {
		return nil
	}
	out := make([]RelatedExistingEntry, 0, len(order))
	for _, index := range order {
		entry := entries[index]
		stale := staleByEntry[staleEntryKey(entry.FilePath, entry.LineNumber)]
		var anchorsCopy []string
		if len(entry.Anchors) > 0 {
			anchorsCopy = append([]string(nil), entry.Anchors...)
		}
		out = append(out, RelatedExistingEntry{
			ID:           entry.ID,
			FilePath:     entry.FilePath,
			LineNumber:   entry.LineNumber,
			Heading:      entry.Heading,
			FactText:     entry.FactText,
			DetailLines:  entry.DetailLines,
			RawLine:      entry.RawLine,
			AddedDate:    entry.AddedDate,
			VerifiedDate: entry.VerifiedDate,
			UntilDate:    entry.UntilDate,
			Kind:         entry.Kind,
			Status:       entry.Status,
			Anchors:      anchorsCopy,
			StaleAnchors: stale,
		})
	}
	return out
}

func staleEntryKey(filePath string, lineNumber int) string {
	return fmt.Sprintf("%s\x00%d", filePath, lineNumber)
}

func collectConflictAndDuplicateKeys(base *baseline, projectNames []string, projectFiles map[string]map[string]bool, now time.Time) map[string]bool {
	if base == nil {
		return nil
	}
	paths := make([]string, 0, len(base.files))
	for rel := range base.files {
		if !markdownPath(rel) {
			continue
		}
		if len(projectNames) > 0 {
			matched := false
			for _, name := range projectNames {
				if projectFiles[name][rel] || vault.IsProjectNotePath(rel, name) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return nil
	}
	files := make([]vault.ParsedFile, 0, len(paths))
	for _, rel := range paths {
		file := base.files[rel]
		files = append(files, vault.ParseFile(rel, file.revision, file.content))
	}
	out := make(map[string]bool)
	cPairs, _ := doctor.ContradictionCandidates(files, now)
	for _, pair := range cPairs {
		out[staleEntryKey(pair.Left.FilePath, pair.Left.LineNumber)] = true
		out[staleEntryKey(pair.Right.FilePath, pair.Right.LineNumber)] = true
	}
	dupPairs, _ := doctor.NearDuplicates(files, now)
	for _, pair := range dupPairs {
		out[staleEntryKey(pair.Left.FilePath, pair.Left.LineNumber)] = true
		out[staleEntryKey(pair.Right.FilePath, pair.Right.LineNumber)] = true
	}
	return out
}

func mapStaleAnchorsByEntry(findings []doctor.StaleAnchorFinding) map[string][]string {
	if len(findings) == 0 {
		return nil
	}
	out := make(map[string][]string, len(findings))
	seen := make(map[string]map[string]bool, len(findings))
	for _, f := range findings {
		key := staleEntryKey(f.FilePath, f.LineNumber)
		if seen[key] == nil {
			seen[key] = make(map[string]bool)
		}
		if seen[key][f.Anchor] {
			continue
		}
		seen[key][f.Anchor] = true
		out[key] = append(out[key], f.Anchor)
	}
	return out
}

// hypothesisEntries lists the unexpired `status: hypothesis` entries of the
// baseline's recallable entries, the UNCONFIRMED_HYPOTHESIS candidates of a
// prepare bundle.
func hypothesisEntries(base *baseline, now time.Time) []vault.MemoryEntry {
	if base == nil {
		return nil
	}
	var out []vault.MemoryEntry
	for _, entry := range recallableEntries(base, now) {
		if doctor.UnconfirmedHypothesis(entry, now) {
			out = append(out, entry)
		}
	}
	return out
}

// recallableEntries lists the unexpired business entries of the baseline's
// Markdown files. MEMORY.md index lines are navigation, not facts, and are
// left out.
func recallableEntries(base *baseline, now time.Time) []vault.MemoryEntry {
	paths := make([]string, 0, len(base.files))
	for rel := range base.files {
		kind := vault.ClassifyKind(rel)
		if kind == vault.KindEntryPoint || kind == vault.KindMarkdown {
			paths = append(paths, rel)
		}
	}
	sort.Strings(paths)
	var entries []vault.MemoryEntry
	for _, rel := range paths {
		file := base.files[rel]
		for _, entry := range vault.ParseFile(rel, file.revision, file.content).Entries {
			if entry.UntilDate != "" && vault.EntryExpired(entry.UntilDate, now) {
				continue
			}
			if rel == vault.EntryPointName && strings.EqualFold(entry.Heading, "Index") {
				continue
			}
			if strings.TrimSpace(entry.FactText) == "" {
				continue
			}
			entries = append(entries, entry)
		}
	}
	return entries
}

// entryInProject reports whether an entry belongs to a project-associated
// topic file (via MEMORY.md ## Index [project: <name>] mapping or
// notes/<project>.md / notes/<project>-*.md) or carries a `project: <name>`
// metadata field. name is lower case.
func entryInProject(entry vault.MemoryEntry, name string, indexFiles map[string]bool) bool {
	if name == "" {
		return false
	}
	if indexFiles[entry.FilePath] || vault.IsProjectNotePath(entry.FilePath, name) {
		return true
	}
	for _, meta := range entry.Metadata {
		if strings.EqualFold(strings.TrimSpace(meta.Key), "project") && strings.EqualFold(strings.TrimSpace(meta.Value), name) {
			return true
		}
	}
	return false
}

// frequentSessionTerms returns the limit highest-weighted informative tokens
// across sessions. Each session normalizes its own log-TF vector with L2 norm
// before pooling so a single verbose multi-turn session cannot drown a brief
// correction session, and turn.Tools tokens are included alongside user,
// assistant and toolOutcomes. Ties are broken by the token itself.
func frequentSessionTerms(sessions []BundleSession, limit int) []string {
	if len(sessions) == 0 || limit <= 0 {
		return nil
	}
	pooled := map[string]float64{}
	for _, session := range sessions {
		counts := map[string]int{}
		addText := func(text string) {
			if text == "" {
				return
			}
			freqs, _ := vault.TokenFreqs(text)
			for token, count := range freqs {
				if informativeTerm(token) {
					counts[token] += count
				}
			}
		}
		for _, turn := range session.Turns {
			addText(turn.User)
			addText(turn.Assistant)
			for _, tool := range turn.Tools {
				addText(tool)
			}
			for _, outcome := range turn.ToolOutcomes {
				addText(outcome)
			}
		}
		if len(counts) == 0 {
			continue
		}
		tokens := make([]string, 0, len(counts))
		for token := range counts {
			tokens = append(tokens, token)
		}
		sort.Strings(tokens)
		logTF := make(map[string]float64, len(tokens))
		normSq := 0.0
		for _, token := range tokens {
			tf := 1.0 + math.Log(float64(counts[token]))
			logTF[token] = tf
			normSq += tf * tf
		}
		norm := math.Sqrt(normSq)
		if norm == 0 {
			continue
		}
		for _, token := range tokens {
			pooled[token] += logTF[token] / norm
		}
	}
	terms := make([]string, 0, len(pooled))
	for token := range pooled {
		terms = append(terms, token)
	}
	sort.Slice(terms, func(i, j int) bool {
		if pooled[terms[i]] != pooled[terms[j]] {
			return pooled[terms[i]] > pooled[terms[j]]
		}
		return terms[i] < terms[j]
	})
	if len(terms) > limit {
		terms = terms[:limit]
	}
	return terms
}

// informativeTerm filters one token produced by vault.Tokenize.
func informativeTerm(token string) bool {
	first, _ := utf8.DecodeRuneInString(token)
	if first >= 0x80 && !unicode.IsLetter(first) && !unicode.IsNumber(first) {
		return false
	}
	if first >= 0x80 {
		// CJK tokens are unigrams or adjacent bigrams; a single character
		// is too ambiguous to recall a topic.
		return utf8.RuneCountInString(token) >= 2
	}
	if len(token) < 3 || relatedStopwords[token] {
		return false
	}
	for _, char := range token {
		if !unicode.IsDigit(char) {
			return true
		}
	}
	return false
}
