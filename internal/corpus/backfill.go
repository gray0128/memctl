package corpus

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

// This file implements the backfill scan of docs/12-session-corpus-dreaming.md
// section 2.2.2: `dream --prepare` sweeps the local session stores of the known
// hosts and adds the recent sessions of the current project to the digest pool.
//
// The documented order is "narrow by project first, then sort by time": hosts
// whose store directory encodes the working directory are filtered by name, and
// a host whose store is not organised by project is sniffed from its own
// metadata and closed as soon as the project differs. Only the matching logs
// become candidates, they are ordered by modification time, and at most
// MaxBackfillFilesPerRun of them are distilled within BackfillBudget. Every
// failure is silent, exactly like the real-time path.

const (
	// MaxBackfillFilesPerRun bounds how many candidate logs one sweep distils.
	MaxBackfillFilesPerRun = 50
	// BackfillBudget is the wall-clock budget of one sweep. Running out of
	// budget keeps what was already distilled and is not a failure.
	BackfillBudget = 5 * time.Second
)

// errBudget stops a log read once the sweep has spent its wall-clock budget. It
// is not reported to the caller: the session is simply not distilled this run.
var errBudget = errors.New("backfill budget exhausted")

// BackfillRequest is one sweep of the local session stores.
type BackfillRequest struct {
	// Cwd is the project whose sessions are collected. Only sessions whose
	// working directory has the same cwdKey enter the pool, unless Project
	// targets another project.
	Cwd string
	// Project optionally targets a project (`sha256:` cwdKey or cwdBase)
	// across all flat and sniffed session stores when it names a project
	// different from Cwd.
	Project string
	// Device is the source-tag device segment.
	Device string
	// Home is the session-store root. An empty value resolves the current
	// user's home directory.
	Home string
	// RepoPath optionally identifies the memory repository directory to exclude
	// during Antigravity path inference.
	RepoPath string
	// WroteMemory reports whether a session already produced a commit with
	// its trailer. It is optional; a nil callback records false.
	WroteMemory func(sid string) bool
	// Named matcher for prompt-injection phrases; injected explicitly by the
	// caller (normally doctor.ContainsSuspiciousInstruction).
	SuspiciousMatcher func(string) bool
	// Now is the injectable clock.
	Now func() time.Time
	// Budget overrides BackfillBudget. Zero keeps the documented constant;
	// tests use it to exercise the deadline without waiting five seconds.
	Budget time.Duration
	// GitRun optionally runs Git commands to resolve subdirectories and
	// linked worktrees to their canonical project root.
	GitRun func(context.Context, string, ...string) (string, error)
}

// BackfillResult reports what one sweep did, for diagnostics and tests.
type BackfillResult struct {
	// Collected is the number of newly distilled sessions.
	Collected int
	// Files is the number of candidate logs that were distilled.
	Files int
	// SkippedProject is the number of sniffed logs whose recorded working
	// directory belongs to another project.
	SkippedProject int
	// TimedOut reports that the wall-clock budget stopped the sweep early.
	TimedOut bool
}

