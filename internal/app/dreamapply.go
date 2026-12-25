package app

import (
	"context"
	"sort"
	"strings"

	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/state"
	"github.com/gray0128/memctl/internal/syncer"
	"github.com/gray0128/memctl/internal/vault"
)

// This file implements the explicit Dreaming apply of stage D-2. It loads a
// persisted, already-reviewed proposal, hands its ordered change set to the
// managed write transaction app.Apply and records the resulting commit on the
// proposal. It never reruns the model and never modifies the main repository
// before the transaction commits. See
// docs/03-workflows-and-dataflows.md section 6 steps 6-7 and
// docs/02-domain-models-and-contracts.md section 3 (app.ApplyDream).

// ApplyDream applies one reviewed Dreaming proposal. The caller quotes the
// proposalId and the patchHash it saw; a stale baseline marks the proposal
// stale and changes nothing. A repeated apply returns the original commit
// instead of committing twice.
func (a *App) ApplyDream(ctx context.Context, proposalID, patchHash string) (MutationResult, error) {
	service := a.dreamService()
	proposal, err := service.Load(ctx, proposalID)
	if err != nil {
		return MutationResult{}, err
	}
	switch proposal.Status {
	case dream.StatusApplied:
		return a.repeatedDreamApply(ctx, service, proposal, patchHash)
	case dream.StatusStale:
		return MutationResult{}, staleProposal(proposalID)
	case dream.StatusGenerating, dream.StatusFailed:
		return MutationResult{}, memerr.New(memerr.InvalidArgument,
			"proposal %s is %s and cannot be applied; generate a new proposal", proposalID, proposal.Status)
	}

	plan, err := service.PrepareApply(ctx, proposalID, patchHash)
	if err != nil {
		// A concurrent apply may have completed between the load above and the
		// status gate. Return its result instead of an error.
		if applied, ok := a.appliedDreamResult(ctx, service, proposalID); ok {
			return applied, nil
		}
		return MutationResult{}, err
	}

	// Review-only proposals (reviewedSessionIndices with no file edits) still
	// revalidate the repository baseline under lock, mark reviewed digests as
	// consumed, and transition to applied without creating an empty Git commit.
	if len(plan.Changes) == 0 {
		session, err := a.beginWrite(ctx)
		if err != nil {
			return MutationResult{}, err
		}
		status, err := git.StatusPorcelain(session.ctx, session.repoPath)
		if err != nil {
			session.Close()
			return MutationResult{}, err
		}
		if status != "" {
			session.Close()
			return MutationResult{}, memerr.New(memerr.ExternalChanges,
				"the repository has staged, unstaged or untracked changes; commit them with `memctl sync --capture` after stopping other writers")
		}
		current, err := a.repoRevision(session.ctx, session)
		session.Close()
		if err != nil {
			return MutationResult{}, err
		}
		if plan.BaseRevision != "" && current != plan.BaseRevision {
			if markErr := service.MarkStale(ctx, proposalID); markErr != nil {
				return MutationResult{}, markErr
			}
			return MutationResult{}, staleProposal(proposalID)
		}
		if err := service.MarkApplied(ctx, proposalID, ""); err != nil {
			if applied, ok := a.appliedDreamResult(ctx, service, proposalID); ok {
				return applied, nil
			}
			return MutationResult{}, err
		}
		result := MutationResult{
			ChangedFiles: []string{},
			SyncState:    a.cachedSyncState(),
		}
		a.consumeDreamCorpus(ctx, service, proposalID, &result)
		return result, nil
	}

	// Reconcile an earlier attempt before starting a new one. A completed
	// transaction record proves the commit happened; an unfinished record is
	// rolled back so the retry commits a clean change set.
	found, recovered, err := a.reconcileDreamApply(ctx, proposalID)
	if err != nil {
		return MutationResult{}, err
	}
	if found {
		if proposal.Status != dream.StatusApplied {
			if markErr := service.MarkApplied(ctx, proposalID, recovered.Commit); markErr != nil {
				return recovered, markErr
			}
		}
		// The reconciled commit was never followed by the normal post-commit
		// bookkeeping, so trigger the best-effort sync here.
		a.triggerBackgroundSync()
		return recovered, nil
	}

	// The proposal is the documented place for bulk cleanup, so it must obey the
	// same 30-day hidden period as a single entry delete. Check before the
	// status moves to applying so a refused proposal stays ready for a later
	// regeneration. Under the same lock, reconcile MEMORY.md when concurrent
	// writes only appended pure navigation links inside `## Index`.
	session, err := a.beginWrite(ctx)
	if err != nil {
		return MutationResult{}, err
	}
	status, err := git.StatusPorcelain(session.ctx, session.repoPath)
	if err != nil {
		session.Close()
		return MutationResult{}, err
	}
	if status != "" {
		session.Close()
		return MutationResult{}, memerr.New(memerr.ExternalChanges,
			"the repository has staged, unstaged or untracked changes; commit them with `memctl sync --capture` after stopping other writers")
	}
	mergedOK, err := a.reconcileMemoryIndexChange(session, &plan)
	if err != nil {
		session.Close()
		return MutationResult{}, err
	}
	if !mergedOK {
		session.Close()
		if markErr := service.MarkStale(ctx, proposalID); markErr != nil {
			return MutationResult{}, markErr
		}
		return MutationResult{}, staleProposal(proposalID)
	}
	if err := a.requireDreamDeleteWindow(session, plan); err != nil {
		session.Close()
		return MutationResult{}, err
	}
	// Apply below refuses the same change; checking here keeps a refused
	// proposal ready instead of moving it to applying first.
	if err := requireDreamEventsKept(session.root, plan); err != nil {
		session.Close()
		return MutationResult{}, err
	}
	session.Close()

	if err := service.MarkApplying(ctx, proposalID); err != nil {
		if applied, ok := a.appliedDreamResult(ctx, service, proposalID); ok {
			return applied, nil
		}
		return MutationResult{}, err
	}
	source := a.localSource()
	result, err := a.Apply(ctx, MutationRequest{
		// Validate per-file ExpectedRevision instead of whole-repo BaseRevision
		// so unrelated concurrent commits never invalidate this proposal.
		BaseRevision:         "",
		DreamProposalID:      proposalID,
		Operation:            "dream apply",
		Agent:                source.Agent,
		SessionID:            source.SessionID,
		Device:               source.Device,
		Changes:              dreamFileChanges(plan),
		allowedEventRemovals: plan.AllowedEventRemovals,
	})
	if err != nil {
		// A lost race is only signalled by RevisionMismatch. ExternalChanges
		// means the worktree is dirty, which is retryable and must not destroy a
		// valid proposal.
		if dreamBaselineError(err) {
			if foundAgain, concurrent, rerr := a.reconcileDreamApply(ctx, proposalID); rerr == nil && foundAgain {
				_ = service.MarkApplied(ctx, proposalID, concurrent.Commit)
				a.triggerBackgroundSync()
				return concurrent, nil
			}
			if applied, ok := a.appliedDreamResult(ctx, service, proposalID); ok {
				return applied, nil
			}
			if markErr := service.MarkStale(ctx, proposalID); markErr != nil {
				return result, markErr
			}
			return result, staleProposal(proposalID)
		}
		if code, ok := memerr.As(err); !ok || code.Code != memerr.RecoveryRequired {
			// A post-commit failure (for example a hook changing the committed
			// path set) can still leave a proven commit. Only a result that
			// carries a commit proves one; a failure before the commit must keep
			// its recovery record so a later retry can detect a manual edit.
			if result.Commit != "" {
				if foundAgain, concurrent, rerr := a.reconcileDreamApply(ctx, proposalID); rerr == nil && foundAgain {
					_ = service.MarkApplied(ctx, proposalID, concurrent.Commit)
					a.triggerBackgroundSync()
					return concurrent, nil
				}
			}
			_ = service.MarkReady(ctx, proposalID)
		}
		return result, err
	}
	if err := service.MarkApplied(ctx, proposalID, result.Commit); err != nil {
		return result, err
	}
	// The commit is the documented precondition of the consumption write-back:
	// only now may the digests a local proposal cited be marked as mined.
	a.consumeDreamCorpus(ctx, service, proposalID, &result)
	// Best-effort cleanup of the completed transaction record the apply kept
	// for reconciliation. It does not block on a concurrent background sync.
	a.clearDreamRecords(ctx, proposalID)
	return result, nil
}

