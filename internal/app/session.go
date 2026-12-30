package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gray0128/memctl/internal/assets"
	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/hookio"
	"github.com/gray0128/memctl/internal/lock"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/state"
	"github.com/gray0128/memctl/internal/syncer"
	"github.com/gray0128/memctl/internal/vault"
)

// Legacy Hook sync states used in the context header, per
// docs/02-domain-models-and-contracts.md section 2.2. They summarize the
// structured remote state for the session banner and never replace it.
const (
	SessionSyncOK     = "ok"
	SessionSyncLocal  = "local"
	SessionSyncCached = "cached"
	SessionSyncFailed = "failed"
	SessionSyncBusy   = "busy"
	SessionSyncNoRepo = "norepo"
)

// Documented session injection budget and folding thresholds from
// docs/03-workflows-and-dataflows.md section 3 and
// docs/04-ui-and-cli-specification.md section 1.
const (
	MaxInjectedLines       = 200
	MaxInjectedBytes       = 16 * 1024
	MaxProjectMemoryBytes  = 6 * 1024
	MaxProjectMemoryItems  = 15
	MaxUnrelatedIndexLines = 12
	MemoryTruncatedNotice  = "[agent-memory] MEMORY.md truncated at 200 lines / 16 KiB; run 'memctl dream --prepare' to move details into notes/."

	// SessionSyncFreshnessWindow is the local freshness window within which
	// SessionStart / context hooks reuse a recent verified sync without
	// reacquiring memctl.lock or contacting the remote.
	SessionSyncFreshnessWindow = 30 * time.Second
	// DefaultSessionLockWait bounds how long a Hook session sync waits for a
	// concurrent sync holding memctl.lock to finish before falling back to
	// sync=busy.
	DefaultSessionLockWait  = 2500 * time.Millisecond
	sessionLockPollInterval = 50 * time.Millisecond
)

// userInstructionsLimit bounds the optional user instruction file.
const userInstructionsLimit = 256 << 10

// SessionOptions controls one start/context/pull invocation.
type SessionOptions struct {
	Agent     string
	SessionID string
	// Cwd is the working directory from the Hook payload; when empty (and
	// WorkspacePaths is also empty), PrepareSession falls back to os.Getwd()
	// for current-project memory lookup.
	Cwd string
	// WorkspacePaths holds optional multi-root workspace paths emitted by the
	// host hook payload (e.g. workspacePaths, workspaceFolders,
	// additional_directories).
	WorkspacePaths []string
	// InstructionsMode selects the embedded instructions profile (full,
	// minimal, or none). When empty, PrepareSession resolves from
	// AGENT_MEMORY_INSTRUCTIONS and $STATE/config.json, defaulting to full.
	InstructionsMode state.InstructionsMode
	// Once suppresses the context body when this session already injected it.
	Once bool
	// NoBody skips assembling the context body entirely. pull sets it because
	// its stdout must stay empty.
	NoBody bool
	// SkipSyncWhenSynced attempts the remote task only while the session has
	// not yet synchronized successfully. context and pull set it; start does
	// not.
	SkipSyncWhenSynced bool
	// Interactive allows Git and SSH native prompts. Hook callers pass false.
	Interactive bool
	// NonBlockingLock takes the repository lock without waiting indefinitely
	// so a busy repository falls back to lock-free snapshot reads instead of
	// blocking the host.
	NonBlockingLock bool
	// Budget bounds the remote task. Zero leaves the default budget to the
	// synchronization service.
	Budget time.Duration
	// SyncFreshnessWindow overrides SessionSyncFreshnessWindow when > 0.
	SyncFreshnessWindow time.Duration
	// LockWait bounds how long a non-blocking session sync polls for a fresh
	// concurrent sync or lock release before returning sync=busy. Zero
	// preserves immediate TryAcquire behavior.
	LockWait time.Duration
}

// SessionOutcome is the assembled session context plus the facts the CLI needs
// to decide an exit code. Repository and sync failures are reported here, not
// as errors, so a hook can always finish.
type SessionOutcome struct {
	RepoPath    string
	RepoID      string
	Device      string
	SourceTag   string
	StableSID   bool
	SyncState   string
	RemoteState string
	ReasonCode  string
	Body        string
	Inject      bool
	// HookFailed reports a repository or sync failure that an automatic hook
	// must not surface as a non-zero exit code.
	HookFailed bool
}

// PrepareSession reads the session cache, runs the conditional remote task and
// assembles the injection body. It does not write stdout and does not mark the
// session injected; the caller does that after a successful write.
func (a *App) PrepareSession(ctx context.Context, opts SessionOptions) (SessionOutcome, error) {
	out := SessionOutcome{
		RepoPath: a.cfg.RepoPath,
		RepoID:   config.RepoID(a.cfg.RepoPath),
		Device:   hookio.ResolveDevice(os.Getenv),
	}
	out.StableSID = opts.SessionID != ""
	if out.StableSID {
		out.SourceTag = hookio.Tag(out.Device, opts.Agent, opts.SessionID)
	}

	if !opts.NoBody {
		if opts.InstructionsMode != "" {
			parsed, ok := state.ParseInstructionsMode(string(opts.InstructionsMode))
			if !ok {
				return out, memerr.New(memerr.InvalidArgument,
					"invalid instructions mode %q; want full, minimal, or none", opts.InstructionsMode)
			}
			opts.InstructionsMode = parsed
		} else {
			resolved, _, err := state.ResolveInstructionsMode("", os.Getenv("AGENT_MEMORY_INSTRUCTIONS"), a.cfg.StateDir)
			if err != nil {
				return out, err
			}
			opts.InstructionsMode = resolved
		}
	}

	cache := state.OpenCache(a.cfg.StateDir, out.RepoID)
	_ = cache.PruneSessions(a.clock())

	var record state.SessionRecord
	var haveRecord bool
	if out.StableSID {
		var err error
		record, haveRecord, err = cache.LoadSession(opts.Agent, opts.SessionID)
		if err != nil {
			return out, err
		}
	}

	if _, err := a.requireRepo(ctx); err != nil {
		out.SyncState = SessionSyncNoRepo
		out.HookFailed = true
	} else if opts.SkipSyncWhenSynced && haveRecord && record.SyncSucceeded {
		out.SyncState = SessionSyncCached
	} else {
		a.runSessionSync(ctx, opts, &out)
	}

	a.buildSessionBodyIfNeeded(ctx, opts, haveRecord, record, &out)

	// Only write the cache when the round changed something: a sync attempt,
	// a first-time verified cached sync for this session, or the first
	// successful injection. A deduplicated round stays read-only, which keeps
	// the hook path free of a per-invocation fsync.
	freshCachedSync := out.SyncState == SessionSyncCached && out.RemoteState == syncer.StateSynced && !out.HookFailed && !(haveRecord && record.SyncSucceeded)
	needsSave := out.StableSID &&
		(out.SyncState != SessionSyncCached || freshCachedSync || (out.Inject && !(haveRecord && record.Injected)))
	if needsSave {
		a.saveSessionRecord(cache, record, opts, out)
	}
	return out, nil
}

