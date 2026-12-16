package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/dream"
	"github.com/gray0128/memctl/internal/vault"
)

// This file verifies the explicit apply of stage D-2 (T036) against the local
// Dreaming pipeline: D04 (the same proposal applied twice returns the same
// commit), D02 (an old-baseline proposal refuses to apply), A03 (the apply
// route is rejected in read-only mode), and end-to-end baseline consolidation
// via replace_entry + targetEntryIds + empty sessionIndices + detailLines.

// dreamProposalJSON is the CLI/HTTP proposal shape this file inspects.
type dreamProposalJSON struct {
	ProposalID    string   `json:"proposalId"`
	Status        string   `json:"status"`
	PatchHash     string   `json:"patchHash"`
	Diff          string   `json:"diff"`
	Warnings      []string `json:"warnings"`
	Error         string   `json:"error"`
	AppliedCommit string   `json:"appliedCommit"`
	Runner        string   `json:"runner"`
	Changes       []struct {
		Path   string `json:"path"`
		Action string `json:"action"`
	} `json:"changes"`
}

// proposeLocalHTTP prepares a local bundle with one live digest on the HTTP
// fixture and submits ops through dream.ProposeLocal.
func proposeLocalHTTP(t *testing.T, fixture *b1Fixture, ops ...dream.DreamOperation) dream.ProposeResult {
	t.Helper()
	service := dream.NewService(dream.Source{
		RepoPath: config.Canonical(fixture.repo),
		RepoID:   config.RepoID(fixture.repo),
		StateDir: filepath.Join(fixture.home, ".agent-memory"),
	})
	fixture.app.SetDreamService(service)

	project := filepath.Join(fixture.home, "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatalf("create project: %v", err)
	}
	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	cache := corpus.OpenCache(filepath.Join(fixture.home, ".agent-memory"), config.RepoID(config.Canonical(fixture.repo)))
	if err := cache.Save(corpus.Digest{
		SchemaVersion: corpus.SchemaVersion,
		Agent:         "claude-code",
		SessionID:     "sess-http",
		SourceTag:     "agent://device/claude-code/sess-http",
		Date:          day,
		UpdatedAt:     now.Format(time.RFC3339),
		CwdBase:       corpus.CwdBase(project),
		CwdKey:        corpus.CwdKey(project),
		Turns:         []corpus.Turn{{User: "organize topic", Assistant: "ok"}},
	}); err != nil {
		t.Fatalf("save digest: %v", err)
	}

	ctx := context.Background()
	bundle, err := service.PrepareLocal(ctx, dream.PrepareRequest{Cwd: project})
	if err != nil {
		t.Fatalf("PrepareLocal: %v", err)
	}
	result, err := service.ProposeLocal(ctx, dream.DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations:   ops,
	})
	if err != nil {
		t.Fatalf("ProposeLocal: %v", err)
	}
	return result
}

