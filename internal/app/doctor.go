package app

import (
	"context"
	"strings"

	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/doctor"
	"github.com/gray0128/memctl/internal/vault"
)

// Doctor runs the read-only repository diagnosis. It validates that the
// configured path is a Git working-tree root without requiring the entry file,
// so a missing entry point is reported as a diagnostic instead of a hard
// failure. It takes no lock and never writes to the repository, the Git index
// or HEAD.
func (a *App) Doctor(ctx context.Context) (doctor.Report, error) {
	return a.DoctorWithOptions(ctx, doctor.CheckOptions{})
}

// DoctorWithOptions runs the read-only repository diagnosis with explicit
// options such as a code workspace path for STALE_CODE_ANCHOR detection.
func (a *App) DoctorWithOptions(ctx context.Context, opts doctor.CheckOptions) (doctor.Report, error) {
	repoPath, err := a.requireRepoRoot(ctx)
	if err != nil {
		return doctor.Report{}, err
	}
	if opts.Now == nil {
		opts.Now = a.clock
	}
	if (strings.TrimSpace(opts.WorkspacePath) != "" || len(opts.ExtraWorkspaceRoots) > 0) && opts.ResolveExtraRoots == nil {
		opts.ResolveExtraRoots = a.loadSharedNoteRootResolver(repoPath)
	}
	return doctor.CheckWithOptions(ctx, repoPath, opts)
}

func (a *App) loadSharedNoteRootResolver(repoPath string) func(relPath string) []string {
	root, err := vault.OpenRoot(repoPath)
	if err != nil {
		return nil
	}
	defer root.Close()
	memFile, err := root.ReadFile(vault.EntryPointName)
	if err != nil {
		return nil
	}
	paths, err := root.ListManaged()
	if err != nil {
		return nil
	}
	return a.sharedNoteRootResolver(config.RepoID(repoPath), memFile.RawContent, vault.NewLinkIndex(paths))
}

// sharedNoteRootResolver maps each shared project note referenced in MEMORY.md
// `## Index` with `[project: ...]` tags to the local sibling repository roots
// recorded in $STATE/repos/<repoId>/cache/corpus/projects.json (0 git calls).
func (a *App) sharedNoteRootResolver(repoID, memoryRaw string, linkIdx *vault.LinkIndex) func(relPath string) []string {
	if a == nil || strings.TrimSpace(a.cfg.StateDir) == "" || strings.TrimSpace(memoryRaw) == "" {
		return nil
	}
	tagsByFile := doctor.IndexProjectTagsByFile(memoryRaw, linkIdx)
	if len(tagsByFile) == 0 {
		return nil
	}
	cache := corpus.OpenCache(a.cfg.StateDir, repoID)
	tagRootCache := make(map[string]string)
	return func(relPath string) []string {
		tags := tagsByFile[relPath]
		if len(tags) == 0 {
			return nil
		}
		var roots []string
		seen := make(map[string]bool, len(tags))
		for _, tag := range tags {
			root, ok := tagRootCache[tag]
			if !ok {
				root = corpus.LookupProjectRoot(cache, tag)
				tagRootCache[tag] = root
			}
			if root == "" || seen[root] {
				continue
			}
			seen[root] = true
			roots = append(roots, root)
		}
		return roots
	}
}