// buildSessionBodyIfNeeded skips assembling the body when --once is set and
// this session already injected it, so a deduplicated round does not read the
// entry file at all.
func (a *App) buildSessionBodyIfNeeded(ctx context.Context, opts SessionOptions, haveRecord bool, record state.SessionRecord, out *SessionOutcome) {
	out.Inject = true
	if opts.NoBody || (opts.Once && haveRecord && record.Injected) {
		out.Inject = false
		return
	}
	a.buildSessionBody(ctx, opts, out)
}

// MarkSessionInjected records that the context body reached stdout. It is
// best-effort: the cache is rebuildable and must never block the host.
func (a *App) MarkSessionInjected(agent, sid string) {
	if sid == "" {
		return
	}
	cache := state.OpenCache(a.cfg.StateDir, config.RepoID(a.cfg.RepoPath))
	record, ok, err := cache.LoadSession(agent, sid)
	if err != nil {
		return
	}
	if !ok {
		record = state.SessionRecord{Agent: agent, SessionID: sid}
	} else if record.Injected {
		// The invocation-state flag is already set; do not rewrite the cache
		// on every non-once round.
		return
	}
	now := a.clock().UTC().Format(time.RFC3339)
	record.Injected = true
	record.LastInjectedAt = now
	record.UpdatedAt = now
	_ = cache.SaveSession(record)
}

func (a *App) runSessionSync(ctx context.Context, opts SessionOptions, out *SessionOutcome) {
	if opts.Budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Budget)
		defer cancel()
	}

	repoPath := config.Canonical(a.cfg.RepoPath)
	gitDir, _ := git.GitDir(ctx, repoPath)
	window := opts.SyncFreshnessWindow
	if window <= 0 {
		window = SessionSyncFreshnessWindow
	}

	// Lock-free freshness fast-path: if a recent sync confirmed synced with
	// ahead == 0, behind == 0, no active conflict/pending transaction, and the
	// branch snapshot commit still matches summary.Head, reuse it immediately
	// without taking memctl.lock or contacting the remote.
	if gitDir != "" {
		if _, fresh := a.canUseFreshSyncCache(ctx, repoPath, gitDir, out.RepoID, window); fresh {
			out.SyncState = SessionSyncCached
			out.RemoteState = syncer.StateSynced
			out.ReasonCode = ""
			out.HookFailed = false
			return
		}
	}

	attemptStart := a.clock()
	cache := state.OpenCache(a.cfg.StateDir, out.RepoID)
	prevSummary, prevOK, _ := cache.LoadSync()
	prevMtime := a.syncCacheModTime(out.RepoID)

	result, err := a.SyncWithOptions(ctx, SyncOptions{
		Interactive: opts.Interactive,
		Background:  opts.NonBlockingLock,
	})
	if err != nil && opts.NonBlockingLock && opts.LockWait > 0 && gitDir != "" {
		if code, ok := memerr.As(err); ok && code.Code == memerr.Busy {
			if _, hasRemote, remErr := git.DefaultRemote(ctx, repoPath); remErr == nil && hasRemote {
				a.waitAndCoalesceSessionSync(ctx, repoPath, gitDir, opts, window, attemptStart, prevSummary, prevOK, prevMtime, out)
				return
			}
		}
	}
	applySessionSyncResult(result, err, out)
}

func (a *App) waitAndCoalesceSessionSync(
	ctx context.Context,
	repoPath, gitDir string,
	opts SessionOptions,
	window time.Duration,
	attemptStart time.Time,
	prevSummary state.SyncSummary,
	prevOK bool,
	prevMtime time.Time,
	out *SessionOutcome,
) {
	deadline := time.Now().Add(opts.LockWait)
	for {
		if _, coalesced := a.checkCoalescedSync(ctx, repoPath, gitDir, out.RepoID, attemptStart, prevSummary, prevOK, prevMtime); coalesced {
			out.SyncState = SessionSyncCached
			out.RemoteState = syncer.StateSynced
			out.ReasonCode = ""
			out.HookFailed = false
			return
		}

		if held, acquired, err := lock.TryAcquire(gitDir); err == nil && acquired {
			// Re-check freshness/coalescing while holding the lock so a
			// concurrent sync that finished just before releasing the lock is
			// reused without issuing a duplicate fetch.
			_, coalesced := a.checkCoalescedSync(ctx, repoPath, gitDir, out.RepoID, attemptStart, prevSummary, prevOK, prevMtime)
			_, fresh := a.canUseFreshSyncCache(ctx, repoPath, gitDir, out.RepoID, window)
			_ = held.Release()
			if coalesced || fresh {
				out.SyncState = SessionSyncCached
				out.RemoteState = syncer.StateSynced
				out.ReasonCode = ""
				out.HookFailed = false
				return
			}
			result, syncErr := a.SyncWithOptions(ctx, SyncOptions{
				Interactive: opts.Interactive,
				Background:  true,
			})
			if syncErr != nil {
				if code, ok := memerr.As(syncErr); ok && code.Code == memerr.Busy {
					// Another process grabbed the lock in the narrow release
					// gap; keep polling until deadline.
					goto sleepNext
				}
			}
			applySessionSyncResult(result, syncErr, out)
			return
		}

	sleepNext:
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		wait := sessionLockPollInterval
		if remaining < wait {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			goto done
		case <-timer.C:
		}
	}

done:
	if _, coalesced := a.checkCoalescedSync(ctx, repoPath, gitDir, out.RepoID, attemptStart, prevSummary, prevOK, prevMtime); coalesced {
		out.SyncState = SessionSyncCached
		out.RemoteState = syncer.StateSynced
		out.ReasonCode = ""
		out.HookFailed = false
		return
	}
	out.SyncState = SessionSyncBusy
	out.ReasonCode = string(memerr.Busy)
	out.HookFailed = true
}

