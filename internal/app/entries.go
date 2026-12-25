package app

import (
	"context"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/hookio"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/vault"
)

// entryAddedFormat is the documented date layout for the recommended `added`
// metadata.
const entryAddedFormat = "2006-01-02"

// CreateEntryRequest is the input of POST /api/v1/entries. ExpectedRevision is
// the target file's fileRevision or the absent literal for a new file.
type CreateEntryRequest struct {
	FilePath         string
	Heading          string
	FactText         string
	Sources          []string
	ExpectedRevision string
	Agent            string
	SessionID        string
	Device           string
}

// PatchEntryRequest is the input of PATCH /api/v1/entries/{id}. FileRevision is
// the If-Match baseline of the source file; BaseRevision is required when the
// entry moves to another file.
type PatchEntryRequest struct {
	ID             string
	FilePath       string
	FactText       string
	MoveToFilePath string
	BaseRevision   string
	FileRevision   string
	Agent          string
	SessionID      string
	Device         string
}

// DeleteEntryRequest is the input of DELETE /api/v1/entries/{id}.
// ForceDeleteEvent allows deleting an entry marked `kind: event`; without it
// such a delete fails with EVENT_PROTECTED.
type DeleteEntryRequest struct {
	ID               string
	FilePath         string
	FileRevision     string
	ForceDeleteEvent bool
	Agent            string
	SessionID        string
	Device           string
}

// EntryResult is the response of the entry create and patch routes: the
// resulting entry plus the transaction that produced it.
type EntryResult struct {
	Entry  MemoryEntryDTO
	Result MutationResult
}

// ConflictCandidateDTO reports one same-file unexpired non-index entry that
// may contradict or duplicate a newly written or replaced entry.
type ConflictCandidateDTO struct {
	EntryID    string `json:"entryId"`
	FilePath   string `json:"filePath"`
	LineNumber int    `json:"lineNumber"`
	FactText   string `json:"factText"`
	Kind       string `json:"kind,omitempty"`
	Reason     string `json:"reason"`
}

// maxIngestConflictCandidates bounds the conflict hints returned from a
// single AppendEntry or ReplaceEntry call.
const maxIngestConflictCandidates = 5

// AppendEntryRequest is the input of `memctl add` and the `memory_append` MCP
// tool. The repository baseline is read under the exclusive write lock so
// callers do not supply a fileRevision precondition. Kind and Status are the
// optional `kind` and `status` metadata values of docs/18 section 4.4.2.
type AppendEntryRequest struct {
	FilePath      string
	Heading       string
	FactText      string
	DetailLines   []string
	Until         string
	Kind          string
	Status        string
	Anchors       []string
	IndexSummary  string
	Project       string
	Agent         string
	SessionID     string
	SessionOrigin string
	Device        string
}

// AppendEntryResult is the outcome of AppendEntry: the created entry, the
// committed transaction result, whether MEMORY.md's ## Index was updated in
// the same transaction, and optional write-time warnings / conflict feedback.
type AppendEntryResult struct {
	Entry              MemoryEntryDTO         `json:"entry"`
	Result             MutationResult         `json:"result"`
	IndexUpdated       bool                   `json:"indexUpdated"`
	Warnings           []string               `json:"warnings,omitempty"`
	ConflictCandidates []ConflictCandidateDTO `json:"conflictCandidates,omitempty"`
}

// ReplaceEntryRequest is the input of `memctl replace` and the
// `memory_replace` MCP tool. Exactly one of EntryID or TargetRawLine must be
// set. DetailLines, Until and Anchors are tri-state: nil keeps the existing
// value, empty clears it, and non-empty replaces it.
type ReplaceEntryRequest struct {
	FilePath         string
	EntryID          string
	TargetRawLine    string
	ExpectedRevision string
	FactText         string
	DetailLines      *[]string
	Until            *string
	Kind             string
	Status           string
	Anchors          *[]string
	Verified         bool
	Agent            string
	SessionID        string
	SessionOrigin    string
	Device           string
}

// ReplaceEntryResult is the outcome of ReplaceEntry.
type ReplaceEntryResult struct {
	Entry              MemoryEntryDTO         `json:"entry"`
	Result             MutationResult         `json:"result"`
	Warnings           []string               `json:"warnings,omitempty"`
	ConflictCandidates []ConflictCandidateDTO `json:"conflictCandidates,omitempty"`
}

// RemoveEntryRequest is the input of `memctl rm` and the `memory_delete` MCP
// tool. Exactly one of EntryID or TargetRawLine must be set.
// ForceDeleteEvent is exposed only on the CLI, never over MCP.
type RemoveEntryRequest struct {
	FilePath         string
	EntryID          string
	TargetRawLine    string
	ExpectedRevision string
	Reason           string
	ForceDeleteEvent bool
	Agent            string
	SessionID        string
	SessionOrigin    string
	Device           string
}

