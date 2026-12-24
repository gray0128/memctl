package hookio

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gray0128/memctl/internal/memerr"
)

func TestReadInputSessionIDPriority(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		want   string
		absent bool
	}{
		{name: "empty input", input: "", absent: true},
		{name: "blank input", input: "  \n", absent: true},
		{name: "session_id", input: `{"session_id":"a"}`, want: "a"},
		{name: "sessionId", input: `{"sessionId":"b"}`, want: "b"},
		{name: "sessionID", input: `{"sessionID":"c"}`, want: "c"},
		{name: "conversationId", input: `{"conversationId":"d"}`, want: "d"},
		{name: "session_id wins over sessionId", input: `{"session_id":"a","sessionId":"b"}`, want: "a"},
		{name: "empty session_id falls through", input: `{"session_id":"","sessionId":"b"}`, want: "b"},
		{name: "null falls through", input: `{"session_id":null,"sessionId":"b"}`, want: "b"},
		{name: "unknown fields ignored", input: `{"prompt":"secret","session_id":"a"}`, want: "a"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in, err := ReadInput(strings.NewReader(tc.input))
			if err != nil {
				t.Fatalf("ReadInput(%q) error: %v", tc.input, err)
			}
			if tc.absent {
				if in.Present || in.SID != "" {
					t.Fatalf("ReadInput(%q) = %+v, want zero", tc.input, in)
				}
				return
			}
			if in.SID != tc.want {
				t.Fatalf("ReadInput(%q).SID = %q, want %q", tc.input, in.SID, tc.want)
			}
		})
	}
}

func TestReadInputErrors(t *testing.T) {
	tests := []struct {
		name string
		data string
		code memerr.Code
	}{
		{name: "not json", data: "not json", code: memerr.InvalidArgument},
		{name: "json array", data: `["a"]`, code: memerr.InvalidArgument},
		{name: "non-string session_id", data: `{"session_id":123}`, code: memerr.InvalidArgument},
		{name: "object session_id", data: `{"session_id":{"a":1}}`, code: memerr.InvalidArgument},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadInput(strings.NewReader(tc.data))
			contractErr, ok := memerr.As(err)
			if !ok || contractErr.Code != tc.code {
				t.Fatalf("ReadInput(%q) error = %v, want code %s", tc.data, err, tc.code)
			}
		})
	}
}

func TestReadInputLimit(t *testing.T) {
	payload := `{"session_id":"` + strings.Repeat("a", MaxStdinBytes) + `"}`
	_, err := ReadInput(strings.NewReader(payload))
	contractErr, ok := memerr.As(err)
	if !ok || contractErr.Code != memerr.LimitExceeded {
		t.Fatalf("oversized input error = %v, want LIMIT_EXCEEDED", err)
	}
}

