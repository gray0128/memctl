package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gray0128/memctl/internal/app"
	"github.com/gray0128/memctl/internal/assets"
	"github.com/gray0128/memctl/internal/config"
	"github.com/gray0128/memctl/internal/corpus"
	"github.com/gray0128/memctl/internal/git"
	"github.com/gray0128/memctl/internal/lock"
	"github.com/gray0128/memctl/internal/state"
)

var (
	t153UUIDPattern = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	t153SyncPattern = regexp.MustCompile(`\[agent-memory\] repo=.* sync=([a-z]+) `)
)

// TestT153InjectionMetadataStrippingAndInstructionsModes verifies through the
// real `memctl` binary:
//  1. Read-time injection stripping removes `[source:...`, 36-char UUIDs,
//     `added:`, `verified:`, `anchors:`, `[project:`, and default `kind: state`
//     / `kind: procedural` / `status: verified` from `start` / `context` stdout
//     while preserving `until:`, `status: hypothesis`, `kind: event`, custom
//     keys, `[STALE_ANCHOR: ...]`, and compact `(+K details, L<line>)`.
//  2. On-disk Markdown, explicit `--raw` / `includeRaw: true` queries stay
//     100% lossless, while default CLI/MCP `read` and `entries` filter
//     provenance/audit metadata and default `read` omits `fileRevision`.
//  3. `CURRENT PROJECT MEMORY` enforces both the 15-item cap and the 6 KiB byte
//     cap with an explicit omission notice.
//  4. Instructions modes (`full`, `minimal`, `none`) follow precedence
//     `--instructions` > `AGENT_MEMORY_INSTRUCTIONS` > `$STATE/config.json` > `full`,
//     preserve `$STATE/INSTRUCTIONS.md`, reject invalid explicit flags/env with
//     `INVALID_ARGUMENT`, and degrade gracefully on corrupt `config.json`
//     without breaking Hook JSON stdout.
func TestT153InjectionMetadataStrippingAndInstructionsModes(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, repo, env := a5LocalRepo(t, bin, root, "home")
	stateDir := filepath.Join(home, ".agent-memory")

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatalf("mkdir notes: %v", err)
	}

	ws := filepath.Join(root, "dds")
	if err := os.MkdirAll(filepath.Join(ws, "pkg"), 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ws, "pkg", "ok.go"), []byte("package pkg\n\nfunc Alive() {}\n"), 0o644); err != nil {
		t.Fatalf("write ok.go: %v", err)
	}
	gitOutput(t, env, ws, "init", "-q", "-b", "main")

	uuidA := "fb9061ef-4f60-4e5b-ac5c-cec50c25365f"
	uuidB := "01a19787-8f92-77f4-900d-a7ee4d828a1e"

	var memLines []string
	memLines = append(memLines,
		"# Memory",
		"",
		"## Working preferences",
		fmt.Sprintf("- Prefer deterministic Go builds [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-20; kind: state; status: verified; anchors: pkg/ok.go#Alive]", uuidA),
		fmt.Sprintf("- Keep release freeze window [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-21; until: 2099-01-15; owner: release-ops; ticket: OPS-7; kind: state; status: verified]", uuidB),
		fmt.Sprintf("- Unconfirmed cache sizing guess [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-22; status: hypothesis]", uuidA),
		fmt.Sprintf("- Migrated cluster to Go 1.24 [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-23; kind: event]", uuidB),
		"",
		"## Index",
	)
	for i := 1; i <= 15; i++ {
		memLines = append(memLines, fmt.Sprintf("- [[notes/unrelated-%02d]] — Unrelated topic %02d [project: unrelated-%02d; source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-01]", i, i, i, uuidB))
	}
	memLines = append(memLines,
		fmt.Sprintf("- [[notes/dds]] — DDS service notes [project: dds; source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-28]", uuidA),
		"",
	)
	rawMemory := strings.Join(memLines, "\n")
	a4WriteFile(t, bin, home, repo, env, "MEMORY.md", rawMemory)

	rawPhaseANote := strings.Join([]string{
		"# DDS",
		"",
		fmt.Sprintf("- Release freeze rule [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-29; until: 2099-06-01; tier: critical; kind: state; status: verified; anchors: pkg/ok.go#Alive]", uuidA),
		fmt.Sprintf("- Deploy recipe [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-28; verified: 2026-12-29; kind: procedural; status: verified]", uuidA),
		"  step 1: make build",
		"  step 2: make verify",
		"  step 3: make push",
		fmt.Sprintf("- Stale DDS rule [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-27; until: 2099-07-01; owner: infra; anchors: pkg/gone.go#GoneFn; kind: state; status: verified]", uuidB),
		fmt.Sprintf("- DDS hypothesis note [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-26; status: hypothesis]", uuidA),
		fmt.Sprintf("- DDS release event [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-25; kind: event]", uuidB),
		"",
	}, "\n")
	a4WriteFile(t, bin, home, repo, env, "notes/dds.md", rawPhaseANote)

	// Phase A: verify stripping + signal preservation on both `start` and `context`.
	for _, cmdName := range []string{"start", "context"} {
		payload, _ := json.Marshal(map[string]string{
			"session_id": "sid-strip-" + cmdName,
			"cwd":        ws,
		})
		res := runMemctlStdin(t, bin, home, env, string(payload), cmdName, "--agent", "antigravity", "--stdin")
		if res.code != 0 {
			t.Fatalf("%s failed: code=%d stderr=%q", cmdName, res.code, res.stderr)
		}
		if strings.Contains(res.stdout, "[source:") {
			t.Fatalf("%s stdout leaked [source: metadata:\n%s", cmdName, res.stdout)
		}
		if matches := t153UUIDPattern.FindAllString(res.stdout, -1); len(matches) != 0 {
			t.Fatalf("%s stdout leaked UUID(s) %v:\n%s", cmdName, matches, res.stdout)
		}
		tailIdx := strings.Index(res.stdout, "[agent-memory] repo=")
		if tailIdx <= 0 {
			t.Fatalf("%s missing volatile tail:\n%s", cmdName, res.stdout)
		}
		staticPrefix := res.stdout[:tailIdx]
		for _, forbidden := range []string{
			"agent://",
			"; added:",
			"; verified:",
			"; anchors:",
			"kind: state",
			"kind: procedural",
			"status: verified",
			"[project:",
			"DDS release event",
			"DDS hypothesis note",
			"[[notes/unrelated-13]]",
		} {
			if strings.Contains(staticPrefix, forbidden) {
				t.Fatalf("%s static prefix leaked %q:\n%s", cmdName, forbidden, staticPrefix)
			}
		}
		for _, want := range []string{
			"- Prefer deterministic Go builds\n",
			"- Keep release freeze window [until: 2099-01-15; owner: release-ops; ticket: OPS-7]\n",
			"- Unconfirmed cache sizing guess [status: hypothesis]\n",
			"- Migrated cluster to Go 1.24 [kind: event]\n",
			"[[notes/unrelated-12]]",
			"[+3 other project topics omitted; query with 'memctl entries --q <keyword>']",
			"[[notes/dds]] — DDS service notes\n",
			"----- CURRENT PROJECT MEMORY (dds) -----\n",
			"- [notes/dds.md] Release freeze rule [until: 2099-06-01; tier: critical]\n",
			"- [notes/dds.md] Deploy recipe (+3 details, L4)\n",
			"- [STALE_ANCHOR: pkg/gone.go#GoneFn] [notes/dds.md] Stale DDS rule [until: 2099-07-01; owner: infra]\n",
			"[agent-memory] project has 1 unconfirmed hypothesis entry; verify or run 'memctl dream --prepare'",
		} {
			if !strings.Contains(res.stdout, want) {
				t.Fatalf("%s stdout missing %q:\n%s", cmdName, want, res.stdout)
			}
		}
		// Detail hint must stay compact and not repeat the file path.
		if strings.Contains(res.stdout, "(+3 details, notes/dds.md") {
			t.Fatalf("%s detail hint duplicated file path:\n%s", cmdName, res.stdout)
		}
	}

	// Verify disk Markdown stays 100% lossless, default CLI & MCP read/entries filter
	// provenance/audit metadata (omitting fileRevision on default read), and explicit
	// `--raw` / `includeRaw: true` remain 100% lossless and support read->write round-trips.
	if got := mustReadFile(t, filepath.Join(repo, "MEMORY.md")); got != rawMemory {
		t.Fatalf("disk MEMORY.md was modified:\ngot:\n%s\nwant:\n%s", got, rawMemory)
	}
	if got := mustReadFile(t, filepath.Join(repo, "notes", "dds.md")); got != rawPhaseANote {
		t.Fatalf("disk notes/dds.md was modified:\ngot:\n%s\nwant:\n%s", got, rawPhaseANote)
	}

	// Default CLI `read` & `read --json` strip UUIDs / `[source:` and omit `fileRevision`,
	// while keeping `until:`, `status: hypothesis`, `kind: event`, custom keys, and `[project:]` in MEMORY.md.
	defaultReadPlain := runMemctl(t, bin, home, env, "read", "notes/dds.md")
	if defaultReadPlain.code != 0 {
		t.Fatalf("default read notes/dds.md failed: code=%d stderr=%q", defaultReadPlain.code, defaultReadPlain.stderr)
	}
	if strings.Contains(defaultReadPlain.stdout, "[source:") || t153UUIDPattern.MatchString(defaultReadPlain.stdout) {
		t.Fatalf("default read notes/dds.md leaked provenance:\n%s", defaultReadPlain.stdout)
	}
	for _, want := range []string{
		"- Release freeze rule [until: 2099-06-01; tier: critical]\n",
		"- Deploy recipe\n",
		"- Stale DDS rule [until: 2099-07-01; owner: infra]\n",
		"- DDS hypothesis note [status: hypothesis]\n",
		"- DDS release event [kind: event]\n",
	} {
		if !strings.Contains(defaultReadPlain.stdout, want) {
			t.Fatalf("default read notes/dds.md missing %q:\n%s", want, defaultReadPlain.stdout)
		}
	}

	defaultMemRead := runMemctl(t, bin, home, env, "read", "MEMORY.md")
	if defaultMemRead.code != 0 {
		t.Fatalf("default read MEMORY.md failed: code=%d stderr=%q", defaultMemRead.code, defaultMemRead.stderr)
	}
	if strings.Contains(defaultMemRead.stdout, "[source:") || t153UUIDPattern.MatchString(defaultMemRead.stdout) {
		t.Fatalf("default read MEMORY.md leaked provenance:\n%s", defaultMemRead.stdout)
	}
	if !strings.Contains(defaultMemRead.stdout, "- [[notes/dds]] — DDS service notes [project: dds]\n") {
		t.Fatalf("default read MEMORY.md lost [project: dds]:\n%s", defaultMemRead.stdout)
	}

	defaultReadJSON := runMemctl(t, bin, home, env, "read", "notes/dds.md", "--json")
	if defaultReadJSON.code != 0 {
		t.Fatalf("default read notes/dds.md --json failed: code=%d stderr=%q", defaultReadJSON.code, defaultReadJSON.stderr)
	}
	if strings.Contains(defaultReadJSON.stdout, "[source:") || t153UUIDPattern.MatchString(defaultReadJSON.stdout) {
		t.Fatalf("default read --json leaked provenance:\n%s", defaultReadJSON.stdout)
	}
	var defaultReadMap map[string]any
	if err := json.Unmarshal([]byte(defaultReadJSON.stdout), &defaultReadMap); err != nil {
		t.Fatalf("decode default read --json: %v\n%s", err, defaultReadJSON.stdout)
	}
	if _, hasRev := defaultReadMap["fileRevision"]; hasRev {
		t.Fatalf("default read --json must omit fileRevision: %s", defaultReadJSON.stdout)
	}
	if _, hasRaw := defaultReadMap["rawContent"]; hasRaw {
		t.Fatalf("default read --json must omit rawContent: %s", defaultReadJSON.stdout)
	}
	if defaultReadMap["metadataFiltered"] != true || defaultReadMap["content"] != defaultReadPlain.stdout {
		t.Fatalf("default read --json payload mismatch: %+v", defaultReadMap)
	}

	// Default CLI `entries --json` emits 0 UUIDs / 0 `[source:` and preserves high-signal non-default fields.
	defaultEntriesRes := runMemctl(t, bin, home, env, "entries", "--file", "notes/dds.md", "--json")
	if defaultEntriesRes.code != 0 {
		t.Fatalf("default entries --json failed: code=%d stderr=%q", defaultEntriesRes.code, defaultEntriesRes.stderr)
	}
	if strings.Contains(defaultEntriesRes.stdout, "[source:") || t153UUIDPattern.MatchString(defaultEntriesRes.stdout) {
		t.Fatalf("default entries --json leaked provenance:\n%s", defaultEntriesRes.stdout)
	}
	var compactEntriesPayload struct {
		Total            int              `json:"total"`
		MetadataFiltered bool             `json:"metadataFiltered"`
		Items            []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(defaultEntriesRes.stdout), &compactEntriesPayload); err != nil {
		t.Fatalf("decode default entries --json: %v\n%s", err, defaultEntriesRes.stdout)
	}
	if !compactEntriesPayload.MetadataFiltered || compactEntriesPayload.Total != 5 || len(compactEntriesPayload.Items) != 5 {
		t.Fatalf("unexpected default entries --json page: %+v", compactEntriesPayload)
	}
	for _, forbidden := range []string{"rawLine", "metadata", "sources", "addedDate", "verifiedDate", "anchors", "kind", "status"} {
		if _, ok := compactEntriesPayload.Items[0][forbidden]; ok {
			t.Fatalf("default entries --json item[0] leaked %q: %s", forbidden, defaultEntriesRes.stdout)
		}
	}
	if compactEntriesPayload.Items[0]["until"] != "2099-06-01" ||
		compactEntriesPayload.Items[3]["status"] != "hypothesis" ||
		compactEntriesPayload.Items[4]["kind"] != "event" {
		t.Fatalf("default entries --json lost until/hypothesis/event: %+v", compactEntriesPayload.Items)
	}

	// MCP `memory_read` and `memory_entries` default filtered vs `includeRaw: true` lossless.
	mcpRes, mcpStderr := runMCPSession(t, bin, home, env,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_read","arguments":{"path":"notes/dds.md"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_read","arguments":{"path":"notes/dds.md","includeRaw":true}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_entries","arguments":{"file":"notes/dds.md"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"memory_entries","arguments":{"file":"notes/dds.md","includeRaw":true}}}`,
	)
	if mcpStderr != "" {
		t.Fatalf("unexpected mcp stderr: %s", mcpStderr)
	}
	mcpReadDefault := decodeCallResult(t, mcpRes[0])
	if mcpReadDefault.IsError || strings.Contains(mcpReadDefault.Content[0].Text, "[source:") || t153UUIDPattern.MatchString(mcpReadDefault.Content[0].Text) || strings.Contains(mcpReadDefault.Content[0].Text, `"fileRevision"`) {
		t.Fatalf("default memory_read leaked provenance or fileRevision: %+v", mcpReadDefault)
	}
	mcpReadRaw := decodeCallResult(t, mcpRes[1])
	if mcpReadRaw.IsError || !strings.Contains(mcpReadRaw.Content[0].Text, `"fileRevision"`) || !strings.Contains(mcpReadRaw.Content[0].Text, uuidA) {
		t.Fatalf("includeRaw memory_read lost fileRevision or provenance: %+v", mcpReadRaw)
	}
	mcpEntriesDefault := decodeCallResult(t, mcpRes[2])
	if mcpEntriesDefault.IsError || strings.Contains(mcpEntriesDefault.Content[0].Text, "[source:") || t153UUIDPattern.MatchString(mcpEntriesDefault.Content[0].Text) || !strings.Contains(mcpEntriesDefault.Content[0].Text, `"metadataFiltered":true`) {
		t.Fatalf("default memory_entries leaked provenance or omitted metadataFiltered: %+v", mcpEntriesDefault)
	}
	mcpEntriesRaw := decodeCallResult(t, mcpRes[3])
	if mcpEntriesRaw.IsError || !strings.Contains(mcpEntriesRaw.Content[0].Text, uuidA) || !strings.Contains(mcpEntriesRaw.Content[0].Text, `"rawLine"`) {
		t.Fatalf("includeRaw memory_entries lost provenance or rawLine: %+v", mcpEntriesRaw)
	}

	// Explicit `--raw --json` stays 100% lossless on both `read` and `entries`.
	readRes := runMemctl(t, bin, home, env, "read", "notes/dds.md", "--raw", "--json")
	if readRes.code != 0 {
		t.Fatalf("read notes/dds.md --raw --json failed: code=%d stderr=%q", readRes.code, readRes.stderr)
	}
	var readPayload struct {
		FileRevision string `json:"fileRevision"`
		RawContent   string `json:"rawContent"`
	}
	if err := json.Unmarshal([]byte(readRes.stdout), &readPayload); err != nil {
		t.Fatalf("decode read --raw --json: %v\n%s", err, readRes.stdout)
	}
	if readPayload.FileRevision == "" || readPayload.RawContent != rawPhaseANote {
		t.Fatalf("read --raw --json lost metadata or fileRevision:\ngot:\n%s\nwant:\n%s", readPayload.RawContent, rawPhaseANote)
	}

	entriesRes := runMemctl(t, bin, home, env, "entries", "--file", "notes/dds.md", "--raw", "--json")
	if entriesRes.code != 0 {
		t.Fatalf("entries --raw --json failed: code=%d stderr=%q", entriesRes.code, entriesRes.stderr)
	}
	var entriesPayload struct {
		Total int `json:"total"`
		Items []struct {
			FactText string `json:"factText"`
			RawLine  string `json:"rawLine"`
			Sources  []struct {
				Raw       string `json:"raw"`
				SessionID string `json:"sessionId"`
			} `json:"sources"`
			Anchors     []string `json:"anchors"`
			DetailLines []string `json:"detailLines"`
			Kind        string   `json:"kind"`
			Status      string   `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(entriesRes.stdout), &entriesPayload); err != nil {
		t.Fatalf("decode entries --raw --json: %v\n%s", err, entriesRes.stdout)
	}
	if entriesPayload.Total != 5 {
		t.Fatalf("entries total = %d, want 5", entriesPayload.Total)
	}
	if len(entriesPayload.Items) != 5 || len(entriesPayload.Items[0].Sources) == 0 || entriesPayload.Items[0].Sources[0].SessionID != uuidA {
		t.Fatalf("entries --raw --json lost structured source sessionId: %+v", entriesPayload.Items)
	}
	if !strings.Contains(entriesRes.stdout, uuidA) || !strings.Contains(entriesRes.stdout, uuidB) ||
		!strings.Contains(entriesRes.stdout, "pkg/ok.go#Alive") || !strings.Contains(entriesRes.stdout, "step 3: make push") {
		t.Fatalf("entries --raw --json lost lossless provenance/anchors/details:\n%s", entriesRes.stdout)
	}

	// Phase B: 15-item cap + explicit omission notice (preserving the append-only event line).
	eventLine := fmt.Sprintf("- DDS release event [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-25; kind: event]", uuidB)
	var manyLines []string
	manyLines = append(manyLines, "# DDS", "")
	for i := 1; i <= 18; i++ {
		manyLines = append(manyLines, fmt.Sprintf("- Active DDS fact %02d [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-%02d; kind: state; status: verified]", i, uuidA, 10+i))
	}
	manyLines = append(manyLines, eventLine)
	a4WriteFile(t, bin, home, repo, env, "notes/dds.md", strings.Join(manyLines, "\n")+"\n")

	itemCapPayload, _ := json.Marshal(map[string]string{"session_id": "sid-item-cap", "cwd": ws})
	itemCapOut := runMemctlStdin(t, bin, home, env, string(itemCapPayload), "start", "--agent", "antigravity", "--stdin")
	if itemCapOut.code != 0 {
		t.Fatalf("start (item cap): code=%d stderr=%q", itemCapOut.code, itemCapOut.stderr)
	}
	if strings.Contains(itemCapOut.stdout, "[source:") || t153UUIDPattern.MatchString(itemCapOut.stdout) {
		t.Fatalf("item-cap start leaked metadata:\n%s", itemCapOut.stdout)
	}
	projSection := extractSectionBeforeTail(t, itemCapOut.stdout, "----- CURRENT PROJECT MEMORY (dds) -----\n")
	if len(projSection) > app.MaxProjectMemoryBytes {
		t.Fatalf("item-cap project section = %d bytes > %d", len(projSection), app.MaxProjectMemoryBytes)
	}
	if got := countBulletLines(projSection); got != app.MaxProjectMemoryItems {
		t.Fatalf("item-cap emitted %d items, want %d:\n%s", got, app.MaxProjectMemoryItems, projSection)
	}
	wantItemNotice := "[+3 more project entries omitted in notes/dds.md; use 'memctl read <path>' or 'memctl entries --q <kw>']"
	if !strings.Contains(projSection, wantItemNotice) {
		t.Fatalf("item-cap missing omission notice %q:\n%s", wantItemNotice, projSection)
	}

	// Phase C: 6 KiB byte cap + explicit omission notice (preserving the append-only event line).
	var hugeLines []string
	hugeLines = append(hugeLines, "# DDS", "")
	for i := 1; i <= 10; i++ {
		hugeLines = append(hugeLines, fmt.Sprintf("- Large DDS entry %02d %s [source: agent://MacBookPro.local/antigravity/%s; added: 2026-12-%02d]", i, strings.Repeat("a", 900), uuidA, 10+i))
	}
	hugeLines = append(hugeLines, eventLine)
	a4WriteFile(t, bin, home, repo, env, "notes/dds.md", strings.Join(hugeLines, "\n")+"\n")

	byteCapPayload, _ := json.Marshal(map[string]string{"session_id": "sid-byte-cap", "cwd": ws})
	byteCapOut := runMemctlStdin(t, bin, home, env, string(byteCapPayload), "context", "--agent", "antigravity", "--stdin")
	if byteCapOut.code != 0 {
		t.Fatalf("context (byte cap): code=%d stderr=%q", byteCapOut.code, byteCapOut.stderr)
	}
	byteProj := extractSectionBeforeTail(t, byteCapOut.stdout, "----- CURRENT PROJECT MEMORY (dds) -----\n")
	if len(byteProj) > app.MaxProjectMemoryBytes {
		t.Fatalf("byte-cap project section = %d bytes > %d", len(byteProj), app.MaxProjectMemoryBytes)
	}
	if got := countBulletLines(byteProj); got == 0 || got >= 10 {
		t.Fatalf("byte-cap emitted %d items, want 1..9:\n%s", got, byteProj)
	}
	if !strings.Contains(byteProj, "more project entries omitted in notes/dds.md; use 'memctl read <path>' or 'memctl entries --q <kw>'") {
		t.Fatalf("byte-cap missing omission notice:\n%s", byteProj)
	}

	// Phase D: instructions modes (`full`, `minimal`, `none`), precedence,
	// invalid explicit flags/env -> INVALID_ARGUMENT, corrupt config.json safety.
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatalf("mkdir stateDir: %v", err)
	}
	userInstr := "- Always verify rollback steps before deploying\n"
	if err := os.WriteFile(filepath.Join(stateDir, "INSTRUCTIONS.md"), []byte(userInstr), 0o600); err != nil {
		t.Fatalf("write INSTRUCTIONS.md: %v", err)
	}
	cleanEnv := envWith(env, "AGENT_MEMORY_INSTRUCTIONS=")

	// 1. Default -> full + user instructions.
	fullOut := runMemctlStdin(t, bin, home, cleanEnv, `{"session_id":"sid-instr-full"}`, "start", "--agent", "antigravity", "--stdin")
	if fullOut.code != 0 {
		t.Fatalf("start default full: code=%d stderr=%q", fullOut.code, fullOut.stderr)
	}
	if !strings.Contains(fullOut.stdout, strings.TrimRight(assets.Instructions, "\n")) ||
		!strings.Contains(fullOut.stdout, userInstr) {
		t.Fatalf("default full mode mismatch:\n%s", fullOut.stdout)
	}

	// 2. $STATE/config.json sets minimal.
	if err := os.WriteFile(state.ConfigPath(stateDir), []byte(`{"instructions":"minimal"}`), 0o600); err != nil {
		t.Fatalf("write config.json: %v", err)
	}
	minOut := runMemctlStdin(t, bin, home, cleanEnv, `{"session_id":"sid-instr-min"}`, "context", "--agent", "claude-code", "--json", "--stdin")
	if minOut.code != 0 || minOut.stderr != "" {
		t.Fatalf("context minimal via config.json: code=%d stderr=%q", minOut.code, minOut.stderr)
	}
	minCtx := decodeEnvelope(t, minOut.stdout).HookSpecificOutput.AdditionalContext
	if !strings.Contains(minCtx, strings.TrimRight(assets.MinimalInstructions, "\n")) ||
		strings.Contains(minCtx, "## Organizing memory") ||
		!strings.Contains(minCtx, userInstr) {
		t.Fatalf("minimal via config.json mismatch:\n%s", minCtx)
	}

	// 3. AGENT_MEMORY_INSTRUCTIONS=none overrides config.json while preserving $STATE/INSTRUCTIONS.md.
	noneEnv := envWith(cleanEnv, "AGENT_MEMORY_INSTRUCTIONS=none")
	noneOut := runMemctlStdin(t, bin, home, noneEnv, `{"session_id":"sid-instr-none"}`, "start", "--agent", "antigravity", "--stdin")
	if noneOut.code != 0 {
		t.Fatalf("start none via env: code=%d stderr=%q", noneOut.code, noneOut.stderr)
	}
	if strings.Contains(noneOut.stdout, "----- INSTRUCTIONS -----") || !strings.Contains(noneOut.stdout, userInstr) {
		t.Fatalf("none via env mismatch:\n%s", noneOut.stdout)
	}

	// 4. Explicit --instructions wins over env and config.json.
	flagFull := runMemctlStdin(t, bin, home, noneEnv, `{"session_id":"sid-instr-flag"}`, "start", "--agent", "antigravity", "--instructions=full", "--stdin")
	if flagFull.code != 0 || !strings.Contains(flagFull.stdout, strings.TrimRight(assets.Instructions, "\n")) {
		t.Fatalf("--instructions=full did not override env: code=%d stderr=%q stdout=%s", flagFull.code, flagFull.stderr, flagFull.stdout)
	}
	flagMin := runMemctlStdin(t, bin, home, noneEnv, `{"session_id":"sid-instr-flag2"}`, "context", "--agent", "claude-code", "--instructions", "minimal", "--stdin")
	if flagMin.code != 0 || !strings.Contains(flagMin.stdout, strings.TrimRight(assets.MinimalInstructions, "\n")) || strings.Contains(flagMin.stdout, "## Organizing memory") {
		t.Fatalf("--instructions minimal did not override env: code=%d stderr=%q stdout=%s", flagMin.code, flagMin.stderr, flagMin.stdout)
	}

	// 5. Invalid explicit --instructions or AGENT_MEMORY_INSTRUCTIONS returns INVALID_ARGUMENT.
	badFlag := runMemctlStdin(t, bin, home, cleanEnv, `{"session_id":"sid-bad-flag"}`, "start", "--instructions=verbose", "--stdin")
	if badFlag.code == 0 || !strings.Contains(badFlag.stderr, "INVALID_ARGUMENT") || badFlag.stdout != "" {
		t.Fatalf("invalid --instructions: code=%d stdout=%q stderr=%q, want non-zero INVALID_ARGUMENT empty stdout", badFlag.code, badFlag.stdout, badFlag.stderr)
	}
	badEnv := runMemctlStdin(t, bin, home, envWith(cleanEnv, "AGENT_MEMORY_INSTRUCTIONS=verbose"), `{"session_id":"sid-bad-env"}`, "context", "--stdin")
	if badEnv.code == 0 || !strings.Contains(badEnv.stderr, "INVALID_ARGUMENT") || badEnv.stdout != "" {
		t.Fatalf("invalid env: code=%d stdout=%q stderr=%q, want non-zero INVALID_ARGUMENT empty stdout", badEnv.code, badEnv.stdout, badEnv.stderr)
	}

	// 6. Corrupt $STATE/config.json warns to stderr and STILL emits valid Hook JSON stdout without crashing.
	if err := os.WriteFile(state.ConfigPath(stateDir), []byte(`{"instructions": broken`), 0o600); err != nil {
		t.Fatalf("write corrupt config.json: %v", err)
	}
	corruptJSON := runMemctlStdin(t, bin, home, cleanEnv, `{"session_id":"sid-corrupt-cc"}`, "start", "--agent", "claude-code", "--json", "--stdin")
	if corruptJSON.code != 0 {
		t.Fatalf("corrupt config.json start --json failed: code=%d stderr=%q", corruptJSON.code, corruptJSON.stderr)
	}
	if !strings.Contains(corruptJSON.stderr, "warning:") {
		t.Fatalf("corrupt config.json expected stderr warning, got %q", corruptJSON.stderr)
	}
	corruptCtx := decodeEnvelope(t, corruptJSON.stdout).HookSpecificOutput.AdditionalContext
	if !strings.Contains(corruptCtx, strings.TrimRight(assets.Instructions, "\n")) {
		t.Fatalf("corrupt config.json did not fall back to full instructions:\n%s", corruptCtx)
	}

	corruptAgy := runMemctlStdin(t, bin, home, cleanEnv, `{"conversationId":"sid-corrupt-agy"}`, "start", "--agent", "antigravity", "--agy", "--stdin")
	if corruptAgy.code != 0 {
		t.Fatalf("corrupt config.json start --agy failed: code=%d stderr=%q", corruptAgy.code, corruptAgy.stderr)
	}
	agyText := decodeAgyInjectStep(t, corruptAgy.stdout)
	if !strings.Contains(agyText, strings.TrimRight(assets.Instructions, "\n")) {
		t.Fatalf("corrupt config.json --agy did not fall back to full instructions:\n%s", agyText)
	}
}

// TestT153MultiWorkspaceIsolationAndNoMismatch verifies multi-root workspace
// pointer-only injection through real Antigravity (`workspacePaths`) and Claude
// Code (`additional_directories`) hook payloads:
//  1. Zero `task-box` (26 entries) bodies leak into stdout.
//  2. Deterministic sorted `ACTIVE WORKSPACE MEMORY (multi-root: ...)` pointer
//     section is emitted with order-independent KV-cache prefix stability.
//  3. Both roots are pinned in `## Index` (never folded past 12 unrelated topics).
//  4. Single-root sessions continue to preload scoped `CURRENT PROJECT MEMORY`.
func TestT153MultiWorkspaceIsolationAndNoMismatch(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, repo, env := a5LocalRepo(t, bin, root, "home")

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatalf("mkdir notes: %v", err)
	}

	wsBase := filepath.Join(root, "workspaces")
	taskBox := filepath.Join(wsBase, "task-box")
	loginOpt := filepath.Join(wsBase, "17-登录页优化")
	for _, dir := range []string{taskBox, loginOpt} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		gitOutput(t, env, dir, "init", "-q", "-b", "main")
	}

	var memLines []string
	memLines = append(memLines, "# Memory", "", "## Index")
	for i := 1; i <= 16; i++ {
		memLines = append(memLines, fmt.Sprintf("- [[notes/unrelated-%02d]] — Unrelated project %02d [project: unrelated-%02d]", i, i, i))
	}
	memLines = append(memLines,
		"- [[notes/task-box]] — Task Box workflows [project: task-box]",
		"- [[notes/17-登录页优化]] — 登录页交互优化 [project: 17-登录页优化]",
		"",
	)
	a4WriteFile(t, bin, home, repo, env, "MEMORY.md", strings.Join(memLines, "\n"))

	var tbLines []string
	tbLines = append(tbLines, "# Task Box", "")
	for i := 1; i <= 26; i++ {
		tbLines = append(tbLines, fmt.Sprintf("- TASK_BOX_SECRET_BODY_%02d workflow note [source: agent://MacBookPro.local/antigravity/fb9061ef-4f60-4e5b-ac5c-cec50c25365f; added: 2026-12-%02d]", i, 1+(i%27)))
	}
	a4WriteFile(t, bin, home, repo, env, "notes/task-box.md", strings.Join(tbLines, "\n")+"\n")
	a4WriteFile(t, bin, home, repo, env, "notes/17-登录页优化.md", strings.Join([]string{
		"# 登录页优化",
		"",
		"- LOGIN_OPT_SECRET_BODY_01 表单校验规则 [source: agent://MacBookPro.local/antigravity/01a19787-8f92-77f4-900d-a7ee4d828a1e; added: 2026-12-20]",
		"- LOGIN_OPT_SECRET_BODY_02 验证码节流阈值 [source: agent://MacBookPro.local/antigravity/01a19787-8f92-77f4-900d-a7ee4d828a1e; added: 2026-12-21]",
		"",
	}, "\n"))

	// 1. Antigravity multi-root: [task-box, 17-登录页优化] and reversed order produce
	// byte-identical static prefix, zero body leakage, deterministic sorted header,
	// and both roots pinned in ## Index.
	agyPayload1, _ := json.Marshal(map[string]any{
		"conversationId": "agy-multi-1",
		"cwd":            taskBox,
		"workspacePaths": []string{taskBox, loginOpt},
	})
	agyPayload2, _ := json.Marshal(map[string]any{
		"conversationId": "agy-multi-2",
		"cwd":            loginOpt,
		"workspacePaths": []string{loginOpt, taskBox},
	})
	agyRes1 := runMemctlStdin(t, bin, home, env, string(agyPayload1), "start", "--agent", "antigravity", "--agy", "--stdin")
	if agyRes1.code != 0 {
		t.Fatalf("antigravity multi-root 1 failed: code=%d stderr=%q", agyRes1.code, agyRes1.stderr)
	}
	agyRes2 := runMemctlStdin(t, bin, home, env, string(agyPayload2), "start", "--agent", "antigravity", "--agy", "--stdin")
	if agyRes2.code != 0 {
		t.Fatalf("antigravity multi-root 2 failed: code=%d stderr=%q", agyRes2.code, agyRes2.stderr)
	}

	agyBody1 := decodeAgyInjectStep(t, agyRes1.stdout)
	agyBody2 := decodeAgyInjectStep(t, agyRes2.stdout)

	idx1 := strings.Index(agyBody1, "[agent-memory] repo=")
	idx2 := strings.Index(agyBody2, "[agent-memory] repo=")
	if idx1 <= 0 || idx2 <= 0 {
		t.Fatalf("missing volatile tail: idx1=%d idx2=%d", idx1, idx2)
	}
	if agyBody1[:idx1] != agyBody2[:idx2] {
		t.Fatalf("multi-root static prefix differs when workspacePaths order changes:\n--- 1 ---\n%s\n--- 2 ---\n%s",
			agyBody1[:idx1], agyBody2[:idx2])
	}

	assertMultiRootPointerOutput := func(label, body string) {
		t.Helper()
		for _, leaked := range []string{
			"CURRENT PROJECT MEMORY",
			"TASK_BOX_SECRET_BODY_",
			"LOGIN_OPT_SECRET_BODY_",
			"[[notes/unrelated-13]]",
			"[source:",
		} {
			if strings.Contains(body, leaked) {
				t.Fatalf("%s leaked %q:\n%s", label, leaked, body)
			}
		}
		for _, want := range []string{
			"[[notes/unrelated-12]]",
			"[+4 other project topics omitted; query with 'memctl entries --q <keyword>']",
			"[[notes/task-box]] — Task Box workflows",
			"[[notes/17-登录页优化]] — 登录页交互优化",
			"----- ACTIVE WORKSPACE MEMORY (multi-root: 17-登录页优化, task-box) -----",
			"- 17-登录页优化: notes/17-登录页优化.md (2) — 登录页交互优化",
			"- task-box: notes/task-box.md (26) — Task Box workflows",
			"[multi-root workspace: project entries not preloaded; query target repo with 'memctl entries --project <name>' or 'memctl read <path>']",
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s missing %q:\n%s", label, want, body)
			}
		}
	}
	assertMultiRootPointerOutput("antigravity multi-root", agyBody1)

	// 2. Claude Code multi-root via `additional_directories`.
	ccPayload, _ := json.Marshal(map[string]any{
		"session_id":             "cc-multi-1",
		"cwd":                    taskBox,
		"additional_directories": []string{loginOpt},
	})
	ccRes := runMemctlStdin(t, bin, home, env, string(ccPayload), "start", "--agent", "claude-code", "--json", "--stdin")
	if ccRes.code != 0 {
		t.Fatalf("claude-code multi-root failed: code=%d stderr=%q", ccRes.code, ccRes.stderr)
	}
	ccBody := decodeEnvelope(t, ccRes.stdout).HookSpecificOutput.AdditionalContext
	assertMultiRootPointerOutput("claude-code multi-root", ccBody)

	// 3. Single-root session still preloads scoped CURRENT PROJECT MEMORY (capped at 15/26).
	singlePayload, _ := json.Marshal(map[string]any{
		"conversationId": "agy-single-1",
		"cwd":            taskBox,
		"workspacePaths": []string{taskBox},
	})
	singleRes := runMemctlStdin(t, bin, home, env, string(singlePayload), "start", "--agent", "antigravity", "--agy", "--stdin")
	if singleRes.code != 0 {
		t.Fatalf("single-root start failed: code=%d stderr=%q", singleRes.code, singleRes.stderr)
	}
	singleBody := decodeAgyInjectStep(t, singleRes.stdout)
	if strings.Contains(singleBody, "ACTIVE WORKSPACE MEMORY") {
		t.Fatalf("single-root session unexpectedly emitted multi-root section:\n%s", singleBody)
	}
	if !strings.Contains(singleBody, "----- CURRENT PROJECT MEMORY (task-box) -----") ||
		!strings.Contains(singleBody, "TASK_BOX_SECRET_BODY_") ||
		!strings.Contains(singleBody, "[+11 more project entries omitted in notes/task-box.md; use 'memctl read <path>' or 'memctl entries --q <kw>']") {
		t.Fatalf("single-root session did not preload capped project memory:\n%s", singleBody)
	}
}