// Backfill distils the recent sessions of req.Cwd (or req.Project when it
// targets another project) that are missing from the pool or newer than their
// cached digest. It never returns an error: a missing store, an unreadable log
// and an exhausted budget all keep the already collected digests. When a cached
// session is re-distilled because its log grew, mergeExistingDigest preserves
// its consumption and wrote-memory metadata.
func Backfill(cache *Cache, req BackfillRequest) BackfillResult {
	result := BackfillResult{}
	project := strings.TrimSpace(req.Project)
	if cache == nil || (req.Cwd == "" && project == "") || !Enabled(os.Getenv) {
		return result
	}
	now := req.Now
	if now == nil {
		now = time.Now
	}
	budget := req.Budget
	if budget <= 0 {
		budget = BackfillBudget
	}
	deadline := now().Add(budget)
	expired := func() bool { return !now().Before(deadline) }

	sweep := &sweep{
		result:   &result,
		expired:  expired,
		now:      now,
		gitRun:   req.GitRun,
		roots:    make(map[string]string),
		repoPath: req.RepoPath,
	}
	projectRoot := ""
	if req.Cwd != "" {
		projectRoot = sweep.resolveRoot(req.Cwd)
	}
	cwdKey := CwdKey(projectRoot)
	isCrossProject := project != "" && (req.Cwd == "" || (project != cwdKey && project != CwdBase(projectRoot)))
	if isCrossProject {
		sweep.targetProject = project
	} else {
		sweep.targetKey = cwdKey
	}

	candidates := discoverCandidates(req, projectRoot, isCrossProject, sweep)
	if len(candidates) == 0 && expired() {
		result.TimedOut = true
		return result
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].mtime.Equal(candidates[j].mtime) {
			return candidates[i].path < candidates[j].path
		}
		return candidates[i].mtime.After(candidates[j].mtime)
	})

	collectorCwd := projectRoot
	if isCrossProject {
		collectorCwd = ""
	}
	collector := Collector{
		Device:            req.Device,
		Cwd:               collectorCwd,
		Home:              req.Home,
		RepoPath:          req.RepoPath,
		SuspiciousMatcher: req.SuspiciousMatcher,
		Now:               now,
		GitRun:            req.GitRun,
		resolveRoot:       sweep.resolveRoot,
	}
	for _, candidate := range candidates {
		if result.Files >= MaxBackfillFilesPerRun || expired() {
			result.TimedOut = expired()
			break
		}
		// The list is ordered by modification time, so the first entry past
		// the TTL ends the sweep instead of scanning a whole archive.
		if now().Sub(candidate.mtime) > CorpusStateTTL {
			break
		}
		// A candidate whose session id is known needs no read when its cached
		// digest is already at least as new as the file.
		if candidate.sid != "" {
			if existing, ok := cache.Load(candidate.agent, candidate.sid); ok && shouldSkipCached(existing, candidate.mtime) {
				continue
			}
		}
		result.Files++
		digest, ok := distillFile(collector, candidate.agent, candidate.sid, candidate.path, deadline, now)
		if !ok {
			if expired() {
				result.TimedOut = true
				break
			}
			continue
		}
		// A store name is a lossy escape, so the log's own working directory
		// is what actually decides the project.
		if !sweep.matchesDigest(digest) {
			result.SkippedProject++
			continue
		}
		if digest.projectRoot != "" {
			cache.SaveProjectRoot(digest.projectRoot, now())
		}
		if req.WroteMemory != nil && req.WroteMemory(digest.SessionID) {
			digest.WroteMemoryInSess = true
		}
		existing, hasExisting := cache.Load(digest.Agent, digest.SessionID)
		changed := !hasExisting
		needsSave := !hasExisting
		if hasExisting {
			digest = mergeExistingDigest(existing, digest)
			changed = digestChanged(existing, digest)
			needsSave = changed || digest.SourceMtime != existing.SourceMtime
		}
		if needsSave {
			if err := cache.Save(digest); err != nil {
				continue
			}
		}
		if changed {
			result.Collected++
		}
	}
	return result
}

// shouldSkipCached reports whether a cached digest already covers mtime. It
// prefers the exact SourceMtime recorded at distillation time and falls back to
// second-precision UpdatedAt for digests written before SourceMtime existed.
func shouldSkipCached(existing Digest, mtime time.Time) bool {
	if existing.SourceMtime != "" {
		if ref, err := time.Parse(time.RFC3339Nano, existing.SourceMtime); err == nil {
			return !mtime.After(ref)
		}
	}
	if existing.UpdatedAt != "" {
		if ref, err := time.Parse(time.RFC3339, existing.UpdatedAt); err == nil {
			return !mtime.Truncate(time.Second).After(ref)
		}
	}
	return false
}

// digestChanged reports whether a re-distilled digest carries any content
// change compared to existing (ignoring bookkeeping timestamps).
func digestChanged(existing, next Digest) bool {
	return !turnsEqual(existing.Turns, next.Turns) ||
		existing.Truncated != next.Truncated ||
		existing.WroteMemoryInSess != next.WroteMemoryInSess ||
		existing.CwdKey != next.CwdKey
}