func applySessionSyncResult(result SyncResult, err error, out *SessionOutcome) {
	out.RemoteState = result.RemoteState
	out.ReasonCode = ""
	out.HookFailed = false

	switch {
	case err != nil:
		out.HookFailed = true
		if code, ok := memerr.As(err); ok {
			out.ReasonCode = string(code.Code)
			if code.Code == memerr.Busy {
				out.SyncState = SessionSyncBusy
				return
			}
		}
		out.SyncState = SessionSyncFailed
	case result.RemoteState == syncer.StateSynced:
		out.SyncState = SessionSyncOK
	case result.RemoteState == syncer.StateLocalOnly:
		out.SyncState = SessionSyncLocal
	default:
		out.SyncState = SessionSyncFailed
		out.HookFailed = true
	}
}

func (a *App) saveSessionRecord(cache *state.Cache, record state.SessionRecord, opts SessionOptions, out SessionOutcome) {
	now := a.clock().UTC().Format(time.RFC3339)
	record.Agent = opts.Agent
	record.SessionID = opts.SessionID
	if out.SyncState != SessionSyncCached {
		record.LastAttemptAt = now
		record.RemoteState = out.RemoteState
		record.ReasonCode = out.ReasonCode
		record.SyncSucceeded = !out.HookFailed
		if record.SyncSucceeded {
			record.LastSyncAt = now
		}
	} else if out.RemoteState == syncer.StateSynced && !out.HookFailed && !record.SyncSucceeded {
		record.RemoteState = out.RemoteState
		record.ReasonCode = ""
		record.SyncSucceeded = true
		record.LastSyncAt = now
	}
	record.UpdatedAt = now
	_ = cache.SaveSession(record)
}

// buildSessionBody assembles the text delivered to the host in static-first,
// volatile-last order for KV-cache prefix stability: embedded instructions
// (according to InstructionsMode), optional user instructions, the budgeted
// metadata-projected entry file, any preloaded single-project dashboard or
// multi-root pointer section, and the volatile status/dream tail.
func (a *App) buildSessionBody(ctx context.Context, opts SessionOptions, out *SessionOutcome) {
	var b strings.Builder

	switch opts.InstructionsMode {
	case state.InstructionsModeNone:
		// Embedded block intentionally omitted; $STATE/INSTRUCTIONS.md still applies.
	case state.InstructionsModeMinimal:
		b.WriteString("----- INSTRUCTIONS -----\n")
		b.WriteString(strings.TrimRight(assets.MinimalInstructions, "\n"))
		b.WriteString("\n")
	default:
		b.WriteString("----- INSTRUCTIONS -----\n")
		b.WriteString(strings.TrimRight(assets.Instructions, "\n"))
		b.WriteString("\n")
	}

	if extra, ok := readUserInstructions(a.cfg.StateDir); ok {
		fmt.Fprintf(&b, "----- %s (user instructions) -----\n", filepath.Join(a.cfg.StateDir, "INSTRUCTIONS.md"))
		b.WriteString(strings.TrimRight(extra, "\n"))
		b.WriteString("\n")
	}

	var readErr error
	staleAnchorCount := 0
	hypothesisCount := 0
	var workspaces []sessionWorkspace
	if out.SyncState != SessionSyncNoRepo {
		forceTruncated := false
		var file vault.FileRead
		file, readErr = a.ReadFile(ctx, vault.EntryPointName)
		if readErr != nil {
			if code, ok := memerr.As(readErr); ok && code.Code == memerr.Busy {
				file, readErr = a.readEntryWithoutLock()
			}
		}
		if readErr != nil {
			if code, ok := memerr.As(readErr); ok && code.Code == memerr.LimitExceeded {
				prefix, prefixErr := a.readOversizedEntryPrefix()
				if prefixErr == nil {
					file = prefix
					readErr = nil
					forceTruncated = true
				}
			}
		}
		if readErr == nil {
			workspaces = a.resolveSessionWorkspaces(ctx, opts.Cwd, opts.WorkspacePaths)
			cwdBases := make([]string, 0, len(workspaces))
			for _, ws := range workspaces {
				cwdBases = append(cwdBases, ws.Base)
			}
			managedPaths, _ := a.listManagedPaths(ctx)
			linkIdx := vault.NewLinkIndex(managedPaths)

			renderedMemory, usedBytes, linkedProjectPaths := renderInjectedMemory(file.RawContent, cwdBases, linkIdx, forceTruncated)

			fmt.Fprintf(&b, "----- %s -----\n", filepath.Join(out.RepoPath, vault.EntryPointName))
			if renderedMemory != "" {
				b.WriteString(strings.TrimRight(renderedMemory, "\n"))
				b.WriteString("\n")
			}

			resolveSiblingRoots := a.sharedNoteRootResolver(out.RepoID, file.RawContent, linkIdx)
			if len(workspaces) == 1 && usedBytes < MaxInjectedBytes {
				projectSection, staleCount, hypCount := a.buildProjectMemorySectionWithResolver(
					ctx,
					workspaces[0].Base,
					workspaces[0].Root,
					managedPaths,
					linkedProjectPaths,
					MaxInjectedBytes-usedBytes,
					resolveSiblingRoots,
				)
				staleAnchorCount = staleCount
				hypothesisCount = hypCount
				if projectSection != "" {
					b.WriteString(projectSection)
				}
			} else if len(workspaces) > 1 && usedBytes < MaxInjectedBytes {
				multiSection, staleCount := a.buildMultiRootPointerSection(
					ctx,
					workspaces,
					file.RawContent,
					managedPaths,
					linkIdx,
					MaxInjectedBytes-usedBytes,
					resolveSiblingRoots,
				)
				staleAnchorCount = staleCount
				if multiSection != "" {
					b.WriteString(multiSection)
				}
			}
		}
	}

	if out.SyncState == SessionSyncNoRepo {
		fmt.Fprintf(&b, "[agent-memory] %s is not a memory repository; run `memctl init` first.\n", out.RepoPath)
	} else if readErr != nil {
		fmt.Fprintf(&b, "[agent-memory] cannot read %s: %v\n", vault.EntryPointName, readErr)
	}
	fmt.Fprintf(&b, "[agent-memory] repo=%s sync=%s device=%s\n", out.RepoPath, out.SyncState, out.Device)
	if out.StableSID {
		fmt.Fprintf(&b, "[agent-memory] source tag: %s\n", out.SourceTag)
	} else {
		b.WriteString("[agent-memory] source tag: unavailable (no stable session id; pass --sid or set AGENT_MEMORY_SID)\n")
	}
	if out.SyncState == SessionSyncFailed || out.SyncState == SessionSyncBusy {
		fmt.Fprintf(&b, "[agent-memory] sync detail: remote=%s reason=%s; local content stays available and the next hook retries\n",
			valueOrUnknown(out.RemoteState), valueOrUnknown(out.ReasonCode))
	}
	if hypothesisCount > 0 {
		noun := "entry"
		if hypothesisCount > 1 {
			noun = "entries"
		}
		fmt.Fprintf(&b, "[agent-memory] project has %d unconfirmed hypothesis %s; verify or run 'memctl dream --prepare'\n", hypothesisCount, noun)
	}
	if out.SyncState != SessionSyncNoRepo && readErr == nil {
		hintCwdKey := ""
		hintCwdBase := ""
		if len(workspaces) == 1 {
			hintCwdKey = corpus.CwdKey(workspaces[0].Root)
			hintCwdBase = workspaces[0].Base
		}
		if hint := a.dreamHintWithScope(ctx, out.RepoID, staleAnchorCount, hintCwdKey, hintCwdBase); hint != "" {
			b.WriteString(hint)
		}
	}

	out.Body = b.String()
}

