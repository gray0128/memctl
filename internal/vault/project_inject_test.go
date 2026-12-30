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
