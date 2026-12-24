package app

import (
	"context"
	"os"

	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/git"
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

// DreamProposal returns one stored proposal.
func (a *App) DreamProposal(ctx context.Context, proposalID string) (dream.Proposal, error) {
	proposal, err := a.dreamService().Load(ctx, proposalID)
	if err != nil {
		return dream.Proposal{}, err
	}
	if proposal.Status == dream.StatusReady && proposal.BaseHead != "" {
		if isProposalHeadDrifted(proposal, a.snapshotHead(ctx)) {
			proposal.HeadDrifted = true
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
			}
		}
	}
	return proposals, nil
}
