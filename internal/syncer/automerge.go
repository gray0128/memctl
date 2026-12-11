package syncer

import (
	"context"
	"io/fs"
	"strings"
	"unicode/utf8"

	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/state"
	"github.com/gray0128/memctl/internal/vault"
)

const maxAutoMergeSteps = 64

type resolvedAutoFile struct {
	path    string
	content string
	mode    fs.FileMode
}

func isMemctlAddCommit(ctx context.Context, repo, commit string) bool {
	if strings.TrimSpace(commit) == "" {
		return false
	}
	msg, err := git.CommitMessage(ctx, repo, commit)
	if err != nil {
		return false
	}
	firstLine := strings.SplitN(msg, "\n", 2)[0]
	return strings.TrimSpace(firstLine) == "memctl add"
}

func tryAutoMergeConflict(ctx context.Context, repo string, conflict *state.Conflict) ([]resolvedAutoFile, bool) {
	if conflict == nil || len(conflict.Files) == 0 {
		return nil, false
	}
	if !isMemctlAddCommit(ctx, repo, conflict.ReplayCommit) {
		return nil, false
	}

	resolved := make([]resolvedAutoFile, 0, len(conflict.Files))
	for _, file := range conflict.Files {
		if file.Kind != KindText {
			return nil, false
		}
		if !strings.HasSuffix(strings.ToLower(file.Path), ".md") {
			return nil, false
		}
		if !file.Base.Exists || !file.Onto.Exists || !file.Replayed.Exists {
			return nil, false
		}
		baseBytes := DecodeSide(file.Base)
		ontoBytes := DecodeSide(file.Onto)
		replayedBytes := DecodeSide(file.Replayed)
		if !utf8.Valid(baseBytes) || !utf8.Valid(ontoBytes) || !utf8.Valid(replayedBytes) {
			return nil, false
		}
		merged, ok := tryAutoMergeAppend(file.Path, string(baseBytes), string(ontoBytes), string(replayedBytes))
		if !ok {
			return nil, false
		}
		resolved = append(resolved, resolvedAutoFile{
			path:    file.Path,
			content: merged,
			mode:    autoMergeFileMode(file),
		})
	}
	return resolved, true
}

func autoMergeFileMode(file state.ConflictFile) fs.FileMode {
	for _, side := range []state.ConflictSide{file.Replayed, file.Onto, file.Base} {
		if side.Exists && side.Mode == "100755" {
			return 0o755
		}
	}
	return 0o644
}

func applyAutoMergeResolved(ctx context.Context, repo string, resolved []resolvedAutoFile) error {
	root, err := vault.OpenRoot(repo)
	if err != nil {
		return err
	}
	defer root.Close()

	paths := make([]string, 0, len(resolved))
	for _, file := range resolved {
		if err := root.WriteAtomic(file.path, []byte(file.content), file.mode); err != nil {
			return err
		}
		paths = append(paths, file.path)
	}
	return git.Add(ctx, repo, paths...)
}

