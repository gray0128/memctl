package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gray0128/memctl/internal/app"
	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/hookio"
)

// This file wires the local session-corpus collector into the Hook commands of
// docs/12-session-corpus-dreaming.md section 2.2. Collection is best effort:
// nothing here may change a Hook's exit code, and every failure is silent by
// design.

// collectCorpus distills the current session log into the local digest cache.
// It runs on `sync` and `end`, with the transcript path coming from the hook
// payload's `transcript_path` or the explicit `--transcript` flag.
func collectCorpus(cfg config.Config, agent, sid, transcript, cwd string) {
	collectCorpusWithOverride(cfg, agent, sid, transcript, cwd, false)
}

func collectCorpusWithOverride(cfg config.Config, agent, sid, transcript, cwd string, overrideCwd bool) {
	if !corpus.Enabled(os.Getenv) || (transcript == "" && sid == "") {
		return
	}
	if cwd == "" {
		if dir, err := os.Getwd(); err == nil && !corpus.IsHostConfigDir(dir) {
			cwd = dir
		}
	}
	if cwd != "" {
		cwd = corpus.ResolveProjectRoot(context.Background(), git.Run, cwd)
		if corpus.IsHostConfigDir(cwd) {
			cwd = ""
			overrideCwd = false
		}
	}
	if transcript == "" && sid != "" {
		transcript = corpus.LocateSession(agent, sid, cwd, "")
	}
	path := corpus.ResolveTranscript(transcript, cwd)
	if path == "" {
		return
	}
	cache := corpus.OpenCache(cfg.StateDir, config.RepoID(cfg.RepoPath))
	// The TTL cleanup runs on every collection so an abandoned cache cannot
	// grow without bound. A consumed digest is kept while its proposal record
	// still exists; the proposal store is the authority for that.
	cache.Prune(time.Now(), corpusProposalExists(cfg))
	writer := corpus.Writer{
		Cache:             cache,
		SuspiciousMatcher: doctor.ContainsSuspiciousInstruction,
	}
	digest, ok := writer.Collect(corpus.RealTimeRequest{
		Agent:             agent,
		SID:               sid,
		TranscriptPath:    path,
		Cwd:               cwd,
		OverrideCwd:       overrideCwd,
		RepoPath:          cfg.RepoPath,
		Device:            hookio.ResolveDevice(os.Getenv),
		SuspiciousMatcher: doctor.ContainsSuspiciousInstruction,
		GitRun:            git.Run,
	})
	if !ok || digest.WroteMemoryInSess {
		return
	}
	// The session's own commits tell the current agent to weigh this digest
	// lower: a session that already recorded memories rarely has more to
	// extract. The check is read-only and bounded, and a failure leaves the
	// flag false rather than claiming the session wrote nothing.
	if app.SessionWroteMemoryFor(cfg, digest.SessionID) {
		digest.WroteMemoryInSess = true
		_ = cache.Save(digest)
	}
}

// collectCorpusFromHook is the Hook form: the transcript path comes from the
// payload unless --transcript supplied one. The agent and session id use the
// documented resolution order so a payload-only invocation still records the
// right source tag.
func collectCorpusFromHook(cfg config.Config, agentFlag, sidFlag, explicit string, payload hookio.Input) {
	agent := hookio.ResolveAgent(agentFlag, os.Getenv)
	sid := hookio.NormalizeSID(hookio.ResolveSID(sidFlag, os.Getenv, payload), agent)
	collectCorpusFromPayload(cfg, agent, sid, explicit, payload)
}

// collectCorpusFromPayload resolves the transcript path and starts one
// bounded collection.
func collectCorpusFromPayload(cfg config.Config, agent, sid, explicit string, payload hookio.Input) {
	if payload.IsSubagentOrWorkflow() && !hookio.IncludeSubagents(os.Getenv) {
		return
	}
	transcript := explicit
	if transcript == "" {
		transcript = payload.TranscriptPath
	}
	cwd := ""
	overrideCwd := false
	if isValidHookCwd(payload.Cwd) {
		cwd = corpus.ResolveProjectRoot(context.Background(), git.Run, strings.TrimSpace(payload.Cwd))
		overrideCwd = !corpus.IsHostConfigDir(cwd)
	} else if len(payload.WorkspacePaths) > 0 && isValidHookCwd(payload.WorkspacePaths[0]) {
		cwd = corpus.ResolveProjectRoot(context.Background(), git.Run, strings.TrimSpace(payload.WorkspacePaths[0]))
	} else if dir, err := os.Getwd(); err == nil && !corpus.IsHostConfigDir(dir) {
		cwd = corpus.ResolveProjectRoot(context.Background(), git.Run, dir)
	}
	if len(payload.WorkspacePaths) > 1 {
		overrideCwd = false
	}
	collectCorpusWithOverride(cfg, agent, sid, transcript, cwd, overrideCwd)
}

func isValidHookCwd(dir string) bool {
	dir = strings.TrimSpace(dir)
	if dir == "" || !filepath.IsAbs(dir) || corpus.IsHostConfigDir(dir) {
		return false
	}
	if info, err := os.Stat(dir); err == nil {
		return info.IsDir()
	}
	return true
}

// corpusProposalExists reports whether a proposal record still exists, so a
// consumed digest survives the TTL exactly as long as its proposal does.
func corpusProposalExists(cfg config.Config) func(string) bool {
	return func(id string) bool {
		store := dream.OpenStore(cfg.StateDir, config.RepoID(cfg.RepoPath))
		_, err := store.Load(id)
		return err == nil
	}
}
