package corpus

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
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

// antigravityPathTools lists the tool calls whose path arguments serve as
// fallback workspace hints when an Antigravity transcript omits run_command.Cwd.
var antigravityPathTools = map[string]bool{
	"read_file":                  true,
	"edit_file":                  true,
	"write_file":                 true,
	"grep_search":                true,
	"find_by_name":               true,
	"list_dir":                   true,
	"view_file":                  true,
	"view_file_outline":          true,
	"view_code_item":             true,
	"replace_file_content":       true,
	"multi_replace_file_content": true,
	"write_to_file":              true,
}

var antigravityPathArgKeys = []string{
	"Path",
	"AbsolutePath",
	"TargetFile",
	"SearchPath",
	"SearchDirectory",
	"DirectoryPath",
}

var antigravityHostConfigSubdirs = []string{
	".gemini",
	".agents",
	".agent-memory",
	".claude",
	".codex",
	".codebuddy",
	".workbuddy",
	".dsh",
	".pi",
	".omp",
}

// parseAntigravity reads one Antigravity transcript. The session id is the
// brain directory name, which the caller passes as the fallback id; the
// working directory prefers explicit `run_command.args.Cwd` or
// `Command Working Directory:` and otherwise falls back to voting over
// non-excluded tool call path arguments.
func parseAntigravity(c Collector, r io.Reader) (parseInput, bool) {
	home, repoPath := resolveAntigravityContext(c.Home, c.RepoPath)
	voter := newAntigravityPathVoter(home, repoPath)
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
		if out.cwd == "" {
			if cwd := antigravityCwdWithContext(value, home, repoPath); cwd != "" {
				out.cwd = cwd
			} else {
				for _, p := range antigravityToolPaths(value) {
					voter.add(p)
				}
			}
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
	if out.cwd == "" {
		out.cwd = voter.winner()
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
// transcript has no session metadata line, so this tool argument is the primary
// project hint the record carries.
func antigravityCwd(value map[string]json.RawMessage) string {
	home, repoPath := resolveAntigravityContext("", "")
	return antigravityCwdWithContext(value, home, repoPath)
}

func antigravityCwdWithContext(value map[string]json.RawMessage, home, repoPath string) string {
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
				if cwd := antigravityArg(args, "Cwd"); cwd != "" && !isExcludedAntigravityCwd(cwd, home, repoPath) {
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
			if cwd := strings.TrimSpace(rest); cwd != "" && !isExcludedAntigravityCwd(cwd, home, repoPath) {
				return cwd
			}
		}
	}
	return ""
}

// antigravityToolPaths extracts absolute path arguments from known file and
// search tool calls in one transcript event.
func antigravityToolPaths(value map[string]json.RawMessage) []string {
	calls, ok := arrayField(value, "tool_calls")
	if !ok {
		return nil
	}
	var paths []string
	for _, raw := range calls {
		var call map[string]json.RawMessage
		if err := json.Unmarshal(raw, &call); err != nil {
			continue
		}
		if !antigravityPathTools[stringField(call, "name")] {
			continue
		}
		args, ok := objectField(call, "args")
		if !ok {
			continue
		}
		for _, key := range antigravityPathArgKeys {
			if p := strings.TrimSpace(antigravityArg(args, key)); filepath.IsAbs(p) {
				paths = append(paths, p)
			}
		}
	}
	return paths
}

func resolveAntigravityContext(home, repoPath string) (string, string) {
	home = strings.TrimSpace(home)
	if home == "" {
		if resolved, err := os.UserHomeDir(); err == nil {
			home = resolved
		}
	}
	return home, strings.TrimSpace(repoPath)
}

func pathVariants(raw string) []string {
	clean := filepath.Clean(raw)
	resolved := evalSymlinksSafe(clean)
	if resolved == clean {
		return []string{clean}
	}
	return []string{clean, resolved}
}

func isSameOrInsideDir(candidate, dir string) bool {
	if candidate == "" || dir == "" {
		return false
	}
	cleanDir := filepath.Clean(dir)
	if candidate == cleanDir {
		return true
	}
	prefix := cleanDir
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(candidate, prefix)
}

func isExcludedAntigravityHostOrRepoPath(rawPath, home, repoPath string) bool {
	p := strings.TrimSpace(rawPath)
	if p == "" || !filepath.IsAbs(p) {
		return true
	}
	variants := pathVariants(p)
	for _, v := range variants {
		if IsHostConfigDir(v) {
			return true
		}
	}
	var homeVariants []string
	if home != "" {
		homeVariants = pathVariants(home)
	}
	for _, hv := range homeVariants {
		for _, v := range variants {
			if v == hv {
				return true
			}
			for _, sub := range antigravityHostConfigSubdirs {
				if isSameOrInsideDir(v, filepath.Join(hv, sub)) {
					return true
				}
			}
		}
	}
	var repoDirs []string
	if repoPath != "" {
		repoDirs = append(repoDirs, pathVariants(repoPath)...)
	}
	if envRepo := strings.TrimSpace(os.Getenv("AGENT_MEMORY_DIR")); envRepo != "" {
		repoDirs = append(repoDirs, pathVariants(envRepo)...)
	}
	for _, hv := range homeVariants {
		repoDirs = append(repoDirs, filepath.Join(hv, "memory"))
	}
	for _, rd := range repoDirs {
		for _, v := range variants {
			if isSameOrInsideDir(v, rd) {
				return true
			}
		}
	}
	return false
}

// isExcludedAntigravityCwd rejects host/config/memory-repo directories, home
// itself, and exact system temp roots on explicit Cwd declarations, while
// permitting concrete subdirectories under os.TempDir() so Go test fixtures
// using t.TempDir() remain valid.
func isExcludedAntigravityCwd(rawPath, home, repoPath string) bool {
	if isExcludedAntigravityHostOrRepoPath(rawPath, home, repoPath) {
		return true
	}
	variants := pathVariants(strings.TrimSpace(rawPath))
	exactRoots := []string{"/tmp", "/private/tmp", "/var/folders", "/private/var/folders"}
	if tmp := strings.TrimSpace(os.TempDir()); tmp != "" {
		exactRoots = append(exactRoots, pathVariants(tmp)...)
	}
	for _, root := range exactRoots {
		cleanRoot := filepath.Clean(root)
		for _, v := range variants {
			if v == cleanRoot {
				return true
			}
		}
	}
	return false
}

// isExcludedAntigravityPath rejects polluted paths that must never vote as an
// inferred project directory: non-absolute paths, host config/store dirs, home
// itself, memory repos, and system temporary directories.
func isExcludedAntigravityPath(rawPath, home, repoPath string) bool {
	if isExcludedAntigravityHostOrRepoPath(rawPath, home, repoPath) {
		return true
	}
	variants := pathVariants(strings.TrimSpace(rawPath))
	tempRoots := []string{"/tmp", "/private/tmp", "/var/folders", "/private/var/folders"}
	if tmp := strings.TrimSpace(os.TempDir()); tmp != "" {
		tempRoots = append(tempRoots, pathVariants(tmp)...)
	}
	for _, root := range tempRoots {
		for _, v := range variants {
			if isSameOrInsideDir(v, root) {
				return true
			}
		}
	}
	return false
}

type antigravityPathVoter struct {
	home    string
	exclude func(string) bool
	counts  map[string]int
	order   []string
}

func newAntigravityPathVoter(home, repoPath string) *antigravityPathVoter {
	return &antigravityPathVoter{
		home: home,
		exclude: func(p string) bool {
			return isExcludedAntigravityPath(p, home, repoPath)
		},
		counts: make(map[string]int),
	}
}

func (v *antigravityPathVoter) add(rawPath string) {
	if v == nil || v.exclude(rawPath) {
		return
	}
	p := filepath.Clean(strings.TrimSpace(rawPath))
	dir := filepath.Dir(p)
	if info, err := os.Stat(p); err == nil && info.IsDir() {
		dir = p
	}
	target := v.findGitRoot(dir)
	if target == "" {
		target = dir
	}
	target = evalSymlinksSafe(target)
	if v.exclude(target) {
		return
	}
	if v.counts[target] == 0 {
		v.order = append(v.order, target)
	}
	v.counts[target]++
}

func (v *antigravityPathVoter) findGitRoot(start string) string {
	curr := filepath.Clean(start)
	var stopHome []string
	if v.home != "" {
		stopHome = pathVariants(v.home)
	}
	for {
		for _, hv := range stopHome {
			if curr == hv || evalSymlinksSafe(curr) == hv {
				return ""
			}
		}
		parent := filepath.Dir(curr)
		if parent == curr {
			return ""
		}
		if _, err := os.Stat(filepath.Join(curr, ".git")); err == nil {
			return curr
		}
		curr = parent
	}
}

func (v *antigravityPathVoter) winner() string {
	best := ""
	bestCount := 0
	for _, key := range v.order {
		if count := v.counts[key]; count > bestCount {
			best = key
			bestCount = count
		}
	}
	return best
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
// stops immediately at the first explicit `run_command.args.Cwd` or
// `Command Working Directory:`, and otherwise votes over non-excluded tool path
// arguments.
func sniffAntigravity(r io.Reader) (string, string) {
	return sniffAntigravityWithContext(r, "", "")
}

func sniffAntigravityWithContext(r io.Reader, home, repoPath string) (string, string) {
	home, repoPath = resolveAntigravityContext(home, repoPath)
	voter := newAntigravityPathVoter(home, repoPath)
	scanner := newLineScanner(r)
	for line := 0; line < antigravitySniffLines && scanner.scan(); line++ {
		value, ok := decodeLine(scanner.text())
		if !ok {
			continue
		}
		if cwd := antigravityCwdWithContext(value, home, repoPath); cwd != "" {
			return cwd, ""
		}
		for _, p := range antigravityToolPaths(value) {
			voter.add(p)
		}
	}
	return voter.winner(), ""
}
