// Package hookio implements the Agent Memory Hook protocol: bounded stdin
// JSON parsing, session identity resolution and the stdout envelope. It is
// pure protocol conversion and never touches the memory repository. See
// docs/04-ui-and-cli-specification.md sections 2 and 3.
package hookio

import (
	"encoding/json"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/gray0128/memctl/internal/memerr"
)

// MaxStdinBytes is the documented Hook stdin limit from
// docs/02-domain-models-and-contracts.md section 4.1.
const MaxStdinBytes = 1 << 20

// Documented identity defaults.
const (
	DefaultAgent  = "unknown"
	DefaultDevice = "unknown"
)

// SessionOrigin values recorded in the Session-Origin commit trailer when a
// session id is present.
const (
	SessionOriginHostFlag = "host-flag"
	SessionOriginEnv      = "env"
	SessionOriginModel    = "model"
)

// Hook event names used by the JSON envelope.
const (
	EventSessionStart     = "SessionStart"
	EventUserPromptSubmit = "UserPromptSubmit"
)

// sessionIDKeys are the payload keys consumed in priority order.
var sessionIDKeys = []string{"session_id", "sessionId", "sessionID", "conversationId"}

// transcriptKeys are the payload keys that carry the host's session log path,
// in priority order. They feed the local deterministic distillation of
// docs/12-session-corpus-dreaming.md section 2.2.
var transcriptKeys = []string{"transcript_path", "transcriptPath"}

// assistantKeys are the payload keys that carry the host's final assistant
// message for this turn.
var assistantKeys = []string{"last_assistant_message", "lastAssistantMessage"}

// cwdKeys are the payload keys that carry the host's working directory for this
// session.
var cwdKeys = []string{"cwd", "workingDirectory", "working_directory"}

// workspacePathKeys are the payload keys that carry multi-root workspace
// directory lists emitted by hosts such as Antigravity Desktop and Claude Code.
var workspacePathKeys = []string{
	"workspacePaths",
	"workspace_paths",
	"workspaceFolders",
	"workspace_roots",
	"additional_directories",
	"additionalDirectories",
}

// HookArgsCommon lineage fields emitted by hosts such as Antigravity Desktop.
var (
	parentConversationIDKeys = []string{"parentConversationId", "parent_conversation_id"}
	rootConversationIDKeys   = []string{"rootConversationId", "root_conversation_id"}
	agentNameKeys            = []string{"agentName", "agent_name"}
	trajectorySourceKeys     = []string{"trajectorySource", "trajectory_source"}
)

// EnvIncludeSubagents opts subagent and workflow sessions back into hook
// injection and corpus collection when set to 1/true/yes/on.
const EnvIncludeSubagents = "AGENT_MEMORY_INCLUDE_SUBAGENTS"

// Input is the session identity subset of a Hook payload.
type Input struct {
	// SID is the first non-empty session id found in the payload.
	SID string
	// TranscriptPath is the host's session log path, when the payload has one.
	TranscriptPath string
	// LastAssistantMessage is the host's final assistant text for this turn.
	LastAssistantMessage string
	// Cwd is the host's working directory for this session, when present.
	Cwd string
	// WorkspacePaths is the deduplicated, order-preserving list of workspace
	// directories merged from Cwd and any multi-root workspace array fields.
	WorkspacePaths []string
	// ParentConversationID is the caller conversation id for subagent sessions.
	ParentConversationID string
	// RootConversationID is the root conversation id for nested trajectories.
	RootConversationID string
	// AgentName identifies a named subagent or workflow worker (for example "self").
	AgentName string
	// TrajectorySource records the host trajectory source when present.
	TrajectorySource string
	// Present reports whether non-empty input was consumed.
	Present bool
}

// IsSubagentOrWorkflow reports whether the hook payload belongs to a child
// conversation, named agent, or nested workflow rather than a root session.
func (in Input) IsSubagentOrWorkflow() bool {
	if strings.TrimSpace(in.ParentConversationID) != "" || strings.TrimSpace(in.AgentName) != "" {
		return true
	}
	root := strings.TrimSpace(in.RootConversationID)
	sid := strings.TrimSpace(in.SID)
	return root != "" && sid != "" && root != sid
}