func TestResolveSIDPriority(t *testing.T) {
	getenv := func(key string) string {
		switch key {
		case "AGENT_MEMORY_SID":
			return "env-session"
		case "DSH_HOOK_SESSION_ID":
			return "dsh-session"
		default:
			return ""
		}
	}

	if got := ResolveSID("flag", getenv, Input{SID: "payload"}); got != "flag" {
		t.Fatalf("explicit SID did not win: %q", got)
	}
	if got := ResolveSID("", getenv, Input{SID: "payload"}); got != "env-session" {
		t.Fatalf("environment SID did not beat payload: %q", got)
	}
	if got := ResolveSID("", func(string) string { return "" }, Input{SID: "payload"}); got != "payload" {
		t.Fatalf("payload SID was not used: %q", got)
	}
	shell := func(key string) string {
		if key == "DSH_SESSION_ID" {
			return "session-shell"
		}
		return ""
	}
	if got := ResolveSID("", shell, Input{}); got != "session-shell" {
		t.Fatalf("DSH session environment was not used: %q", got)
	}

	// Delta injects its thread id into every command the agent runs and has no
	// lifecycle hook, so this variable is its only session identity. It must
	// lose to the DSH and pi variables and win over the payload, like the
	// others.
	delta := func(key string) string {
		if key == "DELTA_CURRENT_THREAD_ID" {
			return "delta-thread"
		}
		return ""
	}
	if got := ResolveSID("", delta, Input{}); got != "delta-thread" {
		t.Fatalf("Delta thread environment was not used: %q", got)
	}
	if got := ResolveSID("", delta, Input{SID: "payload"}); got != "delta-thread" {
		t.Fatalf("Delta thread environment did not beat the payload: %q", got)
	}
	if got := ResolveSID("", func(key string) string {
		if key == "DSH_HOOK_SESSION_ID" {
			return "dsh-session"
		}
		if key == "DELTA_CURRENT_THREAD_ID" {
			return "delta-thread"
		}
		return ""
	}, Input{}); got != "dsh-session" {
		t.Fatalf("Delta thread environment beat the DSH variable: %q", got)
	}

	// pi and OMP inject PI_SESSION_ID into the bash tool, so a manual
	// `memctl write` inside a host session joins the session the extension
	// already tagged.
	pi := func(key string) string {
		if key == "PI_SESSION_ID" {
			return "pi-session"
		}
		return ""
	}
	if got := ResolveSID("", pi, Input{SID: "payload"}); got != "pi-session" {
		t.Fatalf("pi session environment did not beat the payload: %q", got)
	}
	if got := ResolveSID("", func(key string) string {
		if key == "DSH_SESSION_ID" {
			return "dsh-session"
		}
		if key == "PI_SESSION_ID" {
			return "pi-session"
		}
		return ""
	}, Input{}); got != "dsh-session" {
		t.Fatalf("pi session environment beat the DSH variable: %q", got)
	}
	if got := ResolveSID("", func(key string) string {
		if key == "PI_SESSION_ID" {
			return "pi-session"
		}
		if key == "DELTA_CURRENT_THREAD_ID" {
			return "delta-thread"
		}
		return ""
	}, Input{}); got != "pi-session" {
		t.Fatalf("Delta thread environment beat the pi variable: %q", got)
	}

	if got := ResolveSID("", func(string) string { return "" }, Input{}); got != "" {
		t.Fatalf("empty identity resolved to %q, want empty", got)
	}

	if sid, origin := ResolveSIDWithOrigin("flag", getenv, Input{SID: "payload"}); sid != "flag" || origin != SessionOriginHostFlag {
		t.Fatalf("ResolveSIDWithOrigin(flag) = (%q, %q), want (flag, %q)", sid, origin, SessionOriginHostFlag)
	}
	if sid, origin := ResolveSIDWithOrigin("", getenv, Input{SID: "payload"}); sid != "env-session" || origin != SessionOriginEnv {
		t.Fatalf("ResolveSIDWithOrigin(env) = (%q, %q), want (env-session, %q)", sid, origin, SessionOriginEnv)
	}
	if sid, origin := ResolveSIDWithOrigin("", func(string) string { return "" }, Input{}); sid != "" || origin != "" {
		t.Fatalf("ResolveSIDWithOrigin(empty) = (%q, %q), want empty", sid, origin)
	}
}

func TestResolveAgentAndDevice(t *testing.T) {
	getenv := func(key string) string {
		switch key {
		case "AGENT_MEMORY_AGENT":
			return "from-env"
		case "AGENT_MEMORY_DEVICE":
			return "device-env"
		default:
			return ""
		}
	}
	if got := ResolveAgent("flag", getenv); got != "flag" {
		t.Fatalf("explicit agent did not win: %q", got)
	}
	if got := ResolveAgent("", getenv); got != "from-env" {
		t.Fatalf("environment agent not used: %q", got)
	}
	if got := ResolveAgent("", func(string) string { return "" }); got != DefaultAgent {
		t.Fatalf("missing agent = %q, want %q", got, DefaultAgent)
	}
	if got := ResolveDevice(getenv); got != "device-env" {
		t.Fatalf("device = %q, want device-env", got)
	}
}

func TestTagEscapesSegments(t *testing.T) {
	got := Tag("dev ice", "a/b", "s:1")
	want := "agent://dev%20ice/a%2Fb/s:1"
	if got != want {
		t.Fatalf("Tag = %q, want %q", got, want)
	}
}

func TestEncodeInjectSteps(t *testing.T) {
	var buf bytes.Buffer
	if err := EncodeInjectSteps(&buf, "hello \"world\""); err != nil {
		t.Fatalf("EncodeInjectSteps: %v", err)
	}
	var decoded struct {
		InjectSteps []struct {
			SystemMessage struct {
				SystemMessage string `json:"systemMessage"`
			} `json:"systemMessage"`
		} `json:"injectSteps"`
	}
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("decode injectSteps: %v", err)
	}
	if len(decoded.InjectSteps) != 1 || decoded.InjectSteps[0].SystemMessage.SystemMessage != "hello \"world\"" {
		t.Fatalf("unexpected injectSteps payload: %s", buf.String())
	}
}