// repeatedDreamApply builds the idempotent result of an already-applied
// proposal. It still requires the quoted hash to match so a caller cannot use a
// reviewed proposal id with an unrelated hash, and it cleans up any completed
// transaction record left by a crash after the status write.
func (a *App) repeatedDreamApply(ctx context.Context, service *dream.Service, proposal dream.Proposal, patchHash string) (MutationResult, error) {
	if patchHash != "" && proposal.PatchHash != "" && patchHash != proposal.PatchHash {
		return MutationResult{}, memerr.New(memerr.InvalidArgument,
			"the patch hash does not match proposal %s", proposal.ProposalID)
	}
	a.clearDreamRecords(ctx, proposal.ProposalID)
	result := dreamAppliedResult(proposal, a.cachedSyncState())
	// A repeated apply still completes an interrupted write-back before
	// returning the original commit; an already consumed digest is untouched.
	a.consumeDreamCorpus(ctx, service, proposal.ProposalID, &result)
	return result, nil
}

// appliedDreamResult re-reads a proposal after a lost status transition and
// returns its idempotent result when it is already applied. ok is false when
// the proposal is not applied or cannot be read.
func (a *App) appliedDreamResult(ctx context.Context, service *dream.Service, proposalID string) (MutationResult, bool) {
	fresh, err := service.Load(ctx, proposalID)
	if err != nil || fresh.Status != dream.StatusApplied {
		return MutationResult{}, false
	}
	return dreamAppliedResult(fresh, a.cachedSyncState()), true
}