// IncludeSubagents reports whether AGENT_MEMORY_INCLUDE_SUBAGENTS explicitly
// enables hook injection and collection for subagent or workflow sessions.
func IncludeSubagents(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(getenv(EnvIncludeSubagents))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// ReadInput reads at most MaxStdinBytes from r and extracts the session id
// fields. Empty input yields a zero Input. Anything larger than the limit is
// rejected after the limit plus one byte instead of buffering without bound.
func ReadInput(r io.Reader) (Input, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxStdinBytes+1))
	if err != nil {
		return Input{}, memerr.Wrap(memerr.IOFailed, err, "cannot read the hook payload from stdin")
	}
	if int64(len(data)) > MaxStdinBytes {
		return Input{}, memerr.New(memerr.LimitExceeded,
			"the hook payload exceeds the %d byte stdin limit", MaxStdinBytes)
	}
	if strings.TrimSpace(string(data)) == "" {
		return Input{}, nil
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return Input{}, memerr.Wrap(memerr.InvalidArgument, err, "the hook payload is not a JSON object")
	}

	in := Input{Present: true}
	if value, err := firstStringField(fields, transcriptKeys); err != nil {
		return Input{}, err
	} else {
		in.TranscriptPath = value
	}
	if value, err := firstStringField(fields, assistantKeys); err != nil {
		return Input{}, err
	} else {
		in.LastAssistantMessage = value
	}
	if value, err := firstStringField(fields, cwdKeys); err != nil {
		return Input{}, err
	} else {
		in.Cwd = value
	}
	in.WorkspacePaths = extractWorkspacePaths(in.Cwd, fields)
	if value, err := firstStringField(fields, parentConversationIDKeys); err != nil {
		return Input{}, err
	} else {
		in.ParentConversationID = value
	}
	if value, err := firstStringField(fields, rootConversationIDKeys); err != nil {
		return Input{}, err
	} else {
		in.RootConversationID = value
	}
	if value, err := firstStringField(fields, agentNameKeys); err != nil {
		return Input{}, err
	} else {
		in.AgentName = value
	}
	if value, err := firstStringField(fields, trajectorySourceKeys); err != nil {
		return Input{}, err
	} else {
		in.TrajectorySource = value
	}
	for _, key := range sessionIDKeys {
		raw, ok := fields[key]
		if !ok || string(raw) == "null" {
			continue
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return Input{}, memerr.New(memerr.InvalidArgument, "hook field %s must be a string", key)
		}
		if value == "" {
			// An empty value is skipped; the next spelling may still carry it.
			continue
		}
		in.SID = value
		break
	}
	return in, nil
}

// firstStringField returns the first non-empty string among the given keys. A
// key of another type is a protocol error, matching the session id rule.
func firstStringField(fields map[string]json.RawMessage, keys []string) (string, error) {
	for _, key := range keys {
		raw, ok := fields[key]
		if !ok || string(raw) == "null" {
			continue
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", memerr.New(memerr.InvalidArgument, "hook field %s must be a string", key)
		}
		if value != "" {
			return value, nil
		}
	}
	return "", nil
}

// extractWorkspacePaths merges Cwd (if non-empty) with any workspace root
// arrays from workspacePathKeys, normalizing file:// URIs, trimming whitespace,
// and deduplicating while preserving order. Unexpected field or element shapes
// are silently ignored so hook parsing never fails on host schema drift.
func extractWorkspacePaths(cwd string, fields map[string]json.RawMessage) []string {
	var paths []string
	seen := make(map[string]bool)
	add := func(raw string) {
		norm := normalizeWorkspacePath(raw)
		if norm == "" {
			return
		}
		key := dedupWorkspaceKey(norm)
		if seen[key] {
			return
		}
		seen[key] = true
		paths = append(paths, norm)
	}

	add(cwd)
	for _, key := range workspacePathKeys {
		raw, ok := fields[key]
		if !ok || string(raw) == "null" {
			continue
		}
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			continue
		}
		for _, item := range items {
			if p := extractWorkspaceItem(item); p != "" {
				add(p)
			}
		}
	}
	return paths
}

