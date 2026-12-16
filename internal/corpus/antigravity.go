package corpus

import (
	"encoding/json"
	"io"
	"regexp"
	"strings"
)

// This file reads the Antigravity transcript of
// docs/12-session-corpus-dreaming.md section 2.2.1:
// $HOME/.gemini/antigravity/brain/<sid>/.system_generated/logs/transcript.jsonl.
// Each line is one event; `USER_INPUT` records carry the person's request and
// `PLANNER_RESPONSE` records carry the model's text plus its tool calls. Every
// other record type holds tool output, system notices or checkpoints, which the
// digest never keeps.

// Antigravity wraps the person's words in a request element and appends host
// metadata elements to the same record. Only the request body is user speech;
// the metadata is machine bookkeeping.
var (
	antigravityRequest  = regexp.MustCompile(`(?s)<USER_REQUEST>(.*?)</USER_REQUEST>`)
	antigravityMetadata = regexp.MustCompile(`(?s)<ADDITIONAL_METADATA>.*?</ADDITIONAL_METADATA>`)
	antigravitySettings = regexp.MustCompile(`(?s)<USER_SETTINGS_CHANGE>.*?</USER_SETTINGS_CHANGE>`)
)

// antigravitySniffLines bounds how far the backfill reads to find the session's
// working directory. The directory is not in a metadata line, so a sweep stops
// after this many records rather than decoding a whole unrelated session.
const antigravitySniffLines = 400

// parseAntigravity reads one Antigravity transcript. The session id is the
// brain directory name, which the caller passes as the fallback id; the
// working directory only appears in `run_command` tool arguments.
func parseAntigravity(c Collector, r io.Reader) (parseInput, bool) {
	out := parseInput{}
	scanner := newLineScanner(r)
	var pending *Turn
	var pendingCalls []string
	for scanner.scan() {
		value, ok := decodeLine(scanner.text())
		if !ok {
			continue
		}
		out.newest = newestTime(out.newest, timeField(value, "created_at"))
		if cwd := antigravityCwd(value); cwd != "" && out.cwd == "" {
			out.cwd = cwd
		}
		switch stringField(value, "type") {
		case "USER_INPUT":
			// The host also records non-person input; only an explicit user
			// request is speech that can carry a durable preference.
			if stringField(value, "source") != "USER_EXPLICIT" {
				continue
			}
			text := antigravityUserText(stringField(value, "content"))
			if text == "" || looksLikeInjectedContext(text) {
				continue
			}
			pendingCalls = nil
			c.addUser(&pending, &out, text)
		case "PLANNER_RESPONSE":
			calls, _ := arrayField(value, "tool_calls")
			// A planner response before any accepted user message belongs to
			// the harness setup and cannot be attributed to a person.
			if pending == nil {
				continue
			}
			if text := strings.TrimSpace(stringField(value, "content")); text != "" {
				pending.Assistant = appendText(pending.Assistant, text)
			}
			for _, raw := range calls {
				var call map[string]json.RawMessage
				if err := json.Unmarshal(raw, &call); err != nil {
					continue
				}
				signature := antigravityToolSignature(call)
				pending.Tools = append(pending.Tools, signature)
				pendingCalls = append(pendingCalls, signature)
			}
			// A `thinking` field is the model's internal reasoning and is
			// never kept.
		case "GENERIC", "RUN_COMMAND", "VIEW_FILE", "LIST_DIRECTORY", "GREP_SEARCH", "CODE_ACTION":
			if pending == nil || stringField(value, "source") != "MODEL" {
				continue
			}
			status := strings.ToUpper(stringField(value, "status"))
			if status == "RUNNING" {
				continue
			}
			var label string
			if len(pendingCalls) > 0 {
				label = pendingCalls[0]
				pendingCalls = pendingCalls[1:]
			} else {
				label = lastToolSignature(pending)
			}
			errText := strings.TrimSpace(stringField(value, "error"))
			content := stringField(value, "content")
			failed := status == "ERROR" || status == "FAILED" || errText != "" ||
				antigravityExitCodeFailed(value) || exitCodeFailed(content)
			output := errText
			if output == "" {
				output = stripAntigravityHeaders(content)
			}
			recordOutcome(pending, label, output, failed)
		}
	}
	if pending != nil {
		if turn, ok := c.finalizeTurn(*pending); ok {
			out.turns = append(out.turns, turn)
		}
	}
	out.truncated = scanner.truncated
	return out, len(out.turns) > 0
}

