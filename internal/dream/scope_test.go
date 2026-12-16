package dream

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/vault"
)

func TestProtectedPath(t *testing.T) {
	protected := []string{".git/config", ".GIT/config", ".gitconfig", "sub/.gitmodules", ".ssh/id_rsa", "id_rsa", "keys/server.pem", "sub/.claude/settings.json", ".github/workflows/memctl-dream.yml", "sub/.GitHub/x.yml"}
	for _, rel := range protected {
		if !protectedPath(rel) {
			t.Errorf("protectedPath(%q) = false, want true", rel)
		}
	}
	allowed := []string{"MEMORY.md", "topic.md", "notes/plan.md", "queries/report.sql", "scripts/clean.sh"}
	for _, rel := range allowed {
		if protectedPath(rel) {
			t.Errorf("protectedPath(%q) = true, want false", rel)
		}
	}
}

func TestUnifiedDiffShape(t *testing.T) {
	createDiff := unifiedDiff("/dev/null", "b/new.md", "", "# New\n")
	if !strings.Contains(createDiff, "--- /dev/null") || !strings.Contains(createDiff, "+++ b/new.md") || !strings.Contains(createDiff, "+# New") {
		t.Fatalf("create diff is malformed:\n%s", createDiff)
	}
	updateDiff := unifiedDiff("a/x.md", "b/x.md", "one\ntwo\n", "one\nthree\n")
	if !strings.Contains(updateDiff, "-two") || !strings.Contains(updateDiff, "+three") {
		t.Fatalf("update diff is malformed:\n%s", updateDiff)
	}
	deleteDiff := unifiedDiff("a/old.md", "/dev/null", "gone\n", "")
	if !strings.Contains(deleteDiff, "--- a/old.md") || !strings.Contains(deleteDiff, "-gone") {
		t.Fatalf("delete diff is malformed:\n%s", deleteDiff)
	}
	if unifiedDiff("a/x", "b/x", "same\n", "same\n") != "" {
		t.Fatalf("identical content produced a diff")
	}
}

// TestEntryPointIsProtectedFromManagedWrites verifies that the `.github`
// boundary holds for ordinary reads and writes, not just for proposals.
func TestEntryPointIsProtectedFromManagedWrites(t *testing.T) {
	repo := initLocalRepo(t)
	root, err := vault.OpenRoot(repo)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer root.Close()
	if _, err := root.ReadFile(".github/workflows/memctl-dream.yml"); !contractCode(err, "INVALID_PATH") {
		t.Fatalf("reading a workflow path: err=%v, want INVALID_PATH", err)
	}
	paths, err := root.ListManaged()
	if err != nil {
		t.Fatalf("ListManaged: %v", err)
	}
	for _, path := range paths {
		if strings.HasPrefix(strings.ToLower(path), ".github/") {
			t.Fatalf("ListManaged returned %q", path)
		}
	}
}

// TestGitHubBoundaryProtection verifies that `.github` remains isolated across
// repository listing, baseline export, and both local proposal channels.
func TestGitHubBoundaryProtection(t *testing.T) {
	hermeticHome(t)
	repo := initLocalRepo(t)
	// Seed a committed `.github` workflow file on disk: it must never be
	// listed, exported, or reachable from Dreaming proposals.
	writeFile(t, filepath.Join(repo, ".github", "workflows", "memctl-dream.yml"), "name: dream\n")
	env := gitEnv(t)
	gitRun(t, env, repo, "add", "--", ".github/workflows/memctl-dream.yml")
	gitRun(t, env, repo, "commit", "-q", "-m", "seed github workflow")

	root, err := vault.OpenRoot(repo)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer root.Close()

	for _, rel := range []string{".github/workflows/memctl-dream.yml", ".GitHub/workflows/ci.yml", "notes/.github/secret.md"} {
		if _, err := root.ReadFile(rel); !contractCode(err, "INVALID_PATH") {
			t.Fatalf("ReadFile(%q): err=%v, want INVALID_PATH", rel, err)
		}
		if _, err := root.Stat(rel); !contractCode(err, "INVALID_PATH") {
			t.Fatalf("Stat(%q): err=%v, want INVALID_PATH", rel, err)
		}
	}
	managed, err := root.ListManaged()
	if err != nil {
		t.Fatalf("ListManaged: %v", err)
	}
	for _, rel := range managed {
		if strings.Contains(strings.ToLower(rel), ".github") {
			t.Fatalf("ListManaged leaked .github path %q", rel)
		}
	}
	dirs, err := root.ListDirs()
	if err != nil {
		t.Fatalf("ListDirs: %v", err)
	}
	for _, dir := range dirs {
		if strings.Contains(strings.ToLower(dir), ".github") {
			t.Fatalf("ListDirs leaked .github dir %q", dir)
		}
	}

	service := newTestService(t, repo, t.TempDir())
	project := filepath.Join(t.TempDir(), "memctl")
	seedDigest(t, service, "claude-code", "sess-gh", project, 0, "remember rule")
	bundle, err := service.PrepareLocal(context.Background(), PrepareRequest{Cwd: project})
	if err != nil {
		t.Fatalf("PrepareLocal: %v", err)
	}
	for _, file := range bundle.Files {
		if strings.Contains(strings.ToLower(file.Path), ".github") {
			t.Fatalf("PrepareLocal exported .github file %q", file.Path)
		}
	}

	// Both operations[] and files[] refuse `.github` targets.
	if _, err := service.ProposeLocal(context.Background(), DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Operations: []DreamOperation{{
			Op:             OpAppendEntry,
			Path:           ".github/workflows/memctl-dream.yml",
			Fact:           "should fail",
			SessionIndices: []int{0},
		}},
	}); !contractCode(err, "INVALID_PATH") {
		t.Fatalf("operations[] .github path: err=%v, want INVALID_PATH", err)
	}

	if _, err := service.ProposeLocal(context.Background(), DreamProposeInput{
		BundleID:     bundle.BundleID,
		BaseHead:     bundle.BaseHead,
		BaseRevision: bundle.BaseRevision,
		Files: []ProposeFile{{
			Path:    ".GitHub/workflows/ci.yml",
			Action:  ChangeCreate,
			Content: "name: bad\n",
		}},
	}); !contractCode(err, "INVALID_PATH") {
		t.Fatalf("files[] .github path: err=%v, want INVALID_PATH", err)
	}
}