func extractWorkspaceItem(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	if pathRaw, ok := obj["path"]; ok {
		var p string
		if err := json.Unmarshal(pathRaw, &p); err == nil && strings.TrimSpace(p) != "" {
			return p
		}
	}
	if uriRaw, ok := obj["uri"]; ok {
		var u string
		if err := json.Unmarshal(uriRaw, &u); err == nil && strings.TrimSpace(u) != "" {
			return u
		}
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(uriRaw, &nested); err == nil {
			for _, k := range []string{"fsPath", "path"} {
				if vRaw, ok := nested[k]; ok {
					var v string
					if err := json.Unmarshal(vRaw, &v); err == nil && strings.TrimSpace(v) != "" {
						return v
					}
				}
			}
		}
	}
	return ""
}

func normalizeWorkspacePath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if !strings.HasPrefix(strings.ToLower(s), "file://") {
			return ""
		}
		parsed, err := url.Parse(s)
		if err != nil {
			return ""
		}
		if parsed.Host != "" && !strings.EqualFold(parsed.Host, "localhost") {
			return ""
		}
		p := strings.TrimSpace(parsed.Path)
		if len(p) >= 3 && p[0] == '/' && isASCIIAlpha(p[1]) && p[2] == ':' {
			p = p[1:]
		}
		return p
	}
	return s
}