// cachedSyncState reports the persisted remote state without taking the
// repository lock. The idempotent repeat-apply result cannot open a
// transaction, so it must not claim a state that was never computed.
func (a *App) cachedSyncState() string {
	cache := state.OpenCache(a.cfg.StateDir, config.RepoID(a.cfg.RepoPath))
	record, ok, err := cache.LoadSync()
	if err != nil || !ok || record.RemoteState == "" {
		return syncer.StateLocalOnly
	}
	return record.RemoteState
}

// clearDreamRecords deletes the completed transaction records a successful
// apply kept for reconciliation. It takes the repository lock without waiting
// so a background sync that already holds it is never stalled; a skipped
// cleanup only leaves a small completed record behind.
func (a *App) clearDreamRecords(ctx context.Context, proposalID string) {
	session, err := a.beginLocked(ctx, false, false, true)
	if err != nil {
		return
	}
	defer session.Close()
	records, err := session.store.List()
	if err != nil {
		return
	}
	for _, record := range records {
		if record.ProposalID == proposalID && record.Completed {
			_ = session.store.Delete(record.ID)
		}
	}
}

// consumeDreamCorpus writes consumedBy/consumedRevision for the digests of a
// local proposal. It is best effort: a failure is reported as a warning on the
// result because the commit already happened and cannot be undone, and the next
// apply retries the write-back. See docs/12-session-corpus-dreaming.md section
// 2.3 step 4.
func (a *App) consumeDreamCorpus(ctx context.Context, service *dream.Service, proposalID string, result *MutationResult) {
	consume, err := service.ConsumeCorpusDigests(proposalID)
	if err != nil {
		result.Warnings = append(result.Warnings,
			"the session digests were not marked as consumed: "+err.Error())
		return
	}
	for _, skipped := range consume.Skipped {
		result.Warnings = append(result.Warnings,
			"a session digest changed or disappeared after the proposal was built and was not marked as consumed: "+skipped)
	}
}