// distillFile reads one session log under the sweep budget. A false result
// means the log was unreadable, held nothing keepable or was cut short by the
// budget; a cut-short log is not saved, because caching an incomplete session
// would make the next sweep skip it as already present.
func distillFile(c Collector, agent, sid, path string, deadline time.Time, now func() time.Time) (Digest, bool) {
	stream, err := openSessionStream(path)
	if err != nil {
		return Digest{}, false
	}
	defer stream.Close()
	reader := &budgetReader{reader: stream.reader, deadline: deadline, now: now}
	digest, ok := c.Collect(agent, sid, reader)
	if !ok || reader.expired {
		return Digest{}, false
	}
	digest.Truncated = digest.Truncated || stream.Truncated()
	if !stream.mtime.IsZero() {
		digest.SourceMtime = stream.mtime.UTC().Format(time.RFC3339Nano)
	}
	return digest, true
}

// candidate is one session log of the current project.
type candidate struct {
	agent string
	path  string
	// sid is known from the store layout when the directory or file name
	// carries it; a sniffed log leaves it empty and the log fills it in.
	sid   string
	mtime time.Time
}

// discoverCandidates lists the session logs of the target project across the
// supported hosts. It applies the project pre-filter of section 2.2.2 and
// honours the deadline, so a large store cannot spend the whole budget before
// the first log is distilled.
func discoverCandidates(req BackfillRequest, projectRoot string, isCrossProject bool, sweep *sweep) []candidate {
	home := req.Home
	if home == "" {
		resolved, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		home = resolved
	}
	var out []candidate

	if isCrossProject {
		out = append(out, discoverAllFlat(home, filepath.FromSlash(".claude/projects"), "claude-code", claudeSessionID, sweep)...)
		out = append(out, discoverAllFlat(home, filepath.FromSlash(".codebuddy/projects"), "codebuddy", claudeSessionID, sweep)...)
		out = append(out, discoverAllFlat(home, filepath.FromSlash(".workbuddy/projects"), "workbuddy", claudeSessionID, sweep)...)
		out = append(out, discoverAllFlat(home, piSessionStore("pi"), "pi", piSessionID, sweep)...)
		out = append(out, discoverAllFlat(home, piSessionStore("omp"), "omp", piSessionID, sweep)...)
		out = append(out, discoverAllDSH(home, sweep)...)
	} else {
		roots := projectSearchRoots(req.GitRun, projectRoot, req.Cwd)
		// Hosts whose store directory is the escaped working directory: visit
		// the project root, its subdirectories and any linked git worktrees.
		// CodeBuddy and WorkBuddy use their own escaping, which preserves
		// underscores and spaces.
		out = append(out, discoverFlat(home, filepath.FromSlash(".claude/projects"), buildFlatTargets(roots, claudeDir, false), "claude-code", claudeSessionID, sweep)...)
		out = append(out, discoverFlat(home, filepath.FromSlash(".codebuddy/projects"), buildFlatTargets(roots, codeBuddyDir, false), "codebuddy", claudeSessionID, sweep)...)
		out = append(out, discoverFlat(home, filepath.FromSlash(".workbuddy/projects"), buildFlatTargets(roots, codeBuddyDir, false), "workbuddy", claudeSessionID, sweep)...)
		out = append(out, discoverFlat(home, piSessionStore("pi"), buildFlatTargets(roots, piDir, true), "pi", piSessionID, sweep)...)
		// OMP shares pi's session directory naming and transcript format, so the
		// same projection finds its store. See docs/17-omp-integration.md.
		out = append(out, discoverFlat(home, piSessionStore("omp"), buildFlatTargets(roots, piDir, true), "omp", piSessionID, sweep)...)
		out = append(out, discoverDSH(home, buildFlatTargets(roots, escapeDSH, true), sweep)...)
	}
	// Hosts whose store is not organised by project: the log decides, and a
	// log of another project is closed after its metadata records.
	out = append(out, sniffCodexStore(home, sweep)...)
	out = append(out, sniffAntigravityStore(home, sweep)...)
	return out
}

// sweep carries the per-run deadline, target project filter and memoized
// project-root lookups into discovery.
type sweep struct {
	result        *BackfillResult
	expired       func() bool
	now           func() time.Time
	gitRun        func(context.Context, string, ...string) (string, error)
	roots         map[string]string
	targetKey     string
	targetProject string
	repoPath      string
}

// cutoff is the oldest modification time a log may have to enter the pool.
func (s *sweep) cutoff() time.Time { return s.now().Add(-CorpusStateTTL) }

