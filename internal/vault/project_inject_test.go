package vault_test

import (
	"testing"

	"github.com/gray0128/memctl/internal/vault"
)

func TestStripInjectionMetadata(t *testing.T) {
	cases := []struct {
		name         string
		in           string
		stripProject bool
		want         string
	}{
		{
			name: "multi-source UUIDs with default kind and status",
			in:   "- Use ssh tailscale-<short> first [source: agent://MacMini.local/pi/01a19787-8f92-77f4-900d-a7ee4d828a1e; source: agent://MacBookPro.local/omp/01a1be25-4910-70db-9948-bdf3bd4b373e; added: 2026-11-01; kind: state; status: verified]",
			want: "- Use ssh tailscale-<short> first",
		},
		{
			name: "strips anchors and verified and procedural kind",
			in:   "- Analysis template rule [source: agent://MacBookPro.local/antigravity/fb9061ef-4f60-4e5b-ac5c-cec50c25365f; added: 2026-12-28; kind: procedural; status: verified; verified: 2026-12-30; anchors: tools/template-mock/server.ts, ddsat-app/js/core/templateMatch.js#mergeDraft]",
			want: "- Analysis template rule",
		},
		{
			name: "case-insensitive default kind and status",
			in:   "- Case test [SOURCE: test; Added: 2026-12-30; KIND: State; STATUS: VERIFIED]",
			want: "- Case test",
		},
		{
			name: "preserves until metadata",
			in:   "- Release freeze window [source: agent://MacBookPro.local/antigravity/fb9061ef-4f60-4e5b-ac5c-cec50c25365f; added: 2026-12-29; until: 2027-01-10; kind: state; status: verified]",
			want: "- Release freeze window [until: 2027-01-10]",
		},
		{
			name: "preserves hypothesis status and event kind",
			in:   "- Maybe cache races [source: agent://d/c/s1; added: 2026-12-20; kind: event; status: hypothesis]",
			want: "- Maybe cache races [kind: event; status: hypothesis]",
		},
		{
			name: "preserves expired placeholder and until",
			in:   "- [expired entry hidden] [source: agent://dev/claude/s1; added: 2026-04-01; until: 2026-04-10]",
			want: "- [expired entry hidden] [until: 2026-04-10]",
		},
		{
			name: "preserves expired placeholder when no until remains",
			in:   "- [expired entry hidden] [source: agent://dev/claude/s1; added: 2026-04-01]",
			want: "- [expired entry hidden]",
		},
		{
			name: "preserves unknown custom user keys and escaped semicolons",
			in:   `- Run pipeline [source: agent://d/c/s1; owner: alice; cmd: a \; b; quoted: "x; y"; added: 2026-10-01; kind: state]`,
			want: `- Run pipeline [owner: alice; cmd: a \; b; quoted: "x; y"]`,
		},
		{
			name: "multiple trailing metadata groups merged cleanly",
			in:   "- Fact [source: agent://d/c/s1] [owner: ops; added: 2026-10-01; until: 2027-02-01]",
			want: "- Fact [owner: ops; until: 2027-02-01]",
		},
		{
			name:         "strips project tag on index line when stripProject is true",
			in:           "- [[notes/agent-hub]] — ahub architecture [project: agent-hub; project: ahub-assistant]",
			stripProject: true,
			want:         "- [[notes/agent-hub]] — ahub architecture",
		},
		{
			name:         "preserves project tag when stripProject is false",
			in:           "- [[notes/agent-hub]] — ahub architecture [project: agent-hub; project: ahub-assistant]",
			stripProject: false,
			want:         "- [[notes/agent-hub]] — ahub architecture [project: agent-hub; project: ahub-assistant]",
		},
		{
			name:         "star bullet in index with stripProject",
			in:           "* [[notes/dds]] — DDS workflow [project: dds]",
			stripProject: true,
			want:         "* [[notes/dds]] — DDS workflow",
		},
		{
			name: "preserves wikilinks and markdown links and non-metadata brackets",
			in:   "- See [spec](https://example.com) and [[notes/ops]] [P0] [source: agent://d/c/s1; added: 2026-12-01]",
			want: "- See [spec](https://example.com) and [[notes/ops]] [P0]",
		},
		{
			name: "bullet without metadata returned byte-for-byte unchanged",
			in:   "- Plain link [docs](https://example.com) and [[notes/a]]  ",
			want: "- Plain link [docs](https://example.com) and [[notes/a]]  ",
		},
		{
			name: "preserves leading indentation on indented bullet",
			in:   "  - Nested rule [source: agent://d/c/s1; added: 2026-12-01; until: 2027-01-01]",
			want: "  - Nested rule [until: 2027-01-01]",
		},
		{
			name: "non-bullet heading unchanged",
			in:   "## Working preferences [source: literal]",
			want: "## Working preferences [source: literal]",
		},
		{
			name: "non-bullet prose unchanged",
			in:   "Plain paragraph [source: agent://d/c/s1; added: 2026-12-01]",
			want: "Plain paragraph [source: agent://d/c/s1; added: 2026-12-01]",
		},
		{
			name: "empty line unchanged",
			in:   "",
			want: "",
		},
		{
			name: "omitted index notice unchanged",
			in:   "[+15 other project topics omitted; query with 'memctl entries --q <keyword>']",
			want: "[+15 other project topics omitted; query with 'memctl entries --q <keyword>']",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := vault.StripInjectionMetadata(tc.in, tc.stripProject)
			if got != tc.want {
				t.Fatalf("StripInjectionMetadata(%q, %v)\n got: %q\nwant: %q", tc.in, tc.stripProject, got, tc.want)
			}
		})
	}
}

