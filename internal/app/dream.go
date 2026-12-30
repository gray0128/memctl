package app

import (
	"context"
	"os"

	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/vault"
)

// suspiciousMatcher adapts the doctor prompt-injection detector to the corpus
// and Dreaming screening callbacks, so the phrase list has one owner.
func suspiciousMatcher() func(string) bool {
	return doctor.ContainsSuspiciousInstruction
}

// Dreaming is the explicit, user-triggered memory-organization workflow of
// docs/03-workflows-and-dataflows.md section 6. The application service only
// forwards to internal/dream; the proposal is persisted by that package and
// never touches the main repository until stage D-2 applies it explicitly.

// dreamService lazily builds and then reuses the Dreaming service.
func (a *App) dreamService() *dream.Service {
	a.dreamMu.Lock()
	defer a.dreamMu.Unlock()
	if a.dreamSvc == nil {
		a.dreamSvc = dream.NewService(dream.Source{
			RepoPath: config.Canonical(a.cfg.RepoPath),
			RepoID:   config.RepoID(a.cfg.RepoPath),
			StateDir: a.cfg.StateDir,
		})
	}
	return a.dreamSvc
}

// SetDreamService replaces the Dreaming service. Tests use it to inject a
// deterministic service; production code leaves it unset.
func (a *App) SetDreamService(service *dream.Service) {
	a.dreamMu.Lock()
	a.dreamSvc = service
	a.dreamMu.Unlock()
}

// SetCommitSource records the provenance of the commits memctl performs itself:
// repository initialization, an applied proposal and an audit revert. The CLI
// and the UI server set it from the host environment, so those commits appear in
// the audit view with a recorded source instead of an unattributed placeholder.
func (a *App) SetCommitSource(source git.Source) {
	a.dreamMu.Lock()
	defer a.dreamMu.Unlock()
	a.commitSource = source
}

// snapshotHead resolves the current branch commit without acquiring the
// repository lock. An unreadable repository yields an empty string so callers
// fail open on read-only drift hints.
func (a *App) snapshotHead(ctx context.Context) string {
	head, _ := git.SnapshotCommit(ctx, config.Canonical(a.cfg.RepoPath), "")
	return head
}

// isProposalHeadDrifted reports whether a ready proposal's baseHead differs
// from the repository's current branch commit.
func isProposalHeadDrifted(p dream.Proposal, currentHead string) bool {
	return p.Status == dream.StatusReady && currentHead != "" && p.BaseHead != "" && p.BaseHead != currentHead
}

// isProposalTargetDrifted reports whether any target file in a ready proposal
// drifted from its baseline in a way that cannot be safely reconciled by
// merging newly appended MEMORY.md ## Index navigation links. It is lock-free
// and read-only.
func (a *App) isProposalTargetDrifted(ctx context.Context, p dream.Proposal, currentHead string) bool {
	if !isProposalHeadDrifted(p, currentHead) {
		return false
	}
	if len(p.Changes) == 0 {
		return true
	}
	repoPath := config.Canonical(a.cfg.RepoPath)
	for _, change := range p.Changes {
		entry, exists, err := git.LookupTreeEntry(ctx, repoPath, currentHead, change.Path)
		if err != nil {
			return true
		}
		if change.Action == dream.ChangeCreate {
			if exists {
				return true
			}
			continue
		}
		if !exists {
			return true
		}
		currentBlob, err := git.ReadBlob(ctx, repoPath, entry.Object)
		if err != nil {
			return true
		}
		currentRev := vault.FileRevision(entry.Mode, currentBlob)
		if currentRev == change.BaseRevision {
			continue
		}
		if change.Path == vault.EntryPointName && change.Action == dream.ChangeUpdate && p.BaseHead != "" {
			baseEntry, baseExists, berr := git.LookupTreeEntry(ctx, repoPath, p.BaseHead, vault.EntryPointName)
			if berr != nil || !baseExists {
				return true
			}
			baseBlob, berr := git.ReadBlob(ctx, repoPath, baseEntry.Object)
			if berr != nil || vault.FileRevision(baseEntry.Mode, baseBlob) != change.BaseRevision {
				return true
			}
			proposedMem := string(baseBlob)
			var plannedChanges []dream.ApplyChange
			if p.PatchHash != "" {
				if plan, perr := a.dreamService().PrepareApply(ctx, p.ProposalID, p.PatchHash); perr == nil {
					plannedChanges = plan.Changes
					for _, pc := range plan.Changes {
						if pc.Path == vault.EntryPointName && pc.Action == dream.ChangeUpdate {
							proposedMem = pc.Content
							break
						}
					}
				}
			}
			var deletedPaths, afterPaths map[string]bool
			if entries, lerr := git.ListTreeEntries(ctx, repoPath, currentHead); lerr == nil {
				var currentPaths []string
				for _, te := range entries {
					if te.Type == "blob" && vault.ClassifyKind(te.Path) == vault.KindMarkdown {
						currentPaths = append(currentPaths, te.Path)
					}
				}
				if len(plannedChanges) > 0 {
					deletedPaths, afterPaths = buildProposalPathSets(currentPaths, plannedChanges)
				} else {
					deletedPaths = map[string]bool{}
					afterPaths = make(map[string]bool, len(currentPaths)+len(p.Changes))
					for _, rel := range currentPaths {
						afterPaths[rel] = true
					}
					for _, pc := range p.Changes {
						if pc.Action == dream.ChangeDelete {
							deletedPaths[pc.Path] = true
							delete(afterPaths, pc.Path)
						} else {
							afterPaths[pc.Path] = true
						}
					}
				}
			}
			if _, ok := mergeAppendedMemoryIndexChecked(string(baseBlob), string(currentBlob), proposedMem, deletedPaths, afterPaths); ok {
				continue
			}
		}
		return true
	}
	return false
}