// TestT153ConcurrentStartSyncCoalescingAndCleanEndSkip runs a 16-way concurrent
// `memctl start --agent antigravity --stdin` launch barrier against a local
// bare remote behind a deterministic 180ms-latency SSH proxy stub, asserting:
//  1. All 16 processes exit 0 with `sync=busy` count == 0 (only `sync=ok` / `sync=cached`).
//  2. All 16 session cache JSON records are valid and uncorrupted.
//  3. Zero lingering/orphan `memctl`, `git`, or `ssh` child processes remain.
//  4. Clean `Stop`/`end` hooks skip spawning redundant background sync, whereas
//     post-`memctl add` `end` still pushes the new commit to the bare remote.
func TestT153ConcurrentStartSyncCoalescingAndCleanEndSkip(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	bareURL := newBareRemote(t, root, "memory.git")
	home := a4Home(t, root, "home")
	repo := filepath.Join(home, "memory")
	stateDir := filepath.Join(home, ".agent-memory")

	sshLog := filepath.Join(home, ".ssh-calls.log")
	stub := writeStub(t, root, "ssh-latency-proxy.sh",
		"echo \"call $$\" >> \""+sshLog+"\"\n"+
			"sleep 0.18\n"+
			"host=$1\n"+
			"shift\n"+
			"exec sh -c \"$*\"\n")
	sshURL := "ssh://git@example.invalid" + bareURL
	baseEnv := a4Env(home, repo,
		"GIT_SSH_COMMAND="+stub,
		"AGENT_MEMORY_DEVICE=stress-device",
		"AGENT_MEMORY_AGENT=antigravity",
	)
	bgEnv := envWith(baseEnv, "AGENT_MEMORY_BACKGROUND=1")

	if res := runMemctl(t, bin, home, baseEnv, "init", sshURL, "--confirm-private"); res.code != 0 {
		t.Fatalf("init over ssh proxy: code=%d stderr=%q", res.code, res.stderr)
	}
	a4WriteFile(t, bin, home, repo, baseEnv, "MEMORY.md", "# Memory\n\n## Index\n- concurrent stress baseline\n")
	if res := runMemctl(t, bin, home, baseEnv, "sync", "--wait"); res.code != 0 {
		t.Fatalf("initial sync --wait: code=%d stdout=%q stderr=%q", res.code, res.stdout, res.stderr)
	}

	// Clear sync.json and sshLog before the 16-way barrier so the first winner
	// performs a real remote fetch through the 180ms SSH stub while the other
	// 15 processes contend on memctl.lock and coalesce via bounded LockWait.
	repoID := config.RepoID(repo)
	repoKey := strings.TrimPrefix(repoID, "sha256:")
	syncCachePath := filepath.Join(stateDir, "repos", repoKey, "cache", "sync.json")
	if err := os.Remove(syncCachePath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove sync.json: %v", err)
	}
	if err := os.WriteFile(sshLog, nil, 0o644); err != nil {
		t.Fatalf("truncate sshLog: %v", err)
	}

	const workers = 16
	type workerResult struct {
		sid    string
		res    cliResult
		syncSt string
	}
	results := make([]workerResult, workers)
	var readyWG sync.WaitGroup
	var doneWG sync.WaitGroup
	barrier := make(chan struct{})

	readyWG.Add(workers)
	doneWG.Add(workers)
	for i := 0; i < workers; i++ {
		i := i
		sid := fmt.Sprintf("stress-sid-%02d", i+1)
		payload, _ := json.Marshal(map[string]string{
			"conversationId": sid,
			"cwd":            home,
		})
		go func() {
			defer doneWG.Done()
			readyWG.Done()
			<-barrier
			res := runMemctlStdin(t, bin, home, baseEnv, string(payload), "start", "--agent", "antigravity", "--stdin")
			syncState := ""
			if m := t153SyncPattern.FindStringSubmatch(res.stdout); len(m) == 2 {
				syncState = m[1]
			}
			results[i] = workerResult{sid: sid, res: res, syncSt: syncState}
		}()
	}

	readyWG.Wait()
	close(barrier)
	doneWG.Wait()

	okCount := 0
	cachedCount := 0
	busyCount := 0
	otherCount := 0
	for _, r := range results {
		if r.res.code != 0 {
			t.Fatalf("worker %s exited %d: stderr=%q stdout=%q", r.sid, r.res.code, r.res.stderr, r.res.stdout)
		}
		switch r.syncSt {
		case app.SessionSyncOK:
			okCount++
		case app.SessionSyncCached:
			cachedCount++
		case app.SessionSyncBusy:
			busyCount++
		default:
			otherCount++
			t.Errorf("worker %s reported unexpected sync state %q:\n%s", r.sid, r.syncSt, r.res.stdout)
		}
	}

	sshCalls := countNonEmptyLines(mustReadFile(t, sshLog))
	t.Logf("16 concurrent starts: sync=ok=%d sync=cached=%d sync=busy=%d other=%d sshCalls=%d",
		okCount, cachedCount, busyCount, otherCount, sshCalls)

	if busyCount != 0 {
		t.Fatalf("expected sync=busy == 0 across %d concurrent starts, got %d (ok=%d cached=%d other=%d)",
			workers, busyCount, okCount, cachedCount, otherCount)
	}
	if otherCount != 0 || okCount < 1 || okCount+cachedCount != workers {
		t.Fatalf("unexpected sync state counts: ok=%d cached=%d busy=%d other=%d (want ok>=1 and ok+cached==%d)",
			okCount, cachedCount, busyCount, otherCount, workers)
	}

	// Every session cache JSON file must be valid and uncorrupted.
	sessionsDir := filepath.Join(stateDir, "repos", repoKey, "cache", "sessions")
	sessionEntries, err := os.ReadDir(sessionsDir)
	if err != nil {
		t.Fatalf("read sessions dir: %v", err)
	}
	jsonCount := 0
	for _, entry := range sessionEntries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		jsonCount++
		raw, err := os.ReadFile(filepath.Join(sessionsDir, entry.Name()))
		if err != nil {
			t.Fatalf("read session file %s: %v", entry.Name(), err)
		}
		var rec state.SessionRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatalf("corrupt session cache JSON %s: %v\n%s", entry.Name(), err, string(raw))
		}
		if rec.Agent != "antigravity" || rec.SessionID == "" || !rec.Injected || !rec.SyncSucceeded {
			t.Fatalf("unexpected session record in %s: %+v", entry.Name(), rec)
		}
	}
	if jsonCount != workers {
		t.Fatalf("session cache file count = %d, want %d", jsonCount, workers)
	}

	// Zero lingering/orphan memctl, git, or ssh child processes, and memctl.lock is free.
	waitForNoProcesses(t, bin, 5*time.Second)
	waitForNoProcesses(t, stub, 5*time.Second)
	gitDir, err := git.GitDir(context.Background(), repo)
	if err != nil {
		t.Fatalf("git dir: %v", err)
	}
	if held, ok, err := lock.TryAcquire(gitDir); err != nil || !ok {
		t.Fatalf("memctl.lock not free after concurrent starts: ok=%v err=%v", ok, err)
	} else {
		_ = held.Release()
	}

	// Clean Stop (`sync --agy --stdin`) and `end --stdin` must skip spawning
	// redundant background sync when HEAD is already synced and clean.
	if err := os.WriteFile(sshLog, nil, 0o644); err != nil {
		t.Fatalf("truncate sshLog before clean stop/end: %v", err)
	}
	cleanStop := runMemctlStdin(t, bin, home, bgEnv, `{"conversationId":"clean-stop-1"}`, "sync", "--agent", "antigravity", "--agy", "--stdin")
	if cleanStop.code != 0 || strings.TrimSpace(cleanStop.stdout) != `{"decision":""}` {
		t.Fatalf("clean Stop hook: code=%d stdout=%q stderr=%q", cleanStop.code, cleanStop.stdout, cleanStop.stderr)
	}
	cleanEnd := runMemctlStdin(t, bin, home, bgEnv, `{"conversationId":"clean-end-1"}`, "end", "--agent", "antigravity", "--stdin")
	if cleanEnd.code != 0 {
		t.Fatalf("clean end hook: code=%d stderr=%q", cleanEnd.code, cleanEnd.stderr)
	}
	time.Sleep(350 * time.Millisecond)
	waitForNoProcesses(t, bin, 5*time.Second)
	waitForNoProcesses(t, stub, 5*time.Second)
	if calls := countNonEmptyLines(mustReadFile(t, sshLog)); calls != 0 {
		t.Fatalf("clean Stop/end unexpectedly spawned %d background SSH sync call(s):\n%s", calls, mustReadFile(t, sshLog))
	}

	// After a local `memctl add` commit (with background sync disabled on `add`
	// itself so `end` is solely responsible for pushing), `end` MUST spawn the
	// background sync and push the new commit to the bare remote.
	addRes := runMemctl(t, bin, home, baseEnv, "add", "notes/sync-stress.md",
		"--fact", "Post-add end hook must push new local commit",
		"--agent", "antigravity", "--sid", "post-add-sid")
	if addRes.code != 0 {
		t.Fatalf("memctl add failed: code=%d stderr=%q", addRes.code, addRes.stderr)
	}
	localHead := gitOutput(t, baseEnv, repo, "rev-parse", "HEAD")
	if remoteBefore := gitOutput(t, baseEnv, bareURL, "rev-parse", "main"); remoteBefore == localHead {
		t.Fatalf("remote already matched localHead before end hook ran")
	}

	endPush := runMemctlStdin(t, bin, home, bgEnv, `{"conversationId":"post-add-sid"}`, "end", "--agent", "antigravity", "--stdin")
	if endPush.code != 0 {
		t.Fatalf("post-add end hook failed: code=%d stderr=%q", endPush.code, endPush.stderr)
	}

	waitForRemoteHead(t, baseEnv, bareURL, localHead, 10*time.Second)
	waitForNoProcesses(t, bin, 10*time.Second)
	waitForNoProcesses(t, stub, 5*time.Second)
	if calls := countNonEmptyLines(mustReadFile(t, sshLog)); calls == 0 {
		t.Fatalf("post-add end hook pushed without invoking SSH proxy")
	}
}