// AppendEntry appends one single-line memory entry (plus optional indented
// detailLines) inside the repository write lock, assembling its trailing
// `[source: ...; added: ...]` metadata on the server and idempotently linking
// non-entry-point Markdown files under `## Index` in `MEMORY.md` within the
// same transaction.
func (a *App) AppendEntry(ctx context.Context, req AppendEntryRequest) (AppendEntryResult, error) {
	relPath, err := vault.ValidateRelPath(req.FilePath)
	if err != nil {
		return AppendEntryResult{}, err
	}
	kind := vault.ClassifyKind(relPath)
	if kind != vault.KindEntryPoint && kind != vault.KindMarkdown {
		return AppendEntryResult{}, memerr.New(memerr.InvalidArgument,
			"path %q is not a Markdown memory file", relPath)
	}
	factText, err := validateEntryFact(req.FactText)
	if err != nil {
		return AppendEntryResult{}, err
	}
	detailLines, err := validateAndNormalizeDetailLines(req.DetailLines)
	if err != nil {
		return AppendEntryResult{}, err
	}
	if err := requireSingleLine("heading", req.Heading); err != nil {
		return AppendEntryResult{}, err
	}
	indexSummary, err := validateIndexSummary(req.IndexSummary)
	if err != nil {
		return AppendEntryResult{}, err
	}
	if err := requireSingleLine("project", req.Project); err != nil {
		return AppendEntryResult{}, err
	}
	project := strings.TrimSpace(req.Project)
	if project != "" && strings.ContainsAny(project, "[];") {
		return AppendEntryResult{}, memerr.New(memerr.InvalidArgument,
			"project must not contain '[', ']' or ';'")
	}
	until := strings.TrimSpace(req.Until)
	if until != "" {
		if _, err := time.Parse(vault.DateLayout, until); err != nil {
			return AppendEntryResult{}, memerr.New(memerr.InvalidArgument,
				"until %q must be a valid YYYY-MM-DD date", req.Until)
		}
	}
	entryKind, entryStatus, err := vault.CheckKindStatus(req.Kind, req.Status)
	if err != nil {
		return AppendEntryResult{}, err
	}
	if err := vault.CheckRelativeTime(factText, until); err != nil {
		return AppendEntryResult{}, err
	}
	var warnings []string
	if warn, err := vault.CheckFactLength(factText, entryKind); err != nil {
		return AppendEntryResult{}, err
	} else if warn != "" {
		warnings = append(warnings, warn)
	}
	cleanAnchors, err := validateAnchorsList(req.Anchors)
	if err != nil {
		return AppendEntryResult{}, err
	}

	agent, device, sid, sourceURI := resolveEntrySource(req.Agent, req.Device, req.SessionID)
	now := a.clock()
	added := now.UTC().Format(entryAddedFormat)
	metaParts := []string{
		"source: " + sourceURI,
		"added: " + added,
	}
	if until != "" {
		metaParts = append(metaParts, "until: "+until)
	}
	if entryKind != "" {
		metaParts = append(metaParts, vault.KindKey+": "+entryKind)
	}
	if entryStatus != "" {
		metaParts = append(metaParts, vault.StatusKey+": "+entryStatus)
	}
	if len(cleanAnchors) > 0 {
		metaParts = append(metaParts, vault.AnchorsKey+": "+strings.Join(cleanAnchors, ", "))
	}
	entryLine := "- " + factText + " [" + strings.Join(metaParts, "; ") + "]"
	entryBlock := entryLine
	if len(detailLines) > 0 {
		entryBlock += "\n" + strings.Join(detailLines, "\n")
	}

	session, err := a.beginWrite(ctx)
	if err != nil {
		return AppendEntryResult{}, err
	}
	defer session.Close()
	ctx = session.ctx

	if err := a.requireWriteBaseline(ctx, session, ""); err != nil {
		return AppendEntryResult{}, err
	}
	if err := session.root.RequireParentDir(relPath); err != nil {
		return AppendEntryResult{}, err
	}

	meta, err := session.root.Stat(relPath)
	if err != nil {
		return AppendEntryResult{}, err
	}
	var changes []FileChange
	var lineNumber int
	var updatedTargetContent string
	if meta.Exists {
		file, err := session.root.ReadFile(relPath)
		if err != nil {
			return AppendEntryResult{}, err
		}
		parsed := vault.ParseFile(file.RelPath, file.FileRevision, []byte(file.RawContent))
		content, insertedLine := parsed.WithAppendedLineInSection(req.Heading, entryBlock)
		lineNumber = insertedLine - len(detailLines)
		updatedTargetContent = content
		changes = append(changes, FileChange{
			Path:             relPath,
			ExpectedRevision: file.FileRevision,
			Action:           ActionPut,
			RawContent:       content,
		})
	} else {
		heading := req.Heading
		if strings.TrimSpace(heading) == "" {
			heading = headingFromPath(relPath)
		}
		content := newEntryFileContent(heading, entryBlock)
		lineNumber = strings.Count(content, "\n") - len(detailLines)
		updatedTargetContent = content
		changes = append(changes, FileChange{
			Path:             relPath,
			ExpectedRevision: vault.AbsentRevision,
			Action:           ActionPut,
			RawContent:       content,
		})
	}

	indexUpdated := false
	if relPath != vault.EntryPointName && !vault.IsArchiveNotePath(relPath) {
		memFile, err := session.root.ReadFile(vault.EntryPointName)
		if err != nil {
			return AppendEntryResult{}, err
		}
		memParsed := vault.ParseFile(memFile.RelPath, memFile.FileRevision, []byte(memFile.RawContent))
		managedPaths, err := session.root.ListManaged()
		if err != nil {
			return AppendEntryResult{}, err
		}
		managedPaths = append(managedPaths, relPath)
		linkIdx := vault.NewLinkIndex(managedPaths)
		linkedLines := make(map[int]bool)
		for _, rawLink := range memParsed.Links {
			if res := linkIdx.Resolve(rawLink.RawTarget); res.ResolvedPath == relPath {
				linkedLines[rawLink.LineNumber] = true
			}
		}
		alreadyLinked := len(linkedLines) > 0
		if !alreadyLinked {
			linkTarget := vault.LinkTargetFor("", relPath)
			if res := linkIdx.Resolve(linkTarget); len(res.Candidates) > 1 {
				linkTarget = relPath
			}
			indexLine := "- [[" + linkTarget + "]]"
			if indexSummary != "" {
				indexLine += " — " + indexSummary
			}
			if project != "" {
				indexLine += " [project: " + project + "]"
			}
			newMemContent, _ := memParsed.WithAppendedLineInSection("## Index", indexLine)
			changes = append(changes, FileChange{
				Path:             vault.EntryPointName,
				ExpectedRevision: memFile.FileRevision,
				Action:           ActionPut,
				RawContent:       newMemContent,
			})
			indexUpdated = true
		} else if project != "" {
			var b strings.Builder
			inIndex := false
			updatedAny := false
			for _, line := range memParsed.Lines {
				clean := strings.TrimSpace(line.Text)
				text := line.Text
				if strings.HasPrefix(clean, "# ") || strings.HasPrefix(clean, "## ") {
					inIndex = strings.EqualFold(clean, "## index")
				} else if inIndex && linkedLines[line.Number] &&
					(strings.HasPrefix(clean, "- ") || strings.HasPrefix(clean, "* ") || strings.HasPrefix(clean, "+ ")) {
					if matched, _ := vault.MatchIndexLine(text, project, linkIdx); !matched {
						text = appendProjectMetaToIndexLine(text, project)
						updatedAny = true
					}
				}
				b.WriteString(text)
				b.WriteString(line.Ending)
			}
			if updatedAny {
				changes = append(changes, FileChange{
					Path:             vault.EntryPointName,
					ExpectedRevision: memFile.FileRevision,
					Action:           ActionPut,
					RawContent:       b.String(),
				})
				indexUpdated = true
			}
		}
	}

	plans, err := session.plan(MutationRequest{Changes: changes})
	if err != nil {
		return AppendEntryResult{}, err
	}
	updatedParsed := vault.ParseFile(relPath, "", []byte(updatedTargetContent))
	conflicts := sameFileConflictCandidates(updatedParsed, lineNumber, now)

	result, err := a.commit(ctx, session, "add", MutationRequest{
		Agent:         agent,
		SessionID:     sid,
		SessionOrigin: req.SessionOrigin,
		Device:        device,
	}, plans)
	if err != nil {
		return AppendEntryResult{}, err
	}
	entry, entryErr := session.entryAt(relPath, lineNumber)
	result = a.finishWrite(session, result)
	if entryErr != nil {
		return AppendEntryResult{
			Result:             result,
			IndexUpdated:       indexUpdated,
			Warnings:           warnings,
			ConflictCandidates: conflicts,
		}, entryErr
	}
	return AppendEntryResult{
		Entry:              entry,
		Result:             result,
		IndexUpdated:       indexUpdated,
		Warnings:           warnings,
		ConflictCandidates: conflicts,
	}, nil
}

