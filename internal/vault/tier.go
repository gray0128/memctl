package vault

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Documented memory file tiers (docs/21 section 2.3).
const (
	TierActive  = "active"
	TierArchive = "archive"
)

var (
	dailyWorkLogArchiveRE = regexp.MustCompile(`^daily-work-log-\d{4}-w\d{2}[a-z]?$`)
	archivePartSuffixRE   = regexp.MustCompile(`(?i)-p\d+$`)
)

// normalizeNotesStem returns the lowercase stem directly under notes/ for a
// .md or .markdown path, or "" if relPath is not such a file.
func normalizeNotesStem(relPath string) string {
	clean := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(relPath)), "./")
	lowerPath := strings.ToLower(clean)
	if !strings.HasPrefix(lowerPath, "notes/") {
		return ""
	}
	var stem string
	switch {
	case strings.HasSuffix(lowerPath, ".md"):
		stem = strings.TrimSuffix(strings.TrimPrefix(lowerPath, "notes/"), ".md")
	case strings.HasSuffix(lowerPath, ".markdown"):
		stem = strings.TrimSuffix(strings.TrimPrefix(lowerPath, "notes/"), ".markdown")
	default:
		return ""
	}
	if stem == "" || strings.Contains(stem, "/") {
		return ""
	}
	return stem
}

// IsArchiveNotePath reports whether relPath belongs to the first-class cold
// archive tier: a Markdown file under notes/ whose stem matches
// `archive-<non-empty>` or `daily-work-log-YYYY-wNN[a-z]?` (case-insensitive).
func IsArchiveNotePath(relPath string) bool {
	stem := normalizeNotesStem(relPath)
	if stem == "" {
		return false
	}
	if strings.HasPrefix(stem, "archive-") && len(stem) > len("archive-") {
		return true
	}
	return dailyWorkLogArchiveRE.MatchString(stem)
}

// FileTier returns TierArchive when relPath matches IsArchiveNotePath, and
// TierActive otherwise (including MEMORY.md).
func FileTier(relPath string) string {
	if IsArchiveNotePath(relPath) {
		return TierArchive
	}
	return TierActive
}

// ArchiveMatchesProject reports whether a cold archive file belongs to project.
// Primary path: any active non-entrypoint backlink source belongs to project
// (via IsProjectNotePath or projectFiles).
// Fallback: the archive stem matches `archive-<project>` or
// `archive-<project>-p<digits>` (case-insensitive).
func ArchiveMatchesProject(archPath, project string, projectFiles map[string]bool, backlinks map[string][]string) bool {
	if !IsArchiveNotePath(archPath) {
		return false
	}
	trimmedProject := strings.TrimSpace(project)
	lowerProject := strings.ToLower(trimmedProject)
	if lowerProject == "" {
		return false
	}
	for _, src := range backlinks[archPath] {
		if IsEntryPoint(src) || IsArchiveNotePath(src) {
			continue
		}
		if IsProjectNotePath(src, trimmedProject) || projectFiles[src] {
			return true
		}
	}
	stem := normalizeNotesStem(archPath)
	if stem == "archive-"+lowerProject {
		return true
	}
	prefix := "archive-" + lowerProject + "-p"
	if strings.HasPrefix(stem, prefix) && isAllASCIIDigits(stem[len(prefix):]) {
		return true
	}
	return false
}

func isAllASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// archiveSearchStem strips notes/, extension, leading `archive-`, and trailing
// `-p<digits>` from an archive path so generic archive tokens do not bias BM25.
func archiveSearchStem(relPath string) string {
	clean := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(relPath)), "./")
	lower := strings.ToLower(clean)
	rest := clean
	if strings.HasPrefix(lower, "notes/") {
		rest = clean[len("notes/"):]
		lower = lower[len("notes/"):]
	}
	switch {
	case strings.HasSuffix(lower, ".markdown"):
		rest = rest[:len(rest)-len(".markdown")]
	case strings.HasSuffix(lower, ".md"):
		rest = rest[:len(rest)-len(".md")]
	}
	orig := rest
	if strings.HasPrefix(strings.ToLower(rest), "archive-") {
		rest = rest[len("archive-"):]
	}
	if loc := archivePartSuffixRE.FindStringIndex(rest); loc != nil && loc[0] > 0 {
		rest = rest[:loc[0]]
	}
	if rest == "" {
		return orig
	}
	return rest
}
