package app

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"
)

// MaxSkillFileBytes is the hard upper bound on the raw UTF-8 byte length of any
// skills/*/SKILL.md file. Antigravity truncates single files at 24,000 raw
// bytes; keeping a 4,000-byte safety margin guarantees trailing boundary rules
// and reference pointers are never silently cut off.
const MaxSkillFileBytes = 20000

var skillReferenceLinkRe = regexp.MustCompile(`\[[^\]]+\]\((references/[^)#\s]+\.md)(?:#[^)\s]+)?\)`)

func checkSkillByteBudget(skillLabel, skillDir string, raw []byte, maxBytes int) (int, error) {
	if !utf8.Valid(raw) {
		return 0, fmt.Errorf("%s is not valid UTF-8", skillLabel)
	}
	size := len(raw)
	if size > maxBytes {
		return size, fmt.Errorf(
			"%s exceeds maximum raw byte budget: got %d bytes, max allowed is %d (over by %d; Antigravity truncates single files at 24000 bytes).\n"+
				"To fix this:\n"+
				"  1. Extract detailed workflows, schemas, or error tables into %s/references/<topic>.md.\n"+
				"  2. Keep high-signal summaries, hard boundaries, and relative links in SKILL.md.",
			skillLabel, size, maxBytes, size-maxBytes, filepath.ToSlash(filepath.Dir(skillLabel)),
		)
	}

	if skillDir != "" {
		matches := skillReferenceLinkRe.FindAllSubmatch(raw, -1)
		seen := make(map[string]struct{}, len(matches))
		for _, m := range matches {
			relTarget := string(m[1])
			if _, ok := seen[relTarget]; ok {
				continue
			}
			seen[relTarget] = struct{}{}
			targetPath := filepath.Join(skillDir, filepath.FromSlash(relTarget))
			info, err := os.Stat(targetPath)
			if err != nil {
				return size, fmt.Errorf("%s links to missing reference %q: %w", skillLabel, relTarget, err)
			}
			if !info.Mode().IsRegular() {
				return size, fmt.Errorf("%s links to non-regular reference %q", skillLabel, relTarget)
			}
			if info.Size() == 0 {
				return size, fmt.Errorf("%s links to empty reference %q", skillLabel, relTarget)
			}
		}
	}

	return size, nil
}

func TestSkillMarkdownByteBudget(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	pattern := filepath.Join(root, "skills", "*", "SKILL.md")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("glob %s: %v", pattern, err)
	}
	sort.Strings(matches)
	if len(matches) < 2 {
		t.Fatalf("expected at least 2 skills/*/SKILL.md files, found %d (%v)", len(matches), matches)
	}

	var foundMemctl bool
	for _, path := range matches {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			t.Fatalf("rel %s: %v", path, err)
		}
		rel = filepath.ToSlash(rel)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		size, err := checkSkillByteBudget(rel, filepath.Dir(path), raw, MaxSkillFileBytes)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s raw UTF-8 byte count: %d / %d", rel, size, MaxSkillFileBytes)

		if rel == "skills/memctl/SKILL.md" {
			foundMemctl = true
			text := string(raw)
			for _, required := range []string{"## 7. 边界", "references/dreaming.md"} {
				if !strings.Contains(text, required) {
					t.Errorf("%s missing required section or reference %q", rel, required)
				}
			}
		}
	}
	if !foundMemctl {
		t.Fatal("skills/memctl/SKILL.md not found")
	}
}

func TestCheckSkillByteBudgetBoundary(t *testing.T) {
	t.Parallel()
	skillDir := t.TempDir()
	refsDir := filepath.Join(skillDir, "references")
	if err := os.MkdirAll(refsDir, 0o755); err != nil {
		t.Fatalf("mkdir references: %v", err)
	}
	if err := os.WriteFile(filepath.Join(refsDir, "existing.md"), []byte("# Existing\n"), 0o644); err != nil {
		t.Fatalf("write existing.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(refsDir, "empty.md"), nil, 0o644); err != nil {
		t.Fatalf("write empty.md: %v", err)
	}

	cases := []struct {
		name      string
		input     []byte
		wantSize  int
		wantErr   bool
		errSubstr []string
	}{
		{
			name:     "under_limit_19999_bytes",
			input:    []byte(strings.Repeat("a", MaxSkillFileBytes-1)),
			wantSize: MaxSkillFileBytes - 1,
			wantErr:  false,
		},
		{
			name:     "exact_limit_20000_bytes",
			input:    []byte(strings.Repeat("a", MaxSkillFileBytes)),
			wantSize: MaxSkillFileBytes,
			wantErr:  false,
		},
		{
			name:     "over_limit_20001_bytes_rejected",
			input:    []byte(strings.Repeat("a", MaxSkillFileBytes+1)),
			wantSize: MaxSkillFileBytes + 1,
			wantErr:  true,
			errSubstr: []string{
				"20001",
				"20000",
				"24000",
				"references/",
			},
		},
		{
			// 6667 copies of 3-byte UTF-8 rune "记" = 20001 raw bytes (> 20000)
			// even though rune count is only 6667, proving raw byte enforcement.
			name:     "multibyte_utf8_counts_raw_bytes",
			input:    []byte(strings.Repeat("记", MaxSkillFileBytes/3+1)),
			wantSize: (MaxSkillFileBytes/3 + 1) * 3,
			wantErr:  true,
			errSubstr: []string{
				"20001",
				"20000",
			},
		},
		{
			name:    "invalid_utf8_rejected",
			input:   []byte{0xff, 0xfe, 0xfd},
			wantErr: true,
			errSubstr: []string{
				"not valid UTF-8",
			},
		},
		{
			name:     "valid_reference_link_passes",
			input:    []byte("See [Existing](references/existing.md) and [Anchor](references/existing.md#s1).\n"),
			wantSize: len("See [Existing](references/existing.md) and [Anchor](references/existing.md#s1).\n"),
			wantErr:  false,
		},
		{
			name:     "missing_reference_link_rejected",
			input:    []byte("See [Missing](references/missing.md).\n"),
			wantSize: len("See [Missing](references/missing.md).\n"),
			wantErr:  true,
			errSubstr: []string{
				"missing reference",
				"references/missing.md",
			},
		},
		{
			name:     "empty_reference_link_rejected",
			input:    []byte("See [Empty](references/empty.md).\n"),
			wantSize: len("See [Empty](references/empty.md).\n"),
			wantErr:  true,
			errSubstr: []string{
				"empty reference",
				"references/empty.md",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotSize, err := checkSkillByteBudget("skills/demo/SKILL.md", skillDir, tc.input, MaxSkillFileBytes)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (size=%d)", gotSize)
				}
				for _, sub := range tc.errSubstr {
					if !strings.Contains(err.Error(), sub) {
						t.Errorf("error %q missing expected substring %q", err.Error(), sub)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotSize != tc.wantSize {
				t.Fatalf("size = %d, want %d", gotSize, tc.wantSize)
			}
		})
	}
}