const (
	dreamHintMinSessions = 5
	dreamHintCooldown    = 24 * time.Hour
)

// dreamHint returns an optional single-line Dreaming hint from read-only local
// state in $STATE/repos/<repoId>/ when the repository is readable.
func (a *App) dreamHint(repoID string) string {
	return a.dreamHintWithScope(context.Background(), repoID, 0, "", "")
}

func (a *App) dreamHintWithStaleAnchors(ctx context.Context, repoID string, staleAnchorCount int) string {
	return a.dreamHintWithScope(ctx, repoID, staleAnchorCount, "", "")
}

func (a *App) dreamHintWithScope(ctx context.Context, repoID string, staleAnchorCount int, cwdKey, cwdBase string) string {
	proposals := dream.OpenStore(a.cfg.StateDir, repoID).List(dream.DefaultListLimit)
	currentHead := ""
	headLoaded := false
	readyCount := 0
	var lastApplied time.Time
	hasApplied := false
	for _, p := range proposals {
		if p.Status == dream.StatusReady {
			if p.BaseHead != "" && !headLoaded {
				currentHead = a.snapshotHead(ctx)
				headLoaded = true
			}
			if isProposalHeadDrifted(p, currentHead) && a.isProposalTargetDrifted(ctx, p, currentHead) {
				continue
			}
			readyCount++
			continue
		}
		if p.Status == dream.StatusApplied {
			ts := p.AppliedAt
			if ts == "" {
				ts = p.CreatedAt
			}
			if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
				if !hasApplied || parsed.After(lastApplied) {
					lastApplied = parsed
					hasApplied = true
				}
			}
		}
	}
	if readyCount > 0 {
		return fmt.Sprintf("[agent-memory] dream: %d ready proposal(s) pending review; run 'memctl dream --list' or open 'memctl ui'\n", readyCount)
	}
	if staleAnchorCount > 0 {
		return fmt.Sprintf("[agent-memory] dream: %d stale code anchor(s) detected (STALE_CODE_ANCHOR); run 'memctl dream --prepare'\n", staleAnchorCount)
	}
	if !corpus.Enabled(os.Getenv) {
		return ""
	}
	now := a.clock()
	digests := corpus.OpenCache(a.cfg.StateDir, repoID).List()
	unconsumed := 0
	for _, d := range digests {
		if len(d.Turns) == 0 {
			continue
		}
		if d.WroteMemoryInSess {
			continue
		}
		if d.ConsumedBy != "" && (d.ConsumedTurns <= 0 || len(d.Turns) <= d.ConsumedTurns) {
			continue
		}
		updated, err := time.Parse(time.RFC3339, d.UpdatedAt)
		if err != nil || now.Sub(updated) > corpus.CorpusStateTTL {
			continue
		}
		if cwdKey != "" && d.CwdKey != cwdKey {
			continue
		}
		unconsumed++
	}
	if unconsumed < dreamHintMinSessions {
		return ""
	}
	if hasApplied && now.Sub(lastApplied) < dreamHintCooldown {
		return ""
	}
	if cwdKey != "" && cwdBase != "" {
		return fmt.Sprintf("[agent-memory] dream: %d unconsumed session(s) for %s ready (>= 5 sessions, >= 24h since last apply); run 'memctl dream --prepare'\n", unconsumed, cwdBase)
	}
	return fmt.Sprintf("[agent-memory] dream: %d unconsumed session(s) ready (>= 5 sessions, >= 24h since last apply); run 'memctl dream --prepare'\n", unconsumed)
}

func valueOrUnknown(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}

type sessionWorkspace struct {
	Base string
	Root string
}