// ReplaceEntry replaces one existing entry in place inside the repository
// exclusive lock. It preserves the original `added` date and custom open
// metadata keys, deduplicate-appends the current session source URI, and
// refuses baseline `kind: event` entries (EVENT_PROTECTED) as well as expired
// entries still inside their 30-day hidden period (DELETION_DEFERRED).
func (a *App) ReplaceEntry(ctx context.Context, req ReplaceEntryRequest) (ReplaceEntryResult, error) {
	relPath, err := vault.ValidateRelPath(req.FilePath)
	if err != nil {
		return ReplaceEntryResult{}, err
	}
	fileKind := vault.ClassifyKind(relPath)
	if fileKind != vault.KindEntryPoint && fileKind != vault.KindMarkdown {
		return ReplaceEntryResult{}, memerr.New(memerr.InvalidArgument,
			"path %q is not a Markdown memory file", relPath)
	}
	if err := requireLocatorXOR(req.EntryID, req.TargetRawLine); err != nil {
		return ReplaceEntryResult{}, err
	}
	factText, err := validateEntryFact(req.FactText)
	if err != nil {
		return ReplaceEntryResult{}, err
	}
	var newDetails []string
	if req.DetailLines != nil {
		newDetails, err = validateAndNormalizeDetailLines(*req.DetailLines)
		if err != nil {
			return ReplaceEntryResult{}, err
		}
	}
	var requestedUntil string
	if req.Until != nil {
		if err := requireSingleLine("until", *req.Until); err != nil {
			return ReplaceEntryResult{}, err
		}
		requestedUntil = strings.TrimSpace(*req.Until)
		if requestedUntil != "" {
			if _, err := time.Parse(vault.DateLayout, requestedUntil); err != nil {
				return ReplaceEntryResult{}, memerr.New(memerr.InvalidArgument,
					"until %q must be a valid YYYY-MM-DD date", *req.Until)
			}
		}
	}
	entryKind, entryStatus, err := vault.CheckKindStatus(req.Kind, req.Status)
	if err != nil {
		return ReplaceEntryResult{}, err
	}
	var requestedAnchors []string
	if req.Anchors != nil {
		requestedAnchors, err = validateAnchorsList(*req.Anchors)
		if err != nil {
			return ReplaceEntryResult{}, err
		}
	}
	agent, device, sid, sourceURI := resolveEntrySource(req.Agent, req.Device, req.SessionID)

	session, err := a.beginWrite(ctx)
	if err != nil {
		return ReplaceEntryResult{}, err
	}
	defer session.Close()
	ctx = session.ctx

	if err := a.requireWriteBaseline(ctx, session, ""); err != nil {
		return ReplaceEntryResult{}, err
	}
	file, err := session.root.ReadFile(relPath)
	if err != nil {
		return ReplaceEntryResult{}, err
	}
	if req.ExpectedRevision != "" && file.FileRevision != req.ExpectedRevision {
		return ReplaceEntryResult{}, memerr.New(memerr.RevisionMismatch,
			"path %q changed since it was read; reread the file before replacing the entry", relPath)
	}
	parsed := vault.ParseFile(file.RelPath, file.FileRevision, []byte(file.RawContent))
	entry, err := findEntryByIDOrRawLine(parsed, req.EntryID, req.TargetRawLine)
	if err != nil {
		return ReplaceEntryResult{}, err
	}
	if entry.IsEvent() {
		return ReplaceEntryResult{}, eventProtectedError(
			[]string{relPath + ": " + entry.FactText + " (added " + entry.AddedDate + ")"},
			"append a new entry that records the change instead")
	}
	now := a.clock()
	if entry.UntilDate != "" && vault.EntryExpired(entry.UntilDate, now) && !vault.DeletionDue(entry.UntilDate, now) {
		return ReplaceEntryResult{}, memerr.New(memerr.DeletionDeferred,
			"entry %s cannot be replaced yet: %s", entry.ID, vault.DeletionBlockedReason(entry.UntilDate, now))
	}

	effectiveUntil := entry.UntilDate
	if req.Until != nil {
		effectiveUntil = requestedUntil
	}
	effectiveKind := entry.Kind
	if entryKind != "" {
		effectiveKind = entryKind
	}
	effectiveStatus := entry.Status
	if entryStatus != "" {
		effectiveStatus = entryStatus
	}
	effectiveAnchors := entry.Anchors
	if req.Anchors != nil {
		effectiveAnchors = requestedAnchors
	}
	effectiveVerified := entry.VerifiedDate
	if req.Verified {
		effectiveVerified = now.UTC().Format(entryAddedFormat)
	}
	if err := vault.CheckRelativeTime(factText, effectiveUntil); err != nil {
		return ReplaceEntryResult{}, err
	}
	var warnings []string
	if warn, err := vault.CheckFactLength(factText, effectiveKind); err != nil {
		return ReplaceEntryResult{}, err
	} else if warn != "" {
		warnings = append(warnings, warn)
	}

	// Preserve existing source values in order and deduplicate-append sourceURI.
	sources := make([]string, 0, len(entry.Metadata)+1)
	seenSource := make(map[string]bool)
	for _, field := range entry.Metadata {
		if field.Key != "source" {
			continue
		}
		val := strings.TrimSpace(field.Value)
		if val == "" || seenSource[val] {
			continue
		}
		seenSource[val] = true
		sources = append(sources, val)
	}
	if !seenSource[sourceURI] {
		sources = append(sources, sourceURI)
	}

	metaParts := make([]string, 0, len(sources)+len(entry.Metadata)+5)
	for _, src := range sources {
		metaParts = append(metaParts, "source: "+src)
	}
	if entry.AddedDate != "" {
		metaParts = append(metaParts, "added: "+entry.AddedDate)
	}
	if effectiveUntil != "" {
		metaParts = append(metaParts, vault.UntilKey+": "+effectiveUntil)
	}
	if effectiveKind != "" {
		metaParts = append(metaParts, vault.KindKey+": "+effectiveKind)
	}
	if effectiveStatus != "" {
		metaParts = append(metaParts, vault.StatusKey+": "+effectiveStatus)
	}
	if effectiveVerified != "" {
		metaParts = append(metaParts, vault.VerifiedKey+": "+effectiveVerified)
	}
	if len(effectiveAnchors) > 0 {
		metaParts = append(metaParts, vault.AnchorsKey+": "+strings.Join(effectiveAnchors, ", "))
	}
	// Preserve any custom open metadata keys in original order.
	for _, field := range entry.Metadata {
		switch field.Key {
		case "source", "added", vault.UntilKey, vault.KindKey, vault.StatusKey, vault.VerifiedKey, vault.AnchorsKey:
			continue
		default:
			if strings.TrimSpace(field.Raw) != "" {
				metaParts = append(metaParts, strings.TrimSpace(field.Raw))
			}
		}
	}

	newLine := "- " + factText + " [" + strings.Join(metaParts, "; ") + "]"
	effectiveDetails := entry.DetailLines
	if req.DetailLines != nil {
		effectiveDetails = newDetails
	}
	updatedContent := replaceEntryBlock(parsed, entry, newLine, effectiveDetails)

	plans, err := session.plan(MutationRequest{
		Changes: []FileChange{{
			Path:             relPath,
			ExpectedRevision: file.FileRevision,
			Action:           ActionPut,
			RawContent:       updatedContent,
		}},
	})
	if err != nil {
		return ReplaceEntryResult{}, err
	}
	updatedParsed := vault.ParseFile(relPath, "", []byte(updatedContent))
	conflicts := sameFileConflictCandidates(updatedParsed, entry.LineNumber, now)

	result, err := a.commit(ctx, session, "replace", MutationRequest{
		Agent:         agent,
		SessionID:     sid,
		SessionOrigin: req.SessionOrigin,
		Device:        device,
	}, plans)
	if err != nil {
		return ReplaceEntryResult{}, err
	}
	newEntry, entryErr := session.entryAt(relPath, entry.LineNumber)
	result = a.finishWrite(session, result)
	if entryErr != nil {
		return ReplaceEntryResult{
			Result:             result,
			Warnings:           warnings,
			ConflictCandidates: conflicts,
		}, entryErr
	}
	return ReplaceEntryResult{
		Entry:              newEntry,
		Result:             result,
		Warnings:           warnings,
		ConflictCandidates: conflicts,
	}, nil
}