func TestEncodeEnvelope(t *testing.T) {
	var buf bytes.Buffer
	if err := Encode(&buf, EventSessionStart, "hello \"world\""); err != nil {
		t.Fatalf("Encode: %v", err)
	}
	var decoded struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if decoded.HookSpecificOutput.HookEventName != EventSessionStart {
		t.Fatalf("event name = %q", decoded.HookSpecificOutput.HookEventName)
	}
	if decoded.HookSpecificOutput.AdditionalContext != "hello \"world\"" {
		t.Fatalf("context = %q", decoded.HookSpecificOutput.AdditionalContext)
	}
	if strings.Contains(buf.String(), `\u003c`) {
		t.Fatalf("envelope escaped HTML: %q", buf.String())
	}
}

func TestReadInputLineageAndSubagentIsolation(t *testing.T) {
	camel, err := ReadInput(strings.NewReader(`{
		"conversationId":"child-1",
		"parentConversationId":"parent-1",
		"rootConversationId":"root-1",
		"agentName":"self",
		"trajectorySource":"workflow"
	}`))
	if err != nil {
		t.Fatalf("ReadInput camelCase: %v", err)
	}
	if camel.ParentConversationID != "parent-1" || camel.RootConversationID != "root-1" || camel.AgentName != "self" || camel.TrajectorySource != "workflow" {
		t.Fatalf("unexpected camelCase lineage: %+v", camel)
	}
	if !camel.IsSubagentOrWorkflow() {
		t.Fatal("expected camelCase subagent payload to be detected")
	}

	snake, err := ReadInput(strings.NewReader(`{
		"conversationId":"child-2",
		"parent_conversation_id":"parent-2",
		"root_conversation_id":"root-2",
		"agent_name":"research",
		"trajectory_source":"subagent"
	}`))
	if err != nil {
		t.Fatalf("ReadInput snake_case: %v", err)
	}
	if snake.ParentConversationID != "parent-2" || snake.RootConversationID != "root-2" || snake.AgentName != "research" || snake.TrajectorySource != "subagent" {
		t.Fatalf("unexpected snake_case lineage: %+v", snake)
	}
	if !snake.IsSubagentOrWorkflow() {
		t.Fatal("expected snake_case subagent payload to be detected")
	}

	root := Input{SID: "main-1", RootConversationID: "main-1"}
	if root.IsSubagentOrWorkflow() {
		t.Fatal("root conversation with root==sid must not be flagged as subagent")
	}
	emptyRoot := Input{SID: "main-1"}
	if emptyRoot.IsSubagentOrWorkflow() {
		t.Fatal("conversation with empty lineage fields must not be flagged as subagent")
	}
	nested := Input{SID: "child-3", RootConversationID: "main-1"}
	if !nested.IsSubagentOrWorkflow() {
		t.Fatal("conversation with root!=sid must be flagged as subagent")
	}

	for _, on := range []string{"1", "true", "TRUE", " yes ", "On"} {
		if !IncludeSubagents(func(string) string { return on }) {
			t.Fatalf("IncludeSubagents(%q) = false, want true", on)
		}
	}
	for _, off := range []string{"", "0", "false", "no", "off", "maybe"} {
		if IncludeSubagents(func(string) string { return off }) {
			t.Fatalf("IncludeSubagents(%q) = true, want false", off)
		}
	}
}

func TestResolveSIDAntigravityEnvPrecedence(t *testing.T) {
	agyEnv := func(key string) string {
		if key == "ANTIGRAVITY_CONVERSATION_ID" {
			return "agy-env-sid"
		}
		return ""
	}
	if sid, origin := ResolveSIDWithOrigin("", agyEnv, Input{SID: "payload"}); sid != "agy-env-sid" || origin != SessionOriginEnv {
		t.Fatalf("ResolveSIDWithOrigin(ANTIGRAVITY_CONVERSATION_ID) = (%q, %q), want (agy-env-sid, %q)", sid, origin, SessionOriginEnv)
	}
	both := func(key string) string {
		switch key {
		case "DELTA_CURRENT_THREAD_ID":
			return "delta-sid"
		case "ANTIGRAVITY_CONVERSATION_ID":
			return "agy-env-sid"
		default:
			return ""
		}
	}
	if got := ResolveSID("", both, Input{SID: "payload"}); got != "delta-sid" {
		t.Fatalf("DELTA_CURRENT_THREAD_ID must beat ANTIGRAVITY_CONVERSATION_ID, got %q", got)
	}
}