func dedupWorkspaceKey(p string) string {
	if p == "/" || p == `\` {
		return p
	}
	if len(p) == 3 && isASCIIAlpha(p[0]) && p[1] == ':' && (p[2] == '/' || p[2] == '\\') {
		return p
	}
	return strings.TrimRight(p, `/\`)
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// ResolveSID returns the first non-empty session id among the explicit flag,
// AGENT_MEMORY_SID, DSH_HOOK_SESSION_ID, DSH_SESSION_ID, PI_SESSION_ID,
// DELTA_CURRENT_THREAD_ID, ANTIGRAVITY_CONVERSATION_ID and the payload. An
// empty result means no stable session identity is available, so callers must
// not deduplicate across processes or fabricate a source.
//
// PI_SESSION_ID is the session id pi and OMP inject into every command the
// agent runs in their bash tool, so a manual `memctl write` in a host session
// records the same session the extension uses. The extension itself passes
// ctx.sessionManager.getSessionId() explicitly, which wins over this fallback.
//
// DELTA_CURRENT_THREAD_ID is the thread Delta injects into every command the
// agent runs in a Delta terminal. Delta has no lifecycle hook, so this variable
// is the only session identity available there; it sits with the other host
// variables, ahead of the payload. See docs/13-delta-integration.md section 4.
func ResolveSID(explicit string, getenv func(string) string, in Input) string {
	sid, _ := ResolveSIDWithOrigin(explicit, getenv, in)
	return sid
}

// ResolveSIDWithOrigin resolves the session id using the same priority order as
// ResolveSID and also returns the Session-Origin trailer value ("host-flag" for
// explicit CLI/server flags, "env" for environment variables or hook payload,
// or "" when no session id is present).
func ResolveSIDWithOrigin(explicit string, getenv func(string) string, in Input) (string, string) {
	if explicit != "" {
		return explicit, SessionOriginHostFlag
	}
	for _, candidate := range []string{
		getenv("AGENT_MEMORY_SID"),
		getenv("DSH_HOOK_SESSION_ID"),
		getenv("DSH_SESSION_ID"),
		getenv("PI_SESSION_ID"),
		getenv("DELTA_CURRENT_THREAD_ID"),
		getenv("ANTIGRAVITY_CONVERSATION_ID"),
		in.SID,
	} {
		if candidate != "" {
			return candidate, SessionOriginEnv
		}
	}
	return "", ""
}

// ResolveAgent returns --agent, then AGENT_MEMORY_AGENT, then the documented
// unknown default. The raw value is preserved; callers escape it per output.
func ResolveAgent(explicit string, getenv func(string) string) string {
	if explicit != "" {
		return explicit
	}
	if value := getenv("AGENT_MEMORY_AGENT"); value != "" {
		return value
	}
	return DefaultAgent
}

// NormalizeSID unwraps a full agent://<device>/<agent>/<sid> source tag back
// into its decoded <sid> segment when the embedded agent matches expectedAgent
// (or when expectedAgent is empty or DefaultAgent). Malformed tags, escape
// errors, or mismatched agents are returned trimmed and unchanged so callers
// never lose or misattribute the supplied value.
func NormalizeSID(rawSID, expectedAgent string) string {
	trimmed := strings.TrimSpace(rawSID)
	if !strings.HasPrefix(trimmed, "agent://") {
		return trimmed
	}
	rest := strings.TrimPrefix(trimmed, "agent://")
	parts := strings.Split(rest, "/")
	if len(parts) != 3 || parts[1] == "" || parts[2] == "" {
		return trimmed
	}
	decodedAgent, err := url.PathUnescape(parts[1])
	if err != nil {
		return trimmed
	}
	decodedSID, err := url.PathUnescape(parts[2])
	if err != nil || decodedSID == "" {
		return trimmed
	}
	if expectedAgent == "" || expectedAgent == DefaultAgent || strings.EqualFold(decodedAgent, expectedAgent) {
		return decodedSID
	}
	return trimmed
}

// HasControlChar reports whether s contains an ASCII control character
// (0x00-0x1f or 0x7f), including CR and LF.
func HasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// ResolveDevice returns AGENT_MEMORY_DEVICE, then the OS hostname, then the
// documented unknown default. A failed hostname probe is not fatal.
func ResolveDevice(getenv func(string) string) string {
	if value := getenv("AGENT_MEMORY_DEVICE"); value != "" {
		return value
	}
	if hostname, err := os.Hostname(); err == nil && hostname != "" {
		return hostname
	}
	return DefaultDevice
}

// Tag renders the canonical agent://<device>/<agent>/<sid> source URI with
// each segment percent-escaped so different tuples cannot collide.
func Tag(device, agent, sid string) string {
	return "agent://" + url.PathEscape(device) + "/" + url.PathEscape(agent) + "/" + url.PathEscape(sid)
}

// Encode writes the hookSpecificOutput envelope used by `start --json` and
// `context --json`. stdout receives exactly one JSON object.
func Encode(w io.Writer, eventName, additionalContext string) error {
	payload := struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}{}
	payload.HookSpecificOutput.HookEventName = eventName
	payload.HookSpecificOutput.AdditionalContext = additionalContext

	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return memerr.Wrap(memerr.IOFailed, err, "cannot write the hook output envelope")
	}
	return nil
}

// EncodeInjectSteps writes the Antigravity SessionStart envelope. Antigravity
// expects a JSON object on stdout and only consumes system messages from
// injectSteps; `start --agy` uses this shape instead of hookSpecificOutput.
func EncodeInjectSteps(w io.Writer, additionalContext string) error {
	type systemMessage struct {
		SystemMessage string `json:"systemMessage"`
	}
	type injectStep struct {
		SystemMessage systemMessage `json:"systemMessage"`
	}
	payload := struct {
		InjectSteps []injectStep `json:"injectSteps"`
	}{
		InjectSteps: []injectStep{{SystemMessage: systemMessage{SystemMessage: additionalContext}}},
	}

	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return memerr.Wrap(memerr.IOFailed, err, "cannot write the Antigravity hook output envelope")
	}
	return nil
}

// EncodeEmptyInjectSteps writes an empty Antigravity SessionStart envelope.
func EncodeEmptyInjectSteps(w io.Writer) error {
	if _, err := io.WriteString(w, "{\"injectSteps\":[]}\n"); err != nil {
		return memerr.Wrap(memerr.IOFailed, err, "cannot write the empty Antigravity hook output envelope")
	}
	return nil
}

// EncodeStopDecision writes the Antigravity Stop hook acknowledgment envelope.
func EncodeStopDecision(w io.Writer) error {
	if _, err := io.WriteString(w, "{\"decision\":\"\"}\n"); err != nil {
		return memerr.Wrap(memerr.IOFailed, err, "cannot write the Antigravity stop hook output envelope")
	}
	return nil
}