// TestD2DreamHTTPApplyCoversD04 covers the successful apply and the repeated
// apply: the second request returns the same commit and creates no new commit,
// and applying publishes a dream.updated SSE invalidation event.
func TestD2DreamHTTPApplyCoversD04(t *testing.T) {
	fixture := newB1Fixture(t, false)
	fixture.write(t, "topic.md", "# Topic\n- fact [source: test; added: 2026-01-01]\n")

	proposal := proposeLocalHTTP(t, fixture, dream.DreamOperation{
		Op:             dream.OpAppendEntry,
		Path:           "topic.md",
		Fact:           "organized",
		SessionIndices: []int{0},
	})
	if proposal.Status != dream.StatusReady || proposal.PatchHash == "" {
		t.Fatalf("proposal = %+v, want ready with a patch hash", proposal)
	}

	subscription := fixture.server.Events().Subscribe()
	defer subscription.Close()

	applyBody := fmt.Sprintf(`{"proposalId":%q,"patchHash":%q}`, proposal.ProposalID, proposal.PatchHash)
	applied := fixture.send(t, http.MethodPost, "/api/v1/dream:apply", applyBody, nil)
	mustStatus(t, applied.status, http.StatusOK)

	deadline := time.After(5 * time.Second)
	eventSeen := false
	for !eventSeen {
		select {
		case hint := <-subscription.Hints():
			if hint.Reason == "dream.updated" && hint.ProposalID == proposal.ProposalID && hint.Status == "applied" {
				eventSeen = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for the dream.updated event on apply")
		}
	}

	var mutation struct {
		Commit string `json:"commit"`
	}
	if err := json.Unmarshal(applied.body, &mutation); err != nil || mutation.Commit == "" {
		t.Fatalf("decode apply result: %v (%s)", err, applied.body)
	}
	if got := mustReadFile(t, filepath.Join(fixture.repo, "topic.md")); !strings.Contains(got, "organized") {
		t.Fatalf("apply did not write the proposal content: %q", got)
	}
	if head := gitOutput(t, os.Environ(), fixture.repo, "rev-parse", "HEAD"); head != mutation.Commit {
		t.Fatalf("apply commit = %q, HEAD = %q", mutation.Commit, head)
	}
	var stored dreamProposalJSON
	fixture.decode(t, fixture.get(t, "/api/v1/dream/"+proposal.ProposalID), &stored)
	if stored.Status != dream.StatusApplied || stored.AppliedCommit != mutation.Commit {
		t.Fatalf("stored proposal = %+v, want applied as %s", stored, mutation.Commit)
	}

	commits := gitOutput(t, os.Environ(), fixture.repo, "rev-list", "--count", "HEAD")
	repeat := fixture.send(t, http.MethodPost, "/api/v1/dream:apply", applyBody, nil)
	mustStatus(t, repeat.status, http.StatusOK)
	var repeated struct {
		Commit string `json:"commit"`
	}
	if err := json.Unmarshal(repeat.body, &repeated); err != nil {
		t.Fatal(err)
	}
	if repeated.Commit != mutation.Commit {
		t.Fatalf("repeated apply commit = %q, want %q", repeated.Commit, mutation.Commit)
	}
	if got := gitOutput(t, os.Environ(), fixture.repo, "rev-list", "--count", "HEAD"); got != commits {
		t.Fatalf("repeated apply created a commit: %s -> %s", commits, got)
	}
}

// TestD2DreamHTTPStaleCoversD02 covers the old-baseline rejection: after the
// repository moves, the apply is refused with 409 PROPOSAL_STALE, the proposal
// is marked stale and every proposed path is left untouched.
func TestD2DreamHTTPStaleCoversD02(t *testing.T) {
	fixture := newB1Fixture(t, false)
	fixture.write(t, "topic.md", "# Topic\n- fact [source: test; added: 2026-01-01]\n")

	proposal := proposeLocalHTTP(t, fixture, dream.DreamOperation{
		Op:             dream.OpAppendEntry,
		Path:           "topic.md",
		Fact:           "organized",
		SessionIndices: []int{0},
	})
	if proposal.Status != dream.StatusReady {
		t.Fatalf("proposal = %+v, want ready", proposal)
	}
	// Move the repository after generation.
	fixture.update(t, "topic.md", "# Topic\n- fact [source: test; added: 2026-01-01]\n- newer fact\n")

	before := mustReadFile(t, filepath.Join(fixture.repo, "topic.md"))
	commits := gitOutput(t, os.Environ(), fixture.repo, "rev-list", "--count", "HEAD")
	applyBody := fmt.Sprintf(`{"proposalId":%q,"patchHash":%q}`, proposal.ProposalID, proposal.PatchHash)
	stale := fixture.send(t, http.MethodPost, "/api/v1/dream:apply", applyBody, nil)
	mustStatus(t, stale.status, http.StatusConflict)
	mustCode(t, errorCode(t, stale), "PROPOSAL_STALE")
	if got := mustReadFile(t, filepath.Join(fixture.repo, "topic.md")); got != before {
		t.Fatalf("a stale apply modified the file: %q", got)
	}
	if got := gitOutput(t, os.Environ(), fixture.repo, "rev-list", "--count", "HEAD"); got != commits {
		t.Fatalf("a stale apply created a commit: %s -> %s", commits, got)
	}
	var stored dreamProposalJSON
	fixture.decode(t, fixture.get(t, "/api/v1/dream/"+proposal.ProposalID), &stored)
	if stored.Status != dream.StatusStale {
		t.Fatalf("stored proposal status = %q, want stale", stored.Status)
	}
}

// TestD2DreamReadOnlyCoversA03 verifies the server-side read-only gate rejects
// the Dreaming apply route.
func TestD2DreamReadOnlyCoversA03(t *testing.T) {
	fixture := newB1Fixture(t, true)
	blocked := fixture.send(t, http.MethodPost, "/api/v1/dream:apply",
		`{"proposalId":"dp-00000000000000000000000000000000","patchHash":"sha256:x"}`, nil)
	mustStatus(t, blocked.status, http.StatusForbidden)
	mustCode(t, errorCode(t, blocked), "READ_ONLY")
}

// TestD2DreamCLIApplyCoversD04 covers the CLI surface: `dream --prepare`,
// `dream --propose --stdin`, `dream --apply ID --patch-hash HASH`, and a
// repeated apply that returns the same commit.
func TestD2DreamCLIApplyCoversD04(t *testing.T) {
	bin := buildMemctlBinary(t)
	home, repo := h3Home(t)
	env := h3Env(home)
	if res := runMemctlStdin(t, bin, home, env, "# Topic\n- fact one [source: test; added: 2026-01-01]\n", "write", "topic.md", "--base", "absent", "--stdin"); res.code != 0 {
		t.Fatalf("seed topic.md: code=%d stderr=%q", res.code, res.stderr)
	}
	project := filepath.Join(t.TempDir(), "memctl")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatalf("create project: %v", err)
	}
	writeH3Digest(t, home, "claude-code", "sess-cli", project, 0, "organize topic")

	prepOut := runMemctl(t, bin, project, env, "dream", "--prepare")
	if prepOut.code != 0 {
		t.Fatalf("dream --prepare: code=%d stderr=%q", prepOut.code, prepOut.stderr)
	}
	var prep dream.DreamPrepareBundle
	if err := json.Unmarshal([]byte(prepOut.stdout), &prep); err != nil {
		t.Fatalf("decode prepare: %v", err)
	}
	proposePayload, err := json.Marshal(map[string]any{
		"bundleId":     prep.BundleID,
		"baseHead":     prep.BaseHead,
		"baseRevision": prep.BaseRevision,
		"operations": []map[string]any{{
			"op":             "append_entry",
			"path":           "topic.md",
			"fact":           "organized",
			"sessionIndices": []int{0},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	proposed := runMemctlStdin(t, bin, home, env, string(proposePayload), "dream", "--propose", "--stdin")
	if proposed.code != 0 {
		t.Fatalf("dream --propose: code=%d stdout=%q stderr=%q", proposed.code, proposed.stdout, proposed.stderr)
	}
	var proposal dreamProposalJSON
	if err := json.Unmarshal([]byte(proposed.stdout), &proposal); err != nil {
		t.Fatalf("decode proposal: %v\n%s", err, proposed.stdout)
	}
	if proposal.Status != dream.StatusReady || proposal.PatchHash == "" {
		t.Fatalf("proposal = %+v, want ready with a patch hash", proposal)
	}

	applied := runMemctl(t, bin, home, env, "dream", "--apply", proposal.ProposalID, "--patch-hash", proposal.PatchHash)
	if applied.code != 0 {
		t.Fatalf("dream --apply: code=%d stdout=%q stderr=%q", applied.code, applied.stdout, applied.stderr)
	}
	var result struct {
		Commit string `json:"commit"`
	}
	if err := json.Unmarshal([]byte(applied.stdout), &result); err != nil || result.Commit == "" {
		t.Fatalf("decode apply result: %v\n%s", err, applied.stdout)
	}
	if got := mustReadFile(t, filepath.Join(repo, "topic.md")); !strings.Contains(got, "organized") {
		t.Fatalf("apply did not write the proposal content: %q", got)
	}
	if localHead := gitOutput(t, env, repo, "rev-parse", "HEAD"); result.Commit != localHead {
		t.Fatalf("apply commit = %q, HEAD = %q", result.Commit, localHead)
	}

	commits := gitOutput(t, env, repo, "rev-list", "--count", "HEAD")
	repeated := runMemctl(t, bin, home, env, "dream", "--apply", proposal.ProposalID, "--patch-hash", proposal.PatchHash)
	if repeated.code != 0 {
		t.Fatalf("repeated dream --apply: code=%d stderr=%q", repeated.code, repeated.stderr)
	}
	var again struct {
		Commit string `json:"commit"`
	}
	if err := json.Unmarshal([]byte(repeated.stdout), &again); err != nil {
		t.Fatal(err)
	}
	if again.Commit != result.Commit {
		t.Fatalf("repeated apply commit = %q, want %q", again.Commit, result.Commit)
	}
	if got := gitOutput(t, env, repo, "rev-list", "--count", "HEAD"); got != commits {
		t.Fatalf("repeated apply created a commit: %s -> %s", commits, got)
	}
}

// TestD2BaselineConsolidationEndToEnd verifies CLI prepare/propose and HTTP
// inspection/apply for baseline consolidation using replace_entry +
// targetEntryIds + empty sessionIndices + detailLines with no unconsumed
// session digests.
func TestD2BaselineConsolidationEndToEnd(t *testing.T) {
	bin := buildMemctlBinary(t)
	fixture := newB1Fixture(t, false)
	if err := os.MkdirAll(filepath.Join(fixture.repo, "notes"), 0o700); err != nil {
		t.Fatalf("create notes: %v", err)
	}
	fixture.update(t, "MEMORY.md", "# Memory\n\n## Index\n- [[notes/alpha]]\n- [[notes/beta]]\n")
	fixture.write(t, "notes/alpha.md", "# Alpha\n\n- old rule one [source: agent://d1/claude/s1; added: 2026-10-01; kind: procedural]\n  legacy step 1\n")
	fixture.write(t, "notes/beta.md", "# Beta\n\n- old rule two [source: agent://d1/codex/s2; added: 2026-10-12]\n  legacy beta\n")

	env := a2Env(fixture.home, fixture.repo, true)
	prep := runMemctl(t, bin, fixture.repo, env, "dream", "--prepare", "--include-all-files")
	if prep.code != 0 {
		t.Fatalf("dream --prepare: code=%d stderr=%q", prep.code, prep.stderr)
	}
	var bundle dream.DreamPrepareBundle
	if err := json.Unmarshal([]byte(prep.stdout), &bundle); err != nil {
		t.Fatalf("decode prepare bundle: %v", err)
	}
	if len(bundle.Sessions) != 0 {
		t.Fatalf("expected 0 sessions for pure baseline consolidation, got %d", len(bundle.Sessions))
	}

	var idAlpha, idBeta string
	for _, bf := range bundle.Files {
		for _, entry := range vault.ParseFile(bf.Path, bf.Revision, []byte(bf.Content)).Entries {
			switch entry.FactText {
			case "old rule one":
				idAlpha = entry.ID
			case "old rule two":
				idBeta = entry.ID
			}
		}
	}
	if idAlpha == "" || idBeta == "" {
		t.Fatalf("missing entry ids: alpha=%q beta=%q", idAlpha, idBeta)
	}

	proposeBody, err := json.Marshal(map[string]any{
		"bundleId":     bundle.BundleID,
		"baseHead":     bundle.BaseHead,
		"baseRevision": bundle.BaseRevision,
		"operations": []map[string]any{{
			"op":             "replace_entry",
			"path":           "notes/alpha.md",
			"targetEntryIds": []string{idAlpha, idBeta},
			"fact":           "consolidated rule",
			"detailLines":    []string{"step A", "step B"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	proposed := runMemctlStdin(t, bin, fixture.home, env, string(proposeBody), "dream", "--propose", "--stdin")
	if proposed.code != 0 {
		t.Fatalf("dream --propose: code=%d stdout=%q stderr=%q", proposed.code, proposed.stdout, proposed.stderr)
	}
	var prop dreamProposalJSON
	if err := json.Unmarshal([]byte(proposed.stdout), &prop); err != nil {
		t.Fatalf("decode propose output: %v", err)
	}
	if prop.Status != dream.StatusReady || prop.Runner != dream.RunnerLocal || prop.PatchHash == "" {
		t.Fatalf("unexpected proposal: %+v", prop)
	}

	// Inspect the proposal through the HTTP API, then apply via HTTP.
	var shown dreamProposalJSON
	fixture.decode(t, fixture.get(t, "/api/v1/dream/"+prop.ProposalID), &shown)
	if shown.Status != dream.StatusReady || !strings.Contains(shown.Diff, "consolidated rule") {
		t.Fatalf("GET proposal = %+v", shown)
	}

	subscription := fixture.server.Events().Subscribe()
	defer subscription.Close()

	applyRes := fixture.send(t, http.MethodPost, "/api/v1/dream:apply",
		fmt.Sprintf(`{"proposalId":%q,"patchHash":%q}`, prop.ProposalID, prop.PatchHash), nil)
	mustStatus(t, applyRes.status, http.StatusOK)

	deadline := time.After(5 * time.Second)
	eventSeen := false
	for !eventSeen {
		select {
		case hint := <-subscription.Hints():
			if hint.Reason == "dream.updated" && hint.ProposalID == prop.ProposalID && hint.Status == "applied" {
				eventSeen = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for dream.updated SSE event")
		}
	}

	alpha := mustReadFile(t, filepath.Join(fixture.repo, "notes/alpha.md"))
	wantAlpha := "# Alpha\n\n- consolidated rule [source: agent://d1/claude/s1; source: agent://d1/codex/s2; added: 2026-10-12; kind: procedural]\n  step A\n  step B\n"
	if alpha != wantAlpha {
		t.Fatalf("notes/alpha.md = %q, want %q", alpha, wantAlpha)
	}
	beta := mustReadFile(t, filepath.Join(fixture.repo, "notes/beta.md"))
	if strings.Contains(beta, "old rule two") || strings.Contains(beta, "legacy beta") {
		t.Fatalf("notes/beta.md still contains consolidated entry:\n%s", beta)
	}
}
