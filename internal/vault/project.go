package vault

import (
	"path/filepath"
	"strings"
)

// IsProjectNotePath reports whether relPath is a project-scoped note path
// (`notes/<project>.md`, `notes/<project>-*.md`, or `.markdown` equivalents),
// matching case-insensitively on the stem.
func IsProjectNotePath(relPath, project string) bool {
	if project == "" || relPath == "" {
		return false
	}
	if IsArchiveNotePath(relPath) {
		return false
	}
	clean := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(relPath)), "./")
	lowerPath := strings.ToLower(clean)
	lowerBase := strings.ToLower(strings.TrimSpace(project))
	if lowerBase == "" || !strings.HasPrefix(lowerPath, "notes/") {
		return false
	}
	var stem string
	switch {
	case strings.HasSuffix(lowerPath, ".md"):
		stem = strings.TrimSuffix(strings.TrimPrefix(lowerPath, "notes/"), ".md")
	case strings.HasSuffix(lowerPath, ".markdown"):
		stem = strings.TrimSuffix(strings.TrimPrefix(lowerPath, "notes/"), ".markdown")
	default:
		return false
	}
	return stem == lowerBase || strings.HasPrefix(stem, lowerBase+"-")
}

// MatchIndexLine reports whether one bullet line under `## Index` belongs to
// project (via `[project: <project>]` metadata or a `[[...]]` link target
// matching IsProjectNotePath) and returns any resolved target paths referenced
// by the line.
func MatchIndexLine(line, project string, linkIdx *LinkIndex) (bool, []string) {
	project = strings.TrimSpace(project)
	if project == "" {
		return false, nil
	}
	hasProjectTag := lineHasProjectMeta(line, project)
	rawTargets := extractWikiLinkTargets(line)
	var resolvedTargets []string
	matchedByLink := false

	for _, rawTarget := range rawTargets {
		resolved := resolveNoteTarget(rawTarget, linkIdx)
		if resolved != "" {
			resolvedTargets = append(resolvedTargets, resolved)
		}
		if IsProjectNotePath(resolved, project) || IsProjectNotePath(rawTarget, project) {
			matchedByLink = true
		}
	}
	if hasProjectTag || matchedByLink {
		return true, resolvedTargets
	}
	return false, nil
}

// ProjectIndexFiles parses MEMORY.md's `## Index` bullet lines and returns all
// validated non-entrypoint resolved paths belonging to project, either via
// `[project: <name>]` metadata or IsProjectNotePath.
func ProjectIndexFiles(memoryRaw, project string, linkIdx *LinkIndex) map[string]bool {
	targets := make(map[string]bool)
	project = strings.TrimSpace(project)
	if memoryRaw == "" || project == "" {
		return targets
	}
	normalized := strings.ReplaceAll(memoryRaw, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	inIndex := false
	for _, line := range lines {
		clean := strings.TrimSpace(line)
		if strings.HasPrefix(clean, "# ") || strings.HasPrefix(clean, "## ") {
			inIndex = strings.EqualFold(clean, "## index")
			continue
		}
		if !inIndex {
			continue
		}
		if strings.HasPrefix(clean, "- ") || strings.HasPrefix(clean, "* ") || strings.HasPrefix(clean, "+ ") {
			if matched, resolved := MatchIndexLine(line, project, linkIdx); matched {
				for _, rel := range resolved {
					if validated, err := ValidateRelPath(rel); err == nil && !IsEntryPoint(validated) {
						targets[validated] = true
					}
				}
			}
		}
	}
	return targets
}

func lineHasProjectMeta(line, project string) bool {
	project = strings.TrimSpace(project)
	if project == "" {
		return false
	}
	for i := 0; i < len(line); i++ {
		if line[i] != '[' {
			continue
		}
		if i+1 < len(line) && line[i+1] == '[' {
			if end := strings.Index(line[i+2:], "]]"); end >= 0 {
				i += 2 + end + 1
				continue
			}
		}
		end := strings.IndexByte(line[i+1:], ']')
		if end < 0 {
			break
		}
		block := line[i+1 : i+1+end]
		for _, field := range strings.Split(block, ";") {
			key, val, ok := strings.Cut(field, ":")
			if !ok {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(key), "project") && strings.EqualFold(strings.TrimSpace(val), project) {
				return true
			}
		}
		i += end + 1
	}
	return false
}

func extractWikiLinkTargets(line string) []string {
	var targets []string
	rest := line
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
		if target := strings.TrimSpace(rest[:end]); target != "" {
			targets = append(targets, target)
		}
		rest = rest[end+2:]
	}
	return targets
}

func resolveNoteTarget(rawTarget string, linkIdx *LinkIndex) string {
	target := strings.TrimSpace(rawTarget)
	if target == "" {
		return ""
	}
	if linkIdx != nil {
		if res := linkIdx.Resolve(target); res.ResolvedPath != "" {
			return res.ResolvedPath
		}
	}
	clean := strings.TrimPrefix(filepath.ToSlash(target), "./")
	if !strings.Contains(clean, "/") {
		clean = "notes/" + clean
	}
	lower := strings.ToLower(clean)
	if !strings.HasSuffix(lower, ".md") && !strings.HasSuffix(lower, ".markdown") {
		clean += ".md"
	}
	if validated, err := ValidateRelPath(clean); err == nil {
		return validated
	}
	return ""
}