// TestT153SharedNoteCrossRepoAnchorsV2AndDreamPrune verifies through the real
// `memctl` binary:
//  1. Shared notes bound to `[project: agent-hub; project: ahub-assistant]` with
//     sibling roots recorded in local `projects.json` produce 0 `STALE_CODE_ANCHOR`
//     false positives in both `start` and `doctor --json`.
//  2. GitHub Actions tags like `Swatinem/rust-cache@v2` in backticks are never
//     flagged as stale code anchors, while genuinely missing anchors still are.
//  3. `memctl dream --prune` supports `--dry-run`, `--wrote-memory`,
//     `--empty-project`, `--older-than 7d`, `--json`, preserves consumed
//     tombstones and `projects.json`, leaves repo HEAD untouched, and rejects
//     bare `--prune` with `INVALID_ARGUMENT`.
func TestT153SharedNoteCrossRepoAnchorsV2AndDreamPrune(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, repo, env := a5LocalRepo(t, bin, root, "home")
	stateDir := filepath.Join(home, ".agent-memory")

	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o700); err != nil {
		t.Fatalf("mkdir notes: %v", err)
	}

	wsBase := filepath.Join(root, "repos")
	agentHub := filepath.Join(wsBase, "agent-hub")
	ahubAssistant := filepath.Join(wsBase, "ahub-assistant")
	if err := os.MkdirAll(filepath.Join(agentHub, "cmd", "ahub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ahubAssistant, "src", "gateway"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentHub, "cmd", "ahub", "main.go"), []byte("package main\n\nfunc RunHub() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ahubAssistant, "src", "gateway", "router.ts"), []byte("export function routeMsg() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldCommitDate := h3Day(-10) + "T00:00:00Z"
	oldCommitEnv := envWith(env, "GIT_AUTHOR_DATE="+oldCommitDate, "GIT_COMMITTER_DATE="+oldCommitDate)
	for _, dir := range []string{agentHub, ahubAssistant} {
		gitOutput(t, oldCommitEnv, dir, "init", "-q", "-b", "main")
		gitOutput(t, oldCommitEnv, dir, "add", ".")
		gitOutput(t, oldCommitEnv, dir, "commit", "-q", "-m", "init")
	}

	// Register both sibling roots in local projects.json.
	cache := corpus.OpenCache(stateDir, config.RepoID(repo))
	now := time.Now().UTC()
	cache.SaveProjectRoot(agentHub, now)
	cache.SaveProjectRoot(ahubAssistant, now)

	recent := h3Day(-2)
	a4WriteFile(t, bin, home, repo, env, "MEMORY.md", strings.Join([]string{
		"# Memory",
		"",
		"## Index",
		"- [[notes/agent-hub]] — ahub architecture and assistant [project: agent-hub; project: ahub-assistant]",
		"",
	}, "\n"))
	a4WriteFile(t, bin, home, repo, env, "notes/agent-hub.md", strings.Join([]string{
		"# Agent Hub",
		"",
		"- Hub entrypoint lives in main [source: agent://MacBookPro.local/antigravity/fb9061ef-4f60-4e5b-ac5c-cec50c25365f; added: " + recent + "; anchors: cmd/ahub/main.go#RunHub]",
		"- Assistant gateway router dispatches messages [source: agent://MacBookPro.local/antigravity/fb9061ef-4f60-4e5b-ac5c-cec50c25365f; added: " + recent + "; anchors: src/gateway/router.ts#routeMsg]",
		"- CI caches Cargo builds with `Swatinem/rust-cache@v2` and `actions/checkout@v4` [source: agent://MacBookPro.local/antigravity/fb9061ef-4f60-4e5b-ac5c-cec50c25365f; added: " + recent + "]",
		"",
	}, "\n"))

	// 1. `memctl start` in agent-hub: 0 false-positive [STALE_ANCHOR] and 0 STALE_CODE_ANCHOR.
	startPayload, _ := json.Marshal(map[string]string{
		"conversationId": "shared-note-1",
		"cwd":            agentHub,
	})
	startRes := runMemctlStdin(t, bin, home, env, string(startPayload), "start", "--agent", "antigravity", "--stdin")
	if startRes.code != 0 {
		t.Fatalf("start in agent-hub failed: code=%d stderr=%q", startRes.code, startRes.stderr)
	}
	if strings.Contains(startRes.stdout, "[STALE_ANCHOR:") || strings.Contains(startRes.stdout, "STALE_CODE_ANCHOR") {
		t.Fatalf("shared note or @v2 triggered false-positive stale anchor in start:\n%s", startRes.stdout)
	}
	for _, want := range []string{
		"Hub entrypoint lives in main",
		"Assistant gateway router dispatches messages",
		"Swatinem/rust-cache@v2",
	} {
		if !strings.Contains(startRes.stdout, want) {
			t.Fatalf("start output missing %q:\n%s", want, startRes.stdout)
		}
	}

	// 2. `memctl doctor --workspace <agentHub> --json`: 0 STALE_CODE_ANCHOR false positives.
	docRes := runMemctl(t, bin, home, env, "doctor", "--workspace", agentHub, "--json")
	if docRes.code != 0 {
		t.Fatalf("doctor --workspace failed: code=%d stderr=%q", docRes.code, docRes.stderr)
	}
	docReport := decodeDoctorReport(t, docRes.stdout)
	for _, iss := range docReport.Issues {
		if iss.Code == "STALE_CODE_ANCHOR" {
			t.Fatalf("doctor reported false-positive STALE_CODE_ANCHOR: %+v", iss)
		}
	}

	// 3. Falsifiability check: a genuinely missing anchor IS detected while
	// sibling anchors and `Swatinem/rust-cache@v2` remain clean.
	addMissing := runMemctl(t, bin, home, env, "add", "notes/agent-hub.md",
		"--fact", "Removed webhook handler",
		"--anchors", "src/deleted/webhook.ts#RemovedHandler",
		"--agent", "antigravity", "--sid", "shared-note-stale")
	if addMissing.code != 0 {
		t.Fatalf("add missing anchor failed: code=%d stderr=%q", addMissing.code, addMissing.stderr)
	}
	startStale := runMemctlStdin(t, bin, home, env, string(startPayload), "start", "--agent", "antigravity", "--stdin")
	if startStale.code != 0 {
		t.Fatalf("start (stale check) failed: code=%d stderr=%q", startStale.code, startStale.stderr)
	}
	if !strings.Contains(startStale.stdout, "[STALE_ANCHOR: src/deleted/webhook.ts#RemovedHandler]") {
		t.Fatalf("start missed genuinely missing anchor:\n%s", startStale.stdout)
	}
	if strings.Contains(startStale.stdout, "[STALE_ANCHOR: src/gateway/router.ts") ||
		strings.Contains(startStale.stdout, "[STALE_ANCHOR: Swatinem/rust-cache@v2") {
		t.Fatalf("start flagged sibling or @v2 anchor:\n%s", startStale.stdout)
	}
	docStale := runMemctl(t, bin, home, env, "doctor", "--workspace", agentHub, "--json")
	if docStale.code != 0 {
		t.Fatalf("doctor (stale check) failed: code=%d stderr=%q", docStale.code, docStale.stderr)
	}
	docStaleReport := decodeDoctorReport(t, docStale.stdout)
	staleCount := 0
	for _, iss := range docStaleReport.Issues {
		if iss.Code == "STALE_CODE_ANCHOR" {
			staleCount++
			if !strings.Contains(iss.Message, "src/deleted/webhook.ts#RemovedHandler") {
				t.Fatalf("unexpected STALE_CODE_ANCHOR issue: %+v", iss)
			}
		}
	}
	if staleCount != 1 {
		t.Fatalf("STALE_CODE_ANCHOR count = %d, want 1: %+v", staleCount, docStaleReport.Issues)
	}

	// 4. `memctl dream --prune` E2E: bare --prune -> INVALID_ARGUMENT,
	// --dry-run preview, real prune with --wrote-memory --empty-project --older-than 7d --json.
	oldTime := now.Add(-10 * 24 * time.Hour).Format(time.RFC3339)
	recentTime := now.Add(-1 * time.Hour).Format(time.RFC3339)
	hubKey := corpus.CwdKey(config.Canonical(agentHub))
	richTurn := []corpus.Turn{{User: "investigate gateway retry", Tools: []string{"run_command"}, Assistant: "fixed"}}
	seedDigest := func(sid, updatedAt, cwdBase, cwdKey string, wroteMem bool, consumedBy string) {
		t.Helper()
		if err := cache.Save(corpus.Digest{
			SchemaVersion:     corpus.SchemaVersion,
			Agent:             "antigravity",
			SessionID:         sid,
			SourceTag:         "agent://test-device/antigravity/" + sid,
			Date:              updatedAt[:10],
			UpdatedAt:         updatedAt,
			CwdBase:           cwdBase,
			CwdKey:            cwdKey,
			WroteMemoryInSess: wroteMem,
			ConsumedBy:        consumedBy,
			Turns:             richTurn,
		}); err != nil {
			t.Fatalf("seed digest %s: %v", sid, err)
		}
	}
	seedDigest("old-wrote", oldTime, "agent-hub", hubKey, true, "")
	seedDigest("old-empty", oldTime, "", "", false, "")
	seedDigest("old-unmined-keep", oldTime, "agent-hub", hubKey, false, "")
	seedDigest("recent-wrote-keep", recentTime, "agent-hub", hubKey, true, "")
	seedDigest("old-consumed-keep", oldTime, "agent-hub", hubKey, true, "dp-audit-1")

	// Bare `dream --prune` must be rejected with INVALID_ARGUMENT.
	barePrune := runMemctl(t, bin, home, env, "dream", "--prune")
	if barePrune.code != 1 || !strings.Contains(barePrune.stderr, "INVALID_ARGUMENT") {
		t.Fatalf("bare dream --prune: code=%d stderr=%q, want 1 INVALID_ARGUMENT", barePrune.code, barePrune.stderr)
	}

	headBefore := gitOutput(t, env, repo, "rev-parse", "HEAD")

	// Dry-run preview reports exact match set without deleting files.
	dryRes := runMemctl(t, bin, home, env, "dream", "--prune", "--wrote-memory", "--empty-project", "--older-than", "7d", "--dry-run", "--json")
	if dryRes.code != 0 {
		t.Fatalf("dream --prune --dry-run failed: code=%d stderr=%q", dryRes.code, dryRes.stderr)
	}
	var dryOut corpus.PruneResult
	if err := json.Unmarshal([]byte(dryRes.stdout), &dryOut); err != nil {
		t.Fatalf("decode dry-run json: %v\n%s", err, dryRes.stdout)
	}
	if !dryOut.DryRun || dryOut.Scanned != 5 || dryOut.Matched != 2 || dryOut.Removed != 0 {
		t.Fatalf("unexpected dry-run prune result: %+v", dryOut)
	}
	wantIDs := []string{"antigravity/old-empty", "antigravity/old-wrote"}
	if strings.Join(dryOut.RemovedIDs, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("dry-run removedIds = %v, want %v", dryOut.RemovedIDs, wantIDs)
	}
	if _, ok := cache.Load("antigravity", "old-wrote"); !ok {
		t.Fatal("dry-run unexpectedly deleted old-wrote")
	}

	// Execute real prune.
	pruneRes := runMemctl(t, bin, home, env, "dream", "--prune", "--wrote-memory", "--empty-project", "--older-than", "7d", "--json")
	if pruneRes.code != 0 {
		t.Fatalf("dream --prune failed: code=%d stderr=%q", pruneRes.code, pruneRes.stderr)
	}
	var pruneOut corpus.PruneResult
	if err := json.Unmarshal([]byte(pruneRes.stdout), &pruneOut); err != nil {
		t.Fatalf("decode prune json: %v\n%s", err, pruneRes.stdout)
	}
	if pruneOut.DryRun || pruneOut.Scanned != 5 || pruneOut.Matched != 2 || pruneOut.Removed != 2 {
		t.Fatalf("unexpected prune result: %+v", pruneOut)
	}
	if strings.Join(pruneOut.RemovedIDs, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("prune removedIds = %v, want %v", pruneOut.RemovedIDs, wantIDs)
	}

	if _, ok := cache.Load("antigravity", "old-wrote"); ok {
		t.Fatal("old-wrote was not pruned")
	}
	if _, ok := cache.Load("antigravity", "old-empty"); ok {
		t.Fatal("old-empty was not pruned")
	}
	for _, keepSID := range []string{"old-unmined-keep", "recent-wrote-keep", "old-consumed-keep"} {
		if _, ok := cache.Load("antigravity", keepSID); !ok {
			t.Fatalf("digest %s should have been preserved", keepSID)
		}
	}
	if gotRoot := corpus.LookupProjectRoot(cache, "ahub-assistant"); gotRoot == "" {
		t.Fatal("projects.json was lost after dream --prune")
	}
	if headAfter := gitOutput(t, env, repo, "rev-parse", "HEAD"); headAfter != headBefore {
		t.Fatalf("dream --prune mutated memory repo HEAD: %s -> %s", headBefore, headAfter)
	}
}

func decodeAgyInjectStep(t *testing.T, stdout string) string {
	t.Helper()
	var decoded struct {
		InjectSteps []struct {
			SystemMessage struct {
				SystemMessage string `json:"systemMessage"`
			} `json:"systemMessage"`
		} `json:"injectSteps"`
	}
	if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
		t.Fatalf("decode --agy stdout: %v\n%s", err, stdout)
	}
	if len(decoded.InjectSteps) != 1 {
		t.Fatalf("injectSteps len = %d, want 1:\n%s", len(decoded.InjectSteps), stdout)
	}
	return decoded.InjectSteps[0].SystemMessage.SystemMessage
}

func extractSectionBeforeTail(t *testing.T, body, header string) string {
	t.Helper()
	tailIdx := strings.Index(body, "[agent-memory] repo=")
	if tailIdx <= 0 {
		t.Fatalf("missing volatile tail:\n%s", body)
	}
	staticPrefix := body[:tailIdx]
	start := strings.Index(staticPrefix, header)
	if start < 0 {
		t.Fatalf("missing section %q:\n%s", header, staticPrefix)
	}
	return staticPrefix[start:]
}

func countBulletLines(section string) int {
	n := 0
	for _, line := range strings.Split(section, "\n") {
		if strings.HasPrefix(line, "- ") {
			n++
		}
	}
	return n
}

func countNonEmptyLines(text string) int {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

func waitForRemoteHead(t *testing.T, env []string, bareURL, wantHead string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if got := gitOutput(t, env, bareURL, "rev-parse", "main"); got == wantHead {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	got := gitOutput(t, env, bareURL, "rev-parse", "main")
	t.Fatalf("remote main = %s, want %s after %s", got, wantHead, timeout)
}