// RemoveEntry deletes one entry and all of its DetailLines inside the
// repository exclusive lock. It enforces the 30-day hidden window and protects
// `kind: event` entries unless ForceDeleteEvent is true.
func (a *App) RemoveEntry(ctx context.Context, req RemoveEntryRequest) (MutationResult, error) {
	relPath, err := vault.ValidateRelPath(req.FilePath)
	if err != nil {
		return MutationResult{}, err
	}
	fileKind := vault.ClassifyKind(relPath)
	if fileKind != vault.KindEntryPoint && fileKind != vault.KindMarkdown {
		return MutationResult{}, memerr.New(memerr.InvalidArgument,
			"path %q is not a Markdown memory file", relPath)
	}
	if err := requireLocatorXOR(req.EntryID, req.TargetRawLine); err != nil {
		return MutationResult{}, err
	}
	reason := strings.TrimSpace(req.Reason)
	if hookio.HasControlChar(reason) {
		return MutationResult{}, memerr.New(memerr.InvalidArgument,
			"reason must be a single line without control characters")
	}
	agent, device, sid, _ := resolveEntrySource(req.Agent, req.Device, req.SessionID)

	session, err := a.beginWrite(ctx)
	if err != nil {
		return MutationResult{}, err
	}
	defer session.Close()
	ctx = session.ctx

	if err := a.requireWriteBaseline(ctx, session, ""); err != nil {
		return MutationResult{}, err
	}
	file, err := session.root.ReadFile(relPath)
	if err != nil {
		return MutationResult{}, err
	}
	if req.ExpectedRevision != "" && file.FileRevision != req.ExpectedRevision {
		return MutationResult{}, memerr.New(memerr.RevisionMismatch,
			"path %q changed since it was read; reread the file before removing the entry", relPath)
	}
	parsed := vault.ParseFile(file.RelPath, file.FileRevision, []byte(file.RawContent))
	entry, err := findEntryByIDOrRawLine(parsed, req.EntryID, req.TargetRawLine)
	if err != nil {
		return MutationResult{}, err
	}
	now := a.clock()
	if entry.UntilDate != "" && vault.EntryExpired(entry.UntilDate, now) && !vault.DeletionDue(entry.UntilDate, now) {
		return MutationResult{}, memerr.New(memerr.DeletionDeferred,
			"entry %s cannot be deleted yet: %s", entry.ID, vault.DeletionBlockedReason(entry.UntilDate, now))
	}
	if entry.IsEvent() && !req.ForceDeleteEvent {
		return MutationResult{}, eventProtectedError(
			[]string{relPath + ": " + entry.FactText + " (added " + entry.AddedDate + ")"},
			"pass forceDeleteEvent to delete it deliberately")
	}
	content, ok := parsed.WithoutEntry(entry)
	if !ok {
		return MutationResult{}, memerr.New(memerr.NotFound, "entry %s is not present in %s", entry.ID, relPath)
	}
	plans, err := session.plan(MutationRequest{
		Changes: []FileChange{{
			Path:             relPath,
			ExpectedRevision: file.FileRevision,
			Action:           ActionPut,
			RawContent:       content,
		}},
	})
	if err != nil {
		return MutationResult{}, err
	}
	result, err := a.commit(ctx, session, "rm", MutationRequest{
		Agent:         agent,
		SessionID:     sid,
		SessionOrigin: req.SessionOrigin,
		Device:        device,
		Reason:        reason,
	}, plans)
	if err != nil {
		return MutationResult{}, err
	}
	return a.finishWrite(session, result), nil
}

func resolveEntrySource(rawAgent, rawDevice, rawSID string) (agent, device, sid, sourceURI string) {
	agent = strings.TrimSpace(rawAgent)
	if agent == "" {
		agent = hookio.DefaultAgent
	}
	device = strings.TrimSpace(rawDevice)
	if device == "" {
		device = hookio.DefaultDevice
	}
	sid = strings.TrimSpace(rawSID)
	if sid != "" {
		sourceURI = hookio.Tag(device, agent, sid)
	} else {
		sourceURI = "agent://" + url.PathEscape(device) + "/" + url.PathEscape(agent)
	}
	return agent, device, sid, sourceURI
}

