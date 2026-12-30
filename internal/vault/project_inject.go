package vault

import "strings"

// StripInjectionMetadata returns a read-time projection of rawLine for
// SessionStart / context injection, removing provenance, anti-rot and default
// enum metadata fields while preserving the fact text, leading indentation,
// non-metadata brackets (such as `[[wikilinks]]`, `[text](url)`, and
// `[expired entry hidden]`), high-signal operational tags (`until`, non-default
// `kind`/`status`), and unknown custom user metadata keys.
//
// When stripProject is true, `project` tags (used for `## Index` routing after
// matching has already run) are also stripped. Non-bullet lines and bullets
// without trailing metadata are returned byte-for-byte unchanged.
//
// This projection is pure and never mutates on-disk files, Git history, or
// explicit lossless read/search APIs (`--raw` / `includeRaw: true` and Web UI).
func StripInjectionMetadata(rawLine string, stripProject bool) string {
	indentLen := 0
	for indentLen < len(rawLine) && (rawLine[indentLen] == ' ' || rawLine[indentLen] == '\t') {
		indentLen++
	}
	rest := rawLine[indentLen:]
	if len(rest) < 2 || (rest[0] != '-' && rest[0] != '*') || (rest[1] != ' ' && rest[1] != '\t') {
		return rawLine
	}

	prefix := rawLine[:indentLen+2]
	body := rawLine[indentLen+2:]
	fields, fact, _ := splitEntryBody(body)
	if len(fields) == 0 {
		return rawLine
	}

	kept := make([]string, 0, len(fields))
	for _, field := range fields {
		if shouldStripInjectionField(field, stripProject) {
			continue
		}
		raw := strings.TrimSpace(field.Raw)
		if raw != "" {
			kept = append(kept, raw)
		}
	}

	factClean := strings.TrimRight(fact, " \t")
	if len(kept) == 0 {
		return prefix + factClean
	}
	if factClean == "" {
		return prefix + "[" + strings.Join(kept, "; ") + "]"
	}
	return prefix + factClean + " [" + strings.Join(kept, "; ") + "]"
}

// StripFileInjectionMetadata projects an entire Markdown document line-by-line
// using StripInjectionMetadata on non-fenced lines while preserving exact line
// endings and trailing-newline semantics. Lines inside fenced code blocks
// (tracked with the exact same fence rules as ParseFile) are never modified.
func StripFileInjectionMetadata(content string, stripProject bool) string {
	if content == "" {
		return ""
	}
	lines := splitLines(content)
	var b strings.Builder
	b.Grow(len(content))

	inFence := false
	fenceChar := byte(0)
	fenceLen := 0

	for _, line := range lines {
		if inFence {
			if closesFence(line.Text, fenceChar, fenceLen) {
				inFence = false
				fenceChar, fenceLen = 0, 0
			}
			b.WriteString(line.Text)
			b.WriteString(line.Ending)
			continue
		}
		if char, length, ok := opensFence(line.Text); ok {
			inFence = true
			fenceChar, fenceLen = char, length
			b.WriteString(line.Text)
			b.WriteString(line.Ending)
			continue
		}
		b.WriteString(StripInjectionMetadata(line.Text, stripProject))
		b.WriteString(line.Ending)
	}
	return b.String()
}

func shouldStripInjectionField(field MetadataField, stripProject bool) bool {
	key := strings.ToLower(strings.TrimSpace(field.Key))
	val := strings.ToLower(strings.TrimSpace(field.Value))
	switch key {
	case "source", "added", "verified", "anchors":
		return true
	case "project":
		return stripProject
	case KindKey:
		return val == KindState || val == KindProcedural
	case StatusKey:
		return val == StatusVerified
	default:
		return false
	}
}