func tryAutoMergeAppend(relPath, base, onto, replayed string) (string, bool) {
	baseLines := splitNormalizedLines(base)
	replayedLines := splitNormalizedLines(replayed)

	prefixLen := 0
	for prefixLen < len(baseLines) && prefixLen < len(replayedLines) && baseLines[prefixLen] == replayedLines[prefixLen] {
		prefixLen++
	}
	suffixLen := 0
	for prefixLen+suffixLen < len(baseLines) && prefixLen+suffixLen < len(replayedLines) &&
		baseLines[len(baseLines)-1-suffixLen] == replayedLines[len(replayedLines)-1-suffixLen] {
		suffixLen++
	}

	if prefixLen+suffixLen != len(baseLines) || len(replayedLines) <= len(baseLines) {
		return "", false
	}

	addedLines := replayedLines[prefixLen : len(replayedLines)-suffixLen]
	headingLine, bullets, ok := parseAddedBulletLines(addedLines)
	if !ok {
		return "", false
	}

	current := onto
	if headingLine != "" {
		for _, bullet := range bullets {
			if ontoHasExactLine(current, bullet) {
				continue
			}
			parsed := vault.ParseFile(relPath, "", []byte(current))
			current, _ = parsed.WithAppendedLineInSection(headingLine, bullet)
		}
	} else {
		baseParsed := vault.ParseFile(relPath, "", []byte(base))
		sectionHeading := baseParsed.EnclosingHeadingBefore(prefixLen)
		if sectionHeading != "" {
			if !vault.ParseFile(relPath, "", []byte(current)).HasHeading(sectionHeading) {
				return "", false
			}
			for _, bullet := range bullets {
				if ontoHasExactLine(current, bullet) || ontoIndexHasLink(relPath, current, bullet) {
					continue
				}
				parsed := vault.ParseFile(relPath, "", []byte(current))
				current, _ = parsed.WithAppendedLineInSection(sectionHeading, bullet)
			}
		} else {
			if prefixLen != len(baseLines) {
				return "", false
			}
			for _, bullet := range bullets {
				if ontoHasExactLine(current, bullet) {
					continue
				}
				parsed := vault.ParseFile(relPath, "", []byte(current))
				current, _ = parsed.WithAppendedLine(bullet)
			}
		}
	}

	if !utf8.ValidString(current) || len(current) > vault.MaxTextFileBytes {
		return "", false
	}
	return current, true
}

func splitNormalizedLines(text string) []string {
	if text == "" {
		return nil
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	if strings.HasSuffix(normalized, "\n") {
		normalized = normalized[:len(normalized)-1]
	}
	return strings.Split(normalized, "\n")
}

func parseAddedBulletLines(lines []string) (headingLine string, bullets []string, ok bool) {
	var nonBlank []string
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			nonBlank = append(nonBlank, line)
		}
	}
	if len(nonBlank) == 0 {
		return "", nil, false
	}

	idx := 0
	if vault.IsHeadingLine(nonBlank[0]) {
		headingLine = strings.TrimSpace(nonBlank[0])
		idx = 1
	}
	for ; idx < len(nonBlank); idx++ {
		line := nonBlank[idx]
		if !strings.HasPrefix(line, "- ") {
			return "", nil, false
		}
		bullets = append(bullets, line)
	}
	if len(bullets) == 0 {
		return "", nil, false
	}
	return headingLine, bullets, true
}

func ontoHasExactLine(onto, bullet string) bool {
	target := strings.TrimSpace(bullet)
	for _, line := range splitNormalizedLines(onto) {
		if strings.TrimSpace(line) == target {
			return true
		}
	}
	return false
}

func ontoIndexHasLink(relPath, onto, bullet string) bool {
	if relPath != vault.EntryPointName {
		return false
	}
	bulletParsed := vault.ParseFile(relPath, "", []byte(bullet+"\n"))
	if len(bulletParsed.Links) == 0 {
		return false
	}
	target := normalizeWikiTarget(bulletParsed.Links[0].RawTarget)
	if target == "" {
		return false
	}

	ontoParsed := vault.ParseFile(relPath, "", []byte(onto))
	indexLines := map[int]bool{}
	for _, entry := range ontoParsed.Entries {
		if strings.EqualFold(strings.TrimSpace(entry.Heading), "Index") {
			indexLines[entry.LineNumber] = true
		}
	}
	for _, link := range ontoParsed.Links {
		if indexLines[link.LineNumber] && normalizeWikiTarget(link.RawTarget) == target {
			return true
		}
	}
	return false
}

func normalizeWikiTarget(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "./")
	trimmed = strings.TrimPrefix(trimmed, "/")
	trimmed = strings.TrimSuffix(trimmed, ".md")
	trimmed = strings.TrimSuffix(trimmed, ".markdown")
	return trimmed
}