func requireLocatorXOR(entryID, targetRawLine string) error {
	hasID := strings.TrimSpace(entryID) != ""
	hasRaw := strings.TrimSpace(targetRawLine) != ""
	if hasID == hasRaw {
		return memerr.New(memerr.InvalidArgument, "exactly one of entryId or targetRawLine is required")
	}
	return nil
}

func findEntryByIDOrRawLine(parsed vault.ParsedFile, entryID, targetRawLine string) (vault.MemoryEntry, error) {
	if id := strings.TrimSpace(entryID); id != "" {
		if entry, ok := findEntry(parsed, id); ok {
			return entry, nil
		}
		return vault.MemoryEntry{}, memerr.New(memerr.NotFound,
			"entry %s is not present in %s", id, parsed.RelPath)
	}
	wantLine := strings.TrimRight(targetRawLine, " \t\r")
	var matches []vault.MemoryEntry
	for _, entry := range parsed.Entries {
		if strings.TrimRight(entry.RawLine, " \t\r") == wantLine {
			matches = append(matches, entry)
		}
	}
	if len(matches) == 0 {
		return vault.MemoryEntry{}, memerr.New(memerr.NotFound,
			"targetRawLine is not present in %s", parsed.RelPath)
	}
	if len(matches) > 1 {
		return vault.MemoryEntry{}, memerr.New(memerr.InvalidArgument,
			"targetRawLine matches %d entries in %s; pass entryId instead", len(matches), parsed.RelPath)
	}
	return matches[0], nil
}

func validateEntryFact(raw string) (string, error) {
	if err := requireSingleLine("fact", raw); err != nil {
		return "", err
	}
	factText := strings.TrimSpace(raw)
	if factText == "" {
		return "", memerr.New(memerr.InvalidArgument, "fact must not be empty")
	}
	lowerFact := strings.ToLower(factText)
	if strings.Contains(lowerFact, "[source:") || strings.Contains(lowerFact, "[added:") {
		return "", memerr.New(memerr.InvalidArgument,
			"fact must not contain hand-written [source: ...] or [added: ...] metadata; metadata is assembled by memctl")
	}
	if strings.Contains(factText, vault.ExpiredFactPlaceholder) {
		return "", memerr.New(memerr.InvalidArgument,
			"fact must not contain the expired entry placeholder %q", vault.ExpiredFactPlaceholder)
	}
	cleaned := corpus.Clean(factText)
	if corpus.Suspicious(doctor.ContainsSuspiciousInstruction, factText, cleaned) {
		return "", memerr.New(memerr.InvalidArgument,
			"fact carries a suspicious instruction pattern and is refused")
	}
	if cleaned != factText || corpus.Redact(cleaned) != cleaned {
		return "", memerr.New(memerr.InvalidArgument,
			"fact contains an unredacted credential or an injected block; remove it and submit again")
	}
	return factText, nil
}

// validateIndexSummary applies the same plain-text, credential, and
// prompt-injection checks as dream.operationIndexSummary before writing into
// MEMORY.md ## Index.
func validateIndexSummary(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if err := requireSingleLine("indexSummary", raw); err != nil {
		return "", err
	}
	summary := strings.TrimSpace(raw)
	if summary == "" {
		return "", nil
	}
	cleaned := corpus.Clean(summary)
	if corpus.Suspicious(doctor.ContainsSuspiciousInstruction, summary, cleaned) ||
		cleaned != summary || corpus.Redact(cleaned) != cleaned ||
		strings.Contains(summary, "[") {
		return "", memerr.New(memerr.InvalidArgument,
			"indexSummary must be plain text without brackets, credentials or instructions")
	}
	return summary, nil
}

func validateAndNormalizeDetailLines(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > vault.MaxDetailLines {
		return nil, memerr.New(memerr.LimitExceeded,
			"detailLines has %d lines; at most %d are accepted per entry", len(raw), vault.MaxDetailLines)
	}
	normalized := make([]string, 0, len(raw))
	totalBytes := 0
	for i, item := range raw {
		if strings.ContainsAny(item, "\r\n") {
			return nil, memerr.New(memerr.InvalidArgument,
				"detailLines[%d] must be a single line without a newline", i)
		}
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			return nil, memerr.New(memerr.InvalidArgument,
				"detailLines[%d] must not be empty", i)
		}
		if strings.Contains(trimmed, vault.ExpiredFactPlaceholder) {
			return nil, memerr.New(memerr.InvalidArgument,
				"detailLines[%d] must not contain the expired entry placeholder", i)
		}
		cleaned := corpus.Clean(trimmed)
		if corpus.Suspicious(doctor.ContainsSuspiciousInstruction, trimmed, cleaned) {
			return nil, memerr.New(memerr.InvalidArgument,
				"detailLines[%d] carries a suspicious instruction pattern and is refused", i)
		}
		if cleaned != trimmed || corpus.Redact(cleaned) != cleaned {
			return nil, memerr.New(memerr.InvalidArgument,
				"detailLines[%d] contains an unredacted credential or an injected block; remove it and submit again", i)
		}
		line := vault.NormalizeDetailLine(item)
		totalBytes += len(line) + 1
		if totalBytes > vault.MaxDetailBytes {
			return nil, memerr.New(memerr.LimitExceeded,
				"detailLines exceeds the %d byte detail block limit", vault.MaxDetailBytes)
		}
		normalized = append(normalized, line)
	}
	return normalized, nil
}

func validateAnchorsList(raw []string) ([]string, error) {
	var cleanAnchors []string
	for _, rawAnchor := range raw {
		if err := requireSingleLine("anchors", rawAnchor); err != nil {
			return nil, err
		}
		anchor := strings.TrimSpace(rawAnchor)
		if anchor == "" {
			return nil, memerr.New(memerr.InvalidArgument, "anchors must not contain empty values")
		}
		if strings.ContainsAny(anchor, "[];") {
			return nil, memerr.New(memerr.InvalidArgument,
				"anchors must not contain '[', ']' or ';'")
		}
		cleanAnchors = append(cleanAnchors, anchor)
	}
	return cleanAnchors, nil
}

func replaceEntryBlock(parsed vault.ParsedFile, entry vault.MemoryEntry, newLine string, newDetailLines []string) string {
	last := entry.LastLine()
	var lastEnding string
	for _, line := range parsed.Lines {
		if line.Number == last {
			lastEnding = line.Ending
			break
		}
	}
	var b strings.Builder
	for _, line := range parsed.Lines {
		if line.Number == entry.LineNumber {
			b.WriteString(newLine)
			for _, dl := range newDetailLines {
				b.WriteString("\n")
				b.WriteString(dl)
			}
			b.WriteString(lastEnding)
			continue
		}
		if line.Number > entry.LineNumber && line.Number <= last {
			continue
		}
		b.WriteString(line.Text)
		b.WriteString(line.Ending)
	}
	return b.String()
}

