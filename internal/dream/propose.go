package dream

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/vault"
)

// This file implements the Go-side provenance guard and deterministic assembly
// of docs/12-session-corpus-dreaming.md section 2.3 steps 2-4. The current agent
// contributes facts and integer session indices only; every `[source: ...; added:
// ...]` suffix is built here from the authoritative digests, and the resulting
// line must already appear verbatim in the file content the agent submitted.
// A violation is refused before the proposal is persisted, so a rejected input
// never leaves a reviewable artifact behind.

// ProposeLocal validates one DreamProposeInput against the current local
// baseline, persists a ready `local-agent` proposal and returns it. It never
// writes the main repository and never calls a model.
func (s *Service) ProposeLocal(ctx context.Context, input DreamProposeInput) (ProposeResult, error) {
	if err := validateProposeShape(input); err != nil {
		return ProposeResult{}, err
	}
	base, head, revision, err := s.fixLocalBaseline(ctx)
	if err != nil {
		return ProposeResult{}, err
	}
	if input.BaseHead != "" && input.BaseHead != head {
		return ProposeResult{}, memerr.New(memerr.RevisionMismatch,
			"the repository HEAD moved since prepare returned baseHead; run `memctl dream --prepare` again")
	}
	if input.BaseRevision != "" && input.BaseRevision != revision {
		return ProposeResult{}, memerr.New(memerr.RevisionMismatch,
			"the repository revision moved since prepare; run `memctl dream --prepare` again")
	}

	// Session indices are resolved against the prepare snapshot, not against a
	// freshly derived list: an index is only meaningful for the exact list the
	// agent saw. A missing snapshot is the documented "prepare first" error.
	snapshot, err := s.loadPrepare(input.BundleID)
	if err != nil {
		return ProposeResult{}, err
	}
	if snapshot.BaseHead != "" && snapshot.BaseHead != head {
		return ProposeResult{}, memerr.New(memerr.RevisionMismatch,
			"the prepare bundle baseHead %s does not match current HEAD %s; run `memctl dream --prepare` again",
			snapshot.BaseHead, head)
	}
	if input.BaseHead != "" && snapshot.BaseHead != "" && input.BaseHead != snapshot.BaseHead {
		return ProposeResult{}, memerr.New(memerr.RevisionMismatch,
			"input baseHead %s does not match prepare bundle baseHead %s; run `memctl dream --prepare` again",
			input.BaseHead, snapshot.BaseHead)
	}
	if snapshot.BaseRevision != "" && snapshot.BaseRevision != revision {
		return ProposeResult{}, memerr.New(memerr.RevisionMismatch,
			"the prepare bundle baseRevision does not match the current repository revision; run `memctl dream --prepare` again")
	}
	if err := validateSessionIndices(input, len(snapshot.Sessions)); err != nil {
		return ProposeResult{}, err
	}

	// Two input channels build the same target tree, plus a review-only path
	// when the agent explicitly confirms sessions held no durable new memories.
	// operations[] is assembled entirely by memctl; files[] plus newMemories[]
	// is checked against the lines memctl assembles. Every guard below applies
	// to both editing channels.
	reviewOnly := isReviewOnlyProposal(input)
	var accepted, cited []acceptedCandidate
	var warnings, changeWarnings, allowedEvents, allowedEventRemovals []string
	var changes []Change
	var diff string
	var targets map[string]workFile
	if reviewOnly {
		changes = []Change{}
	} else {
		var autoLinkedBare map[string]bool
		if len(input.Operations) > 0 {
			targets, accepted, cited, warnings, allowedEvents, autoLinkedBare, err = s.assembleOperations(input.Operations, snapshot, base)
			if err != nil {
				return ProposeResult{}, err
			}
		} else {
			accepted, warnings, err = s.acceptCandidates(input, snapshot, base)
			if err != nil {
				return ProposeResult{}, err
			}
			targets, err = assembleTargets(base, input.Files)
			if err != nil {
				return ProposeResult{}, err
			}
			cited = accepted
		}
		if err := s.verifyAssembled(base, accepted, targets); err != nil {
			return ProposeResult{}, err
		}
		if len(input.Operations) == 0 {
			lenWarnings, err := verifyFileFactLengths(base, accepted, targets)
			if err != nil {
				return ProposeResult{}, err
			}
			warnings = append(warnings, lenWarnings...)
		}
		// The remaining lifecycle guards of docs/12 section 2.3 step 3 reuse the
		// code the Actions worker applies: a target under a directory that does not
		// exist is refused while it is still a proposal, an expired entry still
		// inside its 30-day hidden period is never deleted, and a newly introduced
		// dangling link, ambiguous link or orphan file is refused instead of
		// becoming a warning.
		if err := verifyParentDirs(base, targets); err != nil {
			return ProposeResult{}, err
		}
		if err := verifyDeleteWindow(base, targets, s.timeNow()); err != nil {
			return ProposeResult{}, err
		}
		allowedEventRemovals, err = verifyEventsKept(base, targets, allowedEvents)
		if err != nil {
			return ProposeResult{}, err
		}
		if err := verifyTargetLinks(base, targets); err != nil {
			return ProposeResult{}, err
		}
		if err := verifyHygieneDeltas(base, targets, autoLinkedBare); err != nil {
			return ProposeResult{}, err
		}
		changes, diff, changeWarnings, err = buildChanges(base, targets)
		if err != nil {
			return ProposeResult{}, err
		}
		if len(changes) == 0 {
			return ProposeResult{}, memerr.New(memerr.InvalidArgument,
				"the proposal changes no file; submit the assembled entries in files[] or as operations[]")
		}
		warnings = append(warnings, changeWarnings...)
		// The entry file is injected into every session, so a proposal that leaves
		// it above the documented hint threshold carries that hint as a warning. It
		// never blocks generation. See docs/12-session-corpus-dreaming.md section
		// 2.3 step 3.
		if entry, ok := targets[vault.EntryPointName]; ok && len(vault.ParseFile(vault.EntryPointName, "", entry.content).Lines) > EntryBloatLines {
			warnings = append(warnings, fmt.Sprintf(
				"%s has more than %d lines; group topics into linked files", vault.EntryPointName, EntryBloatLines))
		}
	}
	warnings = append(warnings, input.Warnings...)
	consumable := s.consumableDigests(snapshot, cited, input.ReviewedSessionIndices)
	if reviewOnly && len(consumable) == 0 {
		return ProposeResult{}, memerr.New(memerr.InvalidArgument,
			"reviewedSessionIndices did not match any prepared session digest")
	}

	id, err := newID("dp")
	if err != nil {
		return ProposeResult{}, err
	}
	var planned map[string]plannedFile
	if len(changes) > 0 {
		planned = plannedFiles(base, targets, changes)
	}
	value := record{
		Proposal: Proposal{
			ProposalID:           id,
			RepoID:               s.Source.RepoID,
			BaseRevision:         revision,
			BaseHead:             head,
			Runner:               RunnerLocal,
			Status:               StatusReady,
			PatchHash:            proposalPatchHashWithEvents(changes, consumable, allowedEventRemovals),
			Diff:                 diff,
			Changes:              changes,
			SessionsScanned:      len(snapshot.Sessions),
			NewMemoriesExtracted: len(accepted),
			Warnings:             warnings,
			CreatedAt:            s.now(),
		},
		Planned:              planned,
		CorpusDigests:        consumable,
		AllowedEventRemovals: allowedEventRemovals,
	}
	if err := s.store.Save(value); err != nil {
		return ProposeResult{}, err
	}
	return ProposeResult{
		ProposalID:           id,
		Status:               StatusReady,
		Runner:               RunnerLocal,
		PatchHash:            value.PatchHash,
		SessionsScanned:      value.SessionsScanned,
		NewMemoriesExtracted: value.NewMemoriesExtracted,
		Changes:              changes,
		Diff:                 diff,
		Warnings:             warnings,
	}, nil
}