func TestEncodeEmptyInjectStepsAndStopDecision(t *testing.T) {
	var empty bytes.Buffer
	if err := EncodeEmptyInjectSteps(&empty); err != nil {
		t.Fatalf("EncodeEmptyInjectSteps: %v", err)
	}
	if empty.String() != "{\"injectSteps\":[]}\n" {
		t.Fatalf("EncodeEmptyInjectSteps = %q", empty.String())
	}
	var stop bytes.Buffer
	if err := EncodeStopDecision(&stop); err != nil {
		t.Fatalf("EncodeStopDecision: %v", err)
	}
	if stop.String() != "{\"decision\":\"\"}\n" {
		t.Fatalf("EncodeStopDecision = %q", stop.String())
	}
}

func TestNormalizeSID(t *testing.T) {
	tests := []struct {
		name          string
		raw           string
		expectedAgent string
		want          string
	}{
		{
			name:          "matching agent unwraps plain uuid",
			raw:           "agent://MacMini.local/antigravity/c6048251-uuid",
			expectedAgent: "antigravity",
			want:          "c6048251-uuid",
		},
		{
			name:          "matching agent case-insensitive with percent-escaped chars",
			raw:           "  agent://MacMini.local/Anti%20Gravity/c6048251%20uuid%2Fv1  ",
			expectedAgent: "anti gravity",
			want:          "c6048251 uuid/v1",
		},
		{
			name:          "empty expected agent unwraps",
			raw:           "agent://MacMini.local/antigravity/c6048251-uuid",
			expectedAgent: "",
			want:          "c6048251-uuid",
		},
		{
			name:          "default unknown expected agent unwraps",
			raw:           "agent://MacMini.local/antigravity/c6048251-uuid",
			expectedAgent: DefaultAgent,
			want:          "c6048251-uuid",
		},
		{
			name:          "mismatched agent is not unwrapped",
			raw:           "agent://dev/codex/123",
			expectedAgent: "antigravity",
			want:          "agent://dev/codex/123",
		},
		{
			name:          "non-uri trimmed unchanged",
			raw:           "  plain-sid  ",
			expectedAgent: "antigravity",
			want:          "plain-sid",
		},
		{
			name:          "wrong segment count unchanged",
			raw:           "agent://dev/antigravity/a/b",
			expectedAgent: "antigravity",
			want:          "agent://dev/antigravity/a/b",
		},
		{
			name:          "empty agent segment unchanged",
			raw:           "agent://dev//123",
			expectedAgent: "antigravity",
			want:          "agent://dev//123",
		},
		{
			name:          "empty sid segment unchanged",
			raw:           "agent://dev/antigravity/",
			expectedAgent: "antigravity",
			want:          "agent://dev/antigravity/",
		},
		{
			name:          "invalid percent escape unchanged",
			raw:           "agent://dev/antigravity/bad%ZZ",
			expectedAgent: "antigravity",
			want:          "agent://dev/antigravity/bad%ZZ",
		},
		{
			name:          "percent-encoded newline unwraps so boundary control-char check rejects it",
			raw:           "agent://dev/antigravity/abc%0AAgent:evil",
			expectedAgent: "antigravity",
			want:          "abc\nAgent:evil",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeSID(tc.raw, tc.expectedAgent); got != tc.want {
				t.Fatalf("NormalizeSID(%q, %q) = %q, want %q", tc.raw, tc.expectedAgent, got, tc.want)
			}
		})
	}
}

func TestHasControlChar(t *testing.T) {
	for _, s := range []string{"abc\n123", "abc\r123", "abc\x00123", "abc\x7f123"} {
		if !HasControlChar(s) {
			t.Fatalf("HasControlChar(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "plain-sid", "c6048251 uuid/v1"} {
		if HasControlChar(s) {
			t.Fatalf("HasControlChar(%q) = true, want false", s)
		}
	}
}
