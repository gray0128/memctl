package corpus

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	projectsFileName        = "projects.json"
	projectRootRefreshAfter = time.Hour
)

// ProjectLocation stores the local-only canonical workspace path for a project
// cwdKey inside $STATE/repos/<repoId>/cache/corpus/projects.json. It is never
// serialized into Digest JSON or BundleSession.
type ProjectLocation struct {
	CwdBase     string `json:"cwdBase"`
	ProjectRoot string `json:"projectRoot"`
	UpdatedAt   string `json:"updatedAt"`
}

func (c *Cache) projectsPath() string {
	return filepath.Join(c.dir, projectsFileName)
}

func (c *Cache) loadProjects() map[string]ProjectLocation {
	if c == nil {
		return nil
	}
	data, err := os.ReadFile(c.projectsPath())
	if err != nil {
		return map[string]ProjectLocation{}
	}
	var out map[string]ProjectLocation
	if err := json.Unmarshal(data, &out); err != nil || out == nil {
		return map[string]ProjectLocation{}
	}
	return out
}

// SaveProjectRoot records cwdKey -> {cwdBase, projectRoot, updatedAt} in the
// local-only projects.json map when cwd is an existing, non-host-config
// directory. It skips rewriting when the exact path was already recorded
// recently.
func (c *Cache) SaveProjectRoot(cwd string, now time.Time) {
	if c == nil || strings.TrimSpace(cwd) == "" || !filepath.IsAbs(cwd) || IsHostConfigDir(cwd) {
		return
	}
	root := evalSymlinksSafe(cwd)
	if root == "" || IsHostConfigDir(root) {
		return
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return
	}
	key := CwdKey(root)
	base := CwdBase(root)
	if key == "" || base == "" || base == "." || base == "/" {
		return
	}

	projects := c.loadProjects()
	if existing, ok := projects[key]; ok && existing.CwdBase == base && existing.ProjectRoot == root {
		if ts, err := time.Parse(time.RFC3339, existing.UpdatedAt); err == nil && now.Sub(ts) < projectRootRefreshAfter && !now.Before(ts) {
			return
		}
	}
	projects[key] = ProjectLocation{
		CwdBase:     base,
		ProjectRoot: root,
		UpdatedAt:   now.UTC().Format(time.RFC3339),
	}
	data, err := json.MarshalIndent(projects, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(c.dir, "."+projectsFileName+".tmp-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	_ = os.Rename(tmpName, c.projectsPath())
}

// LookupProjectRoot resolves project (either a full sha256: cwdKey or an
// unambiguous cwdBase name) from the local-only projects.json map. It returns
// an empty string when no unique non-host-config directory is recorded.
func LookupProjectRoot(cache *Cache, project string) string {
	project = strings.TrimSpace(project)
	if cache == nil || project == "" {
		return ""
	}
	projects := cache.loadProjects()
	if len(projects) == 0 {
		return ""
	}
	if strings.HasPrefix(project, "sha256:") {
		loc, ok := projects[project]
		if !ok || loc.ProjectRoot == "" || IsHostConfigDir(loc.ProjectRoot) {
			return ""
		}
		return loc.ProjectRoot
	}
	match := ""
	for _, loc := range projects {
		if loc.CwdBase != project || loc.ProjectRoot == "" || IsHostConfigDir(loc.ProjectRoot) {
			continue
		}
		if match != "" && match != loc.ProjectRoot {
			return ""
		}
		match = loc.ProjectRoot
	}
	return match
}