// resolveSessionCwdBase resolves the current project's normalized root basename
// from opts.Cwd or os.Getwd(), returning an empty string when the working
// directory is a host configuration directory, the memory repository itself,
// the user's home directory, or cannot be determined.
func (a *App) resolveSessionCwdBase(ctx context.Context, rawCwd string) string {
	base, _ := a.resolveSessionCwd(ctx, rawCwd)
	return base
}

func (a *App) resolveSessionCwd(ctx context.Context, rawCwd string) (string, string) {
	workspaces := a.resolveSessionWorkspaces(ctx, rawCwd, nil)
	if len(workspaces) == 0 {
		return "", ""
	}
	return workspaces[0].Base, workspaces[0].Root
}

// resolveSessionWorkspaces normalizes rawCwd and rawPaths via
// corpus.ResolveProjectRoot, filtering host config directories, $HOME and the
// memory repository itself, and deduplicating by canonical project root while
// preserving input order. When both rawCwd and rawPaths are empty, it falls
// back to os.Getwd().
func (a *App) resolveSessionWorkspaces(ctx context.Context, rawCwd string, rawPaths []string) []sessionWorkspace {
	var candidates []string
	if trimmed := strings.TrimSpace(rawCwd); trimmed != "" {
		candidates = append(candidates, trimmed)
	}
	for _, p := range rawPaths {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			candidates = append(candidates, trimmed)
		}
	}
	if len(candidates) == 0 {
		if dir, err := os.Getwd(); err == nil && strings.TrimSpace(dir) != "" {
			candidates = append(candidates, dir)
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	repoCanon := config.Canonical(a.cfg.RepoPath)
	homeCanon := ""
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		homeCanon = config.Canonical(home)
	}

	seen := make(map[string]bool, len(candidates))
	var out []sessionWorkspace
	for _, raw := range candidates {
		if corpus.IsHostConfigDir(raw) {
			continue
		}
		projectRoot := corpus.ResolveProjectRoot(ctx, git.Run, raw)
		if projectRoot == "" || corpus.IsHostConfigDir(projectRoot) {
			continue
		}
		canon := config.Canonical(projectRoot)
		if canon == "" || canon == repoCanon || (homeCanon != "" && canon == homeCanon) {
			continue
		}
		if seen[canon] {
			continue
		}
		base := corpus.CwdBase(projectRoot)
		if base == "" || base == "." || base == "/" {
			continue
		}
		seen[canon] = true
		out = append(out, sessionWorkspace{Base: base, Root: projectRoot})
	}
	return out
}

type memoryLine struct {
	text string
	// tier 1: top title, `## Working preferences`, `## Index` heading & active-workspace index lines
	// tier 2: other non-index sections
	// tier 3: unrelated index lines & omitted-index summary line
	tier int
}

// renderInjectedMemory pins `## Index` lines matching any active workspace in
// cwdBases in tier 1, strips non-essential injection metadata via
// vault.StripInjectionMetadata AFTER index matching, folds unrelated `## Index`
// lines beyond MaxUnrelatedIndexLines, and truncates at MaxInjectedLines /
// MaxInjectedBytes.
func renderInjectedMemory(rawContent string, cwdBases []string, linkIdx *vault.LinkIndex, forceTruncated bool) (string, int, []string) {
	trimmed := strings.TrimRight(rawContent, "\n")
	if trimmed == "" {
		if forceTruncated {
			return MemoryTruncatedNotice, len(MemoryTruncatedNotice), nil
		}
		return "", 0, nil
	}
	rawLines := strings.Split(trimmed, "\n")

	var folded []memoryLine
	var linkedProjectPaths []string
	seenLinked := make(map[string]bool)
	currentSection := ""
	unrelatedIndexCount := 0
	omittedUnrelatedCount := 0

	flushOmittedIndex := func() {
		if omittedUnrelatedCount <= 0 {
			return
		}
		summary := fmt.Sprintf("[+%d other project topics omitted; query with 'memctl entries --q <keyword>']", omittedUnrelatedCount)
		omittedUnrelatedCount = 0
		if len(folded) > 0 && strings.TrimSpace(folded[len(folded)-1].text) == "" {
			last := folded[len(folded)-1]
			folded[len(folded)-1] = memoryLine{text: summary, tier: 3}
			folded = append(folded, last)
			return
		}
		folded = append(folded, memoryLine{text: summary, tier: 3})
	}

	for _, line := range rawLines {
		cleanLine := strings.TrimSpace(line)
		if strings.HasPrefix(cleanLine, "# ") {
			if currentSection == "## index" {
				flushOmittedIndex()
			}
			currentSection = strings.ToLower(cleanLine)
			folded = append(folded, memoryLine{text: line, tier: 1})
			continue
		}
		if strings.HasPrefix(cleanLine, "## ") {
			if currentSection == "## index" {
				flushOmittedIndex()
			}
			currentSection = strings.ToLower(cleanLine)
			tier := 2
			if currentSection == "## working preferences" || currentSection == "## index" {
				tier = 1
			}
			folded = append(folded, memoryLine{text: line, tier: tier})
			continue
		}

		switch currentSection {
		case "## working preferences":
			folded = append(folded, memoryLine{text: vault.StripInjectionMetadata(line, true), tier: 1})
		case "## index":
			if strings.HasPrefix(cleanLine, "- ") || strings.HasPrefix(cleanLine, "* ") {
				related := false
				for _, base := range cwdBases {
					if matched, targets := vault.MatchIndexLine(line, base, linkIdx); matched {
						related = true
						for _, target := range targets {
							if !seenLinked[target] {
								seenLinked[target] = true
								linkedProjectPaths = append(linkedProjectPaths, target)
							}
						}
					}
				}
				projected := vault.StripInjectionMetadata(line, true)
				if related {
					folded = append(folded, memoryLine{text: projected, tier: 1})
				} else {
					unrelatedIndexCount++
					if unrelatedIndexCount <= MaxUnrelatedIndexLines {
						folded = append(folded, memoryLine{text: projected, tier: 3})
					} else {
						omittedUnrelatedCount++
					}
				}
			} else {
				folded = append(folded, memoryLine{text: vault.StripInjectionMetadata(line, true), tier: 2})
			}
		default:
			folded = append(folded, memoryLine{text: vault.StripInjectionMetadata(line, true), tier: 2})
		}
	}
	if currentSection == "## index" {
		flushOmittedIndex()
	}

	totalLines := len(folded)
	totalBytes := 0
	for i, item := range folded {
		if i > 0 {
			totalBytes++
		}
		totalBytes += len(item.text)
	}

	if !forceTruncated && totalLines <= MaxInjectedLines && totalBytes <= MaxInjectedBytes {
		out := make([]string, len(folded))
		for i, item := range folded {
			out[i] = item.text
		}
		rendered := strings.Join(out, "\n")
		return rendered, len(rendered), linkedProjectPaths
	}

	byteBudget := MaxInjectedBytes - len(MemoryTruncatedNotice) - 1
	if byteBudget < 0 {
		byteBudget = 0
	}
	lineBudget := MaxInjectedLines

	keep := make([]bool, len(folded))
	keptLines := 0
	keptBytes := 0

	for tier := 1; tier <= 3; tier++ {
		for i, item := range folded {
			if item.tier != tier {
				continue
			}
			cost := len(item.text) + 1
			if keptLines+1 <= lineBudget && keptBytes+cost <= byteBudget {
				keep[i] = true
				keptLines++
				keptBytes += cost
			}
		}
	}

	var outLines []string
	for i, item := range folded {
		if keep[i] {
			outLines = append(outLines, item.text)
		}
	}
	outLines = append(outLines, MemoryTruncatedNotice)
	rendered := strings.Join(outLines, "\n")
	return rendered, len(rendered), linkedProjectPaths
}

