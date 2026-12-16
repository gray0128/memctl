package dream

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/lock"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/state"
	"github.com/gray0128/memctl/internal/vault"
)

// Service runs the local Dreaming pipeline against one repository and one state
// root. It is safe for concurrent use.
type Service struct {
	Source Source
	// Now is the injectable clock.
	Now func() time.Time
	// SuspiciousMatcher reports whether a text carries a prompt-injection
	// pattern. ProposeLocal screens every candidate fact through it; the CLI
	// installs the same doctor phrase list the corpus collector uses.
	SuspiciousMatcher func(string) bool
	// SessionWroteMemory reports whether a session already produced a commit
	// carrying its trailer. The local prepare path records the answer on the
	// bundle so the current agent can weigh an already-mined session lower. A
	// nil callback records false.
	SessionWroteMemory func(sid string) bool
	// DeltaRunner opens the watch stream of one Delta thread. Delta has no
	// session log, so its digest comes from the host CLI. Tests replace it to
	// run a deterministic stream; production leaves it nil and the service uses
	// the Delta executable, see corpus.DeltaCLIRunner.
	DeltaRunner corpus.DeltaRunner

	store *Store
	// statusMu serializes the read-modify-write of one proposal status so two
	// in-process applies cannot lose a terminal transition.
	statusMu sync.Mutex
}

// NewService binds a Dreaming service to one repository.
func NewService(source Source) *Service {
	return &Service{
		Source: source,
		Now:    time.Now,
		store:  OpenStore(source.StateDir, source.RepoID),
	}
}

// List returns the persisted proposals in createdAt order descending. The
// internal apply input and the recorded corpus digests are not part of the
// returned records.
func (s *Service) List(limit int) []Proposal {
	return s.store.List(limit)
}

// Load returns one stored proposal. A legacy generating record is reconciled to
// failed so an interrupted generation is never presented as one that can
// continue.
func (s *Service) Load(ctx context.Context, proposalID string) (Proposal, error) {
	value, err := s.loadRecord(ctx, proposalID)
	return value.Proposal, err
}

// loadRecord is the record-level read behind Load and PrepareApply.
// PrepareApply calls it while holding s.statusMu, so this method must not take
// s.statusMu.
func (s *Service) loadRecord(_ context.Context, proposalID string) (record, error) {
	value, err := s.store.Load(proposalID)
	if err != nil {
		return record{}, err
	}
	if value.Status != StatusGenerating {
		return value, nil
	}
	value.Status = StatusFailed
	value.Error = "generation was interrupted before it completed"
	if err := s.store.Save(value); err != nil {
		return value, err
	}
	return value, nil
}

func (s *Service) timeNow() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) now() string {
	return s.timeNow().UTC().Format(time.RFC3339)
}

// lockCleanRepository takes the repository lock and proves the documented
// preconditions every proposal path shares: the entry file exists, no conflict
// or unfinished transaction is pending, no Git operation is active and the work
// tree is clean. The returned context carries the inherited lock descriptor, and
// the caller must release the lock through the returned function.
func (s *Service) lockCleanRepository(ctx context.Context, action string, requireEntry bool) (func(), context.Context, error) {
	if err := git.Available(); err != nil {
		return nil, ctx, err
	}
	gitDir, err := git.GitDir(ctx, s.Source.RepoPath)
	if err != nil {
		return nil, ctx, err
	}
	held, err := lock.Acquire(ctx, gitDir)
	if err != nil {
		return nil, ctx, err
	}
	unlock := func() { _ = held.Release() }
	ctx = git.WithInheritedFile(ctx, held.File())
	if requireEntry {
		if _, err := os.Lstat(filepath.Join(s.Source.RepoPath, vault.EntryPointName)); err != nil {
			unlock()
			return nil, ctx, memerr.New(memerr.NoRepo,
				"%s has no %s; run memctl init", s.Source.RepoPath, vault.EntryPointName)
		}
	}
	store := state.OpenStore(gitDir)
	if conflict, ok, err := store.LoadConflict(); err != nil {
		unlock()
		return nil, ctx, err
	} else if ok {
		unlock()
		return nil, ctx, memerr.New(memerr.OperationActive,
			"conflict %s is awaiting resolution; resolve it before %s", conflict.ConflictID, action)
	}
	if pending, err := store.Pending(); err != nil {
		unlock()
		return nil, ctx, err
	} else if len(pending) > 0 {
		unlock()
		return nil, ctx, memerr.New(memerr.RecoveryRequired,
			"transaction %s is unfinished; run `memctl recover --status` before %s", pending[0].ID, action)
	}
	repoState, err := git.Inspect(ctx, s.Source.RepoPath)
	if err != nil {
		unlock()
		return nil, ctx, err
	}
	switch {
	case repoState.IndexLocked:
		unlock()
		return nil, ctx, memerr.New(memerr.Busy, "another Git process is writing the index (.git/index.lock exists)")
	case repoState.Active():
		unlock()
		return nil, ctx, memerr.New(memerr.OperationActive,
			"a Git operation or unmerged index is active; Dreaming requires a clean repository")
	}
	status, err := git.StatusPorcelain(ctx, s.Source.RepoPath)
	if err != nil {
		unlock()
		return nil, ctx, err
	}
	if status != "" {
		unlock()
		return nil, ctx, memerr.New(memerr.ExternalChanges,
			"the repository has staged, unstaged or untracked changes; commit or capture them before %s", action)
	}
	return unlock, ctx, nil
}

// plannedFiles captures the exact apply input of every create or update change.
// Delete changes need no content. See docs/03-workflows-and-dataflows.md
// section 6 step 5.
func plannedFiles(base *baseline, work map[string]workFile, changes []Change) map[string]plannedFile {
	planned := make(map[string]plannedFile, len(changes))
	for _, change := range changes {
		if change.Action == ChangeDelete {
			continue
		}
		file, ok := work[change.Path]
		if !ok {
			continue
		}
		entry := plannedFile{
			Content: string(file.content),
			// The managed apply creates files as 100644 and preserves the
			// baseline mode otherwise, matching buildChanges' normalization.
			GitMode: "100644",
		}
		if old, ok := base.files[change.Path]; ok {
			entry.GitMode = old.gitMode
			entry.BaseGitMode = old.gitMode
		}
		planned[change.Path] = entry
	}
	return planned
}

// newID returns a random identifier with the given prefix.
func newID(prefix string) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", memerr.Wrap(memerr.IOFailed, err, "cannot generate an identifier")
	}
	return prefix + "-" + hex.EncodeToString(raw[:]), nil
}
