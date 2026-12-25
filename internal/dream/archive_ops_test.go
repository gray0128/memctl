package dream

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/memerr"
	"github.com/gray0128/memctl/internal/vault"
)

func TestD09ArchiveEntriesMixedProposalAndApply(t *testing.T) {
	hermeticHome(t)
	repo := initLocalRepo(t)
	writeFile(t, filepath.Join(repo, "MEMORY.md"), "# Memory\n\n## Index\n- [[topic]] — topic\n- [[notes/app]] — app notes [project: app]\n")

	var appBuf strings.Builder
	appBuf.WriteString("# App\n\n")
	appBuf.WriteString("- current state rule [source: agent://d1/codex/s0; added: 2026-10-01; kind: state]\n")
	appBuf.WriteString("- obsolete temp note [source: agent://d1/codex/s0; added: 2026-10-02; kind: state]\n")
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&appBuf, "- release milestone v1.%d sealed [source: agent://d1/codex/s%d; added: 2026-10-%02d; kind: event]\n", i, i, i)
		if i == 1 {
			appBuf.WriteString("  checksum: sha256:abc\n")
		}
	}
	writeFile(t, filepath.Join(repo, "notes", "app.md"), appBuf.String())

	env := gitEnv(t)
	gitRun(t, env, repo, "add", "--", "MEMORY.md", "notes/app.md")
	gitRun(t, env, repo, "commit", "-q", "-m", "seed D09 repo")

	service := newTestService(t, repo, t.TempDir())
	service.Now = func() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) }
	project := filepath.Join(t.TempDir(), "app")
	if err := service.corpusCache().Save(corpus.Digest{
		SchemaVersion: corpus.SchemaVersion,
		Agent:         "codex",
		SessionID:     "sess-d09",
		SourceTag:     "agent://d1/codex/sess-d09",
		Date:          "2026-12-24",
		UpdatedAt:     "2026-12-24T10:00:00Z",
		CwdBase:       corpus.CwdBase(project),
		CwdKey:        corpus.CwdKey(project),
		Turns:         []corpus.Turn{{User: "update app state and archive events", Assistant: "done"}},
	}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	bundle, err := service.PrepareLocal(ctx, PrepareRequest{Cwd: project, IncludeAllFiles: true})
	if err != nil {
		t.Fatalf("PrepareLocal: %v", err)
	}

	var appContent string
	for _, bf := range bundle.Files {
		if bf.Path == "notes/app.md" {
			appContent = bf.Content
			break
		}
	}
	parsed := vault.ParseFile("notes/app.md", "", []byte(appContent))
	var stateID, deleteID string
	var eventIDs []string
	for _, e := range parsed.Entries {
		switch {
		case e.FactText == "current state rule":
			stateID = e.ID
		case e.FactText == "obsolete temp note":
			deleteID = e.ID
		case e.IsEvent():
			eventIDs = append(eventIDs, e.ID)
		}
	}
	if len(eventIDs) != 20 {
		t.Fatalf("expected 20 event entries, got %d", len(eventIDs))
	}

	res, err := service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{
			{
				Op:             OpAppendEntry,
				Path:           "notes/app.md",
				Fact:           "app uses structured archive_entries",
				Kind:           vault.KindState,
				SessionIndices: []int{0},
			},
			{
				Op:             OpReplaceEntry,
				Path:           "notes/app.md",
				TargetEntryID:  stateID,
				Fact:           "current state rule v2",
				SessionIndices: []int{0},
			},
			{
				Op:            OpDeleteEntry,
				Path:          "notes/app.md",
				TargetEntryID: deleteID,
				Reason:        "obsolete",
			},
			{
				Op:             OpArchiveEntries,
				Path:           "notes/archive-app-p1.md",
				TargetEntryIDs: eventIDs,
			},
		},
	})
	if err != nil {
		t.Fatalf("ProposeLocal mixed D09: %v", err)
	}
	if res.Status != StatusReady {
		t.Fatalf("proposal status = %q, want ready", res.Status)
	}

	plan, err := service.PrepareApply(ctx, res.ProposalID, res.PatchHash)
	if err != nil {
		t.Fatalf("PrepareApply: %v", err)
	}
	for _, ch := range plan.Changes {
		full := filepath.Join(repo, ch.Path)
		if ch.Action == ChangeDelete {
			if err := os.Remove(full); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(full, []byte(ch.Content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, env, repo, "add", "-A")
	gitRun(t, env, repo, "commit", "-q", "-m", "apply D09 proposal")

	appAfterBytes, err := os.ReadFile(filepath.Join(repo, "notes", "app.md"))
	if err != nil {
		t.Fatal(err)
	}
	appAfter := string(appAfterBytes)
	if !strings.Contains(appAfter, "# App\n历史归档：[[notes/archive-app-p1]]\n") &&
		!strings.Contains(appAfter, "# App\n历史归档：[[archive-app-p1]]\n") {
		t.Fatalf("notes/app.md missing 1-way archive link below # App:\n%s", appAfter)
	}
	if strings.Contains(appAfter, "release milestone v1.") || strings.Contains(appAfter, "checksum: sha256:abc") {
		t.Fatalf("archived events or detail lines remained in notes/app.md:\n%s", appAfter)
	}
	if !strings.Contains(appAfter, "current state rule v2") || !strings.Contains(appAfter, "app uses structured archive_entries") || strings.Contains(appAfter, "obsolete temp note") {
		t.Fatalf("mixed append/replace/delete not reflected in notes/app.md:\n%s", appAfter)
	}

	archAfterBytes, err := os.ReadFile(filepath.Join(repo, "notes", "archive-app-p1.md"))
	if err != nil {
		t.Fatal(err)
	}
	archAfter := string(archAfterBytes)
	if !strings.HasPrefix(archAfter, "# archive-app-p1\n") {
		t.Fatalf("new archive missing default stem heading:\n%s", archAfter)
	}
	if !strings.Contains(archAfter, "release milestone v1.1 sealed") || !strings.Contains(archAfter, "  checksum: sha256:abc\n") || !strings.Contains(archAfter, "release milestone v1.20 sealed") {
		t.Fatalf("archive missing verbatim event entries or detail line:\n%s", archAfter)
	}

	memAfterBytes, err := os.ReadFile(filepath.Join(repo, "MEMORY.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(memAfterBytes), "archive-app-p1") {
		t.Fatalf("MEMORY.md ## Index must not link archive file:\n%s", string(memAfterBytes))
	}

	report, err := doctor.CheckWithOptions(ctx, repo, doctor.CheckOptions{Now: service.Now})
	if err != nil {
		t.Fatal(err)
	}
	if report.Counts.Error != 0 || report.Counts.Warning != 0 {
		t.Fatalf("doctor reported issues after D09 apply: %+v", report.Issues)
	}
}

func TestArchiveEntriesValidationErrors(t *testing.T) {
	many := make([]string, MaxArchiveEntriesPerProposal+1)
	for i := range many {
		many[i] = fmt.Sprintf("id-%d", i)
	}
	cases := []struct {
		name string
		ops  []DreamOperation
		code memerr.Code
	}{
		{
			name: "non-archive path",
			ops:  []DreamOperation{{Op: OpArchiveEntries, Path: "notes/app.md", TargetEntryIDs: []string{"id-1"}}},
			code: memerr.InvalidArgument,
		},
		{
			name: "empty targetEntryIds",
			ops:  []DreamOperation{{Op: OpArchiveEntries, Path: "notes/archive-app.md"}},
			code: memerr.InvalidArgument,
		},
		{
			name: "duplicate targetEntryIds",
			ops:  []DreamOperation{{Op: OpArchiveEntries, Path: "notes/archive-app.md", TargetEntryIDs: []string{"id-1", "id-1"}}},
			code: memerr.InvalidArgument,
		},
		{
			name: "disallowed fact field",
			ops:  []DreamOperation{{Op: OpArchiveEntries, Path: "notes/archive-app.md", TargetEntryIDs: []string{"id-1"}, Fact: "bad"}},
			code: memerr.InvalidArgument,
		},
		{
			name: "disallowed targetEntryId field",
			ops:  []DreamOperation{{Op: OpArchiveEntries, Path: "notes/archive-app.md", TargetEntryIDs: []string{"id-1"}, TargetEntryID: "id-1"}},
			code: memerr.InvalidArgument,
		},
		{
			name: "disallowed kind field",
			ops:  []DreamOperation{{Op: OpArchiveEntries, Path: "notes/archive-app.md", TargetEntryIDs: []string{"id-1"}, Kind: vault.KindEvent}},
			code: memerr.InvalidArgument,
		},
		{
			name: "exceeds max archive entries",
			ops:  []DreamOperation{{Op: OpArchiveEntries, Path: "notes/archive-app.md", TargetEntryIDs: many}},
			code: memerr.LimitExceeded,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateOperationsShape(DreamProposeInput{Operations: tc.ops})
			if err == nil {
				t.Fatalf("expected error %s, got nil", tc.code)
			}
			if ce, ok := memerr.As(err); !ok || ce.Code != tc.code {
				t.Fatalf("got err=%v, want code %s", err, tc.code)
			}
		})
	}
}

func TestArchiveEntriesBacklinkIdempotentAndDeletionDeferred(t *testing.T) {
	hermeticHome(t)
	repo := initLocalRepo(t)
	writeFile(t, filepath.Join(repo, "MEMORY.md"), "# Memory\n\n## Index\n- [[notes/app]] — app\n")
	writeFile(t, filepath.Join(repo, "notes", "app.md"),
		"# App\n历史归档：[[notes/archive-app-p1]]\n\n"+
			"- event one [source: s1; added: 2026-10-01; kind: event]\n"+
			"- expired soon [source: s1; added: 2026-10-01; until: 2026-12-20]\n")
	writeFile(t, filepath.Join(repo, "notes", "archive-app-p1.md"), "# Archive App\n\n- old [source: s0; added: 2026-09-01; kind: event]\n")
	env := gitEnv(t)
	gitRun(t, env, repo, "add", "-A")
	gitRun(t, env, repo, "commit", "-q", "-m", "seed idempotent archive test")

	service := newTestService(t, repo, t.TempDir())
	service.Now = func() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) }
	ctx := context.Background()
	bundle, err := service.PrepareLocal(ctx, PrepareRequest{Cwd: t.TempDir(), IncludeAllFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	var appRaw string
	for _, bf := range bundle.Files {
		if bf.Path == "notes/app.md" {
			appRaw = bf.Content
		}
	}
	parsed := vault.ParseFile("notes/app.md", "", []byte(appRaw))
	var eventID, expiredID string
	for _, e := range parsed.Entries {
		if e.FactText == "event one" {
			eventID = e.ID
		}
		if e.FactText == "expired soon" {
			expiredID = e.ID
		}
	}

	// Archiving an expired entry inside the 30-day window returns DELETION_DEFERRED.
	_, err = service.ProposeLocal(ctx, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:             OpArchiveEntries,
			Path:           "notes/archive-app-p1.md",
			TargetEntryIDs: []string{expiredID},
		}},
	})
	if ce, ok := memerr.As(err); !ok || ce.Code != memerr.DeletionDeferred {
		t.Fatalf("expected DELETION_DEFERRED, got %v", err)
	}

	// Existing link to archive-app-p1 must not be duplicated.
	planned := t144Planned(t, service, DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:             OpArchiveEntries,
			Path:           "notes/archive-app-p1.md",
			TargetEntryIDs: []string{eventID},
		}},
	})
	if strings.Count(planned["notes/app.md"], "archive-app-p1") != 1 {
		t.Fatalf("archive backlink was duplicated:\n%s", planned["notes/app.md"])
	}
	if !strings.Contains(planned["notes/archive-app-p1.md"], "event one") {
		t.Fatalf("event one not appended to archive:\n%s", planned["notes/archive-app-p1.md"])
	}
}