func isReviewOnlyProposal(input DreamProposeInput) bool {
	return len(input.Operations) == 0 && len(input.Files) == 0 && len(input.NewMemories) == 0 && len(input.ReviewedSessionIndices) > 0
}

// validateProposeShape enforces the documented per-input limits before any
// repository access.
func validateProposeShape(input DreamProposeInput) error {
	if len(input.Operations) > 0 {
		return validateOperationsShape(input)
	}
	if len(input.NewMemories) > MaxExtractedCandidates {
		return memerr.New(memerr.LimitExceeded,
			"the proposal extracts %d candidates; at most %d are accepted per proposal",
			len(input.NewMemories), MaxExtractedCandidates)
	}
	if isReviewOnlyProposal(input) {
		return nil
	}
	if len(input.Files) == 0 {
		return memerr.New(memerr.InvalidArgument, "files[], operations[] or reviewedSessionIndices is required: one of them is the source of proposal content")
	}
	for _, file := range input.Files {
		if _, err := vault.ValidateRelPath(file.Path); err != nil {
			return err
		}
		switch file.Action {
		case ChangeCreate, ChangeUpdate, ChangeDelete:
		default:
			return memerr.New(memerr.InvalidArgument,
				"file %q uses the unsupported action %q; use create, update or delete", file.Path, file.Action)
		}
	}
	for index, candidate := range input.NewMemories {
		if len(candidate.SessionIndices) == 0 {
			return memerr.New(memerr.InvalidArgument,
				"newMemories[%d] has no sessionIndices; every new memory must cite at least one session", index)
		}
	}
	return nil
}