// resolveRoot normalises cwd to its project root, memoized per sweep by
// evalSymlinksSafe(cwd).
func (s *sweep) resolveRoot(cwd string) string {
	if cwd == "" {
		return ""
	}
	key := evalSymlinksSafe(cwd)
	if s == nil {
		return key
	}
	if s.roots != nil {
		if resolved, ok := s.roots[key]; ok {
			return resolved
		}
	}
	resolved := key
	if s.gitRun != nil {
		resolved = ResolveProjectRoot(context.Background(), s.gitRun, cwd)
	}
	if s.roots == nil {
		s.roots = make(map[string]string)
	}
	s.roots[key] = resolved
	return resolved
}

// matchesTarget reports whether a resolved project root matches this sweep's
// target project.
func (s *sweep) matchesTarget(resolvedCwd string) bool {
	if resolvedCwd == "" {
		return false
	}
	if s.targetProject != "" {
		if strings.HasPrefix(s.targetProject, "sha256:") {
			return CwdKey(resolvedCwd) == s.targetProject
		}
		return CwdBase(resolvedCwd) == s.targetProject
	}
	return CwdKey(resolvedCwd) == s.targetKey
}

// matchesDigest reports whether a distilled digest matches this sweep's target
// project.
func (s *sweep) matchesDigest(d Digest) bool {
	if s.targetProject != "" {
		if strings.HasPrefix(s.targetProject, "sha256:") {
			return d.CwdKey == s.targetProject
		}
		return d.CwdBase == s.targetProject
	}
	return d.CwdKey == s.targetKey
}

type flatTarget struct {
	dir       string
	subPrefix string
}

func buildFlatTargets(roots []string, escape func(string) string, trimDoubleDash bool) []flatTarget {
	targets := make([]flatTarget, 0, len(roots))
	seen := make(map[string]bool, len(roots))
	for _, root := range roots {
		dir := escape(root)
		if dir == "" || dir == "--" || dir == "----" || seen[dir] {
			continue
		}
		seen[dir] = true
		subPrefix := dir + "-"
		if trimDoubleDash {
			subPrefix = strings.TrimSuffix(dir, "--") + "-"
		}
		targets = append(targets, flatTarget{dir: dir, subPrefix: subPrefix})
	}
	return targets
}

func matchesFlatDir(name string, targets []flatTarget) bool {
	for _, target := range targets {
		if name == target.dir || strings.HasPrefix(name, target.subPrefix) {
			return true
		}
	}
	return false
}

// projectSearchRoots collects the canonical project root, the caller's raw cwd
// (if distinct, e.g. symlinked), and any linked git worktree roots.
func projectSearchRoots(run func(context.Context, string, ...string) (string, error), projectRoot, rawCwd string) []string {
	var roots []string
	seen := make(map[string]bool)
	add := func(dir string) {
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		if seen[clean] {
			return
		}
		seen[clean] = true
		roots = append(roots, clean)
	}
	add(projectRoot)
	add(rawCwd)
	for _, wt := range worktreeRoots(context.Background(), run, projectRoot, rawCwd) {
		add(wt)
		add(evalSymlinksSafe(wt))
	}
	return roots
}

// worktreeRoots discovers linked worktree directories via `git worktree list --porcelain`.
func worktreeRoots(ctx context.Context, run func(context.Context, string, ...string) (string, error), projectRoot, rawCwd string) []string {
	if run == nil {
		return nil
	}
	dir := projectRoot
	if dir == "" {
		dir = rawCwd
	}
	if dir == "" {
		return nil
	}
	out, err := run(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil && rawCwd != "" && rawCwd != dir {
		out, err = run(ctx, rawCwd, "worktree", "list", "--porcelain")
	}
	if err != nil {
		return nil
	}
	var roots []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "worktree ") {
			continue
		}
		if wt := strings.TrimSpace(strings.TrimPrefix(line, "worktree ")); wt != "" {
			roots = append(roots, wt)
		}
	}
	return roots
}