// reconcileDreamApply inspects every transaction recorded for one proposal.
// It returns found when a completed record already proves the commit, restores
// the pre-images of an unfinished record and deletes each reconciled record.
func (a *App) reconcileDreamApply(ctx context.Context, proposalID string) (found bool, result MutationResult, err error) {
	session, err := a.beginLocked(ctx, false, false, false)
	if err != nil {
		return false, MutationResult{}, err
	}
	defer session.Close()
	ctx = session.ctx

	records, err := session.store.List()
	if err != nil {
		return false, MutationResult{}, err
	}
	for _, record := range records {
		if record.ProposalID != proposalID {
			continue
		}
		if record.Completed && record.Commit != "" {
			if err := session.store.Delete(record.ID); err != nil {
				return false, MutationResult{}, err
			}
			result := session.dreamResult(record, record.Commit)
			// The crashed process never reached persistLocalCommit, so mark the
			// cache pending for the recovered commit here.
			a.persistLocalCommit(session, result)
			return true, result, nil
		}
		described, err := session.describe(ctx, record)
		if err != nil {
			return false, MutationResult{}, err
		}
		if described.Resolved && described.Commit != "" {
			if err := session.store.Delete(record.ID); err != nil {
				return false, MutationResult{}, err
			}
			result := session.dreamResult(record, described.Commit)
			a.persistLocalCommit(session, result)
			return true, result, nil
		}
		if described.Reason != "" {
			return false, MutationResult{}, memerr.New(memerr.RecoveryRequired,
				"the interrupted apply of proposal %s needs manual recovery: %s", proposalID, described.Reason)
		}
		// Restore only the files that are still exactly the planned content.
		// A file edited by hand after the interruption is never overwritten,
		// matching the W06 rule of `memctl recover`.
		var selected []state.PathRecord
		var manual []string
		for index, file := range described.Files {
			switch file.State {
			case RecoverFileModified:
				manual = append(manual, file.Path)
			case RecoverFilePlanned:
				selected = append(selected, record.Paths[index])
			}
		}
		if len(manual) > 0 {
			return false, MutationResult{}, memerr.New(memerr.RecoveryRequired,
				"the interrupted apply of proposal %s left files that were then edited by hand: %s; run `memctl recover --status`",
				proposalID, strings.Join(manual, ", "))
		}
		if err := session.restoreSelected(ctx, record, selected); err != nil {
			return false, MutationResult{}, memerr.Wrap(memerr.RecoveryRequired, err,
				"cannot roll back the interrupted apply of proposal %s", proposalID)
		}
		if err := session.store.Delete(record.ID); err != nil {
			return false, MutationResult{}, err
		}
		return false, MutationResult{}, nil
	}
	return false, MutationResult{}, nil
}

// dreamResult builds the repeated-apply result from a reconciled transaction.
func (s *writeSession) dreamResult(record state.Transaction, commit string) MutationResult {
	return MutationResult{
		TransactionID: record.ID,
		Commit:        commit,
		ChangedFiles:  record.AffectedPaths(),
		SyncState:     s.remoteStateAfterCommit(s.ctx),
	}
}

// dreamFileChanges maps the validated proposal changes to the managed write
// change set of app.Apply.
func dreamFileChanges(plan dream.ApplyPlan) []FileChange {
	changes := make([]FileChange, 0, len(plan.Changes))
	for _, change := range plan.Changes {
		action := ActionPut
		if change.Action == dream.ChangeDelete {
			action = ActionDelete
		}
		changes = append(changes, FileChange{
			Path:             change.Path,
			ExpectedRevision: change.ExpectedRevision,
			Action:           action,
			RawContent:       change.Content,
		})
	}
	return changes
}

// dreamBaselineError reports whether err means the repository moved past the
// proposal baseline. Only a revision mismatch proves that: a dirty worktree
// (EXTERNAL_CHANGES) is retryable and must not turn a reviewed proposal into a
// terminal stale record.
func dreamBaselineError(err error) bool {
	code, ok := memerr.As(err)
	if !ok {
		return false
	}
	return code.Code == memerr.RevisionMismatch
}

// dreamAppliedResult builds the idempotent result of an already-applied
// proposal.
func dreamAppliedResult(proposal dream.Proposal, syncState string) MutationResult {
	files := make([]string, 0, len(proposal.Changes))
	for _, change := range proposal.Changes {
		files = append(files, change.Path)
	}
	return MutationResult{Commit: proposal.AppliedCommit, ChangedFiles: files, SyncState: syncState}
}

// staleProposal is the shared rejection of an expired proposal.
func staleProposal(proposalID string) error {
	return memerr.New(memerr.ProposalStale,
		"proposal %s was generated against an older repository revision; generate a new proposal", proposalID)
}