type projectMemoryItem struct {
	relPath          string
	lineNumber       int
	recencyDate      string
	rawLine          string
	firstStaleAnchor string
	detailCount      int
}

func (a *App) buildProjectMemorySection(ctx context.Context, cwdBase string, managedPaths, linkedProjectPaths []string, remainingBytes int) string {
	section, _ := a.buildProjectMemorySectionWithAnchors(ctx, cwdBase, "", managedPaths, linkedProjectPaths, remainingBytes)
	return section
}

func (a *App) buildProjectMemorySectionWithAnchors(ctx context.Context, cwdBase, workspaceRoot string, managedPaths, linkedProjectPaths []string, remainingBytes int) (string, int) {
	section, staleCount, _ := a.buildProjectMemorySectionWithStats(ctx, cwdBase, workspaceRoot, managedPaths, linkedProjectPaths, remainingBytes)
	return section, staleCount
}

func (a *App) buildProjectMemorySectionWithStats(ctx context.Context, cwdBase, workspaceRoot string, managedPaths, linkedProjectPaths []string, remainingBytes int) (string, int, int) {
	return a.buildProjectMemorySectionWithResolver(ctx, cwdBase, workspaceRoot, managedPaths, linkedProjectPaths, remainingBytes, nil)
}

func (a *App) buildProjectMemorySectionWithResolver(
	ctx context.Context,
	cwdBase, workspaceRoot string,
	managedPaths, linkedProjectPaths []string,
	remainingBytes int,
	resolveSiblingRoots func(relPath string) []string,
) (string, int, int) {
	if cwdBase == "" || remainingBytes <= 0 {
		return "", 0, 0
	}
	projectBudget := remainingBytes
	if projectBudget > MaxProjectMemoryBytes {
		projectBudget = MaxProjectMemoryBytes
	}

	targetFiles := collectProjectNoteFiles(cwdBase, managedPaths, linkedProjectPaths)
	if len(targetFiles) == 0 {
		return "", 0, 0
	}

	now := a.clock()
	var items []projectMemoryItem
	staleAnchors := 0
	hypothesisCount := 0
	for _, relPath := range targetFiles {
		file, err := a.ReadFile(ctx, relPath)
		if err != nil {
			continue
		}
		var candidateRoots []string
		if workspaceRoot != "" {
			candidateRoots = append(candidateRoots, workspaceRoot)
		}
		if resolveSiblingRoots != nil {
			candidateRoots = mergeWorkspaceRoots(candidateRoots, resolveSiblingRoots(relPath))
		}
		parsed := vault.ParseFile(file.RelPath, file.FileRevision, []byte(file.RawContent))
		for _, entry := range parsed.Entries {
			if entry.IsEvent() || vault.EntryExpired(entry.UntilDate, now) || entry.FactText == vault.ExpiredFactPlaceholder {
				continue
			}
			if entry.Status == vault.StatusHypothesis {
				hypothesisCount++
				continue
			}
			firstStale := ""
			if len(candidateRoots) > 0 {
				if staleList := doctor.CheckEntryAnchorsFastMulti(candidateRoots, entry); len(staleList) > 0 {
					firstStale = staleList[0]
					staleAnchors += len(staleList)
				}
			}
			items = append(items, projectMemoryItem{
				relPath:          relPath,
				lineNumber:       entry.LineNumber,
				recencyDate:      entry.EffectiveRecencyDate(),
				rawLine:          entry.RawLine,
				firstStaleAnchor: firstStale,
				detailCount:      len(entry.DetailLines),
			})
		}
	}
	if len(items) == 0 {
		return "", staleAnchors, hypothesisCount
	}

	sort.SliceStable(items, func(i, j int) bool {
		staleI := items[i].firstStaleAnchor != ""
		staleJ := items[j].firstStaleAnchor != ""
		if staleI != staleJ {
			return !staleI
		}
		if items[i].recencyDate != items[j].recencyDate {
			return items[i].recencyDate > items[j].recencyDate
		}
		if items[i].relPath != items[j].relPath {
			return items[i].relPath < items[j].relPath
		}
		return items[i].lineNumber < items[j].lineNumber
	})

	header := fmt.Sprintf("----- CURRENT PROJECT MEMORY (%s) -----\n", cwdBase)
	if len(header) >= projectBudget {
		return "", staleAnchors, hypothesisCount
	}

	formatted := make([]string, len(items))
	for i, item := range items {
		projected := vault.StripInjectionMetadata(item.rawLine, true)
		body := strings.TrimSpace(projected)
		if strings.HasPrefix(body, "- ") || strings.HasPrefix(body, "* ") {
			body = body[2:]
		}
		prefix := ""
		if item.firstStaleAnchor != "" {
			prefix = fmt.Sprintf("[STALE_ANCHOR: %s] ", item.firstStaleAnchor)
		}
		suffix := ""
		if item.detailCount > 0 {
			suffix = fmt.Sprintf(" (+%d details, L%d)", item.detailCount, item.lineNumber)
		}
		formatted[i] = fmt.Sprintf("- %s[%s] %s%s\n", prefix, item.relPath, body, suffix)
	}

	usedBytes := len(header)
	emitted := make([]string, 0, minInt(len(items), MaxProjectMemoryItems))
	for i := 0; i < len(items) && len(emitted) < MaxProjectMemoryItems; i++ {
		if usedBytes+len(formatted[i]) > projectBudget {
			break
		}
		emitted = append(emitted, formatted[i])
		usedBytes += len(formatted[i])
	}

	notice := ""
	if len(emitted) < len(items) {
		notice = formatProjectOmissionNotice(items[len(emitted):])
		for len(emitted) > 0 && usedBytes+len(notice) > projectBudget {
			last := emitted[len(emitted)-1]
			emitted = emitted[:len(emitted)-1]
			usedBytes -= len(last)
			notice = formatProjectOmissionNotice(items[len(emitted):])
		}
		if usedBytes+len(notice) > projectBudget {
			notice = ""
		}
	}

	if len(emitted) == 0 && notice == "" {
		return "", staleAnchors, hypothesisCount
	}

	var b strings.Builder
	b.WriteString(header)
	for _, line := range emitted {
		b.WriteString(line)
	}
	if notice != "" {
		b.WriteString(notice)
	}
	return b.String(), staleAnchors, hypothesisCount
}