// discoverFlat lists the session files of one host that keys its store by the
// escaped working directory, including escaped subdirectory and worktree
// directories.
func discoverFlat(home, store string, targets []flatTarget, agent string, sessionID func(string) string, sweep *sweep) []candidate {
	if sweep.expired() || len(targets) == 0 {
		return nil
	}
	storeRoot := filepath.Join(home, store)
	dirs, err := os.ReadDir(storeRoot)
	if err != nil {
		return nil
	}
	var out []candidate
	for _, dirEntry := range dirs {
		if sweep.expired() {
			return out
		}
		if !dirEntry.IsDir() || !matchesFlatDir(dirEntry.Name(), targets) {
			continue
		}
		out = append(out, readFlatDir(filepath.Join(storeRoot, dirEntry.Name()), agent, sessionID)...)
	}
	return out
}

func readFlatDir(root, agent string, sessionID func(string) string) []candidate {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []candidate
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, candidate{
			agent: agent,
			path:  filepath.Join(root, entry.Name()),
			sid:   sessionID(entry.Name()),
			mtime: info.ModTime(),
		})
	}
	return out
}

// discoverAllFlat sweeps every project directory under a flat store for
// cross-project `--project` backfill, pre-filtering logs by cutoff and sniffed
// project root.
func discoverAllFlat(home, store, agent string, sessionID func(string) string, sweep *sweep) []candidate {
	if sweep.expired() {
		return nil
	}
	storeRoot := filepath.Join(home, store)
	dirs, err := os.ReadDir(storeRoot)
	if err != nil {
		return nil
	}
	cutoff := sweep.cutoff()
	var out []candidate
	for _, dirEntry := range dirs {
		if sweep.expired() {
			return out
		}
		if !dirEntry.IsDir() {
			continue
		}
		root := filepath.Join(storeRoot, dirEntry.Name())
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if sweep.expired() {
				return out
			}
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
				continue
			}
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() || info.ModTime().Before(cutoff) {
				continue
			}
			path := filepath.Join(root, entry.Name())
			cwd := sniffFlatCwd(agent, path)
			if cwd == "" || !sweep.matchesTarget(sweep.resolveRoot(cwd)) {
				sweep.result.SkippedProject++
				continue
			}
			out = append(out, candidate{
				agent: agent,
				path:  path,
				sid:   sessionID(entry.Name()),
				mtime: info.ModTime(),
			})
		}
	}
	return out
}

// discoverDSH lists the DSH session records of the matching escaped project,
// subdirectory, and worktree directories. Each session has its own directory
// with one or more versioned zstd records and the highest version is kept.
func discoverDSH(home string, targets []flatTarget, sweep *sweep) []candidate {
	if sweep.expired() || len(targets) == 0 {
		return nil
	}
	storeRoot := filepath.Join(home, ".dsh", "sessions")
	dirs, err := os.ReadDir(storeRoot)
	if err != nil {
		return nil
	}
	var out []candidate
	for _, dirEntry := range dirs {
		if sweep.expired() {
			return out
		}
		if !dirEntry.IsDir() || !matchesFlatDir(dirEntry.Name(), targets) {
			continue
		}
		out = append(out, readDSHProjectDir(filepath.Join(storeRoot, dirEntry.Name()))...)
	}
	return out
}

func readDSHProjectDir(root string) []candidate {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []candidate
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		name, version := "", -1
		var modified time.Time
		for _, file := range files {
			if file.IsDir() {
				continue
			}
			next := dshVersion(file.Name())
			if next < 0 || next <= version {
				continue
			}
			info, err := file.Info()
			if err != nil {
				continue
			}
			name, version, modified = file.Name(), next, info.ModTime()
		}
		if name == "" {
			continue
		}
		out = append(out, candidate{
			agent: "dsh",
			path:  filepath.Join(dir, name),
			sid:   entry.Name(),
			mtime: modified,
		})
	}
	return out
}

// discoverAllDSH sweeps every DSH project directory for cross-project
// `--project` backfill.
func discoverAllDSH(home string, sweep *sweep) []candidate {
	if sweep.expired() {
		return nil
	}
	storeRoot := filepath.Join(home, ".dsh", "sessions")
	dirs, err := os.ReadDir(storeRoot)
	if err != nil {
		return nil
	}
	cutoff := sweep.cutoff()
	var out []candidate
	for _, dirEntry := range dirs {
		if sweep.expired() {
			return out
		}
		if !dirEntry.IsDir() {
			continue
		}
		for _, cand := range readDSHProjectDir(filepath.Join(storeRoot, dirEntry.Name())) {
			if sweep.expired() {
				return out
			}
			if cand.mtime.Before(cutoff) {
				continue
			}
			cwd := sniffFlatCwd("dsh", cand.path)
			if cwd == "" || !sweep.matchesTarget(sweep.resolveRoot(cwd)) {
				sweep.result.SkippedProject++
				continue
			}
			out = append(out, cand)
		}
	}
	return out
}