// reconcileMemoryIndexChange checks whether MEMORY.md is an update in plan
// whose on-disk FileRevision drifted from ExpectedRevision. When the sole diff
// from plan.BaseHead:MEMORY.md to the on-disk file consists of pure navigation
// link bullet lines appended to `## Index`, those lines are idempotently merged
// into the planned content and ExpectedRevision is advanced to the current
// on-disk revision. Returns ok=false when the drift is incompatible.
func (a *App) reconcileMemoryIndexChange(session *writeSession, plan *dream.ApplyPlan) (bool, error) {
	for i := range plan.Changes {
		change := &plan.Changes[i]
		if change.Path != vault.EntryPointName || change.Action != dream.ChangeUpdate {
			continue
		}
		currentFile, err := session.root.ReadFile(vault.EntryPointName)
		if err != nil {
			return false, nil
		}
		if currentFile.FileRevision == change.ExpectedRevision {
			return true, nil
		}
		if plan.BaseHead == "" {
			return false, nil
		}
		baseEntry, exists, err := git.LookupTreeEntry(session.ctx, session.repoPath, plan.BaseHead, vault.EntryPointName)
		if err != nil || !exists {
			return false, nil
		}
		baseBlob, err := git.ReadBlob(session.ctx, session.repoPath, baseEntry.Object)
		if err != nil {
			return false, nil
		}
		if vault.FileRevision(baseEntry.Mode, baseBlob) != change.ExpectedRevision {
			return false, nil
		}
		managedPaths, err := session.root.ListManaged()
		if err != nil {
			return false, err
		}
		deletedPaths, afterPaths := buildProposalPathSets(managedPaths, plan.Changes)
		merged, ok := mergeAppendedMemoryIndexChecked(string(baseBlob), currentFile.RawContent, change.Content, deletedPaths, afterPaths)
		if !ok {
			return false, nil
		}
		change.Content = merged
		change.ExpectedRevision = currentFile.FileRevision
		return true, nil
	}
	return true, nil
}

func buildProposalPathSets(managedPaths []string, changes []dream.ApplyChange) (deletedPaths, afterPaths map[string]bool) {
	deletedPaths = map[string]bool{}
	afterPaths = make(map[string]bool, len(managedPaths)+len(changes))
	for _, rel := range managedPaths {
		afterPaths[rel] = true
	}
	for _, change := range changes {
		if change.Action == dream.ChangeDelete {
			deletedPaths[change.Path] = true
			delete(afterPaths, change.Path)
			continue
		}
		afterPaths[change.Path] = true
	}
	return deletedPaths, afterPaths
}

// mergeAppendedMemoryIndex verifies that the only difference between base and
// current consists of pure navigation link bullet lines (`- [[...]]...` or
// `* [[...]]...`) newly appended at the end of `## Index`. When verified, it
// idempotently merges those lines into proposed.
func mergeAppendedMemoryIndex(base, current, proposed string) (string, bool) {
	return mergeAppendedMemoryIndexChecked(base, current, proposed, nil, nil)
}

// mergeAppendedMemoryIndexChecked enforces the same pure-index rules as
// mergeAppendedMemoryIndex and additionally rejects links targeting cold
// archives, files deleted by the proposal, or targets absent from afterPaths
// when afterPaths is provided.
func mergeAppendedMemoryIndexChecked(base, current, proposed string, deletedPaths, afterPaths map[string]bool) (string, bool) {
	if base == current {
		return proposed, true
	}
	baseLines := splitNormalizedDreamLines(base)
	currentLines := splitNormalizedDreamLines(current)
	if len(currentLines) <= len(baseLines) {
		return "", false
	}

	prefixLen := 0
	for prefixLen < len(baseLines) && prefixLen < len(currentLines) && baseLines[prefixLen] == currentLines[prefixLen] {
		prefixLen++
	}
	suffixLen := 0
	for prefixLen+suffixLen < len(baseLines) && prefixLen+suffixLen < len(currentLines) &&
		baseLines[len(baseLines)-1-suffixLen] == currentLines[len(currentLines)-1-suffixLen] {
		suffixLen++
	}
	if prefixLen+suffixLen != len(baseLines) {
		return "", false
	}

	baseParsed := vault.ParseFile(vault.EntryPointName, "", []byte(base))
	if !baseParsed.HasHeading("## Index") {
		return "", false
	}
	if !strings.EqualFold(strings.TrimSpace(baseParsed.EnclosingHeadingBefore(prefixLen)), "## Index") {
		return "", false
	}
	for i := prefixLen; i < len(baseLines); i++ {
		if strings.TrimSpace(baseLines[i]) == "" {
			continue
		}
		if vault.IsHeadingLine(baseLines[i]) {
			break
		}
		return "", false
	}

	var deletedIdx *vault.LinkIndex
	if len(deletedPaths) > 0 {
		deletedIdx = vault.NewLinkIndex(sortedTrueKeys(deletedPaths))
	}
	var afterIdx *vault.LinkIndex
	if afterPaths != nil {
		afterIdx = vault.NewLinkIndex(sortedTrueKeys(afterPaths))
	}

	addedLines := currentLines[prefixLen : len(currentLines)-suffixLen]
	var newIndexBullets []indexLinkBullet
	for _, line := range addedLines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		bullet, ok := parseIndexLinkBullet(line)
		if !ok {
			return "", false
		}
		if !indexTargetAllowed(bullet.rawTarget, deletedPaths, deletedIdx, afterIdx) {
			return "", false
		}
		newIndexBullets = append(newIndexBullets, bullet)
	}
	if len(newIndexBullets) == 0 {
		return "", false
	}

	proposedParsed := vault.ParseFile(vault.EntryPointName, "", []byte(proposed))
	if !proposedParsed.HasHeading("## Index") {
		return "", false
	}
	merged := proposed
	for _, bullet := range newIndexBullets {
		merged = mergeIndexBulletIntoSection(merged, bullet, afterIdx)
	}
	return merged, true
}

func sortedTrueKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k, ok := range m {
		if ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func indexTargetAllowed(rawTarget string, deletedPaths map[string]bool, deletedIdx, afterIdx *vault.LinkIndex) bool {
	if isArchiveIndexTarget(rawTarget, "") {
		return false
	}
	norm := normalizeDreamWikiTarget(rawTarget)
	for rel, deleted := range deletedPaths {
		if deleted && normalizeDreamWikiTarget(rel) == norm {
			return false
		}
	}
	if afterIdx != nil {
		res := afterIdx.Resolve(rawTarget)
		if res.ResolvedPath == "" || isArchiveIndexTarget(rawTarget, res.ResolvedPath) {
			return false
		}
		if deletedPaths[res.ResolvedPath] {
			return false
		}
		return true
	}
	if deletedIdx != nil {
		if res := deletedIdx.Resolve(rawTarget); res.ResolvedPath != "" {
			return false
		}
	}
	return true
}

func isArchiveIndexTarget(rawTarget, resolvedPath string) bool {
	if resolvedPath != "" && vault.IsArchiveNotePath(resolvedPath) {
		return true
	}
	clean := strings.TrimPrefix(strings.TrimSpace(rawTarget), "./")
	clean = strings.TrimPrefix(clean, "/")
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
	if !hasExt {
		return vault.IsArchiveNotePath(clean + ".md")
	}
	return false
}

func splitNormalizedDreamLines(text string) []string {
	if text == "" {
		return nil
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	if strings.HasSuffix(normalized, "\n") {
		normalized = normalized[:len(normalized)-1]
	}
	return strings.Split(normalized, "\n")
}

type indexLinkBullet struct {
	bulletPrefix   string
	linkSpan       string
	rawTarget      string
	summary        string
	project        string
	bodyBeforeMeta string
	line           string
}

func isPureIndexLinkBullet(line string) bool {
	_, ok := parseIndexLinkBullet(line)
	return ok
}

func parseIndexLinkBullet(line string) (indexLinkBullet, bool) {
	if !strings.HasPrefix(line, "- ") && !strings.HasPrefix(line, "* ") {
		return indexLinkBullet{}, false
	}
	bulletPrefix := line[:2]
	body := strings.TrimSpace(line[2:])
	if !strings.HasPrefix(body, "[[") {
		return indexLinkBullet{}, false
	}
	closeIdx := strings.Index(body, "]]")
	if closeIdx <= 2 {
		return indexLinkBullet{}, false
	}
	linkSpan := body[:closeIdx+2]
	parsed := vault.ParseFile(vault.EntryPointName, "", []byte("- "+body+"\n"))
	if len(parsed.Links) != 1 || parsed.Links[0].LineNumber != 1 {
		return indexLinkBullet{}, false
	}
	rawTarget := parsed.Links[0].RawTarget
	if normalizeDreamWikiTarget(rawTarget) == "" || isArchiveIndexTarget(rawTarget, "") {
		return indexLinkBullet{}, false
	}
	if !isCleanIndexText(body) || !isCleanIndexText(rawTarget) {
		return indexLinkBullet{}, false
	}

	factPart, metaSuffix := vault.SplitFactAndMetadata(body)
	if len(factPart) < closeIdx+2 {
		return indexLinkBullet{}, false
	}
	project := ""
	if metaSuffix != "" {
		if len(parsed.Entries) != 1 || len(parsed.Entries[0].Metadata) == 0 {
			return indexLinkBullet{}, false
		}
		for _, meta := range parsed.Entries[0].Metadata {
			key := strings.ToLower(strings.TrimSpace(meta.Key))
			val := strings.TrimSpace(meta.Value)
			if key != "project" || project != "" || val == "" {
				return indexLinkBullet{}, false
			}
			if strings.ContainsAny(val, "[];\r\n") || !isCleanIndexText(val) {
				return indexLinkBullet{}, false
			}
			project = val
		}
	}

	rest := strings.TrimSpace(factPart[closeIdx+2:])
	summary := ""
	if rest != "" {
		var afterSep string
		switch {
		case strings.HasPrefix(rest, "—"):
			afterSep = strings.TrimPrefix(rest, "—")
		case strings.HasPrefix(rest, "–"):
			afterSep = strings.TrimPrefix(rest, "–")
		case strings.HasPrefix(rest, "-"):
			afterSep = strings.TrimPrefix(rest, "-")
		case strings.HasPrefix(rest, ":"):
			afterSep = strings.TrimPrefix(rest, ":")
		default:
			return indexLinkBullet{}, false
		}
		summary = strings.TrimSpace(afterSep)
		if summary == "" || strings.ContainsAny(summary, "[]") || !isCleanIndexText(summary) {
			return indexLinkBullet{}, false
		}
	}
	return indexLinkBullet{
		bulletPrefix:   bulletPrefix,
		linkSpan:       linkSpan,
		rawTarget:      rawTarget,
		summary:        summary,
		project:        project,
		bodyBeforeMeta: bulletPrefix + strings.TrimSpace(factPart),
		line:           line,
	}, true
}

func isCleanIndexText(text string) bool {
	cleaned := corpus.Clean(text)
	if corpus.Suspicious(doctor.ContainsSuspiciousInstruction, text, cleaned) {
		return false
	}
	return cleaned == text && corpus.Redact(cleaned) == cleaned
}

func mergeIndexBulletIntoSection(content string, incoming indexLinkBullet, afterIdx *vault.LinkIndex) string {
	parsed := vault.ParseFile(vault.EntryPointName, "", []byte(content))
	incomingNorm := normalizeDreamWikiTarget(incoming.rawTarget)
	incomingResolved := ""
	if afterIdx != nil {
		incomingResolved = afterIdx.Resolve(incoming.rawTarget).ResolvedPath
	}

	matchLine := 0
	for _, link := range parsed.Links {
		if !strings.EqualFold(strings.TrimSpace(parsed.EnclosingHeadingBefore(link.LineNumber)), "## Index") {
			continue
		}
		if normalizeDreamWikiTarget(link.RawTarget) == incomingNorm {
			matchLine = link.LineNumber
			break
		}
		if incomingResolved != "" && afterIdx != nil && afterIdx.Resolve(link.RawTarget).ResolvedPath == incomingResolved {
			matchLine = link.LineNumber
			break
		}
	}
	if matchLine == 0 {
		merged, _ := parsed.WithAppendedLineInSection("## Index", incoming.line)
		return merged
	}

	existingText := ""
	for _, l := range parsed.Lines {
		if l.Number == matchLine {
			existingText = l.Text
			break
		}
	}
	existing, ok := parseIndexLinkBullet(existingText)
	if !ok {
		return content
	}
	needSummary := existing.summary == "" && incoming.summary != ""
	needProject := existing.project == "" && incoming.project != ""
	if !needSummary && !needProject {
		return content
	}
	var rebuilt string
	if needSummary {
		rebuilt = existing.bulletPrefix + existing.linkSpan + " — " + incoming.summary
		project := existing.project
		if needProject {
			project = incoming.project
		}
		if project != "" {
			rebuilt += " [project: " + project + "]"
		}
	} else {
		rebuilt = existing.bodyBeforeMeta + " [project: " + incoming.project + "]"
	}
	updated, ok := parsed.WithReplacedLine(matchLine, rebuilt)
	if !ok {
		return content
	}
	return updated
}

func normalizeDreamWikiTarget(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "./")
	trimmed = strings.TrimPrefix(trimmed, "/")
	trimmed = strings.TrimSuffix(trimmed, ".md")
	trimmed = strings.TrimSuffix(trimmed, ".markdown")
	return trimmed
}