// validateSessionIndices rejects an out-of-range index before any candidate is
// assembled.
func validateSessionIndices(input DreamProposeInput, count int) error {
	for index, candidate := range input.NewMemories {
		for _, value := range candidate.SessionIndices {
			if value < 0 || value >= count {
				return memerr.New(memerr.InvalidArgument,
					"newMemories[%d].sessionIndices contains %d, but the prepare bundle has %d session(s) indexed 0..%d",
					index, value, count, count-1)
			}
		}
	}
	for index, op := range input.Operations {
		for _, value := range op.SessionIndices {
			if value < 0 || value >= count {
				return memerr.New(memerr.InvalidArgument,
					"operations[%d].sessionIndices contains %d, but the prepare bundle has %d session(s) indexed 0..%d",
					index, value, count, count-1)
			}
		}
	}
	for index, value := range input.ReviewedSessionIndices {
		if value < 0 || value >= count {
			return memerr.New(memerr.InvalidArgument,
				"reviewedSessionIndices[%d] contains %d, but the prepare bundle has %d session(s) indexed 0..%d",
				index, value, count, count-1)
		}
	}
	return nil
}

// acceptedCandidate is one candidate that passed the provenance guard.
type acceptedCandidate struct {
	line       string
	path       string
	sessionIDs []string
}

// acceptCandidates applies the per-candidate guards: single-line fact, no
// hand-written metadata suffix, redaction and suspicious-instruction screening,
// a valid `until` not older than the cited sessions, and duplicate suppression.
// A duplicate of an existing normalized fact is skipped, not refused, and is
// exempt from the files[] comparison by construction.
func (s *Service) acceptCandidates(input DreamProposeInput, snapshot prepareSnapshot, base *baseline) ([]acceptedCandidate, []string, error) {
	known := knownFacts(base)
	var accepted []acceptedCandidate
	var warnings []string
	seen := map[string]bool{}
	for index, candidate := range input.NewMemories {
		if strings.ContainsAny(candidate.Fact, "\r\n") {
			return nil, nil, memerr.New(memerr.InvalidArgument,
				"newMemories[%d].fact must be one line without a newline", index)
		}
		fact := strings.TrimSpace(candidate.Fact)
		if fact == "" {
			return nil, nil, memerr.New(memerr.InvalidArgument,
				"newMemories[%d].fact is empty", index)
		}
		if strings.Contains(fact, "[source:") || strings.Contains(fact, "[added:") {
			return nil, nil, memerr.New(memerr.InvalidArgument,
				"newMemories[%d].fact must not carry source or added metadata; memctl assembles it from sessionIndices", index)
		}
		cleaned := corpus.Clean(fact)
		if corpus.Suspicious(s.suspiciousMatcher(), fact, cleaned) {
			return nil, nil, memerr.New(memerr.InvalidArgument,
				"newMemories[%d].fact carries a suspicious instruction pattern and is refused", index)
		}
		redacted := corpus.Redact(cleaned)
		if redacted != fact {
			warnings = append(warnings,
				fmt.Sprintf("newMemories[%d].fact contained credentials or injected blocks and was redacted", index))
		}

		latest := ""
		var tags, sessionIDs []string
		seenIndex := map[int]bool{}
		for _, value := range candidate.SessionIndices {
			if seenIndex[value] {
				continue
			}
			seenIndex[value] = true
			session, ok := sessionByIndex(snapshot.Sessions, value)
			if !ok {
				return nil, nil, memerr.New(memerr.InvalidArgument,
					"newMemories[%d].sessionIndices references %d, which the prepare bundle does not contain", index, value)
			}
			tags = append(tags, session.SourceTag)
			sessionIDs = append(sessionIDs, session.SessionID)
			if session.Date > latest {
				latest = session.Date
			}
		}
		if strings.EqualFold(strings.TrimSpace(candidate.Kind), "time_limited") {
			if candidate.Until == "" {
				return nil, nil, memerr.New(memerr.InvalidArgument,
					"newMemories[%d] is time_limited but has no until date", index)
			}
			if _, err := time.Parse(vault.DateLayout, candidate.Until); err != nil {
				return nil, nil, memerr.New(memerr.InvalidArgument,
					"newMemories[%d].until %q is not a YYYY-MM-DD date", index, candidate.Until)
			}
			if latest != "" && candidate.Until < latest {
				return nil, nil, memerr.New(memerr.InvalidArgument,
					"newMemories[%d].until %s is earlier than the cited sessions' date %s", index, candidate.Until, latest)
			}
		}

		if err := vault.CheckRelativeTime(redacted, candidate.Until); err != nil {
			if contractErr, ok := memerr.As(err); ok {
				return nil, nil, memerr.New(contractErr.Code, "newMemories[%d]: %s", index, contractErr.Message)
			}
			return nil, nil, err
		}
		lengthKind := ""
		if strings.EqualFold(strings.TrimSpace(candidate.Kind), vault.KindEvent) {
			lengthKind = vault.KindEvent
		}
		if warn, err := vault.CheckFactLength(redacted, lengthKind); err != nil {
			if contractErr, ok := memerr.As(err); ok {
				return nil, nil, memerr.New(contractErr.Code, "newMemories[%d]: %s", index, contractErr.Message)
			}
			return nil, nil, err
		} else if warn != "" {
			warnings = append(warnings, fmt.Sprintf("newMemories[%d]: %s", index, warn))
		}

		key := normalizeFact(redacted)
		if key != "" && (known[key] || seen[key]) {
			continue
		}
		seen[key] = true

		line := "- " + redacted + " [source: " + strings.Join(tags, "; source: ") + "; added: " + latest
		if strings.EqualFold(strings.TrimSpace(candidate.Kind), "time_limited") {
			line += "; until: " + candidate.Until
		}
		line += "]"
		accepted = append(accepted, acceptedCandidate{line: line, path: candidate.TargetPath, sessionIDs: sessionIDs})
	}
	return accepted, warnings, nil
}