const flatSniffLines = 50

// sniffFlatCwd reads the working directory from the leading metadata of a
// flat-store session log so cross-project backfill can pre-filter before
// hitting MaxBackfillFilesPerRun.
func sniffFlatCwd(agent, path string) string {
	stream, err := openSessionStream(path)
	if err != nil {
		return ""
	}
	defer stream.Close()
	reader := stream.reader
	if agent == "dsh" {
		decoder, err := zstd.NewReader(reader, zstd.WithDecoderConcurrency(1))
		if err != nil {
			return ""
		}
		defer decoder.Close()
		reader = decoder
	}
	scanner := newLineScanner(reader)
	for line := 0; line < flatSniffLines && scanner.scan(); line++ {
		value, ok := decodeLine(scanner.text())
		if !ok {
			continue
		}
		switch agent {
		case "pi", "omp", "dsh":
			if stringField(value, "type") == "session" {
				if cwd := stringField(value, "cwd"); cwd != "" {
					return cwd
				}
			}
		default:
			if cwd := stringField(value, "cwd"); cwd != "" {
				return cwd
			}
		}
	}
	return ""
}

// dshVersion returns the N of session.vN.jsonl.zstd; an unsuffixed record is
// version 0 and any other name is not a record.
func dshVersion(name string) int {
	const prefix, suffix = "session.v", ".jsonl.zstd"
	if name == "session.jsonl.zstd" {
		return 0
	}
	if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
		return -1
	}
	value := 0
	for _, digit := range strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix) {
		if digit < '0' || digit > '9' {
			return -1
		}
		value = value*10 + int(digit-'0')
	}
	return value
}

// sniffCodexStore lists the recent Codex rollouts of the target project. The
// store is partitioned by date, so each rollout is opened only up to its
// session_meta line; a rollout of another project is counted as skipped and
// closed before its dialogue is read.
func sniffCodexStore(home string, sweep *sweep) []candidate {
	if sweep.expired() {
		return nil
	}
	var out []candidate
	walkSessionFiles(filepath.Join(home, filepath.FromSlash(".codex/sessions")), func(path string, info fs.FileInfo) {
		if sweep.expired() || info.ModTime().Before(sweep.cutoff()) {
			return
		}
		cwd, sid := sniffCodexFile(path)
		if cwd == "" || !sweep.matchesTarget(sweep.resolveRoot(cwd)) {
			sweep.result.SkippedProject++
			return
		}
		out = append(out, candidate{agent: "codex", path: path, sid: sid, mtime: info.ModTime()})
	})
	return out
}

// sniffAntigravityStore lists the recent Antigravity transcripts of the target
// project. The brain directory is the session id and the working directory only
// appears in the conversation's tool arguments, so the log decides.
func sniffAntigravityStore(home string, sweep *sweep) []candidate {
	if sweep.expired() {
		return nil
	}
	var out []candidate
	seen := make(map[string]bool)
	for _, store := range antigravityBrainDirs {
		root := filepath.Join(home, filepath.FromSlash(store))
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() || seen[entry.Name()] {
				continue
			}
			path := filepath.Join(root, entry.Name(), ".system_generated", "logs", "transcript.jsonl")
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() || info.ModTime().Before(sweep.cutoff()) {
				continue
			}
			if sweep.expired() {
				return out
			}
			cwd, _ := sniffAntigravityFileWithContext(path, home, sweep.repoPath)
			if cwd == "" || !sweep.matchesTarget(sweep.resolveRoot(cwd)) {
				sweep.result.SkippedProject++
				continue
			}
			seen[entry.Name()] = true
			out = append(out, candidate{agent: "antigravity", path: path, sid: entry.Name(), mtime: info.ModTime()})
		}
	}
	return out
}

// sniffCodexFile reads a rollout's working directory and session id from its
// session_meta line.
func sniffCodexFile(path string) (string, string) {
	stream, err := openSessionStream(path)
	if err != nil {
		return "", ""
	}
	defer stream.Close()
	return sniffCodex(stream.reader)
}

