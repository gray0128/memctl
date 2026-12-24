package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestT042AntigravityHookProtocol covers the host-specific fixes for
// Antigravity: camelCase conversationId is a stable session id, `start --agy`
// emits injectSteps, `sync --agy` emits {"decision":""}, and non-root
// subagent/workflow sessions are skipped unless AGENT_MEMORY_INCLUDE_SUBAGENTS=1.
func TestT042AntigravityHookProtocol(t *testing.T) {
	bin := buildMemctlBinary(t)
	root := t.TempDir()
	home, _, env := a5LocalRepo(t, bin, root, "home")
	payload := `{"conversationId":"agy-session"}`

	start := runMemctlStdin(t, bin, home, env, payload, "start", "--agent", "antigravity", "--agy", "--stdin")
	if start.code != 0 {
		t.Fatalf("start --agy: code=%d stderr=%q", start.code, start.stderr)
	}
	var decoded struct {
		InjectSteps []struct {
			SystemMessage struct {
				SystemMessage string `json:"systemMessage"`
			} `json:"systemMessage"`
		} `json:"injectSteps"`
	}
	if err := json.Unmarshal([]byte(start.stdout), &decoded); err != nil {
		t.Fatalf("start --agy stdout is not the injectSteps envelope: %v\n%s", err, start.stdout)
	}
	if len(decoded.InjectSteps) != 1 {
		t.Fatalf("injectSteps length = %d, want 1:\n%s", len(decoded.InjectSteps), start.stdout)
	}
	context := decoded.InjectSteps[0].SystemMessage.SystemMessage
	if !strings.Contains(context, "source tag: agent://test-device/antigravity/agy-session") {
		t.Fatalf("conversationId was not used as the session id:\n%s", context)
	}

	sync := runMemctlStdin(t, bin, home, env, payload, "sync", "--agent", "antigravity", "--agy", "--stdin")
	if sync.code != 0 {
		t.Fatalf("sync --agy: code=%d stderr=%q", sync.code, sync.stderr)
	}
	if strings.TrimSpace(sync.stdout) != `{"decision":""}` {
		t.Fatalf("sync --agy stdout = %q, want {\"decision\":\"\"}", sync.stdout)
	}

	// Subagent and workflow `self` sessions skip session/corpus writes by default.
	subRoot := t.TempDir()
	subHome, _, subEnv := a5LocalRepo(t, bin, subRoot, "subhome")
	stateDir := filepath.Join(subHome, ".agent-memory")
	transcript := filepath.Join(subRoot, "sub-transcript.jsonl")
	if err := os.WriteFile(transcript, []byte(
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-24T01:00:00Z","content":"<USER_REQUEST>subagent task</USER_REQUEST>"}`+"\n"+
			`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-24T01:00:01Z","content":"done"}`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		payload string
	}{
		{
			name:    "subagent",
			payload: `{"conversationId":"sub-1","parentConversationId":"root-1","transcript_path":"` + transcript + `"}`,
		},
		{
			name:    "workflow-self",
			payload: `{"conversationId":"wf-1","agentName":"self","transcript_path":"` + transcript + `"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := runMemctlStdin(t, bin, subHome, subEnv, tc.payload, "start", "--agent", "antigravity", "--agy", "--stdin")
			if s.code != 0 || strings.TrimSpace(s.stdout) != `{"injectSteps":[]}` {
				t.Fatalf("start --agy %s: code=%d stdout=%q stderr=%q", tc.name, s.code, s.stdout, s.stderr)
			}
			y := runMemctlStdin(t, bin, subHome, subEnv, tc.payload, "sync", "--agent", "antigravity", "--agy", "--stdin")
			if y.code != 0 || strings.TrimSpace(y.stdout) != `{"decision":""}` {
				t.Fatalf("sync --agy %s: code=%d stdout=%q stderr=%q", tc.name, y.code, y.stdout, y.stderr)
			}
		})
	}
	for _, cacheSub := range []string{"cache/sessions", "cache/corpus"} {
		matches, _ := filepath.Glob(filepath.Join(stateDir, "repos", "*", cacheSub, "*"))
		if len(matches) != 0 {
			t.Fatalf("expected no %s writes for skipped subagent/workflow sessions, found %v", cacheSub, matches)
		}
	}

	// Explicit opt-in re-enables injection for subagent sessions.
	optInEnv := append(append([]string(nil), subEnv...), "AGENT_MEMORY_INCLUDE_SUBAGENTS=1")
	optIn := runMemctlStdin(t, bin, subHome, optInEnv, `{"conversationId":"sub-optin","parentConversationId":"root-1"}`, "start", "--agent", "antigravity", "--agy", "--stdin")
	if optIn.code != 0 {
		t.Fatalf("opt-in start --agy: code=%d stderr=%q", optIn.code, optIn.stderr)
	}
	var optInDecoded struct {
		InjectSteps []struct {
			SystemMessage struct {
				SystemMessage string `json:"systemMessage"`
			} `json:"systemMessage"`
		} `json:"injectSteps"`
	}
	if err := json.Unmarshal([]byte(optIn.stdout), &optInDecoded); err != nil {
		t.Fatalf("opt-in start --agy decode: %v\n%s", err, optIn.stdout)
	}
	if len(optInDecoded.InjectSteps) != 1 || !strings.Contains(optInDecoded.InjectSteps[0].SystemMessage.SystemMessage, "antigravity/sub-optin") {
		t.Fatalf("expected non-empty injectSteps with opt-in, got:\n%s", optIn.stdout)
	}
}
