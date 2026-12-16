package vault

import (
	"regexp"
	"strings"

	"github.com/gray0128/memctl/internal/memerr"
)

var (
	explicitDateRe = regexp.MustCompile(`(?:20\d{2}-\d{2}-\d{2}|20\d{2}年\d{1,2}月\d{1,2}日)`)
	explicitVerRe  = regexp.MustCompile(`\bv\d+\.\d+`)

	cnRelativeTimeRe = regexp.MustCompile(`昨天|前天|今天|明天|后天|上周|本周|这周|下周|上个月|上月|本月|下个月|下月|近期|最近|刚才|刚刚|前几天|几天前`)
	enRelativeTimeRe = regexp.MustCompile(`(?i)\b(?:yesterday|today|tomorrow|last\s+week|this\s+week|next\s+week|last\s+month|this\s+month|next\s+month|recently|just\s+now|earlier\s+today|\d+\s+(?:hours?|days?|weeks?|months?)\s+ago)\b`)
)

// CheckRelativeTime refuses facts that rely on unanchored relative time
// expressions unless until is set or the fact already names an explicit date
// (YYYY-MM-DD / YYYY年M月D日) or version (vX.Y). Inline backtick code spans
// are stripped before scanning so literal identifiers and flags are ignored.
func CheckRelativeTime(fact, until string) error {
	if strings.TrimSpace(until) != "" {
		return nil
	}
	if explicitDateRe.MatchString(fact) || explicitVerRe.MatchString(fact) {
		return nil
	}
	stripped := stripCodeSpans(fact)
	if match := cnRelativeTimeRe.FindString(stripped); match != "" {
		return memerr.New(memerr.InvalidArgument,
			"fact contains unanchored relative time expression %q; rewrite with an explicit YYYY-MM-DD date or concrete version (e.g. v1.2), or pass --until",
			match)
	}
	if match := enRelativeTimeRe.FindString(stripped); match != "" {
		return memerr.New(memerr.InvalidArgument,
			"fact contains unanchored relative time expression %q; rewrite with an explicit YYYY-MM-DD date or concrete version (e.g. v1.2), or pass --until",
			match)
	}
	return nil
}

// stripCodeSpans replaces matched inline backtick spans with a space while
// preserving unmatched literal backticks.
func stripCodeSpans(text string) string {
	if !strings.ContainsRune(text, '`') {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); {
		if text[i] != '`' {
			b.WriteByte(text[i])
			i++
			continue
		}
		open := i
		for open < len(text) && text[open] == '`' {
			open++
		}
		next := skipCodeSpan(text, i)
		if next > open {
			b.WriteByte(' ')
		} else {
			b.WriteString(text[i:next])
		}
		i = next
	}
	return b.String()
}