func formatProjectOmissionNotice(omitted []projectMemoryItem) string {
	seen := make(map[string]bool, len(omitted))
	files := make([]string, 0, len(omitted))
	for _, item := range omitted {
		if !seen[item.relPath] {
			seen[item.relPath] = true
			files = append(files, item.relPath)
		}
	}
	sort.Strings(files)
	return fmt.Sprintf("[+%d more project entries omitted in %s; use 'memctl read <path>' or 'memctl entries --q <kw>']\n",
		len(omitted), strings.Join(files, ", "))
}

func collectProjectNoteFiles(cwdBase string, managedPaths, linkedProjectPaths []string) []string {
	seen := map[string]bool{}
	var targetFiles []string
	for _, rel := range managedPaths {
		if vault.IsArchiveNotePath(rel) {
			continue
		}
		if vault.IsProjectNotePath(rel, cwdBase) && !seen[rel] {
			seen[rel] = true
			targetFiles = append(targetFiles, rel)
		}
	}
	for _, rel := range linkedProjectPaths {
		clean, err := vault.ValidateRelPath(rel)
		if err == nil && clean != vault.EntryPointName && !vault.IsArchiveNotePath(clean) && !seen[clean] {
			seen[clean] = true
			targetFiles = append(targetFiles, clean)
		}
	}
	sort.Strings(targetFiles)
	return targetFiles
}

// buildMultiRootPointerSection renders the deterministic, pointer-only memory
// summary for multi-root workspaces without preloading full entry bodies.
func (a *App) buildMultiRootPointerSection(
	ctx context.Context,
	workspaces []sessionWorkspace,
	memoryRaw string,
	managedPaths []string,
	linkIdx *vault.LinkIndex,
	remainingBytes int,
	resolveSiblingRoots func(relPath string) []string,
) (string, int) {
	if len(workspaces) < 2 || remainingBytes <= 0 {
		return "", 0
	}
	budget := remainingBytes
	if budget > MaxProjectMemoryBytes {
		budget = MaxProjectMemoryBytes
	}

	sortedWS := append([]sessionWorkspace(nil), workspaces...)
	sort.Slice(sortedWS, func(i, j int) bool {
		li, lj := strings.ToLower(sortedWS[i].Base), strings.ToLower(sortedWS[j].Base)
		if li != lj {
			return li < lj
		}
		if sortedWS[i].Base != sortedWS[j].Base {
			return sortedWS[i].Base < sortedWS[j].Base
		}
		return sortedWS[i].Root < sortedWS[j].Root
	})

	activeRoots := make([]string, 0, len(sortedWS))
	bases := make([]string, 0, len(sortedWS))
	for _, ws := range sortedWS {
		activeRoots = append(activeRoots, ws.Root)
		bases = append(bases, ws.Base)
	}

	header := fmt.Sprintf("----- ACTIVE WORKSPACE MEMORY (multi-root: %s) -----\n", strings.Join(bases, ", "))
	footer := "[multi-root workspace: project entries not preloaded; query target repo with 'memctl entries --project <name>' or 'memctl read <path>']\n"
	if len(header)+len(footer) > budget {
		return "", 0
	}

	indexSummaries := extractIndexSummariesByFile(memoryRaw, linkIdx)
	now := a.clock()
	checkedFiles := make(map[string]bool)
	fileCounts := make(map[string]int)
	staleAnchors := 0

	var b strings.Builder
	b.WriteString(header)
	for _, ws := range sortedWS {
		linkedMap := vault.ProjectIndexFiles(memoryRaw, ws.Base, linkIdx)
		linkedList := make([]string, 0, len(linkedMap))
		for rel := range linkedMap {
			linkedList = append(linkedList, rel)
		}
		targetFiles := collectProjectNoteFiles(ws.Base, managedPaths, linkedList)

		var line string
		if len(targetFiles) == 0 {
			line = fmt.Sprintf("- %s: (no dedicated project note yet)\n", ws.Base)
		} else {
			parts := make([]string, 0, len(targetFiles))
			var summaries []string
			seenSummary := make(map[string]bool)
			for _, relPath := range targetFiles {
				count, counted := fileCounts[relPath]
				if !counted {
					if file, err := a.ReadFile(ctx, relPath); err == nil {
						parsed := vault.ParseFile(file.RelPath, file.FileRevision, []byte(file.RawContent))
						var candidateRoots []string
						if !checkedFiles[relPath] {
							checkedFiles[relPath] = true
							candidateRoots = activeRoots
							if resolveSiblingRoots != nil {
								candidateRoots = mergeWorkspaceRoots(candidateRoots, resolveSiblingRoots(relPath))
							}
						}
						for _, entry := range parsed.Entries {
							if vault.EntryExpired(entry.UntilDate, now) || entry.FactText == vault.ExpiredFactPlaceholder {
								continue
							}
							count++
							if len(candidateRoots) > 0 && !entry.IsEvent() && entry.Status != vault.StatusHypothesis {
								if staleList := doctor.CheckEntryAnchorsFastMulti(candidateRoots, entry); len(staleList) > 0 {
									staleAnchors += len(staleList)
								}
							}
						}
					}
					fileCounts[relPath] = count
				}
				parts = append(parts, fmt.Sprintf("%s (%d)", relPath, count))
				if sum := indexSummaries[relPath]; sum != "" && !seenSummary[sum] {
					seenSummary[sum] = true
					summaries = append(summaries, sum)
				}
			}
			line = fmt.Sprintf("- %s: %s", ws.Base, strings.Join(parts, ", "))
			if len(summaries) > 0 {
				line += " — " + strings.Join(summaries, "; ")
			}
			line += "\n"
		}
		if b.Len()+len(line)+len(footer) <= budget {
			b.WriteString(line)
		}
	}
	b.WriteString(footer)
	return b.String(), staleAnchors
}