// antigravityUserText keeps the request body and drops the host metadata that
// Antigravity appends to the same record.
func antigravityUserText(content string) string {
	if match := antigravityRequest.FindStringSubmatch(content); match != nil {
		content = match[1]
	} else {
		content = antigravityMetadata.ReplaceAllString(content, " ")
		content = antigravitySettings.ReplaceAllString(content, " ")
	}
	return strings.TrimSpace(content)
}

// antigravityCwd reads the working directory a run_command call was given. The
// transcript has no session metadata line, so this tool argument is the only
// project hint the record carries.
func antigravityCwd(value map[string]json.RawMessage) string {
	if calls, ok := arrayField(value, "tool_calls"); ok {
		for _, raw := range calls {
			var call map[string]json.RawMessage
			if err := json.Unmarshal(raw, &call); err != nil {
				continue
			}
			if stringField(call, "name") != "run_command" {
				continue
			}
			if args, ok := objectField(call, "args"); ok {
				if cwd := antigravityArg(args, "Cwd"); cwd != "" && !IsHostConfigDir(cwd) {
					return cwd
				}
			}
		}
	}
	if content := stringField(value, "content"); content != "" {
		const marker = "Command Working Directory:"
		if idx := strings.Index(content, marker); idx >= 0 {
			rest := content[idx+len(marker):]
			if end := strings.IndexAny(rest, "\r\n<"); end >= 0 {
				rest = rest[:end]
			}
			if cwd := strings.TrimSpace(rest); cwd != "" && !IsHostConfigDir(cwd) {
				return cwd
			}
		}
	}
	return ""
}

// antigravityToolSignature renders one tool call as `name: target`. The first
// path or command shaped argument is enough to recognise what the turn did.
func antigravityToolSignature(call map[string]json.RawMessage) string {
	name := stringField(call, "name")
	args, ok := objectField(call, "args")
	if !ok {
		return name
	}
	for _, key := range []string{"CommandLine", "AbsolutePath", "Path", "DirectoryPath", "Query"} {
		if target := antigravityArg(args, key); target != "" {
			return name + ": " + target
		}
	}
	return name
}

// antigravityExitCodeFailed checks whether an Antigravity tool step carries a
// numeric non-zero `exit_code`.
func antigravityExitCodeFailed(value map[string]json.RawMessage) bool {
	raw, ok := value["exit_code"]
	if !ok {
		return false
	}
	var code int
	if err := json.Unmarshal(raw, &code); err == nil {
		return code != 0
	}
	return false
}

// stripAntigravityHeaders drops leading timestamp bookkeeping lines emitted by
// Antigravity tool steps so outcome summaries keep the actual result lines.
func stripAntigravityHeaders(content string) string {
	if content == "" {
		return ""
	}
	lines := strings.Split(content, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Created At:") || strings.HasPrefix(trimmed, "Completed At:") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// antigravityArg decodes one argument. Antigravity stores every argument as a
// JSON string whose own value is quoted once more, so the decoded value keeps
// its surrounding double quotes until they are stripped here.
func antigravityArg(args map[string]json.RawMessage, key string) string {
	raw, ok := args[key]
	if !ok {
		return ""
	}
	value := firstCommandString(string(raw))
	return strings.Trim(value, `"`)
}

// sniffAntigravity returns the project directory of a transcript and an empty
// session id: the id is the directory name, which the caller already has. It
// stops at the first `run_command`, so an unrelated session is closed early.
func sniffAntigravity(r io.Reader) (string, string) {
	scanner := newLineScanner(r)
	for line := 0; line < antigravitySniffLines && scanner.scan(); line++ {
		value, ok := decodeLine(scanner.text())
		if !ok {
			continue
		}
		if cwd := antigravityCwd(value); cwd != "" {
			return cwd, ""
		}
	}
	return "", ""
}