// DreamProposal returns one stored proposal.
func (a *App) DreamProposal(ctx context.Context, proposalID string) (dream.Proposal, error) {
	proposal, err := a.dreamService().Load(ctx, proposalID)
	if err != nil {
		return dream.Proposal{}, err
	}
	if proposal.Status == dream.StatusReady && proposal.BaseHead != "" {
		currentHead := a.snapshotHead(ctx)
		if isProposalHeadDrifted(proposal, currentHead) {
			proposal.HeadDrifted = true
			if a.isProposalTargetDrifted(ctx, proposal, currentHead) {
				proposal.TargetDrifted = true
			}
		}
	}
	return proposal, nil
}

// ApplyDream applies one reviewed proposal through the managed write
// transaction. See app.ApplyDream in dreamapply.go.

// LocalDreaming is the local current-agent interactive path of
// docs/12-session-corpus-dreaming.md section 2.3: prepare fixes a local baseline
// and returns the memory files, the static diagnosis and the unconsumed session
// digests; propose validates the structured candidates and persists a
// `local-agent` proposal. Neither entry point requires a remote, and neither
// writes the main repository.

// DreamPrepareLocal returns the bundle the current agent organizes from. The
// caller identity refreshes its own session digest first and the store sweep
// adds the recent sessions of the project.
func (a *App) DreamPrepareLocal(ctx context.Context, req dream.PrepareRequest) (dream.DreamPrepareBundle, error) {
	service := a.dreamService()
	service.SuspiciousMatcher = suspiciousMatcher()
	service.SessionWroteMemory = a.sessionWroteMemory
	if req.Cwd == "" {
		req.Cwd = a.cfg.RepoPath
		if dir, err := os.Getwd(); err == nil {
			req.Cwd = dir
		}
	}
	return service.PrepareLocal(ctx, req)
}

// DreamProposeLocal validates one structured proposal input and persists it.
func (a *App) DreamProposeLocal(ctx context.Context, input dream.DreamProposeInput) (dream.ProposeResult, error) {
	service := a.dreamService()
	service.SuspiciousMatcher = suspiciousMatcher()
	return service.ProposeLocal(ctx, input)
}

// DreamList returns the persisted proposals in createdAt order descending. The
// internal apply input and the corpus digests stay on disk.
func (a *App) DreamList(ctx context.Context, limit int) ([]dream.Proposal, error) {
	// A scan is read-only and needs no repository precondition beyond the
	// configured state root, so a repository with an unfinished transaction can
	// still list the proposals that were already generated.
	proposals := a.dreamService().List(limit)
	hasReady := false
	for _, p := range proposals {
		if p.Status == dream.StatusReady && p.BaseHead != "" {
			hasReady = true
			break
		}
	}
	if hasReady {
		currentHead := a.snapshotHead(ctx)
		for i := range proposals {
			if isProposalHeadDrifted(proposals[i], currentHead) {
				proposals[i].HeadDrifted = true
				if a.isProposalTargetDrifted(ctx, proposals[i], currentHead) {
					proposals[i].TargetDrifted = true
				}
			}
		}
	}
	return proposals, nil
}

// PruneDreamCorpus deterministically removes unconsumed session digests
// matching opts from the local corpus cache while preserving consumed audit
// records. It never accesses the network or modifies the memory repository.
func (a *App) PruneDreamCorpus(opts corpus.PruneOptions) (corpus.PruneResult, error) {
	cache := corpus.OpenCache(a.cfg.StateDir, config.RepoID(a.cfg.RepoPath))
	return cache.PruneFiltered(a.clock(), opts)
}