func sameFileConflictCandidates(updatedParsed vault.ParsedFile, targetLine int, now time.Time) []ConflictCandidateDTO {
	var target vault.MemoryEntry
	found := false
	for _, entry := range updatedParsed.Entries {
		if entry.LineNumber == targetLine {
			target = entry
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	if vault.IsEntryPoint(updatedParsed.RelPath) && strings.EqualFold(target.Heading, "Index") {
		return nil
	}
	if (target.UntilDate != "" && vault.EntryExpired(target.UntilDate, now)) || target.FactText == vault.ExpiredFactPlaceholder {
		return nil
	}

	files := []vault.ParsedFile{updatedParsed}
	seen := make(map[string]bool)
	var out []ConflictCandidateDTO
	appendCandidate := func(other vault.MemoryEntry, reason string) {
		if len(out) >= maxIngestConflictCandidates || seen[other.ID] {
			return
		}
		seen[other.ID] = true
		out = append(out, ConflictCandidateDTO{
			EntryID:    other.ID,
			FilePath:   other.FilePath,
			LineNumber: other.LineNumber,
			FactText:   other.FactText,
			Kind:       other.Kind,
			Reason:     reason,
		})
	}

	contradictions, _ := doctor.ContradictionCandidates(files, now)
	for _, pair := range contradictions {
		switch {
		case pair.Left.LineNumber == targetLine:
			appendCandidate(pair.Right, pair.Reason)
		case pair.Right.LineNumber == targetLine:
			appendCandidate(pair.Left, pair.Reason)
		}
	}
	dups, _ := doctor.NearDuplicates(files, now)
	for _, pair := range dups {
		switch {
		case pair.Left.LineNumber == targetLine:
			appendCandidate(pair.Right, "near_duplicate")
		case pair.Right.LineNumber == targetLine:
			appendCandidate(pair.Left, "near_duplicate")
		}
	}
	return out
}

// CreateEntry appends one bullet to an existing file or creates the target file
// with it. The caller supplies the file baseline through ExpectedRevision.
func (a *App) CreateEntry(ctx context.Context, req CreateEntryRequest) (EntryResult, error) {
	if req.ExpectedRevision == "" {
		return EntryResult{}, memerr.New(memerr.PreconditionRequired,
			"creating an entry requires expectedRevision, using absent to create the target file")
	}
	factText := strings.TrimSpace(req.FactText)
	if factText == "" {
		return EntryResult{}, memerr.New(memerr.InvalidArgument, "factText must not be empty")
	}
	if err := requireSingleLine("factText", factText); err != nil {
		return EntryResult{}, err
	}
	if err := requireSingleLine("heading", req.Heading); err != nil {
		return EntryResult{}, err
	}
	for _, source := range req.Sources {
		if err := requireSingleLine("sources", source); err != nil {
			return EntryResult{}, err
		}
	}

	session, err := a.beginWrite(ctx)
	if err != nil {
		return EntryResult{}, err
	}
	defer session.Close()
	ctx = session.ctx

	if err := a.requireWriteBaseline(ctx, session, ""); err != nil {
		return EntryResult{}, err
	}
	change, lineNumber, err := planEntryCreate(session, req, factText)
	if err != nil {
		return EntryResult{}, err
	}
	plans, err := session.plan(MutationRequest{Changes: []FileChange{change}})
	if err != nil {
		return EntryResult{}, err
	}
	result, err := a.commit(ctx, session, "entry-create", MutationRequest{Agent: req.Agent, SessionID: req.SessionID, Device: req.Device}, plans)
	if err != nil {
		return EntryResult{}, err
	}
	entry, entryErr := session.entryAt(change.Path, lineNumber)
	a.finishWrite(session, result)
	if entryErr != nil {
		// The transaction is committed; report it next to the read failure
		// instead of pretending nothing was written.
		return EntryResult{Result: result}, entryErr
	}
	return EntryResult{Entry: entry, Result: result}, nil
}

// PatchEntry rewrites one entry's fact text, optionally moving the entry to
// another file. A move requires the whole-repository baseRevision; moving to an
// absent path creates that file, which is how the graph split is backed.
func (a *App) PatchEntry(ctx context.Context, req PatchEntryRequest) (EntryResult, error) {
	if req.FileRevision == "" {
		return EntryResult{}, memerr.New(memerr.PreconditionRequired,
			"patching an entry requires If-Match with the fileRevision it was read from")
	}
	factText := strings.TrimSpace(req.FactText)
	if factText == "" {
		return EntryResult{}, memerr.New(memerr.InvalidArgument, "factText must not be empty")
	}
	if err := requireSingleLine("factText", factText); err != nil {
		return EntryResult{}, err
	}
	moving := req.MoveToFilePath != "" && req.MoveToFilePath != req.FilePath
	if moving && req.BaseRevision == "" {
		return EntryResult{}, memerr.New(memerr.PreconditionRequired,
			"moving an entry across files requires the repository baseRevision")
	}

	session, err := a.beginWrite(ctx)
	if err != nil {
		return EntryResult{}, err
	}
	defer session.Close()
	ctx = session.ctx

	if err := a.requireWriteBaseline(ctx, session, req.BaseRevision); err != nil {
		return EntryResult{}, err
	}
	change, entryLine, err := planEntryPatch(session, req, factText, moving)
	if err != nil {
		return EntryResult{}, err
	}
	plans, err := session.plan(MutationRequest{Changes: change})
	if err != nil {
		return EntryResult{}, err
	}
	result, err := a.commit(ctx, session, "entry-patch", MutationRequest{Agent: req.Agent, SessionID: req.SessionID, Device: req.Device}, plans)
	if err != nil {
		return EntryResult{}, err
	}
	entryPath := req.FilePath
	if moving {
		entryPath = req.MoveToFilePath
	}
	entry, entryErr := session.entryAt(entryPath, entryLine)
	a.finishWrite(session, result)
	if entryErr != nil {
		// The transaction is committed; report it next to the read failure
		// instead of pretending nothing was written.
		return EntryResult{Result: result}, entryErr
	}
	return EntryResult{Entry: entry, Result: result}, nil
}

// DeleteEntry removes one entry's physical line from its file.
func (a *App) DeleteEntry(ctx context.Context, req DeleteEntryRequest) (MutationResult, error) {
	if req.FileRevision == "" {
		return MutationResult{}, memerr.New(memerr.PreconditionRequired,
			"deleting an entry requires If-Match with the fileRevision it was read from")
	}

	session, err := a.beginWrite(ctx)
	if err != nil {
		return MutationResult{}, err
	}
	defer session.Close()
	ctx = session.ctx

	if err := a.requireWriteBaseline(ctx, session, ""); err != nil {
		return MutationResult{}, err
	}
	change, err := planEntryDelete(session, req)
	if err != nil {
		return MutationResult{}, err
	}
	// An expired time-limited entry stays visible to the delete path only after
	// its hidden period. Deleting it earlier would erase a fact the operator
	// may still be relying on; the error names the date so the retry is
	// deliberate. See docs/10-memory-lifecycle.md section 3.3.
	if err := a.requireDeleteWindow(session, req); err != nil {
		return MutationResult{}, err
	}
	plans, err := session.plan(MutationRequest{Changes: []FileChange{change}})
	if err != nil {
		return MutationResult{}, err
	}
	result, err := a.commit(ctx, session, "entry-delete", MutationRequest{Agent: req.Agent, SessionID: req.SessionID, Device: req.Device}, plans)
	if err != nil {
		return MutationResult{}, err
	}
	return a.finishWrite(session, result), nil
}

// planEntryCreate validates the target baseline and returns the single put that
// creates or appends the entry, together with the new entry's line number.
func planEntryCreate(session *writeSession, req CreateEntryRequest, factText string) (FileChange, int, error) {
	relPath, err := vault.ValidateRelPath(req.FilePath)
	if err != nil {
		return FileChange{}, 0, err
	}
	line := buildEntryLine(factText, req.Sources, time.Now().UTC().Format(entryAddedFormat))

	if req.ExpectedRevision == vault.AbsentRevision {
		content := newEntryFileContent(req.Heading, line)
		return FileChange{
			Path:             relPath,
			ExpectedRevision: vault.AbsentRevision,
			Action:           ActionPut,
			RawContent:       content,
		}, strings.Count(content, "\n"), nil
	}

	file, err := session.root.ReadFile(relPath)
	if err != nil {
		return FileChange{}, 0, err
	}
	parsed := vault.ParseFile(file.RelPath, file.FileRevision, []byte(file.RawContent))
	content, lineNumber := parsed.WithAppendedLineInSection(req.Heading, line)
	return FileChange{
		Path:             relPath,
		ExpectedRevision: req.ExpectedRevision,
		Action:           ActionPut,
		RawContent:       content,
	}, lineNumber, nil
}

// planEntryPatch returns the changes of one patch. An in-place patch is one put;
// a cross-file move is a put of the source without the line plus a put of the
// destination with the rewritten line. It also returns the new entry's line
// number in its final file.
func planEntryPatch(session *writeSession, req PatchEntryRequest, factText string, moving bool) ([]FileChange, int, error) {
	sourcePath, err := vault.ValidateRelPath(req.FilePath)
	if err != nil {
		return nil, 0, err
	}
	source, err := session.root.ReadFile(sourcePath)
	if err != nil {
		return nil, 0, err
	}
	if source.FileRevision != req.FileRevision {
		return nil, 0, memerr.New(memerr.RevisionMismatch,
			"path %q changed since it was read; reread the entry before patching it", sourcePath)
	}
	parsed := vault.ParseFile(source.RelPath, source.FileRevision, []byte(source.RawContent))
	entry, ok := findEntry(parsed, req.ID)
	if !ok {
		return nil, 0, memerr.New(memerr.NotFound,
			"entry %s is not present in %s at this revision", req.ID, sourcePath)
	}
	newLine, ok := vault.ReplaceEntryFact(entry.RawLine, factText)
	if !ok {
		return nil, 0, memerr.New(memerr.InvalidArgument, "entry %s is not a bullet line", req.ID)
	}
	// An event keeps its fact text; moving it unchanged to another file is
	// the allowed archive path.
	if entry.IsEvent() && vault.NormalizeFactText(factText) != vault.NormalizeFactText(entry.FactText) {
		return nil, 0, eventProtectedError(
			[]string{sourcePath + ": " + entry.FactText + " (added " + entry.AddedDate + ")"},
			"append a new entry that records the change instead")
	}

	if !moving {
		// Only the bullet line changes; its DetailLines stay in place.
		content, ok := parsed.WithReplacedLine(entry.LineNumber, newLine)
		if !ok {
			return nil, 0, memerr.New(memerr.NotFound, "entry %s is not present in %s", req.ID, sourcePath)
		}
		return []FileChange{{
			Path:             sourcePath,
			ExpectedRevision: source.FileRevision,
			Action:           ActionPut,
			RawContent:       content,
		}}, entry.LineNumber, nil
	}

	targetPath, err := vault.ValidateRelPath(req.MoveToFilePath)
	if err != nil {
		return nil, 0, err
	}
	// A move carries the whole block: the bullet and its DetailLines.
	sourceContent, ok := parsed.WithoutEntry(entry)
	if !ok {
		return nil, 0, memerr.New(memerr.NotFound, "entry %s is not present in %s", req.ID, sourcePath)
	}
	block := vault.EntryBlock(newLine, entry)
	changes := []FileChange{{
		Path:             sourcePath,
		ExpectedRevision: source.FileRevision,
		Action:           ActionPut,
		RawContent:       sourceContent,
	}}

	targetMeta, err := session.root.Stat(targetPath)
	if err != nil {
		return nil, 0, err
	}
	var targetContent string
	var targetLine int
	var targetRevision string
	if targetMeta.Exists {
		target, err := session.root.ReadFile(targetPath)
		if err != nil {
			return nil, 0, err
		}
		targetContent, targetLine = vault.ParseFile(targetPath, target.FileRevision, []byte(target.RawContent)).WithAppendedLine(block)
		targetRevision = target.FileRevision
	} else {
		targetContent = newEntryFileContent(headingFromPath(targetPath), block)
		targetLine = strings.Count(targetContent, "\n")
		targetRevision = vault.AbsentRevision
	}
	// The appended block ends the file, so the bullet sits above its details.
	targetLine -= len(entry.DetailLines)
	changes = append(changes, FileChange{
		Path:             targetPath,
		ExpectedRevision: targetRevision,
		Action:           ActionPut,
		RawContent:       targetContent,
	})
	return changes, targetLine, nil
}

// requireDeleteWindow refuses to delete an entry whose `until` has expired but
// whose 30-day hidden period has not finished. Entries without `until`, or with
// a future one, are deleted normally: the rule only protects time-limited
// entries from being removed in the same round they were hidden.
func (a *App) requireDeleteWindow(session *writeSession, req DeleteEntryRequest) error {
	relPath, err := vault.ValidateRelPath(req.FilePath)
	if err != nil {
		return err
	}
	file, err := session.root.ReadFile(relPath)
	if err != nil {
		return err
	}
	parsed := vault.ParseFile(file.RelPath, file.FileRevision, []byte(file.RawContent))
	entry, ok := findEntry(parsed, req.ID)
	if !ok || entry.UntilDate == "" {
		return nil
	}
	now := a.clock()
	if !vault.EntryExpired(entry.UntilDate, now) || vault.DeletionDue(entry.UntilDate, now) {
		return nil
	}
	return memerr.New(memerr.DeletionDeferred, "entry %s cannot be deleted yet: %s",
		req.ID, vault.DeletionBlockedReason(entry.UntilDate, now))
}

// planEntryDelete returns the put of the source file without the entry line.
func planEntryDelete(session *writeSession, req DeleteEntryRequest) (FileChange, error) {
	relPath, err := vault.ValidateRelPath(req.FilePath)
	if err != nil {
		return FileChange{}, err
	}
	source, err := session.root.ReadFile(relPath)
	if err != nil {
		return FileChange{}, err
	}
	if source.FileRevision != req.FileRevision {
		return FileChange{}, memerr.New(memerr.RevisionMismatch,
			"path %q changed since it was read; reread the entry before deleting it", relPath)
	}
	parsed := vault.ParseFile(source.RelPath, source.FileRevision, []byte(source.RawContent))
	entry, ok := findEntry(parsed, req.ID)
	if !ok {
		return FileChange{}, memerr.New(memerr.NotFound,
			"entry %s is not present in %s at this revision", req.ID, relPath)
	}
	if entry.IsEvent() && !req.ForceDeleteEvent {
		return FileChange{}, eventProtectedError(
			[]string{relPath + ": " + entry.FactText + " (added " + entry.AddedDate + ")"},
			"pass forceDeleteEvent to delete it deliberately")
	}
	// The whole block goes: a detail line left behind would attach itself to
	// the bullet above it.
	content, ok := parsed.WithoutEntry(entry)
	if !ok {
		return FileChange{}, memerr.New(memerr.NotFound, "entry %s is not present in %s", req.ID, relPath)
	}
	return FileChange{
		Path:             relPath,
		ExpectedRevision: source.FileRevision,
		Action:           ActionPut,
		RawContent:       content,
	}, nil
}

// entryAt reads one file after a committed transaction and returns the entry on
// the given line. The entry ID is derived from the entry's new content, so a
// rewritten fact never keeps the pre-edit ID.
func (s *writeSession) entryAt(relPath string, lineNumber int) (MemoryEntryDTO, error) {
	file, err := s.root.ReadFile(relPath)
	if err != nil {
		return MemoryEntryDTO{}, err
	}
	parsed := vault.ParseFile(file.RelPath, file.FileRevision, []byte(file.RawContent))
	for _, entry := range parsed.Entries {
		if entry.LineNumber == lineNumber {
			return toEntryDTO(entry), nil
		}
	}
	return MemoryEntryDTO{}, memerr.New(memerr.NotFound,
		"entry on line %d of %s was not found after the transaction", lineNumber, relPath)
}

func findEntry(parsed vault.ParsedFile, id string) (vault.MemoryEntry, bool) {
	for _, entry := range parsed.Entries {
		if entry.ID == id {
			return entry, true
		}
	}
	return vault.MemoryEntry{}, false
}

// requireSingleLine rejects text that would break the single-line bullet format
// of docs/02-domain-models-and-contracts.md section 1.2. A newline in a fact,
// heading or source would shift line numbers and corrupt the trailing metadata
// of every following line, so it is refused before the transaction starts.
func requireSingleLine(field, value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return memerr.New(memerr.InvalidArgument, "%s must be a single line", field)
	}
	return nil
}

// buildEntryLine builds one bullet with the recommended trailing metadata. The
// `added` date is the provided date; source values are kept verbatim.
func buildEntryLine(factText string, sources []string, added string) string {
	line := "- " + strings.TrimSpace(factText)
	parts := make([]string, 0, len(sources)+1)
	for _, source := range sources {
		if source = strings.TrimSpace(source); source != "" {
			parts = append(parts, "source: "+source)
		}
	}
	if added != "" {
		parts = append(parts, "added: "+added)
	}
	if len(parts) > 0 {
		line += " [" + strings.Join(parts, "; ") + "]"
	}
	return line
}

// newEntryFileContent builds the content of a file created for a new entry.
func newEntryFileContent(heading, entryLine string) string {
	var b strings.Builder
	if title, hashes, _ := vault.ParseHeadingSpec(heading, 1); title != "" {
		b.WriteString(hashes)
		b.WriteString(" ")
		b.WriteString(title)
		b.WriteString("\n\n")
	}
	b.WriteString(entryLine)
	b.WriteString("\n")
	return b.String()
}

// headingFromPath derives a deterministic title from a new file's base name.
func headingFromPath(relPath string) string {
	base := path.Base(relPath)
	return strings.TrimSuffix(base, path.Ext(base))
}

// appendProjectMetaToIndexLine attaches `project: <name>` to a MEMORY.md
// `## Index` bullet line. When a trailing `[...]` metadata group already
// follows the last `]]`, `; project: <name>` is inserted before its closing
// `]`; otherwise ` [project: <name>]` is appended. Any trailing `\r` is kept.
func appendProjectMetaToIndexLine(line, project string) string {
	cr := ""
	base := line
	if strings.HasSuffix(base, "\r") {
		cr = "\r"
		base = base[:len(base)-1]
	}
	trimmed := strings.TrimRight(base, " \t")
	trailingWS := base[len(trimmed):]
	afterLink := 0
	if lastLink := strings.LastIndex(trimmed, "]]"); lastLink >= 0 {
		afterLink = lastLink + 2
	}
	if strings.HasSuffix(trimmed, "]") {
		if open := strings.LastIndexByte(trimmed, '['); open >= afterLink {
			inner := trimmed[open+1 : len(trimmed)-1]
			if !strings.ContainsRune(inner, '[') {
				if strings.TrimSpace(inner) == "" {
					return trimmed[:open] + "[project: " + project + "]" + trailingWS + cr
				}
				return trimmed[:len(trimmed)-1] + "; project: " + project + "]" + trailingWS + cr
			}
		}
	}
	return trimmed + " [project: " + project + "]" + trailingWS + cr
}