func extractIndexSummariesByFile(memoryRaw string, linkIdx *vault.LinkIndex) map[string]string {
	out := make(map[string]string)
	if strings.TrimSpace(memoryRaw) == "" {
		return out
	}
	normalized := strings.ReplaceAll(memoryRaw, "\r\n", "\n")
	inIndex := false
	for _, line := range strings.Split(normalized, "\n") {
		clean := strings.TrimSpace(line)
		if strings.HasPrefix(clean, "# ") || strings.HasPrefix(clean, "## ") {
			inIndex = strings.EqualFold(clean, "## index")
			continue
		}
		if !inIndex {
			continue
		}
		if !strings.HasPrefix(clean, "- ") && !strings.HasPrefix(clean, "* ") {
			continue
		}
		factText, _ := vault.SplitFactAndMetadata(clean[2:])
		summary := vault.ExtractEntryIndexSummary(factText)
		if summary == "" {
			continue
		}
		rest := factText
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
			target := strings.TrimSpace(rest[:end])
			rest = rest[end+2:]
			if target == "" {
				continue
			}
			resolved := ""
			if linkIdx != nil {
				if res := linkIdx.Resolve(target); res.ResolvedPath != "" {
					resolved = res.ResolvedPath
				}
			}
			if resolved == "" {
				cleanTarget := strings.TrimPrefix(filepath.ToSlash(target), "./")
				if !strings.Contains(cleanTarget, "/") {
					cleanTarget = "notes/" + cleanTarget
				}
				lower := strings.ToLower(cleanTarget)
				if !strings.HasSuffix(lower, ".md") && !strings.HasSuffix(lower, ".markdown") {
					cleanTarget += ".md"
				}
				if validated, err := vault.ValidateRelPath(cleanTarget); err == nil {
					resolved = validated
				}
			}
			if resolved != "" && out[resolved] == "" {
				out[resolved] = summary
			}
		}
	}
	return out
}

func mergeWorkspaceRoots(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	out := make([]string, 0, len(base)+len(extra))
	seen := make(map[string]bool, len(base)+len(extra))
	for _, r := range base {
		trimmed := strings.TrimSpace(r)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	for _, r := range extra {
		trimmed := strings.TrimSpace(r)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// readEntryWithoutLock reads the context entry file for injection when an
// unborn repository has no commits yet while the lock is held.
func (a *App) readEntryWithoutLock() (vault.FileRead, error) {
	root, err := vault.OpenRoot(a.cfg.RepoPath)
	if err != nil {
		return vault.FileRead{}, err
	}
	defer root.Close()
	file, err := root.ReadFile(vault.EntryPointName)
	return a.projectRead(vault.EntryPointName, file, err)
}

// readOversizedEntryPrefix reads a bounded prefix of MEMORY.md when the on-disk
// file exceeds MaxTextFileBytes, so `start` and `context` can still inject the
// valid top lines and append the documented truncation notice instead of
// failing the hook.
func (a *App) readOversizedEntryPrefix() (vault.FileRead, error) {
	path := filepath.Join(a.cfg.RepoPath, vault.EntryPointName)
	f, err := os.Open(path)
	if err != nil {
		return vault.FileRead{}, err
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, int64(MaxInjectedBytes*2)))
	if err != nil {
		return vault.FileRead{}, err
	}
	for len(buf) > 0 && !utf8.Valid(buf) {
		buf = buf[:len(buf)-1]
	}
	raw := vault.FileRead{
		RelPath:      vault.EntryPointName,
		FileRevision: vault.FileRevision("100644", buf),
		Kind:         vault.KindEntryPoint,
		SizeBytes:    int64(len(buf)),
		Editable:     true,
		RawContent:   string(buf),
	}
	return a.projectRead(vault.EntryPointName, raw, nil)
}

// readUserInstructions returns the optional $STATE/INSTRUCTIONS.md, bounded and
// without following a symbolic link. A missing or unreadable file is not an
// error: the embedded instructions still apply.
func readUserInstructions(stateDir string) (string, bool) {
	path := filepath.Join(stateDir, "INSTRUCTIONS.md")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > userInstructionsLimit {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > userInstructionsLimit {
		return "", false
	}
	if strings.TrimSpace(string(data)) == "" {
		return "", false
	}
	return string(data), true
}