// verifyDeleteWindow refuses a proposal that removes an expired time-limited
// entry before its 30-day hidden period ends. This is the same rule the apply
// path enforces, checked earlier so the current agent can correct the proposal in
// the same turn instead of after review. A changed or deleted file is compared
// line by line: an entry that is merely edited keeps its line and is not a
// deletion.
func verifyDeleteWindow(base *baseline, targets map[string]workFile, now time.Time) error {
	var deferred []string
	paths := make([]string, 0, len(base.files))
	for rel := range base.files {
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	for _, rel := range paths {
		before := vault.ParseFile(rel, base.files[rel].revision, base.files[rel].content)
		if len(before.Entries) == 0 {
			continue
		}
		kept := map[string]bool{}
		if after, ok := targets[rel]; ok {
			for _, entry := range vault.ParseFile(rel, "", after.content).Entries {
				kept[entry.RawLine] = true
			}
		}
		for _, entry := range before.Entries {
			if kept[entry.RawLine] || entry.UntilDate == "" {
				continue
			}
			if vault.EntryExpired(entry.UntilDate, now) && !vault.DeletionDue(entry.UntilDate, now) {
				deferred = append(deferred, rel+": "+vault.DeletionBlockedReason(entry.UntilDate, now))
			}
		}
	}
	if len(deferred) == 0 {
		return nil
	}
	return memerr.New(memerr.DeletionDeferred,
		"the proposal removes an expired entry before its hidden period ends (%s); keep it until the named date",
		joinLimited(deferred, 3))
}

// verifyEventsKept refuses a proposal that deletes an entry marked `kind:
// event` or rewrites its fact text or `added` date. Moving the event unchanged
// to another file of the proposal is allowed. A proposal has no force flag:
// an event is only removed by a deliberate `memctl write
// --force-delete-event`. See docs/18-agent-memory-review-and-optimization.md
// section 4.4.2.
func verifyEventsKept(base *baseline, targets map[string]workFile, allowedCandidates []string) ([]string, error) {
	before := map[string][]byte{}
	after := map[string][]byte{}
	for rel, file := range base.files {
		if markdownPath(rel) {
			before[rel] = file.content
		}
	}
	for rel, file := range targets {
		if markdownPath(rel) {
			after[rel] = file.content
		}
	}
	removed := vault.EventRemovals(before, after)
	if len(removed) == 0 {
		return nil, nil
	}
	remaining := make(map[string]int, len(allowedCandidates))
	for _, sig := range allowedCandidates {
		remaining[sig]++
	}
	var actualAllowed, disallowed []string
	for _, sig := range removed {
		if remaining[sig] > 0 {
			remaining[sig]--
			actualAllowed = append(actualAllowed, sig)
			continue
		}
		disallowed = append(disallowed, sig)
	}
	if len(disallowed) > 0 {
		noun := "entries"
		if len(disallowed) == 1 {
			noun = "entry"
		}
		return nil, memerr.New(memerr.EventProtected,
			"the proposal deletes or rewrites %d kind: event %s (%s); events are append-only: keep the fact and added date unchanged or move the entry to another file, and record the change as a new entry",
			len(disallowed), noun, joinLimited(disallowed, 3))
	}
	sort.Strings(actualAllowed)
	return actualAllowed, nil
}

// markdownPath reports whether rel is a Markdown memory file, the files whose
// entries the lifecycle guards inspect.
func markdownPath(rel string) bool {
	kind := vault.ClassifyKind(rel)
	return kind == vault.KindEntryPoint || kind == vault.KindMarkdown
}

// verifyParentDirs refuses a proposal that creates or updates a file under a
// directory the baseline does not contain. memctl never creates directory
// structure while holding the repository lock, so such a proposal would pass
// review and only fail inside the apply transaction with NOT_FOUND. The check
// compares against the fixed baseline, which is the same tree the apply
// revalidates. See docs/01-architecture-and-modules.md section 3.2.
func verifyParentDirs(base *baseline, targets map[string]workFile) error {
	var missing []string
	paths := make([]string, 0, len(targets))
	for rel := range targets {
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	for _, rel := range paths {
		if _, existed := base.files[rel]; existed {
			continue
		}
		parent := path.Dir(rel)
		if parent == "." || base.dirs[parent] {
			continue
		}
		missing = append(missing, rel+" (needs "+parent+"/)")
	}
	if len(missing) == 0 {
		return nil
	}
	return memerr.New(memerr.NotFound,
		"%d target file(s) sit under a directory that does not exist: %s; memctl does not create directories, so create the directory first",
		len(missing), joinLimited(missing, 3))
}

// verifyTargetLinks refuses a proposal that introduces a link problem or an
// orphan file the baseline did not have. A problem the repository already had is
// not this proposal's job to fix and never blocks it. Orphans are checked here
// too because docs/12 section 2.3 step 3 names both: a topic file that is not
// reachable from MEMORY.md would be invisible to every read surface.
func verifyTargetLinks(base *baseline, targets map[string]workFile) error {
	before := baselineTree(base)
	after := targetTree(targets)
	known := problemSet(&fileSet{files: before})
	current := problemSet(&fileSet{files: after})
	var introduced []string
	for key := range current {
		if !known[key] {
			introduced = append(introduced, key)
		}
	}
	introduced = append(introduced, introducedOrphans(before, after)...)
	if len(introduced) == 0 {
		return nil
	}
	sort.Strings(introduced)
	return memerr.New(memerr.Unsupported,
		"the proposal introduces %d structural problem(s): %s; add the [[target]] index links or restore the resolved files (INVALID_LINK, ORPHAN_FILE)",
		len(introduced), joinLimited(introduced, 3))
}

func parsedFilesFromBaseline(base *baseline) []vault.ParsedFile {
	paths := make([]string, 0, len(base.files))
	for rel := range base.files {
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	files := make([]vault.ParsedFile, 0, len(paths))
	for _, rel := range paths {
		files = append(files, vault.ParseFile(rel, base.files[rel].revision, base.files[rel].content))
	}
	return files
}

func parsedFilesFromTargets(targets map[string]workFile) []vault.ParsedFile {
	paths := make([]string, 0, len(targets))
	for rel := range targets {
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	files := make([]vault.ParsedFile, 0, len(paths))
	for _, rel := range paths {
		files = append(files, vault.ParseFile(rel, "", targets[rel].content))
	}
	return files
}

// verifyHygieneDeltas refuses newly introduced COLD_ARCHIVE_HOT_LEAK issues and
// newly introduced explicit BARE_INDEX_LINK bullets. Pre-existing baseline
// violations never block unrelated proposals, and bare links auto-inserted by
// linkAppendedFiles are exempt (reported as warnings instead).
func verifyHygieneDeltas(base *baseline, targets map[string]workFile, autoLinkedBare map[string]bool) error {
	beforeParsed := parsedFilesFromBaseline(base)
	afterParsed := parsedFilesFromTargets(targets)

	// 1. COLD_ARCHIVE_HOT_LEAK delta guard (both channels).
	leakKey := func(files []vault.ParsedFile, iss doctor.Issue) string {
		if iss.LineNumber > 0 {
			for _, f := range files {
				if f.RelPath == iss.FilePath {
					if line := entryLineAt(f, iss.LineNumber); line != "" {
						return iss.FilePath + "\x00line\x00" + line
					}
				}
			}
		}
		return iss.FilePath + "\x00file"
	}
	baseLeaks := map[string]bool{}
	for _, iss := range doctor.ColdArchiveHotLeaks(beforeParsed) {
		baseLeaks[leakKey(beforeParsed, iss)] = true
	}
	var newLeaks []string
	for _, iss := range doctor.ColdArchiveHotLeaks(afterParsed) {
		key := leakKey(afterParsed, iss)
		if !baseLeaks[key] {
			newLeaks = append(newLeaks, fmt.Sprintf("%s: %s", iss.FilePath, iss.Message))
		}
	}
	if len(newLeaks) > 0 {
		sort.Strings(newLeaks)
		return memerr.New(memerr.InvalidArgument,
			"the proposal introduces %s violation(s): %s",
			doctor.CodeColdArchiveHotLeak, joinLimited(newLeaks, 3))
	}

	// 2. Explicit BARE_INDEX_LINK delta guard.
	baseBare := map[string]bool{}
	if entry, ok := base.files[vault.EntryPointName]; ok {
		parsedMem := vault.ParseFile(vault.EntryPointName, entry.revision, entry.content)
		for _, iss := range doctor.BareIndexLinks([]vault.ParsedFile{parsedMem}) {
			if line := entryLineAt(parsedMem, iss.LineNumber); line != "" {
				baseBare[line] = true
			}
		}
	}
	var newBare []string
	if entry, ok := targets[vault.EntryPointName]; ok {
		parsedMem := vault.ParseFile(vault.EntryPointName, "", entry.content)
		for _, iss := range doctor.BareIndexLinks([]vault.ParsedFile{parsedMem}) {
			line := entryLineAt(parsedMem, iss.LineNumber)
			if line == "" || baseBare[line] || autoLinkedBare[line] {
				continue
			}
			newBare = append(newBare, line)
		}
	}
	if len(newBare) > 0 {
		sort.Strings(newBare)
		return memerr.New(memerr.InvalidArgument,
			"the proposal introduces %s violation(s) in %s ## Index: %s; append ' — <summary>' after each [[target]] link",
			doctor.CodeBareIndexLink, vault.EntryPointName, joinLimited(newBare, 3))
	}
	return nil
}

func entryLineAt(parsed vault.ParsedFile, lineNumber int) string {
	for _, entry := range parsed.Entries {
		if entry.LineNumber == lineNumber {
			return strings.TrimRight(entry.RawLine, " \t\r")
		}
	}
	return ""
}

// verifyFileFactLengths enforces vault.CheckFactLength on newly introduced
// non-index business entries in files[] that were not already validated via
// newMemories[] acceptCandidates.
func verifyFileFactLengths(base *baseline, accepted []acceptedCandidate, targets map[string]workFile) ([]string, error) {
	acceptedLines := make(map[string]bool, len(accepted))
	for _, c := range accepted {
		acceptedLines[strings.TrimRight(c.line, " \t\r")] = true
	}
	baselineRaw := map[string]bool{}
	for rel, file := range base.files {
		if !markdownPath(rel) {
			continue
		}
		for _, entry := range vault.ParseFile(rel, file.revision, file.content).Entries {
			baselineRaw[strings.TrimRight(entry.RawLine, " \t\r")] = true
		}
	}
	var warnings []string
	paths := make([]string, 0, len(targets))
	for rel := range targets {
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	for _, rel := range paths {
		if !markdownPath(rel) {
			continue
		}
		for _, entry := range vault.ParseFile(rel, "", targets[rel].content).Entries {
			if vault.IsEntryPoint(rel) && strings.EqualFold(entry.Heading, "Index") {
				continue
			}
			raw := strings.TrimRight(entry.RawLine, " \t\r")
			if baselineRaw[raw] || acceptedLines[raw] {
				continue
			}
			warn, err := vault.CheckFactLength(entry.FactText, entry.Kind)
			if err != nil {
				if contractErr, ok := memerr.As(err); ok {
					return nil, memerr.New(contractErr.Code, "files[] %q:%d: %s", rel, entry.LineNumber, contractErr.Message)
				}
				return nil, err
			}
			if warn != "" {
				warnings = append(warnings, fmt.Sprintf("files[] %q:%d: %s", rel, entry.LineNumber, warn))
			}
		}
	}
	return warnings, nil
}

// introducedOrphans lists the topic files the proposal leaves unreachable from
// the entry file. A file is an introduced orphan when it is new, or when it was
// reachable in the baseline and the proposal disconnects it. A file the baseline
// already had orphaned is not this proposal's job to fix.
func introducedOrphans(before, after map[string][]byte) []string {
	wasReachable := reachableSet(before)
	nowReachable := reachableSet(after)
	var orphans []string
	for rel := range after {
		if rel == vault.EntryPointName || nowReachable[rel] {
			continue
		}
		if _, existed := before[rel]; existed && !wasReachable[rel] {
			continue
		}
		orphans = append(orphans, "ORPHAN_FILE "+rel)
	}
	return orphans
}

// reachableSet reports the files reachable from the entry file of one tree.
func reachableSet(files map[string][]byte) map[string]bool {
	paths := make([]string, 0, len(files))
	for rel := range files {
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	index := vault.NewLinkIndex(paths)
	parsed := make(map[string]*vault.ParsedFile, len(paths))
	for _, rel := range paths {
		value := vault.ParseFile(rel, "", files[rel])
		parsed[rel] = &value
	}
	return reachablePaths(parsed, index)
}

// joinLimited joins up to limit items and appends a count of the rest, so a
// proposal touching many files produces a bounded message.
func joinLimited(values []string, limit int) string {
	if len(values) <= limit {
		return strings.Join(values, "; ")
	}
	return strings.Join(values[:limit], "; ") + "; and more"
}

// targetTree materializes the proposed tree for the link check.
func targetTree(targets map[string]workFile) map[string][]byte {
	files := make(map[string][]byte, len(targets))
	for rel, file := range targets {
		files[rel] = file.content
	}
	return files
}

// knownFacts collects the normalized fact text of every entry in the baseline.
func knownFacts(base *baseline) map[string]bool {
	known := map[string]bool{}
	for rel, file := range base.files {
		parsed := vault.ParseFile(rel, file.revision, file.content)
		for _, entry := range parsed.Entries {
			if key := normalizeFact(entry.FactText); key != "" {
				known[key] = true
			}
		}
	}
	return known
}

// assembleTargets turns files[] into the resulting tree the proposal is built
// from. The fixed baseline supplies every file the agent did not resubmit, so a
// create/update/delete only replaces what it names.
func assembleTargets(base *baseline, files []ProposeFile) (map[string]workFile, error) {
	targets := make(map[string]workFile, len(base.files)+len(files))
	for rel, file := range base.files {
		targets[rel] = workFile{content: append([]byte(nil), file.content...), fsMode: file.fsMode}
	}
	for _, file := range files {
		if protectedPath(file.Path) {
			return nil, memerr.New(memerr.Unsupported,
				"files[] modifies the protected path %q; proposals never rewrite Git or workflow configuration", file.Path)
		}
		switch file.Action {
		case ChangeDelete:
			if file.Path == vault.EntryPointName {
				return nil, memerr.New(memerr.Unsupported,
					"files[] deletes %s; the entry file must always exist", vault.EntryPointName)
			}
			if _, ok := targets[file.Path]; !ok {
				return nil, memerr.New(memerr.InvalidArgument,
					"files[] deletes %q, which the repository does not contain", file.Path)
			}
			delete(targets, file.Path)
		case ChangeCreate, ChangeUpdate:
			if strings.TrimSpace(file.Content) == "" {
				return nil, memerr.New(memerr.InvalidArgument,
					"files[] %s %q has empty content", file.Action, file.Path)
			}
			mode := os.FileMode(0o644)
			if old, ok := base.files[file.Path]; ok {
				mode = old.fsMode
			}
			targets[file.Path] = workFile{content: []byte(file.Content), fsMode: mode}
		}
	}
	return targets, nil
}

// verifyAssembled enforces that every accepted candidate line already appears
// verbatim in the target file content the agent submitted, and that files[]
// introduces no undeclared business memory bullets, forged [source: ...]
// metadata, unredacted credentials, or suspicious instructions relative to the
// baseline snapshot.
func (s *Service) verifyAssembled(base *baseline, accepted []acceptedCandidate, targets map[string]workFile) error {
	acceptedByPath := make(map[string]map[string]bool, len(accepted))
	acceptedLines := make(map[string]bool, len(accepted))
	for _, candidate := range accepted {
		if candidate.path == "" {
			return memerr.New(memerr.InvalidArgument,
				"a candidate has no targetPath; name the file that must contain its assembled line")
		}
		file, ok := targets[candidate.path]
		if !ok || file.content == nil {
			return memerr.New(memerr.InvalidArgument,
				"files[] has no create or update of %q, which must contain the assembled entry line", candidate.path)
		}
		if !containsLine(string(file.content), candidate.line) {
			return memerr.New(memerr.InvalidArgument,
				"files[] %q does not contain the assembled entry line %q verbatim; add it to that file's content",
				candidate.path, candidate.line)
		}
		if acceptedByPath[candidate.path] == nil {
			acceptedByPath[candidate.path] = make(map[string]bool)
		}
		trimmed := strings.TrimRight(candidate.line, " \t\r")
		acceptedByPath[candidate.path][trimmed] = true
		acceptedLines[trimmed] = true
	}

	baselineRawEntries := make(map[string]bool)
	baselineLinesByFile := make(map[string]map[string]bool, len(base.files))
	baselineAllLines := make(map[string]bool)
	baselineFacts := knownFacts(base)
	baselineSources := make(map[string]bool)
	for rel, file := range base.files {
		parsed := vault.ParseFile(rel, file.revision, file.content)
		lineSet := make(map[string]bool, len(parsed.Lines))
		for _, line := range parsed.Lines {
			trimmed := strings.TrimRight(line.Text, " \t\r")
			lineSet[trimmed] = true
			baselineAllLines[trimmed] = true
		}
		baselineLinesByFile[rel] = lineSet
		for _, entry := range parsed.Entries {
			baselineRawEntries[strings.TrimRight(entry.RawLine, " \t\r")] = true
			for _, meta := range entry.Metadata {
				if meta.Key == "source" {
					baselineSources[meta.Value] = true
				}
			}
		}
	}

	matcher := s.suspiciousMatcher()
	paths := make([]string, 0, len(targets))
	for rel := range targets {
		paths = append(paths, rel)
	}
	sort.Strings(paths)

	for _, rel := range paths {
		target := targets[rel]
		if baseFile, existed := base.files[rel]; existed && bytes.Equal(baseFile.content, target.content) {
			continue
		}
		parsed := vault.ParseFile(rel, "", target.content)
		baseLines := baselineLinesByFile[rel]
		for _, line := range parsed.Lines {
			trimmed := strings.TrimRight(line.Text, " \t\r")
			if trimmed == "" || (baseLines != nil && baseLines[trimmed]) || baselineAllLines[trimmed] {
				continue
			}
			cleaned := corpus.Clean(trimmed)
			if corpus.Suspicious(matcher, trimmed, cleaned) {
				return memerr.New(memerr.InvalidArgument,
					"files[] %q introduces a suspicious instruction line %q and is refused", rel, trimmed)
			}
			if !acceptedLines[trimmed] && corpus.Redact(cleaned) != cleaned {
				return memerr.New(memerr.InvalidArgument,
					"files[] %q introduces an unredacted credential in line %q and is refused", rel, trimmed)
			}
		}

		for _, entry := range parsed.Entries {
			raw := strings.TrimRight(entry.RawLine, " \t\r")
			if baselineRawEntries[raw] {
				continue
			}
			if acceptedByPath[rel] != nil && acceptedByPath[rel][raw] {
				continue
			}
			if entryCarriesProvenance(entry, raw) {
				if isBaselineDeduplicatedEntry(entry, baselineFacts, baselineSources) {
					continue
				}
				return memerr.New(memerr.InvalidArgument,
					"files[] %q contains an undeclared or forged provenance entry %q; declare new memories in newMemories[] with sessionIndices",
					rel, raw)
			}
			if isAllowedIndexOrNavigationEntry(rel, entry) {
				continue
			}
			return memerr.New(memerr.InvalidArgument,
				"files[] %q contains an undeclared business memory entry %q; declare new memories in newMemories[] with sessionIndices",
				rel, raw)
		}
	}
	return nil
}

func entryCarriesProvenance(entry vault.MemoryEntry, raw string) bool {
	if strings.Contains(raw, "[source:") || strings.Contains(raw, "[added:") {
		return true
	}
	for _, meta := range entry.Metadata {
		if meta.Key == "source" || meta.Key == "added" {
			return true
		}
	}
	return false
}

func isBaselineDeduplicatedEntry(entry vault.MemoryEntry, baselineFacts, baselineSources map[string]bool) bool {
	key := normalizeFact(entry.FactText)
	if key == "" || !baselineFacts[key] {
		return false
	}
	sawSource := false
	for _, meta := range entry.Metadata {
		if meta.Key == "source" {
			sawSource = true
			if !baselineSources[meta.Value] {
				return false
			}
		}
	}
	return sawSource
}

func isAllowedIndexOrNavigationEntry(rel string, entry vault.MemoryEntry) bool {
	if strings.Contains(entry.FactText, "[[") && strings.Contains(entry.FactText, "]]") {
		return true
	}
	if rel == vault.EntryPointName && strings.EqualFold(entry.Heading, "Index") && strings.HasPrefix(entry.FactText, "filler line ") {
		return true
	}
	return false
}

// containsLine reports whether text holds line as one complete line.
func containsLine(text, line string) bool {
	for _, candidate := range strings.Split(text, "\n") {
		if strings.TrimRight(candidate, " \t\r") == line {
			return true
		}
	}
	return false
}

// consumableDigests returns the digests whose material the accepted candidates
// actually cited or that the agent explicitly marked in reviewedSessionIndices,
// together with the content hash recorded at prepare time. Only cited or
// explicitly reviewed sessions are consumed by apply: an unreviewed session in
// the bundle stays unconsumed for the next batch.
func (s *Service) consumableDigests(snapshot prepareSnapshot, accepted []acceptedCandidate, reviewedIndices []int) []CorpusDigest {
	cache := s.corpusCache()
	cited := map[string]bool{}
	for _, candidate := range accepted {
		for _, id := range candidate.sessionIDs {
			cited[id] = true
		}
	}
	for _, idx := range reviewedIndices {
		if session, ok := sessionByIndex(snapshot.Sessions, idx); ok && session.SessionID != "" {
			cited[session.SessionID] = true
		}
	}
	digests := make([]CorpusDigest, 0, len(snapshot.Digests))
	for _, digest := range snapshot.Digests {
		session, ok := snapshot.sessionByFile(digest.File)
		if !ok || !cited[session.SessionID] {
			continue
		}
		file := digest.File
		if file == "" {
			file = cache.Path(session.Agent, session.SessionID)
		}
		revision := digest.Revision
		if revision == "" {
			revision = digestRevision(cache, session.Agent, session.SessionID)
		}
		digests = append(digests, CorpusDigest{
			File:     file,
			Revision: revision,
		})
	}
	return digests
}