// sniffAntigravityFile reads a transcript's working directory from its
// explicit Cwd metadata or tool path voting.
func sniffAntigravityFile(path string) (string, string) {
	return sniffAntigravityFileWithContext(path, "", "")
}

func sniffAntigravityFileWithContext(path, home, repoPath string) (string, string) {
	stream, err := openSessionStream(path)
	if err != nil {
		return "", ""
	}
	defer stream.Close()
	return sniffAntigravityWithContext(stream.reader, home, repoPath)
}

// walkSessionFiles visits every regular .jsonl file under root without
// following a symbolic link. An unreadable directory is skipped instead of
// aborting the walk.
func walkSessionFiles(root string, visit func(path string, info fs.FileInfo)) {
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if entry != nil && entry.IsDir() && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		visit(path, info)
		return nil
	})
}

// budgetReader stops a log read when the sweep deadline passes and records that
// it did, so a half-read session is not reported as complete.
type budgetReader struct {
	reader   io.Reader
	deadline time.Time
	now      func() time.Time
	expired  bool
}

// Read implements io.Reader.
func (b *budgetReader) Read(p []byte) (int, error) {
	if !b.now().Before(b.deadline) {
		b.expired = true
		return 0, errBudget
	}
	return b.reader.Read(p)
}

// claudeDir returns the store directory name Claude Code uses for one working
// directory. Every separator, space and underscore becomes a dash; the escaping
// is one-way, so the match is made forward and the log's own `cwd` field remains
// authoritative.
func claudeDir(cwd string) string {
	var builder strings.Builder
	for _, char := range cwd {
		switch char {
		case '/', '\\', '_', ' ':
			builder.WriteByte('-')
		default:
			builder.WriteRune(char)
		}
	}
	return builder.String()
}

// claudeSessionID reads the session id from a Claude Code transcript name:
// the file is named `<sid>.jsonl`.
func claudeSessionID(name string) string {
	return strings.TrimSuffix(name, ".jsonl")
}

// piDir returns the pi session directory name for one working directory: pi
// only replaces separators and wraps the result in `--`.
func piDir(cwd string) string {
	return "--" + strings.Trim(strings.ReplaceAll(cwd, "/", "-"), "-") + "--"
}

// piSessionStore returns the store root, relative to the home directory, of a
// host with pi's session layout. pi and OMP differ only in this root, so the
// sweep and LocateSession share it instead of repeating the path.
func piSessionStore(agent string) string {
	if agent == "omp" {
		return filepath.FromSlash(".omp/agent/sessions")
	}
	return filepath.FromSlash(".pi/agent/sessions")
}

// piSessionID reads the session id from a pi transcript name, which is
// `<timestamp>_<sid>.jsonl`. The file name is a lookup shortcut only; the log's
// own `session` record stays authoritative.
func piSessionID(name string) string {
	name = strings.TrimSuffix(name, ".jsonl")
	if index := strings.LastIndex(name, "_"); index >= 0 {
		return name[index+1:]
	}
	return name
}

// escapeDSH renders a working directory the way DSH names its session
// directories: separators become dashes, every character outside the literal
// set (letters, digits, `_` and `-`) becomes an uppercase `~XXXX` escape, and
// the result is wrapped in `--`. A space is therefore `~0020`, not a literal
// blank.
func escapeDSH(cwd string) string {
	var builder strings.Builder
	builder.WriteString("--")
	for _, char := range strings.TrimPrefix(strings.ReplaceAll(cwd, "\\", "/"), "/") {
		switch {
		case char == '/':
			builder.WriteByte('-')
		case char == '_' || char == '-' || char >= '0' && char <= '9' ||
			char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z':
			builder.WriteRune(char)
		default:
			builder.WriteByte('~')
			builder.WriteString(hex4(char))
		}
	}
	builder.WriteString("--")
	return builder.String()
}

// hex4 formats one rune as four uppercase hexadecimal digits, the escape width
// DSH uses for every non-ASCII character.
func hex4(char rune) string {
	const digits = "0123456789ABCDEF"
	value := int(char)
	return string([]byte{
		digits[(value>>12)&0xF],
		digits[(value>>8)&0xF],
		digits[(value>>4)&0xF],
		digits[value&0xF],
	})
}