func TestStripFileInjectionMetadata(t *testing.T) {
	cases := []struct {
		name         string
		in           string
		stripProject bool
		want         string
	}{
		{
			name: "empty file",
			in:   "",
			want: "",
		},
		{
			name: "fenced code blocks stay verbatim with backticks and tildes",
			in: "# Notes\n\n" +
				"- Real fact [source: agent://MacMini.local/pi/01a19787-8f92-77f4-900d-a7ee4d828a1e; added: 2026-12-01; kind: state; status: verified]\n" +
				"```markdown\n" +
				"- Example in backtick fence [source: agent://dev/claude/01a19787-8f92-77f4-900d-a7ee4d828a1e; added: 2026-12-01]\n" +
				"```not-a-closing-fence\n" +
				"- Still inside fence [source: agent://dev/claude/s2; added: 2026-12-02]\n" +
				"```\n" +
				"  ~~~md\n" +
				"  - Indented tilde fence item [source: agent://dev/claude/s3; added: 2026-12-03]\n" +
				"  ~~~\n" +
				"- After fences [source: agent://dev/claude/s4; added: 2026-12-04; anchors: internal/a.go#Fn; verified: 2026-12-05; kind: procedural; status: verified]\n",
			want: "# Notes\n\n" +
				"- Real fact\n" +
				"```markdown\n" +
				"- Example in backtick fence [source: agent://dev/claude/01a19787-8f92-77f4-900d-a7ee4d828a1e; added: 2026-12-01]\n" +
				"```not-a-closing-fence\n" +
				"- Still inside fence [source: agent://dev/claude/s2; added: 2026-12-02]\n" +
				"```\n" +
				"  ~~~md\n" +
				"  - Indented tilde fence item [source: agent://dev/claude/s3; added: 2026-12-03]\n" +
				"  ~~~\n" +
				"- After fences\n",
		},
		{
			name:         "MEMORY.md keeps project tags when stripProject is false",
			stripProject: false,
			in: "# Memory\n\n## Index\n" +
				"- [[notes/agent-hub]] — ahub architecture [project: agent-hub; source: agent://mac/agy/fb9061ef-4f60-4e5b-ac5c-cec50c25365f; added: 2026-12-28; verified: 2026-12-29; anchors: cmd/main.go; kind: state; status: verified]\n" +
				"- Keep freeze [source: agent://mac/agy/s1; added: 2026-12-20; until: 2027-01-10; owner: ops; kind: event; status: hypothesis]\n" +
				"- [expired entry hidden] [source: agent://mac/agy/s2; added: 2026-04-01; until: 2026-04-10]\n",
			want: "# Memory\n\n## Index\n" +
				"- [[notes/agent-hub]] — ahub architecture [project: agent-hub]\n" +
				"- Keep freeze [until: 2027-01-10; owner: ops; kind: event; status: hypothesis]\n" +
				"- [expired entry hidden] [until: 2026-04-10]\n",
		},
		{
			name:         "MEMORY.md strips project tags when stripProject is true",
			stripProject: true,
			in:           "- [[notes/agent-hub]] — ahub [project: agent-hub; source: agent://mac/agy/s1; added: 2026-12-28]\n",
			want:         "- [[notes/agent-hub]] — ahub\n",
		},
		{
			name: "preserves missing trailing newline and CRLF line endings",
			in:   "# Title\r\n- Fact one [source: agent://d/c/s1; added: 2026-12-01]\r\n- Fact two [source: agent://d/c/s2; until: 2027-02-01]",
			want: "# Title\r\n- Fact one\r\n- Fact two [until: 2027-02-01]",
		},
		{
			name: "preserves trailing newline when present",
			in:   "- Only line [source: agent://d/c/s1; added: 2026-12-01]\n",
			want: "- Only line\n",
		},
		{
			name: "preserves expired placeholder without until",
			in:   "- [expired entry hidden] [source: agent://d/c/s1; added: 2026-04-01]\n",
			want: "- [expired entry hidden]\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := vault.StripFileInjectionMetadata(tc.in, tc.stripProject)
			if got != tc.want {
				t.Fatalf("StripFileInjectionMetadata(..., %v)\n got: %q\nwant: %q", tc.stripProject, got, tc.want)
			}
		})
	}
}

func TestIsMarkdownPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"MEMORY.md", true},
		{"notes/topic.md", true},
		{"notes/README.MD", true},
		{"notes/guide.markdown", true},
		{"scripts/deploy.sh", false},
		{"queries/report.sql", false},
		{"notes/data.json", false},
		{"notes/plain.txt", false},
	}
	for _, tc := range cases {
		if got := vault.IsMarkdownPath(tc.path); got != tc.want {
			t.Errorf("IsMarkdownPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}
