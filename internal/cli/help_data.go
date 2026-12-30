package cli

// This file is the single source of truth for the agent-oriented CLI help.
// Every command that Run dispatches must have one entry in helpCommandData and
// one group membership in helpRootData.Groups. The help text documents the
// observable contract; docs/04-ui-and-cli-specification.md remains the
// authoritative design document.

// localizedText carries the English and Chinese form of one help string.
// Only help text is localized. Command output keys, JSON fields, error codes
// and exit codes stay in English so agents can parse them regardless of locale.
type localizedText struct {
	EN string
	ZH string
}

func loc(en, zh string) localizedText { return localizedText{EN: en, ZH: zh} }

func (t localizedText) text(lang helpLang) string {
	if lang == helpLangZH {
		return t.ZH
	}
	return t.EN
}

// helpItem is one argument or flag entry.
type helpItem struct {
	Name        string
	Value       string
	Required    bool
	Description localizedText
}

// helpExample is one copy-pasteable command with an optional explanation.
type helpExample struct {
	Command string
	Note    localizedText
}

// helpExit documents one exit status.
type helpExit struct {
	Code    int
	Meaning localizedText
}

// helpCommand is one command page.
type helpCommand struct {
	Name        string
	Usage       []string
	Summary     localizedText
	Description localizedText
	Arguments   []helpItem
	Flags       []helpItem
	Input       []localizedText
	Output      []localizedText
	ExitCodes   []helpExit
	Examples    []helpExample
	Notes       []localizedText
	Related     []string
}

// helpEnv documents one environment variable.
type helpEnv struct {
	Name        string
	Default     string
	Description localizedText
}

// helpGroup groups commands in the overview.
type helpGroup struct {
	Title localizedText
	Names []string
}

// helpRoot is the overview page.
type helpRoot struct {
	Title       localizedText
	Summary     localizedText
	Usage       []string
	QuickStart  []helpExample
	Rules       []localizedText
	Groups      []helpGroup
	Environment []helpEnv
	ExitCodes   []helpExit
	Language    localizedText
	MoreHelp    localizedText
}

var helpRootData = helpRoot{
	Title: loc(
		"memctl - manage the agent memory repository",
		"memctl - 管理 Agent 记忆仓库",
	),
	Summary: loc(
		"memctl keeps agent memory as Markdown in a dedicated Git repository. It provides managed reads and writes, local commits, remote synchronization, host hooks, a local Web UI, and explicitly confirmed Dreaming proposals. Repository commands resolve the repository from AGENT_MEMORY_DIR, not from the current directory.",
		"memctl 把 Agent 记忆以 Markdown 保存在独立 Git 仓库中，提供受管读写、本地提交、远端同步、宿主 Hook、本地 Web UI 和需显式确认的 Dreaming 提案。仓库类命令从 `AGENT_MEMORY_DIR` 解析仓库，不根据当前目录猜测。",
	),
	Usage: []string{
		"memctl <subcommand> [flags] [-- command...]",
		"memctl <subcommand> --help",
		"memctl help [command] [--lang en|zh] [--json]",
	},
	QuickStart: []helpExample{
		{
			Command: "memctl init",
			Note: loc(
				"Create a local-only repository at ~/memory (or AGENT_MEMORY_DIR). No network access.",
				"在 `~/memory`（或 `AGENT_MEMORY_DIR`）创建仅本地仓库，不访问网络。",
			),
		},
		{
			Command: `memctl read MEMORY.md --raw --json`,
			Note: loc(
				"Read the lossless file and keep fileRevision as the write baseline (default `read` filters metadata and omits fileRevision).",
				"读取无损文件原文，并保留返回的 fileRevision 作为写入基线（默认 `read` 过滤元数据且不返回 fileRevision）。",
			),
		},
		{
			Command: `printf '# Memory\n\n## Index\n- new entry\n' | memctl write MEMORY.md --base FILE_REVISION --stdin --agent my-agent --sid SESSION_ID`,
			Note: loc(
				"Replace FILE_REVISION with the value from step 2. Project decisions and topic detail go to notes/<topic>.md; MEMORY.md holds only the index and cross-project preferences. SESSION_ID is the host session id; omit --sid only if you do not need a stable source tag.",
				"用第 2 步得到的值替换 FILE_REVISION。项目决策与主题事实写入 `notes/<topic>.md`，`MEMORY.md` 只保留索引与跨项目偏好。SESSION_ID 是宿主会话 ID；不需要稳定来源标签时可省略 `--sid`。",
			),
		},
		{
			Command: "memctl sync --wait",
			Note: loc(
				"Run a foreground remote sync when the next step depends on the remote.",
				"下一步依赖远端时，运行前台同步并等待结果。",
			),
		},
		{
			Command: "memctl help write",
			Note: loc(
				"Inspect flags, input, output, exit codes and examples for one command.",
				"查看单个命令的参数、输入、输出、退出码和示例。",
			),
		},
	},
	Rules: []localizedText{
		loc(
			"Read before write. Use fileRevision from `memctl read <path> --raw --json` as `--base`; do not edit repository files directly.",
			"先读后写。把 `memctl read <path> --raw --json` 返回的 fileRevision 作为 `--base`；不要直接编辑仓库文件。",
		),
		loc(
			"`memctl write` reads raw file text from stdin. It does not parse Hook JSON.",
			"`memctl write` 从 stdin 读取原始文件文本，不解析 Hook JSON。",
		),
		loc(
			"Use `memctl sync --wait` when a foreground result matters. `start`, `context` and `pull` run a bounded sync during the hook; the automatic `sync` and `end` paths only start a best-effort background sync.",
			"需要前台结果时使用 `memctl sync --wait`。`start`、`context` 和 `pull` 在 Hook 内执行有界同步；`sync` 和 `end` 的自动路径只尽力启动后台同步，不等待结果。",
		),
		loc(
			"`memctl sync --capture` accepts edits made serially outside memctl. Do not use it with parallel writers.",
			"`memctl sync --capture` 只接收在 memctl 之外串行完成的编辑；不要与并行写入者同时使用。",
		),
		loc(
			"Hook commands (`start`, `context`, `pull`, `sync`, `end`) suppress repository and sync failures to exit 0 when invoked with `--stdin`, so a host is not blocked. Explicit modes such as `sync --wait`, `sync --capture` and `resolve` still return 1; see each command page.",
			"带 `--stdin` 调用 Hook 命令（`start`、`context`、`pull`、`sync`、`end`）时，仓库和同步失败不阻断宿主，返回 0。`sync --wait`、`sync --capture`、`resolve` 等显式模式失败仍返回 1；详见对应命令页。",
		),
		loc(
			"`--json` output is JSON only. Diagnostics and stable `CODE: message` errors go to stderr.",
			"`--json` 只输出 JSON；诊断信息和稳定的 `CODE: message` 错误写入 stderr。",
		),
		loc(
			"Help reads only arguments and environment. It does not access the repository, Git, Node.js, or the network.",
			"帮助只读取命令行参数和环境变量，不访问仓库、Git、Node.js 或网络。",
		),
	},
	Groups: []helpGroup{
		{
			Title: loc("Repository", "仓库"),
			Names: []string{"init", "read", "entries", "add", "replace", "rm", "write", "sync", "resolve", "recover", "doctor"},
		},
		{
			Title: loc("Host hooks and sessions", "宿主 Hook 与会话"),
			Names: []string{"start", "context", "pull", "end", "tag", "wrap"},
		},
		{
			Title: loc("Setup and maintenance", "配置与维护"),
			Names: []string{"ui", "install", "dsh", "pi", "mcp", "dream", "update"},
		},
		{
			Title: loc("Information", "信息"),
			Names: []string{"version", "help"},
		},
	},
	Environment: []helpEnv{
		{
			Name:    "AGENT_MEMORY_DIR",
			Default: "~/memory",
			Description: loc(
				"Memory repository root. A missing repository fails with NO_REPO and a `memctl init` hint.",
				"记忆仓库根目录。仓库缺失时返回 NO_REPO，并提示运行 `memctl init`。",
			),
		},
		{
			Name:    "AGENT_MEMORY_STATE",
			Default: "~/.agent-memory",
			Description: loc(
				"Runtime state root: locks, session cache, transaction records, proposals and generated plugin files.",
				"运行状态根目录：锁、会话缓存、事务记录、提案和生成的插件文件。",
			),
		},
		{
			Name:    "AGENT_MEMORY_BACKGROUND",
			Default: "on",
			Description: loc(
				"Set to 0, false, off or no to disable best-effort background sync after managed writes and automatic hooks.",
				"设为 `0`、`false`、`off` 或 `no` 可关闭受管写入与自动 Hook 之后的尽力后台同步。",
			),
		},
		{
			Name:    "AGENT_MEMORY_CORPUS",
			Default: "on",
			Description: loc(
				"Set to 0, false, off or no to disable local session distillation on sync/end and the corpus cache under the state root.",
				"设为 `0`、`false`、`off` 或 `no` 可关闭 `sync`/`end` 的本地会话蒸馏，以及状态根下的会话摘要缓存。",
			),
		},
		{
			Name:    "AGENT_MEMORY_TELEMETRY",
			Default: "on",
			Description: loc(
				"Set to 0, false, off or no to disable anonymized local search and read telemetry under the state root.",
				"设为 `0`、`false`、`off` 或 `no` 可关闭状态目录下的本地脱敏检索与读取遥测。",
			),
		},
		{
			Name:    "AGENT_MEMORY_AGENT",
			Default: "unknown",
			Description: loc(
				"Default agent name when --agent is omitted.",
				"省略 `--agent` 时使用的默认 Agent 名称。",
			),
		},
		{
			Name:    "AGENT_MEMORY_DEVICE",
			Default: "hostname",
			Description: loc(
				"Device name used in source tags. Falls back to unknown when detection fails.",
				"来源标签中使用的设备名。探测失败时回退为 `unknown`。",
			),
		},
		{
			Name: "AGENT_MEMORY_SID",
			Description: loc(
				"Session id for source tags and provenance. --sid wins; AGENT_MEMORY_SID, DSH_HOOK_SESSION_ID, DSH_SESSION_ID, PI_SESSION_ID, DELTA_CURRENT_THREAD_ID, ANTIGRAVITY_CONVERSATION_ID and Hook JSON are fallbacks.",
				"用于来源标签和溯源信息的会话 ID。`--sid` 优先，`AGENT_MEMORY_SID`、`DSH_HOOK_SESSION_ID`、`DSH_SESSION_ID`、`PI_SESSION_ID`、`DELTA_CURRENT_THREAD_ID`、`ANTIGRAVITY_CONVERSATION_ID` 和 Hook JSON 是回退来源。",
			),
		},
		{
			Name: "ANTIGRAVITY_CONVERSATION_ID",
			Description: loc(
				"Antigravity conversation id injected into terminal child processes; fallback after DELTA_CURRENT_THREAD_ID and before Hook JSON.",
				"Antigravity 注入终端子进程的会话 ID，优先级位于 `DELTA_CURRENT_THREAD_ID` 之后、Hook JSON 之前。",
			),
		},
		{
			Name:    "AGENT_MEMORY_INCLUDE_SUBAGENTS",
			Default: "off",
			Description: loc(
				"Set to 1 (or true, yes, on) to allow `start`, `sync` and `end` hooks to process subagent or workflow invocations (skipped by default).",
				"设为 `1`（或 `true`、`yes`、`on`）时允许 `start`、`sync` 与 `end` Hook 处理子智能体或工作流调用（默认跳过）。",
			),
		},
		{
			Name:    "AGENT_MEMORY_INSTRUCTIONS",
			Default: "full",
			Description: loc(
				"Embedded instruction profile injected by `start` and `context`: `full`, `minimal`, or `none`. Precedence: `--instructions` > `AGENT_MEMORY_INSTRUCTIONS` > `$STATE/config.json` (`{\"instructions\": \"...\"}`) > `full`.",
				"`start` 与 `context` 注入的内嵌指引档位：`full`、`minimal` 或 `none`。优先级：`--instructions` > `AGENT_MEMORY_INSTRUCTIONS` > `$STATE/config.json`（`{\"instructions\": \"...\"}`）> `full`。",
			),
		},
		{
			Name: "DSH_HOOK_SESSION_ID",
			Description: loc(
				"DSH hook session id fallback when no explicit --sid or AGENT_MEMORY_SID is set.",
				"未设置 `--sid` 或 `AGENT_MEMORY_SID` 时，作为 DSH Hook 会话 ID 的回退来源。",
			),
		},
		{
			Name: "DSH_SESSION_ID",
			Description: loc(
				"DSH session id exported to session shells; another fallback before Hook JSON. MCP and hook child processes do not inherit it.",
				"DSH 导出到会话 shell 的会话 ID，在 Hook JSON 之前作为回退。MCP 与 Hook 子进程不继承该变量。",
			),
		},
		{
			Name: "PI_SESSION_ID",
			Description: loc(
				"pi and OMP session id injected into the host bash tool; another fallback before Hook JSON. The native extension passes the session id explicitly, so this only covers manual CLI calls inside a host session.",
				"pi 与 OMP 注入到宿主 bash 工具的会话 ID，在 Hook JSON 之前作为回退。原生扩展会显式传会话 ID，因此该变量只覆盖宿主会话内手工执行的 CLI 调用。",
			),
		},
		{
			Name: "DELTA_CURRENT_THREAD_ID",
			Description: loc(
				"Delta thread id; another fallback before Hook JSON. Delta injects it into every command the agent runs, and Delta has no lifecycle hook, so it is the only session identity available there.",
				"Delta 线程 ID，在 Hook JSON 之前作为回退。Delta 把它注入 Agent 运行的每条命令；Delta 没有生命周期 Hook，因此这是该宿主唯一的会话身份来源。",
			),
		},
		{
			Name: "MEMCTL_LANG",
			Description: loc(
				"Help language: en or zh. Overrides locale detection.",
				"帮助语言：en 或 zh。优先于 `LC_ALL`、`LC_MESSAGES` 和 `LANG`。",
			),
		},
		{
			Name: "LC_ALL / LC_MESSAGES / LANG",
			Description: loc(
				"Used only to choose the help language when --lang and MEMCTL_LANG are unset. The first non-empty value is used; a value starting with zh selects Chinese, any other value selects English.",
				"仅在未设置 `--lang` 和 `MEMCTL_LANG` 时用于选择帮助语言。使用第一个非空值：以 zh 开头选择中文，其他值（包括 C 和 POSIX）选择英文。",
			),
		},
	},
	ExitCodes: []helpExit{
		{Code: 0, Meaning: loc(
			"Success, or an automatic Hook completed without blocking the host.",
			"成功；或自动 Hook 已结束且未阻断宿主。",
		)},
		{Code: 1, Meaning: loc(
			"Command failed, or reported a negative result (doctor error, update failure, no stable session id). A stable error code appears on stderr.",
			"命令失败，或结果不符合预期（诊断存在 error 级问题、更新失败、缺少稳定会话 ID）。stderr 会给出稳定错误码。",
		)},
		{Code: 2, Meaning: loc(
			"Usage or protocol error: unknown command or flag, missing required value, or invalid Hook JSON.",
			"用法或协议错误：未知命令或选项、缺少必填值、Hook JSON 无效。",
		)},
	},
	Language: loc(
		"Help supports English and Chinese. Selection order: --lang, MEMCTL_LANG, then the first non-empty LC_ALL, LC_MESSAGES or LANG; the default is English. An invalid --lang is a usage error. A locale selects Chinese only when it starts with zh; other locales select English. Only help is localized: command output keys, JSON fields, and error codes stay in English.",
		"帮助支持英文和中文。选择顺序为 `--lang`、`MEMCTL_LANG`，然后是第一个非空的 `LC_ALL`、`LC_MESSAGES` 或 `LANG`；均未设置时使用英文。无效的 `--lang` 返回用法错误（退出码 2）。locale 以 zh 开头时选择中文，其他 locale 选择英文。只有帮助文本本地化：命令输出键、JSON 字段和错误码保持英文。",
	),
	MoreHelp: loc(
		"Run `memctl help <command>` for one command, or `memctl help --json` for the full machine-readable catalog. `memctl <command> --help` is equivalent to `memctl help <command>`.",
		"运行 `memctl help <command>` 查看单个命令，或 `memctl help --json` 获取完整机器可读目录。`memctl <command> --help` 等价于 `memctl help <command>`。",
	),
}

var helpCommandData = []helpCommand{
	{
		Name:    "help",
		Usage:   []string{"memctl help [command] [--lang en|zh] [--json]"},
		Summary: loc("Show agent-oriented CLI help.", "显示面向 Agent 的命令行帮助。"),
		Description: loc(
			"Without a command, prints the overview, quick start, rules, environment, exit codes and command list. With a command, prints usage, arguments, flags, input, output, exit codes, examples and related commands. The page is equivalent to `memctl <command> --help`. Help never accesses the repository, Git, Node.js or the network.",
			"不带命令时输出概览、快速开始、使用规则、环境变量、退出码和命令列表；带命令时输出用法、参数、选项、输入、输出、退出码、示例和相关命令。该页面等价于 `memctl <command> --help`。帮助不访问仓库、Git、Node.js 或网络。",
		),
		Arguments: []helpItem{
			{Name: "[command]", Description: loc(
				"Command name to describe. Run `memctl help` for the list.",
				"要查看的命令名。运行 `memctl help` 查看列表。",
			)},
		},
		Flags: []helpItem{
			{Name: "--lang", Value: "LANG", Description: loc(
				"Help language: en or zh. Accepted before `--` for every command, overrides the environment, and only changes help text.",
				"帮助语言：en 或 zh。可在任意命令的 `--` 之前使用，覆盖环境变量，且只影响帮助文本。",
			)},
			{Name: "--json", Description: loc(
				"Print the machine-readable help object instead of text.",
				"输出机器可读帮助对象，而不是文本。",
			)},
		},
		Output: []localizedText{
			loc("Text help on stdout, or one JSON object with schemaVersion 1.", "stdout 输出文本帮助，或输出 schemaVersion 为 1 的 JSON 对象。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Help was printed.", "已输出帮助。")},
			{Code: 2, Meaning: loc("Unknown help topic, unknown flag, or invalid --lang value.", "未知帮助主题、未知选项或 `--lang` 值无效。")},
		},
		Examples: []helpExample{
			{Command: "memctl help", Note: loc("Overview and command list.", "概览和命令列表。")},
			{Command: "memctl help write", Note: loc("One command page.", "单个命令页。")},
			{Command: "memctl help write --json", Note: loc("One command as JSON.", "以 JSON 输出单个命令。")},
			{Command: "MEMCTL_LANG=zh memctl help", Note: loc("Chinese overview.", "中文概览。")},
			{Command: "memctl help --lang zh", Note: loc("Per-invocation language override.", "单次调用的语言覆盖。")},
		},
		Notes: []localizedText{
			loc("`memctl <command> -h` and `memctl <command> --help` also open the command page.", "`memctl <command> -h` 和 `memctl <command> --help` 也会打开命令页。"),
			loc("Flags after `--` belong to the wrapped command and are never treated as help flags.", "`--` 之后的参数属于被包装命令，不会被当作帮助参数。"),
		},
		Related: []string{"version"},
	},
	{
		Name:    "version",
		Usage:   []string{"memctl version", "memctl --version", "memctl -v"},
		Summary: loc("Print the memctl version.", "输出 memctl 版本。"),
		Description: loc(
			"Prints `memctl <version>` to stdout and exits 0. It never accesses the repository, state directory, Git or Node.js.",
			"向 stdout 输出 `memctl <version>` 并返回 0。不访问仓库、状态目录、Git 或 Node.js。",
		),
		Output: []localizedText{
			loc("One line: `memctl <version>`.", "一行：`memctl <version>`。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Version printed.", "已输出版本。")},
			{Code: 2, Meaning: loc("Unexpected arguments.", "存在多余参数。")},
		},
		Examples: []helpExample{
			{Command: "memctl version"},
			{Command: "memctl --version"},
		},
		Notes: []localizedText{
			loc("`memctl version --help` shows this page.", "`memctl version --help` 显示本页。"),
		},
		Related: []string{"help"},
	},
	{
		Name: "init",
		Usage: []string{
			"memctl init",
			"memctl init <remote-url> --confirm-private",
		},
		Summary: loc("Create, clone or attach the memory repository.", "创建、克隆或接入记忆仓库。"),
		Description: loc(
			"Without a URL, creates a local-only repository at AGENT_MEMORY_DIR with an initial commit, or reuses an existing repository without changing its remote. With a URL, attaches or clones the remote: an empty remote receives the first push, a remote with history is cloned and upstream is set, and an existing local repository gets the remote attached. The URL form requires an explicit confirmation that the repository is private and owned by you. Repeated init is idempotent and never changes an existing remote.",
			"不带 URL 时，在 `AGENT_MEMORY_DIR` 创建仅本地仓库并生成初始提交；仓库已存在时直接复用，不修改 remote。带 URL 时接入或克隆远端：空远端完成首次推送，有历史的远端先克隆再建立 upstream，已有本地仓库只附加 remote。带 URL 时必须显式确认仓库为私有且归你所有。重复执行 init 是幂等的，也不会修改已有的 remote。",
		),
		Arguments: []helpItem{
			{Name: "[remote-url]", Description: loc(
				"Remote Git URL. Omit it for a local-only repository.",
				"远端 Git URL。省略时创建仅本地仓库。",
			)},
		},
		Flags: []helpItem{
			{Name: "--confirm-private", Description: loc(
				"Required with a remote URL; forbidden without one. Confirms the remote is private and owned by you.",
				"提供远端 URL 时必填，无 URL 时禁止使用。确认远端为私有且归你所有。",
			)},
		},
		Output: []localizedText{
			loc("`memory repo:`, `state:`, and when available `head:` and `remote:`.", "`memory repo:`、`state:`，可用时还有 `head:` 和 `remote:`。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Repository created, cloned or reused.", "仓库已创建、克隆或复用。")},
			{Code: 1, Meaning: loc("Configuration, Git, identity or network failure.", "配置、Git、身份或网络失败。")},
			{Code: 2, Meaning: loc("URL without confirmation, confirmation without URL, or unknown argument.", "URL 缺少确认、无 URL 却使用确认，或存在未知选项。")},
		},
		Examples: []helpExample{
			{Command: "memctl init", Note: loc("Local-only repository with no network access.", "仅本地仓库，不访问网络。")},
			{Command: "memctl init git@github.com:me/agent-memory.git --confirm-private", Note: loc("Attach or clone a private remote.", "接入或克隆私有远端。")},
		},
		Notes: []localizedText{
			loc("An existing remote that differs from the URL is refused. Change the remote manually, then confirm the new target with init.", "已有 remote 与 URL 不同时会被拒绝。先手工修改 remote，再用 init 确认新目标。"),
			loc("Local initialization may require Git author identity. memctl does not change global Git config.", "本地初始化可能需要 Git 作者身份。memctl 不修改全局 Git 配置。"),
		},
		Related: []string{"read", "sync", "install"},
	},
	{
		Name: "read",
		Usage: []string{
			"memctl read <path> [--raw | --include-raw]",
			"memctl read <path> --json [--raw | --include-raw]",
		},
		Summary: loc("Read a memory file or its lossless revision baseline.", "读取记忆文件或其无损修订基线。"),
		Description: loc(
			"Reads a text file relative to the repository root. The path must stay inside the repository; symlinks or paths that escape it, and Git internal paths, are rejected. Text files are limited to 2 MiB. By default, Markdown files filter trailing provenance/audit metadata (`source`, `added`, `verified`, `anchors`, and default `kind`/`status`) while preserving `until`, `kind: event`, `status: hypothesis`, `project` tags, custom keys and fenced code blocks; default JSON output returns `{filePath, content, metadataFiltered, hiddenExpired?, relatedFiles?}` and omits `fileRevision` so filtered text cannot accidentally clobber disk metadata. Pass `--raw` (or `--include-raw`) for lossless `rawContent` and the `fileRevision` baseline required by `memctl write`.",
			"读取相对于仓库根目录的文本文件。路径必须位于仓库内；越出仓库的路径、符号链接和 Git 内部路径都会被拒绝。文本文件上限为 2 MiB。默认对 Markdown 文件过滤行尾溯源与审计元数据（`source`、`added`、`verified`、`anchors` 及默认 `kind`/`status`），保留 `until`、`kind: event`、`status: hypothesis`、`project` 标签、自定义键与代码围栏；默认 JSON 返回 `{filePath, content, metadataFiltered, hiddenExpired?, relatedFiles?}` 且省略 `fileRevision`，避免误将过滤正文写回覆盖磁盘元数据。整文件写入前需传 `--raw`（别名 `--include-raw`）获取无损 `rawContent` 与 `fileRevision` 基线。",
		),
		Arguments: []helpItem{
			{Name: "<path>", Required: true, Description: loc(
				"Repository-relative file path, for example MEMORY.md.",
				"相对仓库根目录的文件路径，例如 MEMORY.md。",
			)},
		},
		Flags: []helpItem{
			{Name: "--json", Description: loc(
				"Return JSON (`{filePath, content, metadataFiltered, hiddenExpired?, relatedFiles?}` by default; `{filePath, fileRevision, rawContent, hiddenExpired?, relatedFiles?}` with `--raw`).",
				"返回 JSON（默认 `{filePath, content, metadataFiltered, hiddenExpired?, relatedFiles?}`；带 `--raw` 时返回 `{filePath, fileRevision, rawContent, hiddenExpired?, relatedFiles?}`）。",
			)},
			{Name: "--raw", Description: loc(
				"Return lossless file bytes (`rawContent`) and `fileRevision` baseline without metadata filtering (alias: `--include-raw`). Required before `memctl write`.",
				"跳过元数据过滤，返回无损文件原文（`rawContent`）与 `fileRevision` 基线（别名 `--include-raw`）；执行 `memctl write` 前必须使用。",
			)},
			{Name: "--include-raw", Description: loc(
				"Alias for `--raw`.",
				"`--raw` 的别名。",
			)},
		},
		Output: []localizedText{
			loc("Text: metadata-filtered Markdown (or untouched non-Markdown) by default; exact stored bytes with `--raw`.", "文本：默认输出过滤元数据后的 Markdown（非 Markdown 原样输出）；带 `--raw` 输出磁盘原文。"),
			loc("JSON: `{filePath, content, metadataFiltered, hiddenExpired?, relatedFiles?}` by default; `{filePath, fileRevision, rawContent, hiddenExpired?, relatedFiles?}` with `--raw`.", "JSON：默认 `{filePath, content, metadataFiltered, hiddenExpired?, relatedFiles?}`；带 `--raw` 时 `{filePath, fileRevision, rawContent, hiddenExpired?, relatedFiles?}`。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("File read successfully.", "文件读取成功。")},
			{Code: 1, Meaning: loc("NOT_FOUND, INVALID_PATH, LIMIT_EXCEEDED or IO_FAILED.", "NOT_FOUND、INVALID_PATH、LIMIT_EXCEEDED 或 IO_FAILED。")},
			{Code: 2, Meaning: loc("Missing path, extra argument or unknown flag.", "缺少路径、存在多余参数或未知选项。")},
		},
		Examples: []helpExample{
			{Command: "memctl read MEMORY.md", Note: loc("Print the metadata-filtered file for reading.", "输出过滤冗余元数据后的正文供阅读。")},
			{Command: "memctl read MEMORY.md --json", Note: loc("Read filtered content and 1-hop relatedFiles as JSON.", "以 JSON 读取过滤后的正文与一跳关联文件。")},
			{Command: "memctl read MEMORY.md --raw --json", Note: loc("Get lossless rawContent and the fileRevision baseline for `write`.", "获取无损 `rawContent` 与供 `write` 使用的 `fileRevision` 基线。")},
		},
		Notes: []localizedText{
			loc("Always use `--raw --json` before whole-file `memctl write`; default `read --json` intentionally omits `fileRevision`.", "整文件执行 `memctl write` 前必须使用 `--raw --json`；默认 `read --json` 刻意省略 `fileRevision`。"),
			loc("Use `absent` as --base when creating a new file.", "创建新文件时使用 `absent` 作为 `--base`。"),
			loc("Binary or oversized files are not editable text and fail instead of being truncated.", "二进制或超限文件不属于可编辑文本，会明确失败而不是截断。"),
		},
		Related: []string{"entries", "write", "help"},
	},
	{
		Name: "entries",
		Usage: []string{
			"memctl entries",
			"memctl entries --q TEXT [--file PATH] [--project NAME] [--scope all|active|archive] [--include-transcripts] [--limit N] [--json] [--raw | --include-raw]",
		},
		Summary: loc("List or search memory entries with BM25 ranking and graph hints.", "列出或按多字段 BM25 与图谱提示检索记忆条目。"),
		Description: loc(
			"Reads and searches parsed memory entries across the repository without loading whole files. When `--q` is set, memctl tokenizes English/ASCII compound words and CJK characters/bigrams in memory and ranks entries by multi-field weighted BM25 (`FilePath` 2.0, `Heading` 1.8, `FactText` 1.5, `DetailLines` 1.0) plus phrase and recency boosts scaled by retrieval-strength tier multipliers (`active` 1.00, `event` 0.85, `hypothesis` 0.75, `archive` 0.45), prioritizing 100% AND coverage before >= 50% OR fallback. `--file`, `--project`, `--scope`, `--agent`, `--device`, `--from` and `--to` narrow the result, `--include-transcripts` also searches recent (<= 14d) local SessionDigests, and JSON output includes 1-hop `relatedFiles` graph hints. By default, `--json` returns a compact metadata-filtered projection (`metadataFiltered: true`) omitting `rawLine`, `metadata`, `sources`, `addedDate`, `verifiedDate`, `anchors` and default `kind`/`status` while keeping `until`, `kind: event` and `status: hypothesis`; pass `--raw` (or `--include-raw`) for the full lossless `EntryPage` shared with GET /api/v1/entries. Read-only: it never writes the repository.",
			"在不整份读取文件的情况下检索仓库中已解析的记忆条目。指定 `--q` 时，memctl 在内存中对中英文与复合标识符分词，按多字段加权 BM25（`FilePath` 2.0、`Heading` 1.8、`FactText` 1.5、`DetailLines` 1.0）叠加短语与新鲜度加分并乘以分层检索强度系数（活跃已确认 `1.00`、活跃事件 `0.85`、未确认假设 `0.75`、冷归档 `0.45`）排序（优先返回 100% 词项全命中，不足时补充 `>= 50%` 覆盖率结果）。`--file`、`--project`、`--scope`、`--agent`、`--device`、`--from` 与 `--to` 收窄范围，`--include-transcripts` 同步检索最近 14 天内的本地会话摘要（SessionDigest），JSON 模式额外返回一跳图谱导航提示 `relatedFiles`。默认 `--json` 输出紧凑的元数据过滤投影（`metadataFiltered: true`），省略 `rawLine`、`metadata`、`sources`、`addedDate`、`verifiedDate`、`anchors` 及默认 `kind`/`status`，保留 `until`、`kind: event` 与 `status: hypothesis`；传入 `--raw`（别名 `--include-raw`）时返回与 `GET /api/v1/entries` 一致的完整无损 `EntryPage`。只读，不写仓库。",
		),
		Flags: []helpItem{
			{Name: "--q", Value: "TEXT", Description: loc("Search query ranked by multi-field tokenized BM25 and recency.", "按多字段分词 BM25 与新鲜度排序的检索词。")},
			{Name: "--file", Value: "PATH", Description: loc("Only entries of this repository-relative file.", "只返回该仓库相对路径文件的条目。")},
			{Name: "--project", Value: "NAME", Description: loc("Only entries belonging to this project (`notes/<name>.md`, `notes/<name>-*.md`, `[project: <name>]` in `MEMORY.md` `## Index`, or cold archives linked from project notes / named `archive-<name>[-p<N>].md`).", "只返回归属该项目的条目（匹配 `notes/<name>.md`、`notes/<name>-*.md`、`MEMORY.md` `## Index` 中带 `[project: <name>]` 的主题文件，以及由项目活跃文件一跳链接或命名为 `archive-<name>[-p<N>].md` 的冷归档）。")},
			{Name: "--scope", Value: "MODE", Description: loc("Retrieval tier filter: `all` (default), `active` (exclude cold archives), or `archive` (cold archives only).", "检索层级过滤：`all`（默认）、`active`（仅活跃层，排除冷归档）或 `archive`（仅冷归档层）。")},
			{Name: "--include-transcripts", Description: loc("When `--q` is non-empty, also search recent (<= 14d) local session transcripts (`SessionDigest`) and return bounded `transcriptHits`.", "当 `--q` 非空时，一并检索最近 14 天内的本地会话轨迹摘要（`SessionDigest`），返回有界的 `transcriptHits`。")},
			{Name: "--agent", Value: "NAME", Description: loc("Only entries whose source records this agent.", "只返回来源记录为该 Agent 的条目。")},
			{Name: "--device", Value: "NAME", Description: loc("Only entries whose source records this device label.", "只返回来源记录为该设备标签的条目。")},
			{Name: "--from", Value: "YYYY-MM-DD", Description: loc("Earliest added date, inclusive.", "最早的 added 日期，含当天。")},
			{Name: "--to", Value: "YYYY-MM-DD", Description: loc("Latest added date, inclusive.", "最晚的 added 日期，含当天。")},
			{Name: "--limit", Value: "N", Description: loc("Page size, 1-200. Defaults to 50.", "每页条数，1–200，默认 50。")},
			{Name: "--offset", Value: "N", Description: loc("Number of matching entries to skip.", "跳过的匹配条目数。")},
			{Name: "--json", Description: loc("Return compact `{revision, items, total, metadataFiltered: true, relatedFiles?, transcriptHits?}` by default (or lossless `EntryPage` with `--raw`).", "默认返回紧凑过滤的 `{revision, items, total, metadataFiltered: true, relatedFiles?, transcriptHits?}`（配合 `--raw` 返回完整无损 `EntryPage`）。")},
			{Name: "--raw", Description: loc("With `--json`, return full lossless entries including `rawLine`, `metadata`, `sources`, `addedDate`, `verifiedDate`, `anchors` and default `kind`/`status` (alias: `--include-raw`).", "配合 `--json` 返回包含 `rawLine`、`metadata`、`sources`、`addedDate`、`verifiedDate`、`anchors` 与默认 `kind`/`status` 的完整无损条目（别名 `--include-raw`）。")},
			{Name: "--include-raw", Description: loc("Alias for `--raw`.", "`--raw` 的别名。")},
		},
		Output: []localizedText{
			loc("Text: one `<path>:<line> <fact>` per entry plus a `--- N of M entries` trailer (and transcript hit lines when `--include-transcripts` matches).", "文本：每个条目一行 `<path>:<line> <fact>`，末尾输出 `--- N of M entries`（启用 `--include-transcripts` 命中时追加会话轨迹摘要行）。"),
			loc("JSON (default): `{revision, items, total, metadataFiltered: true, relatedFiles?, transcriptHits?}` where each item carries `id`, `filePath`, `fileRevision`, `lineNumber`, `heading?`, `factText`, `detailLines?`, `inlineLinks?`, `until?`, and non-default `kind?`/`status?`. With `--raw`: full lossless `EntryPage` with `rawLine`, `sources`, `metadata`, `addedDate`, `verifiedDate` and `anchors`.", "JSON（默认）：`{revision, items, total, metadataFiltered: true, relatedFiles?, transcriptHits?}`，每项包含 `id`、`filePath`、`fileRevision`、`lineNumber`、`heading?`、`factText`、`detailLines?`、`inlineLinks?`、`until?` 及非默认 `kind?`/`status?`；加 `--raw` 时返回含 `rawLine`、`sources`、`metadata`、`addedDate`、`verifiedDate` 与 `anchors` 的完整无损 `EntryPage`。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Entries listed, including an empty result.", "已列出条目，包括空结果。")},
			{Code: 1, Meaning: loc("NO_REPO, BUSY, RECOVERY_REQUIRED, LIMIT_EXCEEDED or IO_FAILED.", "NO_REPO、BUSY、RECOVERY_REQUIRED、LIMIT_EXCEEDED 或 IO_FAILED。")},
			{Code: 2, Meaning: loc("Unknown flag, missing value or a non-integer limit/offset.", "未知选项、缺少取值，或 limit/offset 不是整数。")},
		},
		Examples: []helpExample{
			{Command: "memctl entries --q \"tag release\" --json", Note: loc("Rank entries matching multi-word query with 1-hop relatedFiles.", "检索多词查询并返回一跳关联文件提示。")},
			{Command: "memctl entries --project atlas --q db --include-transcripts --json", Note: loc("Search project entries and recent session transcripts.", "按项目过滤并联合检索近期会话轨迹。")},
		},
		Notes: []localizedText{
			loc("Use this to locate where a fact lives and see 1-hop `relatedFiles`, then `memctl read <path>` for the full file.", "先用它定位事实所在文件及一跳关联文件 `relatedFiles`，再用 `memctl read <path>` 读取整份文件。"),
			loc("Pure Go in-memory tokenization and BM25 ranking; no external database or vector index is required.", "采用纯 Go 内存分词与多字段 BM25 排序，无需外部数据库或向量索引。"),
		},
		Related: []string{"read", "add", "write", "mcp"},
	},
	{
		Name: "add",
		Usage: []string{
			"memctl add <path> --fact TEXT [--detail LINE ...] [--heading TEXT] [--until YYYY-MM-DD] [--kind state|event|procedural] [--status verified|hypothesis] [--anchors LIST] [--index-summary TEXT] [--project NAME] [--agent NAME] [--sid ID] [--json]",
		},
		Summary: loc("Append one memory entry inside the repository lock.", "在仓库排他锁内追加单条记忆。"),
		Description: loc(
			"Appends one single-line memory entry (and optional indented detail lines) to a Markdown file under the repository exclusive lock without requiring a prior `read --json` or `--base` revision, eliminating `REVISION_MISMATCH` false conflicts across concurrent sessions. memctl assembles the trailing `[source: ...; added: ...]` metadata on the server from `--agent`, `--sid`, the device label and today's date (plus `until`, `kind` and `status` when supplied). When `--heading` is given on an existing file, the entry is inserted at the end of the matching section (or a new section is created at the end of the file). When `<path>` is an active non-`MEMORY.md` file (cold archive paths such as `notes/archive-*.md` or `notes/daily-work-log-YYYY-wNN.md` skip root index linking), memctl idempotently adds `- [[<linkTarget>]]` (with ` — <indexSummary>` when `--index-summary` is set) under `## Index` in `MEMORY.md` within the same transaction. Returns same-file `conflictCandidates` and fact-length `warnings` when triggered.",
			"在仓库排他锁内向 Markdown 文件追加单条记忆（及可选的缩进详情子行），无需预先执行 `read --json` 或传入 `--base` 修订号，从根源消除多会话并发写入时的 `REVISION_MISMATCH` 假冲突。memctl 在服务端根据 `--agent`、`--sid`、设备名与当日日期自动拼装末尾的 `[source: ...; added: ...]` 元数据（提供 `--until`、`--kind`、`--status` 时一并写入）。对已存在文件传入 `--heading` 时，精确插入到匹配小节末尾（不存在该小节则在文件末尾新建小节）。当 `<path>` 是活跃的非 `MEMORY.md` 文件时（`notes/archive-*.md` 与 `notes/daily-work-log-YYYY-wNN.md` 等冷归档路径自动跳过根索引挂接），在同一事务中自动幂等维护 `MEMORY.md` 的 `## Index` 链接（提供 `--index-summary` 时追加 ` — <摘要>`），避免产生孤立文件。命中时返回同文件 `conflictCandidates` 与行长 `warnings`。",
		),
		Arguments: []helpItem{
			{Name: "<path>", Required: true, Description: loc(
				"Repository-relative Markdown file path, for example MEMORY.md or notes/topic.md. The parent directory must already exist.",
				"相对仓库根目录的 Markdown 文件路径，例如 MEMORY.md 或 notes/topic.md。父目录必须已存在。",
			)},
		},
		Flags: []helpItem{
			{Name: "--fact", Value: "TEXT", Required: true, Description: loc(
				"Non-empty single-line fact text, without a leading bullet or hand-written [source: ...] / [added: ...] metadata. Soft warning above 600 B; hard limit 1200 B (600 B for `kind: event`).",
				"非空单行事实正文，不含前导 `- ` 或手写的 `[source: ...]` / `[added: ...]` 元数据。超过 600 B 产生软警告；硬上限 1200 B（`kind: event` 为 600 B）。",
			)},
			{Name: "--detail", Value: "LINE", Description: loc(
				"Repeatable indented detail line appended directly under the entry (max 20 lines, 2048 B total). Lines without leading two-space or tab indent are prefixed with two spaces.",
				"可重复的缩进详情子行，紧跟在条目下方写入（上限 20 行、总计 2048 B）。未以两空格或 Tab 开头的子行自动补齐两空格前缀。",
			)},
			{Name: "--heading", Value: "TEXT", Description: loc(
				"Optional Markdown section heading (for example Decisions or ## Decisions). Inserts at the end of the matching section or creates a new section at the end of the file.",
				"可选的 Markdown 小节标题（例如 Decisions 或 ## Decisions）。插入到匹配小节末尾，若不存在则在文件末尾新建小节。",
			)},
			{Name: "--until", Value: "YYYY-MM-DD", Description: loc(
				"Optional expiration date for a time-limited entry.",
				"可选的到期日期（YYYY-MM-DD），用于时效性记忆条目。",
			)},
			{Name: "--kind", Value: "state|event|procedural", Description: loc(
				"Optional lifecycle kind written as `kind: <kind>`: `state` for evolving drafts, current architecture, preferences or active constraints (rewritten when changed), `event` strictly for sealed releases, merges or incident milestones (<= 600 B; deleting it or changing its fact text or added date later returns EVENT_PROTECTED), `procedural` for a verified recipe. Other values are INVALID_ARGUMENT.",
				"可选的生命周期类别，写为 `kind: <kind>`：`state` 表示随变化改写的演进草稿、现行架构、偏好或当前约束，`event` 严格限于已定稿的发布、合并或事故里程碑（`<= 600 B`；之后删除或修改其事实正文、`added` 日期返回 `EVENT_PROTECTED`），`procedural` 表示经过验证的操作配方。其他取值返回 `INVALID_ARGUMENT`。",
			)},
			{Name: "--status", Value: "verified|hypothesis", Description: loc(
				"Optional verification status written as `status: <status>`. Use `hypothesis` for a conclusion that is not proven yet; `doctor` reports it as UNCONFIRMED_HYPOTHESIS and `dream --prepare` asks a later session to verify or remove it. Other values are INVALID_ARGUMENT.",
				"可选的验证状态，写为 `status: <status>`。尚未证实的结论使用 `hypothesis`；`doctor` 将其报告为 `UNCONFIRMED_HYPOTHESIS`，`dream --prepare` 提示后续会话核验或清理。其他取值返回 `INVALID_ARGUMENT`。",
			)},
			{Name: "--anchors", Value: "LIST", Description: loc(
				"Optional comma-separated workspace-relative code anchors (<relPath>[#<symbol>][@<commit>]) written as `anchors: ...` for drift checking in `doctor --workspace` and `dream --prepare`.",
				"可选的逗号分隔代码工作区锚点（`<relPath>[#<symbol>][@<commit>]`），写为 `anchors: ...`，供 `doctor --workspace` 与 `dream --prepare` 检查代码漂移。",
			)},
			{Name: "--index-summary", Value: "TEXT", Description: loc(
				"Optional one-line summary appended as ' — <summary>' when adding a new [[link]] to MEMORY.md ## Index.",
				"可选的单行索引摘要，在向 MEMORY.md 的 ## Index 新增 [[链接]] 时以 ` — <摘要>` 追加。",
			)},
			{Name: "--project", Value: "NAME", Description: loc(
				"Optional project name written as `[project: <name>]` in MEMORY.md ## Index (also tags an existing bare index line idempotently). Use when the topic file name differs from the repository name.",
				"可选的项目名称，在 `MEMORY.md` 的 `## Index` 中写为 `[project: <name>]`（也会幂等补标既有的裸索引行）。主题文件名与仓库名不同时使用。",
			)},
			{Name: "--agent", Value: "NAME", Description: loc(
				"Agent name for provenance. Falls back to AGENT_MEMORY_AGENT, then unknown.",
				"用于溯源的 Agent 名称。依次回退到 `AGENT_MEMORY_AGENT` 和 `unknown`。",
			)},
			{Name: "--sid", Value: "ID", Description: loc(
				"Session id for provenance. Falls back to AGENT_MEMORY_SID and host session environment variables.",
				"用于溯源的会话 ID。回退到 `AGENT_MEMORY_SID` 及宿主会话环境变量。",
			)},
			{Name: "--json", Description: loc(
				"Return {transaction, commit, revision, sync, indexUpdated, entry, warnings?, conflictCandidates?} as JSON.",
				"以 JSON 返回 {transaction, commit, revision, sync, indexUpdated, entry, warnings?, conflictCandidates?}。",
			)},
		},
		Output: []localizedText{
			loc("Text: `transaction:`, `commit:`, `revision:`, `sync:`, `file:`, `line:`, `indexUpdated:` and optional `warning:` lines.", "文本：输出 `transaction:`、`commit:`、`revision:`、`sync:`、`file:`、`line:`、`indexUpdated:` 及可选 `warning:` 行。"),
			loc("JSON: {transaction, commit, revision, sync, indexUpdated, entry, warnings?, conflictCandidates?}.", "JSON：{transaction, commit, revision, sync, indexUpdated, entry, warnings?, conflictCandidates?}。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Entry appended and committed locally; background sync was started or skipped by configuration.", "条目已追加并在本地提交；后台同步已启动或因配置跳过。")},
			{Code: 1, Meaning: loc("INVALID_ARGUMENT, NOT_FOUND, NO_REPO, BUSY, LIMIT_EXCEEDED, IO_FAILED or GIT_FAILED.", "INVALID_ARGUMENT、NOT_FOUND、NO_REPO、BUSY、LIMIT_EXCEEDED、IO_FAILED 或 GIT_FAILED。")},
			{Code: 2, Meaning: loc("Missing <path> or --fact, unexpected argument, or an unknown flag.", "缺少 `<path>` 或 `--fact`、存在多余参数或未知选项。")},
		},
		Examples: []helpExample{
			{
				Command: `memctl add notes/arch.md --heading "Decisions" --fact "Use SQLite in WAL mode" --detail "PRAGMA journal_mode=WAL;" --index-summary "Architecture decisions" --agent claude-code --sid "$SESSION_ID"`,
				Note:    loc("Append a fact with a detail line to a topic file and idempotently ensure notes/arch is linked under ## Index in MEMORY.md.", "向主题文件追加带详情子行的事实，并在同一事务中幂等确保 `MEMORY.md` 的 `## Index` 包含 `[[notes/arch]]` 链接。"),
			},
			{
				Command: `memctl add MEMORY.md --heading "Preferences" --fact "Always run focused unit tests first" --json`,
				Note:    loc("Append a cross-project preference to a specific section in MEMORY.md and print JSON.", "向 `MEMORY.md` 指定小节追加跨项目偏好并输出 JSON。"),
			},
		},
		Notes: []localizedText{
			loc("Prefer `memctl add` for daily single-entry additions; use `memctl replace` or `memctl rm` to update or delete a single entry by id, and `memctl write` for full-file rewrites.", "日常新增单条记忆优先使用 `memctl add`；按 ID 修改或删除单条使用 `memctl replace` / `memctl rm`；整文件重写使用 `memctl write`。"),
			loc("Do not include `[source: ...]` or `[added: ...]` in `--fact`: memctl constructs them deterministically.", "不要在 `--fact` 中手写 `[source: ...]` 或 `[added: ...]`，它们由 memctl 确定性拼装。"),
			loc("A useful engineering or troubleshooting entry states the rule or conclusion, the evidence that proves it (command, probe output or code line) and the common pitfall. Multi-step recipes go into `--detail` lines indented by two spaces under the bullet; they belong to the entry and are searched by `entries`.", "工程规则与排障记忆建议写成「结论或规则 + 证明它成立的实测依据（命令、探针输出或代码行）+ 常见陷阱」。多步配方通过 `--detail` 写在条目下方缩进两个空格的子行中；子行归属该条目，并可被 `entries` 检索。"),
		},
		Related: []string{"entries", "read", "replace", "rm", "write", "mcp"},
	},
	{
		Name: "replace",
		Usage: []string{
			"memctl replace <path> (--id ENTRY_ID | --target-line RAW_LINE) --fact TEXT [--detail LINE ... | --clear-details] [--until YYYY-MM-DD | --clear-until] [--kind state|procedural|event] [--status verified|hypothesis] [--anchors LIST | --clear-anchors] [--verified] [--base FILE_REV] [--agent NAME] [--sid ID] [--json]",
		},
		Summary: loc("Replace one memory entry in place inside the repository lock.", "在仓库排他锁内原位替换单条记忆。"),
		Description: loc(
			"Rewrites one existing bullet entry in place without requiring a whole-file rewrite. Locates the entry by content-hashed `--id` or unique `--target-line`, preserves its original `added` date and custom metadata keys, deduplicate-appends the current session source URI, and keeps `detailLines`, `until`, `kind`, `status`, and `anchors` when omitted. Refuses baseline `kind: event` entries (`EVENT_PROTECTED`) and expired entries inside their 30-day hidden period (`DELETION_DEFERRED`).",
			"无需整文件重写即可在仓库排他锁内原位替换单条既有记忆。通过内容哈希 `--id` 或唯一匹配的 `--target-line` 定位目标条目，保留原 `added` 日期与自定义元数据键，去重追加当前会话来源 URI；省略 `detailLines`、`until`、`kind`、`status`、`anchors` 时保留原值。拒绝修改基线 `kind: event` 条目（`EVENT_PROTECTED`）以及未满 30 天隐藏期的到期条目（`DELETION_DEFERRED`）。",
		),
		Arguments: []helpItem{
			{Name: "<path>", Required: true, Description: loc(
				"Repository-relative Markdown file path.",
				"相对仓库根目录的 Markdown 文件路径。",
			)},
		},
		Flags: []helpItem{
			{Name: "--id", Value: "ENTRY_ID", Description: loc("Entry id to replace (mutually exclusive with --target-line).", "要替换的条目 ID（与 `--target-line` 二选一必填）。")},
			{Name: "--target-line", Value: "RAW_LINE", Description: loc("Exact baseline raw bullet line to replace (mutually exclusive with --id).", "要替换的基线原始行文本（与 `--id` 二选一必填）。")},
			{Name: "--fact", Value: "TEXT", Required: true, Description: loc("Replacement single-line fact text without hand-written metadata.", "替换后的单行事实正文，不含手写元数据。")},
			{Name: "--detail", Value: "LINE", Description: loc("Repeatable replacement detail line (mutually exclusive with --clear-details). Omit both to keep existing detail lines.", "可重复的替换详情子行（与 `--clear-details` 互斥）。均省略时保留原详情子行。")},
			{Name: "--clear-details", Description: loc("Remove all detail lines from the entry.", "清空该条目的全部详情子行。")},
			{Name: "--until", Value: "YYYY-MM-DD", Description: loc("Set or update expiration date (mutually exclusive with --clear-until).", "设置或更新到期日期（与 `--clear-until` 互斥）。")},
			{Name: "--clear-until", Description: loc("Clear the `until` metadata.", "清除 `until` 到期元数据。")},
			{Name: "--kind", Value: "state|procedural|event", Description: loc("Override lifecycle kind. Baseline `kind: event` targets remain EVENT_PROTECTED.", "覆盖生命周期类别；基线已为 `kind: event` 的条目仍受 `EVENT_PROTECTED` 保护。")},
			{Name: "--status", Value: "verified|hypothesis", Description: loc("Override verification status.", "覆盖验证状态。")},
			{Name: "--anchors", Value: "LIST", Description: loc("Comma-separated code anchors (mutually exclusive with --clear-anchors).", "逗号分隔的代码锚点列表（与 `--clear-anchors` 互斥）。")},
			{Name: "--clear-anchors", Description: loc("Clear the `anchors` metadata.", "清除 `anchors` 元数据。")},
			{Name: "--verified", Description: loc("Stamp `verified: <today>` while preserving the original `added` date.", "保留原 `added` 日期并写入 `verified: <today>`。")},
			{Name: "--base", Value: "FILE_REV", Description: loc("Optional fileRevision precondition (returns REVISION_MISMATCH if stale).", "可选的单文件 `fileRevision` 基线校验（过期返回 `REVISION_MISMATCH`）。")},
			{Name: "--agent", Value: "NAME", Description: loc("Agent name for provenance.", "用于溯源的 Agent 名称。")},
			{Name: "--sid", Value: "ID", Description: loc("Session id for provenance.", "用于溯源的会话 ID。")},
			{Name: "--json", Description: loc("Return {transaction, commit, revision, sync, entry, warnings?, conflictCandidates?} as JSON.", "以 JSON 返回 {transaction, commit, revision, sync, entry, warnings?, conflictCandidates?}。")},
		},
		Output: []localizedText{
			loc("Text: `transaction:`, `commit:`, `revision:`, `sync:`, `file:`, `line:`, `id:` and optional `warning:` lines.", "文本：输出 `transaction:`、`commit:`、`revision:`、`sync:`、`file:`、`line:`、`id:` 及可选 `warning:` 行。"),
			loc("JSON: {transaction, commit, revision, sync, entry, warnings?, conflictCandidates?}.", "JSON：{transaction, commit, revision, sync, entry, warnings?, conflictCandidates?}。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Entry replaced and committed locally.", "条目已原位替换并提交。")},
			{Code: 1, Meaning: loc("NOT_FOUND, EVENT_PROTECTED, DELETION_DEFERRED, REVISION_MISMATCH, INVALID_ARGUMENT, LIMIT_EXCEEDED or BUSY.", "NOT_FOUND、EVENT_PROTECTED、DELETION_DEFERRED、REVISION_MISMATCH、INVALID_ARGUMENT、LIMIT_EXCEEDED 或 BUSY。")},
			{Code: 2, Meaning: loc("Missing path/locator/--fact or conflicting flags.", "缺少路径、定位参数或 `--fact`，或选项冲突。")},
		},
		Examples: []helpExample{
			{Command: `memctl replace notes/arch.md --id sha256:... --fact "Use WAL mode with synchronous=NORMAL" --verified --json`, Note: loc("Update a state entry in place and stamp verified.", "原位更新状态条目并盖章 verified。")},
		},
		Related: []string{"add", "rm", "entries", "write", "mcp"},
	},
	{
		Name: "rm",
		Usage: []string{
			"memctl rm <path> (--id ENTRY_ID | --target-line RAW_LINE) [--reason TEXT] [--base FILE_REV] [--force-delete-event] [--agent NAME] [--sid ID] [--json]",
		},
		Summary: loc("Delete one memory entry and its detail lines inside the repository lock.", "在仓库排他锁内删除单条记忆及其详情子行。"),
		Description: loc(
			"Removes one bullet entry together with all of its indented `detailLines` inside the repository exclusive lock. Enforces the 30-day hidden period (`DELETION_DEFERRED`) and protects `kind: event` entries (`EVENT_PROTECTED`) unless `--force-delete-event` is passed.",
			"在仓库排他锁内连同所有缩进 `detailLines` 整块删除单条记忆条目。执行 30 天到期隐藏期检查（`DELETION_DEFERRED`），并在未传 `--force-delete-event` 时保护 `kind: event` 条目（`EVENT_PROTECTED`）。",
		),
		Arguments: []helpItem{
			{Name: "<path>", Required: true, Description: loc(
				"Repository-relative Markdown file path.",
				"相对仓库根目录的 Markdown 文件路径。",
			)},
		},
		Flags: []helpItem{
			{Name: "--id", Value: "ENTRY_ID", Description: loc("Entry id to delete (mutually exclusive with --target-line).", "要删除的条目 ID（与 `--target-line` 二选一必填）。")},
			{Name: "--target-line", Value: "RAW_LINE", Description: loc("Exact baseline raw bullet line to delete (mutually exclusive with --id).", "要删除的基线原始行文本（与 `--id` 二选一必填）。")},
			{Name: "--reason", Value: "TEXT", Description: loc("Optional single-line deletion reason recorded in the commit `Reason:` trailer.", "可选的单行删除原因，记录在提交说明的 `Reason:` trailer 中。")},
			{Name: "--base", Value: "FILE_REV", Description: loc("Optional fileRevision precondition.", "可选的单文件 `fileRevision` 基线校验。")},
			{Name: "--force-delete-event", Description: loc("Allow deleting a `kind: event` entry deliberately (CLI only; never exposed on MCP).", "允许显式删除 `kind: event` 条目（仅 CLI 可用，MCP 不开放）。")},
			{Name: "--agent", Value: "NAME", Description: loc("Agent name for provenance.", "用于溯源的 Agent 名称。")},
			{Name: "--sid", Value: "ID", Description: loc("Session id for provenance.", "用于溯源的会话 ID。")},
			{Name: "--json", Description: loc("Return {transaction, commit, revision, sync, changedFiles} as JSON.", "以 JSON 返回 {transaction, commit, revision, sync, changedFiles}。")},
		},
		Output: []localizedText{
			loc("Text: `transaction:`, `commit:`, `revision:` and `sync:` lines.", "文本：输出 `transaction:`、`commit:`、`revision:` 与 `sync:` 行。"),
			loc("JSON: {transaction, commit, revision, sync, changedFiles}.", "JSON：{transaction, commit, revision, sync, changedFiles}。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Entry deleted and committed locally.", "条目已删除并提交。")},
			{Code: 1, Meaning: loc("NOT_FOUND, EVENT_PROTECTED, DELETION_DEFERRED, REVISION_MISMATCH, INVALID_ARGUMENT or BUSY.", "NOT_FOUND、EVENT_PROTECTED、DELETION_DEFERRED、REVISION_MISMATCH、INVALID_ARGUMENT 或 BUSY。")},
			{Code: 2, Meaning: loc("Missing path/locator or conflicting flags.", "缺少路径或定位参数，或选项冲突。")},
		},
		Examples: []helpExample{
			{Command: `memctl rm notes/arch.md --id sha256:... --reason "superseded by v2"`, Note: loc("Remove a stale entry with a commit reason.", "删除过时条目并记录提交原因。")},
		},
		Related: []string{"add", "replace", "entries", "write", "mcp"},
	},
	{
		Name:    "write",
		Usage:   []string{"memctl write <path> --base REV --stdin [--agent NAME] [--sid ID] [--force-delete-event]"},
		Summary: loc("Write a memory file with a baseline check.", "按修订基线受管写入记忆文件。"),
		Description: loc(
			"Managed whole-file write. Prefer `memctl add` for daily single-entry additions so you do not need a prior read or `--base` revision; use `memctl write` when rewriting, reordering or deleting existing lines. Reads the complete new file text from stdin, verifies that the current file still matches the --base revision, applies the write atomically, creates one local Git commit, and starts a best-effort background sync unless disabled. A stale baseline returns REVISION_MISMATCH and changes nothing. A write that deletes an entry marked `kind: event`, or changes its fact text or `added` date, returns EVENT_PROTECTED unless `--force-delete-event` is set; moving the entry unchanged to another file is not a deletion. Indented lines directly under a bullet are that entry's detail lines. stdin is raw file text, not Hook JSON.",
			"整文件受管写入。日常新增单条记忆优先使用无需基线的 `memctl add`；仅在重写、重排或删除既有内容时使用 `memctl write`。从 stdin 读取完整的新文件文本，校验当前文件是否仍与 `--base` 修订一致，然后原子写入并生成一个本地 Git 提交，最后尽力尝试后台同步（可关闭）。旧基线返回 REVISION_MISMATCH，且不修改任何内容。删除标记 `kind: event` 的条目，或修改其事实正文、`added` 日期时返回 `EVENT_PROTECTED`，除非显式传入 `--force-delete-event`；将条目原样迁移到其他文件不算删除。紧随条目下方的缩进行属于该条目的详情子行。stdin 是原始文件文本，不是 Hook JSON。",
		),
		Arguments: []helpItem{
			{Name: "<path>", Required: true, Description: loc(
				"Repository-relative file path.",
				"相对仓库根目录的文件路径。",
			)},
		},
		Flags: []helpItem{
			{Name: "--base", Value: "REV", Required: true, Description: loc(
				"fileRevision from `read --raw --json`, or `absent` when creating a new file.",
				"`read --raw --json` 返回的 fileRevision；创建新文件时使用 `absent`。",
			)},
			{Name: "--stdin", Required: true, Description: loc(
				"Read the new file text from stdin. The flag is required even for empty files.",
				"从 stdin 读取新文件文本。即使写入空文件也必须提供该参数。",
			)},
			{Name: "--agent", Value: "NAME", Description: loc(
				"Agent name for provenance. Falls back to AGENT_MEMORY_AGENT, then unknown.",
				"用于溯源的 Agent 名称。依次回退到 `AGENT_MEMORY_AGENT` 和 `unknown`。",
			)},
			{Name: "--sid", Value: "ID", Description: loc(
				"Session id for provenance. Falls back to AGENT_MEMORY_SID.",
				"用于溯源的会话 ID。回退到 `AGENT_MEMORY_SID`。",
			)},
			{Name: "--force-delete-event", Description: loc(
				"Explicitly allow this write to delete or rewrite entries marked `kind: event`. Without it such a write returns EVENT_PROTECTED and changes nothing.",
				"显式允许本次写入删除或改写标记 `kind: event` 的条目。不传时此类写入返回 `EVENT_PROTECTED`，且不修改任何内容。",
			)},
		},
		Input: []localizedText{
			loc("Raw file text on stdin, at most 2 MiB. Bytes and trailing newline are preserved.", "stdin 上的原始文件文本，最多 2 MiB；保留字节内容和结尾换行。"),
		},
		Output: []localizedText{
			loc("`transaction:`, `commit:`, `revision:` and `sync:` lines.", "输出 `transaction:`、`commit:`、`revision:` 和 `sync:` 行。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Committed locally; background sync was started or skipped by configuration.", "已在本地提交；后台同步已启动或因配置跳过。")},
			{Code: 1, Meaning: loc("REVISION_MISMATCH, EVENT_PROTECTED, DELETION_DEFERRED, NO_REPO, INVALID_PATH, LIMIT_EXCEEDED, IO_FAILED or GIT_FAILED.", "REVISION_MISMATCH、EVENT_PROTECTED、DELETION_DEFERRED、NO_REPO、INVALID_PATH、LIMIT_EXCEEDED、IO_FAILED 或 GIT_FAILED。")},
			{Code: 2, Meaning: loc("Missing <path>, --base or --stdin, or an unknown flag.", "缺少 `<path>`、`--base` 或 `--stdin`，或存在未知选项。")},
		},
		Examples: []helpExample{
			{
				Command: `memctl read MEMORY.md --raw --json`,
				Note:    loc("Read the current lossless file and take fileRevision from the JSON output.", "读取当前无损文件原文，并从 JSON 输出中取 fileRevision。"),
			},
			{
				Command: `printf '# Topic\n\n- new entry\n' | memctl write notes/topic.md --base absent --stdin --agent my-agent --sid "$SESSION_ID"`,
				Note:    loc("New project facts go to notes/<topic>.md; --base absent creates the file. Replace it with a fileRevision when updating an existing file, and add the [[link]] to the MEMORY.md index.", "项目事实写入 `notes/<topic>.md`；`--base absent` 表示新建文件。更新已有文件时改用它的 fileRevision，并在 `MEMORY.md` 索引中补 `[[链接]]`。"),
			},
		},
		Notes: []localizedText{
			loc("Do not use shell redirection to edit files inside the repository; that bypasses the baseline and commit protocol.", "不要用 shell 重定向直接编辑仓库内文件；这会绕过基线校验和提交协议。"),
			loc("Set AGENT_MEMORY_BACKGROUND=0 to keep the write local. The commit is still created.", "设置 `AGENT_MEMORY_BACKGROUND=0` 可只做本地写入，仍会创建提交。"),
		},
		Related: []string{"read", "sync", "recover"},
	},
	{
		Name: "sync",
		Usage: []string{
			"memctl sync",
			"memctl sync --wait",
			"memctl sync --capture [--wait]",
			"memctl sync --corpus-only [--stdin] [--agy] [--agent NAME] [--sid ID] [--transcript PATH]",
			"memctl sync --agy",
			"memctl sync --agent NAME --sid ID --stdin --transcript PATH",
		},
		Summary: loc("Synchronize with the remote, or capture serial external edits.", "同步远端，或接收在 memctl 之外完成的编辑。"),
		Description: loc(
			"With no mode, starts a detached best-effort background sync and returns immediately with empty stdout; this is the automatic Hook path. `--wait` runs the remote sync in the foreground and reports the result. `--capture` commits edits made serially outside memctl, then starts background sync unless `--wait` is also set. Capture is refused while Git is in a merge, rebase, revert or cherry-pick state. `--agy` prints `{\"decision\":\"\"}` for Antigravity hooks. Every mode also distills the current session log into the local corpus cache when a transcript path is available: `--transcript` wins, otherwise the Hook JSON field `transcript_path` is used. Distillation is deterministic, redacted, bounded and never changes the exit code; AGENT_MEMORY_CORPUS=0 disables it.",
			"不带模式时启动一个分离的后台同步并立即返回，stdout 为空；这是自动 Hook 路径，尽力执行，不等待结果。`--wait` 在前台执行远端同步并报告结果。`--capture` 提交在 memctl 之外串行完成的编辑，然后启动后台同步；同时提供 `--wait` 时改为前台同步。Git 处于 merge、rebase、revert 或 cherry-pick 状态时拒绝 `--capture`。`--agy` 为 Antigravity Hook 输出 `{\"decision\":\"\"}`。所有模式在能取得会话日志路径时，还会把当前会话日志确定性蒸馏进本地会话摘要缓存：`--transcript` 优先，否则使用 Hook JSON 的 `transcript_path`。蒸馏是确定性、已脱敏、有界的，且从不改变退出码；`AGENT_MEMORY_CORPUS=0` 可关闭。",
		),
		Flags: []helpItem{
			{Name: "--wait", Description: loc(
				"Run the remote sync in the foreground and report branch, head, remote/local state, reason and ahead/behind.",
				"在前台执行远端同步，输出 branch、head、remote/local 状态、原因、conflict 和 ahead/behind。",
			)},
			{Name: "--capture", Description: loc(
				"Capture and commit serial external edits. Prints `nothing to capture` when the tree is clean.",
				"接收并提交在 memctl 之外串行完成的编辑。工作树干净时输出 `nothing to capture`。",
			)},
			{Name: "--corpus-only", Description: loc(
				"Only distill the current session transcript into the local corpus cache without running Git or remote synchronization (used by PreCompact hooks). Cannot be combined with --wait or --capture.",
				"仅将当前会话日志蒸馏进本地会话摘要缓存，不执行 Git 或远端同步（供 PreCompact Hook 使用）。不能与 `--wait` 或 `--capture` 联用。",
			)},
			{Name: "--stdin", Description: loc(
				"Read at most 1 MiB of Hook JSON and use its session id. Invalid JSON exits 2.",
				"读取最多 1 MiB 的 Hook JSON 并使用其中的会话 ID。JSON 无效时返回 2。",
			)},
			{Name: "--agy", Description: loc(
				"Print `{\"decision\":\"\"}`, the Antigravity Stop hook envelope (also emitted when skipping a subagent/workflow invocation).",
				"输出 `{\"decision\":\"\"}`，即 Antigravity Stop Hook envelope（跳过子智能体或工作流调用时同样输出）。",
			)},
			{Name: "--agent", Value: "NAME", Description: loc("Agent name for capture provenance.", "capture 溯源使用的 Agent 名称。")},
			{Name: "--sid", Value: "ID", Description: loc("Session id for capture provenance.", "capture 溯源使用的会话 ID。")},
			{Name: "--transcript", Value: "PATH", Description: loc(
				"Absolute path of the host session log to distill into the local corpus cache. Takes precedence over the Hook JSON transcript_path.",
				"要蒸馏进本地会话摘要缓存的宿主会话日志绝对路径。优先于 Hook JSON 中的 `transcript_path`。",
			)},
		},
		Output: []localizedText{
			loc("Default: empty stdout; failures are reported on stderr and still exit 0 for the Hook path.", "默认：stdout 为空；失败写入 stderr，Hook 路径仍返回 0。"),
			loc("No digest is printed: the distilled session digest is written to $STATE/repos/<repoId>/cache/corpus/ and never leaves the machine except through the current agent's context in a later `dream --prepare`.", "不输出摘要：蒸馏结果写入 `$STATE/repos/<repoId>/cache/corpus/`，除后续 `dream --prepare` 经当前 Agent 上下文外不离开本机。"),
			loc("--wait: branch, head, remote, local, reason, conflict and ahead/behind when available.", "`--wait`：输出 branch、head、remote、local、reason、conflict，以及可用时的 ahead/behind。"),
			loc("--capture: transaction, commit, revision, changed and sync.", "`--capture`：输出 transaction、commit、revision、changed 和 sync。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Background sync was started or attempted (a failure is reported on stderr), capture completed, or foreground sync succeeded.", "后台同步已启动或已尝试（失败写入 stderr），`--capture` 已完成，或前台同步成功。")},
			{Code: 1, Meaning: loc("--wait or --capture failed with a stable error code.", "`--wait` 或 `--capture` 失败，并返回稳定错误码。")},
			{Code: 2, Meaning: loc("Invalid Hook JSON, unknown argument, or missing flag value.", "Hook JSON 无效、存在未知选项或缺少选项值。")},
		},
		Examples: []helpExample{
			{Command: "memctl sync --wait", Note: loc("Foreground sync; inspect the exit code and remote state.", "前台同步；检查退出码和远端状态。")},
			{Command: "memctl sync --capture --agent my-agent --sid \"$SESSION_ID\"", Note: loc("Commit serial edits made outside memctl.", "提交在 memctl 之外串行完成的编辑。")},
		},
		Notes: []localizedText{
			loc("Use `write` for memory edits. Capture is not a replacement for the managed write path.", "记忆编辑使用 `write`；`--capture` 不能替代受管写入路径。"),
			loc("Hooks should not pass --wait; use foreground sync only from an interactive or scripted caller that can wait.", "Hook 不应传 `--wait`；只有能等待的交互式或脚本调用才使用前台同步。"),
		},
		Related: []string{"write", "end", "resolve"},
	},
	{
		Name:    "end",
		Usage:   []string{"memctl end [--agent NAME] [--sid ID] [--stdin] [--transcript PATH]"},
		Summary: loc("Trigger session-end synchronization.", "触发会话结束同步。"),
		Description: loc(
			"SessionEnd Hook. Starts a detached background sync, consumes an optional bounded Hook payload and exits without waiting for Git or the network. It is idempotent, does not release the repository lock and does not mark a session as closed. Turn-level durability belongs to `sync`; `end` is for host session shutdown.",
			"SessionEnd Hook。启动分离的后台同步，有界读取可选的 Hook JSON，然后立即返回，不等待 Git 或网络。该命令幂等，不释放仓库锁，也不把会话标记为关闭。回合级耐久性由 `sync` 负责，`end` 只用于宿主会话退出。",
		),
		Flags: []helpItem{
			{Name: "--stdin", Description: loc("Consume at most 1 MiB of Hook JSON. Invalid JSON exits 2.", "消费最多 1 MiB 的 Hook JSON。JSON 无效时返回 2。")},
			{Name: "--agent", Value: "NAME", Description: loc("Agent name recorded in the session digest source tag and the session identity for capture provenance.", "会话摘要来源标签中的 Agent 名称，同时作为 capture 溯源的会话身份。")},
			{Name: "--sid", Value: "ID", Description: loc("Session id recorded in the session digest source tag. Falls back to AGENT_MEMORY_SID, DSH_HOOK_SESSION_ID, DSH_SESSION_ID, PI_SESSION_ID, DELTA_CURRENT_THREAD_ID, ANTIGRAVITY_CONVERSATION_ID, then Hook JSON.", "会话摘要来源标签中的会话 ID。依次回退到 `AGENT_MEMORY_SID`、`DSH_HOOK_SESSION_ID`、`DSH_SESSION_ID`、`PI_SESSION_ID`、`DELTA_CURRENT_THREAD_ID`、`ANTIGRAVITY_CONVERSATION_ID` 和 Hook JSON。")},
			{Name: "--transcript", Value: "PATH", Description: loc("Absolute path of the host session log to distill into the local corpus cache. Takes precedence over the Hook JSON transcript_path.", "要蒸馏进本地会话摘要缓存的宿主会话日志绝对路径。优先于 Hook JSON 中的 `transcript_path`。")},
		},
		Output: []localizedText{
			loc("Empty stdout.", "stdout 为空。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Background sync was started or attempted; failures are reported on stderr and do not block the host.", "后台同步已启动或已尝试；失败写入 stderr，不阻断宿主。")},
			{Code: 2, Meaning: loc("Invalid Hook JSON or unknown argument.", "Hook JSON 无效或存在未知选项。")},
		},
		Examples: []helpExample{
			{Command: "memctl end --stdin --agent claude-code --sid \"$AGENT_MEMORY_SID\"", Note: loc("Host SessionEnd hook.", "宿主 SessionEnd Hook。")},
		},
		Notes: []localizedText{
			loc("A crash or SIGKILL can skip end. The next `start` or `sync` retries the sync.", "崩溃或 SIGKILL 可能跳过 end；下一次 `start` 或 `sync` 会重试同步。"),
			loc("When a transcript path is available the session log is distilled into the local corpus cache before the detached sync starts. AGENT_MEMORY_CORPUS=0 disables it; a missing or unreadable log is skipped.", "能取得会话日志路径时，会先把会话日志蒸馏进本地会话摘要缓存，再启动分离同步。`AGENT_MEMORY_CORPUS=0` 可关闭；日志缺失或不可读时静默跳过。"),
			loc("Do not use `end` to release locks or abort Git operations; it does neither.", "不要用 `end` 释放锁或中止 Git 操作；它两者都不做。"),
		},
		Related: []string{"sync", "start"},
	},
	{
		Name:    "start",
		Usage:   []string{"memctl start [--agent NAME] [--sid ID] [--stdin] [--json] [--agy] [--instructions full|minimal|none]"},
		Summary: loc("SessionStart hook: sync and inject context.", "SessionStart Hook：同步并注入上下文。"),
		Description: loc(
			"SessionStart Hook. Checks a 30s local sync freshness fast-path (returning `sync=cached` when already synced and HEAD is unchanged), uses bounded 2.5s single-flight lock coalescing when a remote sync is in flight, builds the metadata-projected memory context (16 KiB total / 12 unrelated index lines; single-root 6 KiB & 15 items project dashboard or multi-root pointer-only summary), and writes it to stdout. Plain text is the default; `--json` emits the hookSpecificOutput envelope for SessionStart; `--agy` emits the Antigravity injectSteps envelope. Diagnostics go to stderr, so stdout contains only context or one JSON object.",
			"SessionStart Hook。先检查 30 秒本机同步新鲜度快速路径（已同步且 HEAD 未变时直接输出 `sync=cached`），远端同步并发冲突时采用 2.5 秒有界单飞等待合并，随后按只读元数据投影构建记忆上下文（总上限 16 KiB / 12 条无关索引；单工作区 6 KiB 与 15 条项目仪表盘，多工作区输出仅指针摘要）并写入 stdout。默认输出纯文本；`--json` 输出 SessionStart 的 hookSpecificOutput envelope；`--agy` 输出 Antigravity 的 injectSteps envelope。诊断写入 stderr，stdout 只包含上下文或单个 JSON 对象。",
		),
		Flags: []helpItem{
			{Name: "--agent", Value: "NAME", Description: loc("Agent name for session identity.", "用于会话身份的 Agent 名称。")},
			{Name: "--sid", Value: "ID", Description: loc("Session id. Falls back to AGENT_MEMORY_SID, DSH_HOOK_SESSION_ID, DSH_SESSION_ID, PI_SESSION_ID, DELTA_CURRENT_THREAD_ID, ANTIGRAVITY_CONVERSATION_ID, then Hook JSON.", "会话 ID。依次回退到 `AGENT_MEMORY_SID`、`DSH_HOOK_SESSION_ID`、`DSH_SESSION_ID`、`PI_SESSION_ID`、`DELTA_CURRENT_THREAD_ID`、`ANTIGRAVITY_CONVERSATION_ID` 和 Hook JSON。")},
			{Name: "--stdin", Description: loc("Read at most 1 MiB of Hook JSON. Invalid JSON exits 2.", "读取最多 1 MiB 的 Hook JSON。JSON 无效时返回 2。")},
			{Name: "--json", Description: loc("Emit the SessionStart hookSpecificOutput envelope.", "输出 SessionStart 的 hookSpecificOutput envelope。")},
			{Name: "--agy", Description: loc("Emit the Antigravity injectSteps envelope (outputs `{\"injectSteps\":[]}` when skipping a subagent/workflow invocation unless AGENT_MEMORY_INCLUDE_SUBAGENTS=1).", "输出 Antigravity 的 injectSteps envelope（未设 `AGENT_MEMORY_INCLUDE_SUBAGENTS=1` 且为子智能体或工作流调用时跳过并输出 `{\"injectSteps\":[]}`）。")},
			{Name: "--instructions", Value: "MODE", Description: loc("Embedded instructions profile: `full` (default), `minimal` (compact safety boundary + `--sid`/skill pointer), or `none` (omit embedded block; `$STATE/INSTRUCTIONS.md` still applies). Overrides `AGENT_MEMORY_INSTRUCTIONS` and `$STATE/config.json`.", "内嵌指引档位：`full`（默认）、`minimal`（精简安全边界与 `--sid`/Skill 提示）或 `none`（省略内嵌块，`$STATE/INSTRUCTIONS.md` 仍生效）。优先于 `AGENT_MEMORY_INSTRUCTIONS` 与 `$STATE/config.json`。")},
		},
		Output: []localizedText{
			loc("Plain text context, or one JSON object with --json/--agy. No Git output on stdout.", "纯文本上下文，或带 `--json`/`--agy` 的单个 JSON 对象。stdout 不混入 Git 输出。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Hook invocation completed; a repository or sync failure is reported without blocking the host. Manual invocation also returns 0 on success.", "Hook 调用已结束；仓库或同步失败只报告，不阻断宿主。手工调用成功时也返回 0。")},
			{Code: 1, Meaning: loc("Manual invocation (no --stdin) could not read the repository or sync.", "手工调用（未带 `--stdin`）无法读取仓库，或同步失败。")},
			{Code: 2, Meaning: loc("Unknown flag or invalid Hook JSON.", "存在未知选项或 Hook JSON 无效。")},
		},
		Examples: []helpExample{
			{Command: "memctl start --agent claude-code --sid \"$AGENT_MEMORY_SID\" --stdin --json", Note: loc("Host SessionStart hook with Hook JSON on stdin.", "宿主 SessionStart Hook，stdin 传入 Hook JSON。")},
			{Command: "memctl start --agent my-agent", Note: loc("Manual call; failures return 1.", "手工调用；失败返回 1。")},
		},
		Notes: []localizedText{
			loc("A missing repository reports NO_REPO with a `memctl init` hint. Do not ignore it in a host hook without a reason.", "仓库缺失时报告 NO_REPO 并提示运行 `memctl init`。宿主 Hook 中没有理由时不要忽略该提示。"),
			loc("Without a stable session id the context is still injected, but the source tag is unavailable and cross-process dedupe is disabled.", "缺少稳定会话 ID 时仍会注入上下文，但来源标签不可用，且不做跨进程去重。"),
		},
		Related: []string{"context", "pull", "tag", "wrap", "install"},
	},
	{
		Name:    "context",
		Usage:   []string{"memctl context [--once] [--agent NAME] [--sid ID] [--stdin] [--json] [--instructions full|minimal|none]"},
		Summary: loc("UserPromptSubmit hook: sync and inject context.", "UserPromptSubmit Hook：同步并注入上下文。"),
		Description: loc(
			"UserPromptSubmit Hook. Runs the same synchronization flow as start and injects context for the current turn. `--once` suppresses repeated body output after a successful injection in this session, but the sync still runs. The JSON envelope uses the UserPromptSubmit event name.",
			"UserPromptSubmit Hook。使用与 start 相同的同步流程，并为当前回合注入上下文。`--once` 在本会话成功注入后抑制重复正文输出，但同步仍会尝试。JSON envelope 使用 UserPromptSubmit 事件名。",
		),
		Flags: []helpItem{
			{Name: "--once", Description: loc("Suppress repeated context body after a successful injection.", "成功注入后抑制重复的上下文正文。")},
			{Name: "--agent", Value: "NAME", Description: loc("Agent name for session identity.", "用于会话身份的 Agent 名称。")},
			{Name: "--sid", Value: "ID", Description: loc("Session id; same fallback order as start.", "会话 ID；回退顺序与 start 相同。")},
			{Name: "--stdin", Description: loc("Read at most 1 MiB of Hook JSON. Invalid JSON exits 2.", "读取最多 1 MiB 的 Hook JSON。JSON 无效时返回 2。")},
			{Name: "--json", Description: loc("Emit the UserPromptSubmit hookSpecificOutput envelope.", "输出 UserPromptSubmit 的 hookSpecificOutput envelope。")},
			{Name: "--instructions", Value: "MODE", Description: loc("Embedded instructions profile: `full` (default), `minimal`, or `none`. Same precedence as start (`--instructions` > `AGENT_MEMORY_INSTRUCTIONS` > `$STATE/config.json` > `full`).", "内嵌指引档位：`full`（默认）、`minimal` 或 `none`。优先级与 start 一致（`--instructions` > `AGENT_MEMORY_INSTRUCTIONS` > `$STATE/config.json` > `full`）。")},
		},
		Output: []localizedText{
			loc("Context text, one JSON object with --json, or empty stdout with --once after a successful injection.", "上下文文本；带 `--json` 时为单个 JSON 对象；成功注入后带 `--once` 时 stdout 可为空。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Hook invocation completed; failures are reported without blocking the host.", "Hook 调用已结束；失败只报告，不阻断宿主。")},
			{Code: 1, Meaning: loc("Manual invocation (no --stdin) could not read the repository or sync.", "手工调用（未带 `--stdin`）无法读取仓库，或同步失败。")},
			{Code: 2, Meaning: loc("Unknown flag or invalid Hook JSON.", "存在未知选项或 Hook JSON 无效。")},
		},
		Examples: []helpExample{
			{Command: "memctl context --once --agent claude-code --sid \"$AGENT_MEMORY_SID\" --stdin --json", Note: loc("Per-turn hook that injects once per session.", "每回合触发、每会话只注入一次正文的 Hook。")},
			{Command: "memctl context --agent my-agent", Note: loc("Manual call; failures return 1.", "手工调用；失败返回 1。")},
		},
		Notes: []localizedText{
			loc("Dedupe is keyed by agent and session id. Without a stable id, the body is not deduplicated across processes.", "去重键为 Agent 和会话 ID。缺少稳定 ID 时，不跨进程去重正文。"),
		},
		Related: []string{"start", "pull", "sync"},
	},
	{
		Name:    "pull",
		Usage:   []string{"memctl pull [--once] [--agent NAME] [--sid ID] [--stdin]"},
		Summary: loc("Silent hook synchronization.", "静默 Hook 同步。"),
		Description: loc(
			"Runs the same synchronization flow as start but writes nothing to stdout; use it when a host only needs the memory repository synchronized. `--once` is accepted. `--json` and `--agy` are not supported.",
			"使用与 start 相同的同步流程，但不向 stdout 写任何内容；适用于宿主只需要同步记忆仓库的场景。接受 `--once`，不支持 `--json` 和 `--agy`。",
		),
		Flags: []helpItem{
			{Name: "--once", Description: loc("Accepted for Hook symmetry.", "为保持 Hook 参数一致而接受。")},
			{Name: "--agent", Value: "NAME", Description: loc("Agent name for session identity.", "用于会话身份的 Agent 名称。")},
			{Name: "--sid", Value: "ID", Description: loc("Session id; same fallback order as start.", "会话 ID；回退顺序与 start 相同。")},
			{Name: "--stdin", Description: loc("Read at most 1 MiB of Hook JSON. Invalid JSON exits 2.", "读取最多 1 MiB 的 Hook JSON。JSON 无效时返回 2。")},
		},
		Output: []localizedText{
			loc("Empty stdout.", "stdout 为空。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Hook invocation completed; failures are reported without blocking the host.", "Hook 调用已结束；失败只报告，不阻断宿主。")},
			{Code: 1, Meaning: loc("Manual invocation (no --stdin) could not read the repository or sync.", "手工调用（未带 `--stdin`）无法读取仓库，或同步失败。")},
			{Code: 2, Meaning: loc("Unsupported --json/--agy, unknown flag or invalid Hook JSON.", "不支持 `--json`/`--agy`、存在未知选项或 Hook JSON 无效。")},
		},
		Examples: []helpExample{
			{Command: "memctl pull --agent claude-code --sid \"$AGENT_MEMORY_SID\" --stdin", Note: loc("Silent hook sync.", "静默 Hook 同步。")},
		},
		Notes: []localizedText{
			loc("Use `sync --wait` when you need a foreground result; pull never prints one.", "需要前台结果时使用 `sync --wait`；pull 不输出结果。"),
		},
		Related: []string{"start", "context", "sync"},
	},
	{
		Name:    "tag",
		Usage:   []string{"memctl tag [--agent NAME] [--sid ID]"},
		Summary: loc("Print the canonical session source URI.", "输出当前会话的规范来源 URI。"),
		Description: loc(
			"Prints `agent://<device>/<agent>/<sid>` for the current session. The agent comes from --agent or AGENT_MEMORY_AGENT; the device comes from AGENT_MEMORY_DEVICE or the hostname; the session id must come from --sid, AGENT_MEMORY_SID, DSH_HOOK_SESSION_ID, DSH_SESSION_ID, PI_SESSION_ID, DELTA_CURRENT_THREAD_ID or ANTIGRAVITY_CONVERSATION_ID. The command never reads stdin and never guesses a session from shared state.",
			"输出当前会话的 `agent://<device>/<agent>/<sid>`。Agent 取自 `--agent` 或 `AGENT_MEMORY_AGENT`，设备取自 `AGENT_MEMORY_DEVICE` 或主机名，会话 ID 必须来自 `--sid`、`AGENT_MEMORY_SID`、`DSH_HOOK_SESSION_ID`、`DSH_SESSION_ID`、`PI_SESSION_ID`、`DELTA_CURRENT_THREAD_ID` 或 `ANTIGRAVITY_CONVERSATION_ID`。命令不读取 stdin，也不从共享状态推测会话。",
		),
		Flags: []helpItem{
			{Name: "--agent", Value: "NAME", Description: loc("Agent name; falls back to AGENT_MEMORY_AGENT.", "Agent 名称；回退到 `AGENT_MEMORY_AGENT`。")},
			{Name: "--sid", Value: "ID", Description: loc("Stable session id; required when no environment session id is set.", "稳定会话 ID；未设置环境会话 ID 时必填。")},
		},
		Output: []localizedText{
			loc("One URI line.", "一行 URI。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("URI printed.", "已输出 URI。")},
			{Code: 1, Meaning: loc("NO_SESSION_ID: no stable session id is available.", "NO_SESSION_ID：没有可用的稳定会话 ID。")},
			{Code: 2, Meaning: loc("Unknown argument or missing flag value.", "存在未知选项或缺少选项值。")},
		},
		Examples: []helpExample{
			{Command: "memctl tag --agent claude-code --sid \"$AGENT_MEMORY_SID\""},
			{Command: "memctl tag", Note: loc("Works only when AGENT_MEMORY_SID, DSH_HOOK_SESSION_ID, DSH_SESSION_ID, PI_SESSION_ID, DELTA_CURRENT_THREAD_ID or ANTIGRAVITY_CONVERSATION_ID is set.", "仅在设置了 `AGENT_MEMORY_SID`、`DSH_HOOK_SESSION_ID`、`DSH_SESSION_ID`、`PI_SESSION_ID`、`DELTA_CURRENT_THREAD_ID` 或 `ANTIGRAVITY_CONVERSATION_ID` 时可用。")},
		},
		Notes: []localizedText{
			loc("`wrap` exports AGENT_MEMORY_SID to its child, so a wrapped program can call tag without --sid.", "`wrap` 会向子进程导出 `AGENT_MEMORY_SID`，因此被包装程序可以不带 `--sid` 调用 `tag`。"),
		},
		Related: []string{"wrap", "write", "start"},
	},
	{
		Name:    "wrap",
		Usage:   []string{"memctl wrap [--agent NAME] [--sid ID] -- <command...>"},
		Summary: loc("Run a command with session identity and sync.", "以会话身份运行命令，并在前后同步。"),
		Description: loc(
			"Runs a child command with the session environment. Before the child starts, memctl attempts a bounded non-fatal sync. It then exports AGENT_MEMORY_SID, AGENT_MEMORY_AGENT, AGENT_MEMORY_DIR and AGENT_MEMORY_STATE, inherits stdio, forwards SIGINT/SIGTERM to the child, waits, and starts a best-effort background sync. The child's exit code is returned unchanged; a sync failure never overwrites it. argv is not re-split through a shell.",
			"在会话环境中运行子进程。子进程启动前尝试一次有界且不致命的同步，然后导出 `AGENT_MEMORY_SID`、`AGENT_MEMORY_AGENT`、`AGENT_MEMORY_DIR` 和 `AGENT_MEMORY_STATE`，继承 stdio，把 SIGINT 和 SIGTERM 转发给子进程；子进程结束后尽力启动后台同步。退出码原样取自子进程，同步失败不会覆盖它。命令行参数不经过 shell 重新拼接。",
		),
		Arguments: []helpItem{
			{Name: "<command...>", Required: true, Description: loc(
				"Command and arguments after the required `--` separator.",
				"必填 `--` 分隔符之后的命令和参数。",
			)},
		},
		Flags: []helpItem{
			{Name: "--agent", Value: "NAME", Description: loc("Agent name; falls back to AGENT_MEMORY_AGENT.", "Agent 名称；回退到 `AGENT_MEMORY_AGENT`。")},
			{Name: "--sid", Value: "ID", Description: loc("Session id; a random id is generated when omitted and no environment id exists.", "会话 ID；省略且环境变量中没有 ID 时生成随机 ID。")},
		},
		Input: []localizedText{
			loc("The child inherits stdin, stdout and stderr.", "子进程继承 stdin、stdout 和 stderr。"),
		},
		Output: []localizedText{
			loc("The child's output is passed through. Wrapper diagnostics and the source tag go to stderr.", "原样转发子进程的输出；包装器诊断和来源标签写入 stderr。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("The child exited 0.", "子进程退出码为 0。")},
			{Code: 1, Meaning: loc("The wrapper could not load configuration or start the child.", "包装器无法加载配置或启动子进程。")},
			{Code: 2, Meaning: loc("Missing `--`, missing command, or unknown wrapper flag.", "缺少 `--`、缺少命令，或存在未知的包装器选项。")},
		},
		Examples: []helpExample{
			{Command: "memctl wrap --agent claude-code -- claude", Note: loc("Run a host CLI with session identity.", "带会话身份运行宿主 CLI。")},
			{Command: "memctl wrap --agent my-agent --sid \"$AGENT_MEMORY_SID\" -- ./agent.sh --flag", Note: loc("Everything after `--` goes to the child unchanged.", "`--` 之后的内容原样传给子进程。")},
		},
		Notes: []localizedText{
			loc("Use `memctl wrap --help` for this page. Flags after `--` are not parsed by memctl.", "使用 `memctl wrap --help` 查看本页；`--` 之后的参数不由 memctl 解析。"),
		},
		Related: []string{"tag", "sync", "start"},
	},
	{
		Name: "resolve",
		Usage: []string{
			"memctl resolve [--json]",
			"memctl resolve --apply FILE --conflict ID [--json]",
			"memctl resolve --abort --conflict ID [--json]",
		},
		Summary: loc("Inspect, apply or abort a rebase conflict.", "查看冲突状态、应用解决结果或中止 rebase。"),
		Description: loc(
			"The default view prints the current conflict id, phase, upstream and replay commits, and each conflicted file with base/onto/replayed states. `--apply FILE` reads a JSON object with a non-empty baseRevision and a resolvedFiles array covering every conflicted path; each file has path, action (put or delete) and rawContent. `--abort` restores the original HEAD. The view, apply and abort modes are mutually exclusive. A successful apply may enter the next conflict stage; repeat the process until no conflict remains.",
			"默认视图输出当前冲突 ID、所处阶段、upstream 提交和待重放的提交，以及每个冲突文件在 base/onto/replayed 三方的状态。`--apply FILE` 读取 JSON 对象，要求非空 baseRevision 和覆盖每个冲突路径的 resolvedFiles 数组；每项包含 path、action（put 或 delete）和 rawContent。`--abort` 恢复原始 HEAD。查看、应用和中止模式互斥。应用成功后可能进入下一冲突阶段，需要重复执行，直到没有冲突。",
		),
		Flags: []helpItem{
			{Name: "--json", Description: loc("Print the view or outcome as JSON.", "以 JSON 输出视图或结果。")},
			{Name: "--apply", Value: "FILE", Description: loc("Apply a resolution JSON file. Use `-` only as a path character; stdin is not read.", "应用解决结果 JSON 文件。`-` 按普通路径字符处理，不读取 stdin。")},
			{Name: "--abort", Description: loc("Abort the captured conflict and restore the original HEAD.", "中止已捕获的冲突并恢复原始 HEAD。")},
			{Name: "--conflict", Value: "ID", Required: true, Description: loc("Conflict id from the view. Required with --apply and --abort.", "视图中的冲突 ID。与 `--apply` 或 `--abort` 一起使用时必填。")},
		},
		Input: []localizedText{
			loc(
				"For --apply, a JSON file with baseRevision and resolvedFiles, for example {\"baseRevision\":\"...\",\"resolvedFiles\":[{\"path\":\"MEMORY.md\",\"action\":\"put\",\"rawContent\":\"...\"}]}. action is put or delete; every conflicted path must be covered.",
				"`--apply` 的 JSON 文件包含 baseRevision 和 resolvedFiles，例如 {\"baseRevision\":\"...\",\"resolvedFiles\":[{\"path\":\"MEMORY.md\",\"action\":\"put\",\"rawContent\":\"...\"}]}。action 为 put 或 delete；必须覆盖每个冲突路径。",
			),
		},
		Output: []localizedText{
			loc("Text: head, remote, conflict id and file states.", "文本：head、remote、冲突 ID 和文件状态。"),
			loc("JSON: {conflictId, head, remoteState, conflict}.", "JSON：{conflictId, head, remoteState, conflict}。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("View, apply or abort completed; a next stage may still be pending.", "查看、应用或中止已完成；可能仍有下一阶段。")},
			{Code: 1, Meaning: loc("CONFLICT_STALE, INVALID_ARGUMENT, NOT_FOUND or GIT_FAILED.", "CONFLICT_STALE、INVALID_ARGUMENT、NOT_FOUND 或 GIT_FAILED。")},
			{Code: 2, Meaning: loc("Mutually exclusive modes, missing --conflict, or unknown argument.", "同时使用互斥模式、缺少 `--conflict`，或存在未知选项。")},
		},
		Examples: []helpExample{
			{Command: "memctl resolve --json", Note: loc("Inspect the current conflict.", "查看当前冲突。")},
			{Command: "memctl resolve --apply /tmp/resolution.json --conflict CONFLICT_ID", Note: loc("Apply a complete resolution.", "应用完整解决结果。")},
			{Command: "memctl resolve --abort --conflict CONFLICT_ID", Note: loc("Restore the original HEAD.", "恢复原始 HEAD。")},
		},
		Notes: []localizedText{
			loc("Do not run ordinary merge, rebase or revert commands while a captured conflict is active.", "已捕获冲突处于活动状态时，不要执行普通 merge、rebase 或 revert 命令。"),
			loc("Unsupported conflict types require manual handling; memctl does not claim a lossless one-click resolution.", "不支持的冲突类型需要人工处理；memctl 不提供一键无损解决。"),
		},
		Related: []string{"sync", "recover"},
	},
	{
		Name: "recover",
		Usage: []string{
			"memctl recover --status",
			"memctl recover --rollback",
		},
		Summary: loc("Inspect or roll back unfinished transactions.", "查看或回滚未完成事务。"),
		Description: loc(
			"Inspects transactions that memctl recorded but did not finish, or rolls them back to their pre-images. It does not take over an external merge, rebase or revert. Rollback refuses to overwrite a file that changed after the interruption and reports the path for manual handling.",
			"查看 memctl 已记录但未完成的事务，或将其回滚到前镜像。不接管外部的 merge、rebase 或 revert。若文件在中断后发生变化，回滚会拒绝覆盖，并报告该路径供人工处理。`--status` 与 `--rollback` 互斥，必须且只能提供其中一个。",
		),
		Flags: []helpItem{
			{Name: "--status", Description: loc("List unfinished transactions without writing. Exactly one of --status or --rollback is required.", "只列出未完成事务，不写文件。")},
			{Name: "--rollback", Description: loc("Roll back unfinished transactions. Exactly one of --status or --rollback is required.", "把未完成事务回滚到前镜像。")},
		},
		Output: []localizedText{
			loc("`no unfinished transactions`, or transaction id, start time, original head, resolution and affected files.", "输出 `no unfinished transactions`，或事务 ID、开始时间、原始 head、处理结果和受影响文件。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Status or rollback completed.", "查看或回滚已完成。")},
			{Code: 1, Meaning: loc("Recovery failed or the repository is busy.", "恢复失败，或仓库正忙。")},
			{Code: 2, Meaning: loc("Missing both modes, both modes, or an unknown flag.", "没有提供模式、同时提供两种模式，或存在未知选项。")},
		},
		Examples: []helpExample{
			{Command: "memctl recover --status", Note: loc("Check for interrupted work after a crash.", "崩溃后检查是否有中断的工作。")},
			{Command: "memctl recover --rollback", Note: loc("Restore pre-images when no conflicting edit exists.", "在没有冲突编辑时恢复前镜像。")},
		},
		Notes: []localizedText{
			loc("Run recovery before starting a new write when a previous process was interrupted.", "上一个进程被中断时，先恢复再开始新的写入。"),
		},
		Related: []string{"resolve", "doctor"},
	},
	{
		Name: "doctor",
		Usage: []string{
			"memctl doctor [--json] [--fix] [--workspace DIR [--all-projects]]",
			"memctl doctor --telemetry [--days N] [--json]",
		},
		Summary: loc("Diagnose the repository; optionally apply deterministic fixes or summarize local telemetry.", "诊断仓库，可选执行确定性修复或汇总本地遥测统计。"),
		Description: loc(
			"By default, runs a read-only diagnosis of dead links, orphan files, entry growth and runtime state. Pass `--workspace DIR` to also check `anchors:` and code references against a workspace checkout (`STALE_CODE_ANCHOR`). Pass `--telemetry` (with optional `--days N`, default 7) to summarize anonymized local search/read telemetry from `AGENT_MEMORY_STATE` without touching the repository. `--fix` applies only deterministic repairs through the managed transaction; currently this is recreating a missing entry file. Issues without a deterministic repair are not guessed. An error-level issue makes the command exit 1; warnings and info alone exit 0.",
			"默认执行只读诊断，检查死链、孤立文件、入口膨胀和运行状态。传入 `--workspace DIR` 可进一步对照代码工作区检查 `anchors:` 与代码引用漂移（`STALE_CODE_ANCHOR`）。传入 `--telemetry`（可选 `--days N`，默认 7）可只读汇总 `AGENT_MEMORY_STATE` 中的本地脱敏检索与读取遥测，不触碰仓库。`--fix` 只通过受管事务执行确定性修复，目前唯一的修复是重建缺失的入口文件；没有确定修复方式的问题不会被猜测处理。存在 error 级问题时返回 1，只有 warning 和 info 时返回 0。",
		),
		Flags: []helpItem{
			{Name: "--json", Description: loc("Print the diagnostic report or telemetry summary as JSON.", "以 JSON 输出诊断报告或遥测汇总。")},
			{Name: "--fix", Description: loc("Apply deterministic fixes and print the resulting report.", "执行确定性修复并输出修复后的报告。")},
			{Name: "--workspace", Value: "DIR", Description: loc("Optional code workspace directory for read-only `STALE_CODE_ANCHOR` checking (scoped to that workspace's project by default).", "可选的代码工作区目录，用于只读检查 `STALE_CODE_ANCHOR` 锚点漂移（默认仅检查归属该工作区项目的条目）。")},
			{Name: "--all-projects", Description: loc("Only with --workspace. Check `STALE_CODE_ANCHOR` across every project instead of scoping to the workspace project. Cannot be combined with --telemetry.", "仅用于 `--workspace`。跨全部项目检查 `STALE_CODE_ANCHOR`，而不是仅检查当前工作区项目；不能与 `--telemetry` 联用。")},
			{Name: "--telemetry", Description: loc("Summarize anonymized local search and read telemetry under AGENT_MEMORY_STATE.", "汇总 AGENT_MEMORY_STATE 下的本地脱敏检索与读取遥测指标。")},
			{Name: "--days", Value: "N", Description: loc("Only with --telemetry. Lookback window in days; defaults to 7.", "仅用于 `--telemetry`。回溯统计天数，默认 7。")},
		},
		Output: []localizedText{
			loc("Text: revision, checkedAt, counts and one line per issue with a suggestion (or telemetry window, rates, channels, topZeroHitTokens and hot-residency hints with --telemetry).", "文本：revision、checkedAt、计数，以及每个问题一行并附建议（使用 `--telemetry` 时输出统计窗口、命中率/改写率/检后点击率、渠道计数、零命中高频词与热驻留诊断）。"),
			loc("JSON: {revision, checkedAt, counts, issues}; with --fix also {report, result}; with --telemetry {days, since, until, totalSearches, totalReads, zeroHitSearches, zeroHitRate, queryReformulationRate, searchToReadRate, topZeroHitTokens, channelCounts, hotFilesZeroSearchHits?, highReadUnindexedOrUntaggedFiles?}.", "JSON：{revision, checkedAt, counts, issues}；带 `--fix` 时还有 {report, result}；带 `--telemetry` 时输出 {days, since, until, totalSearches, totalReads, zeroHitSearches, zeroHitRate, queryReformulationRate, searchToReadRate, topZeroHitTokens, channelCounts, hotFilesZeroSearchHits?, highReadUnindexedOrUntaggedFiles?}。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("No error-level issue remains (or telemetry summary printed).", "没有剩余的 error 级问题（或已输出遥测汇总）。")},
			{Code: 1, Meaning: loc("An error-level issue exists, or a fix failed with a stable error code.", "存在 error 级问题，或修复失败并返回稳定错误码。")},
			{Code: 2, Meaning: loc("Unknown flag or invalid flag combination/value.", "存在未知选项，或选项组合/取值无效。")},
		},
		Examples: []helpExample{
			{Command: "memctl doctor", Note: loc("Read-only diagnosis.", "只读诊断。")},
			{Command: "memctl doctor --json", Note: loc("Machine-readable report.", "机器可读报告。")},
			{Command: "memctl doctor --fix", Note: loc("Apply deterministic repairs only.", "仅执行确定性修复。")},
			{Command: "memctl doctor --telemetry --days 7 --json", Note: loc("Weekly anonymized search and read telemetry summary.", "近 7 天本地脱敏检索与读取遥测汇总。")},
		},
		Notes: []localizedText{
			loc("--fix binds the revision from the diagnosis it just ran. If the repository changed in between, the fix is rejected; rerun doctor.", "`--fix` 绑定刚刚执行的诊断修订。若期间仓库发生变化，修复会被拒绝；重新运行 doctor。"),
			loc("Warning-level review hints: UNCONFIRMED_HYPOTHESIS (unexpired `status: hypothesis` entries), STALE_HYPOTHESIS (unexpired `status: hypothesis` older than 21 days from effective recency date), STALE_CODE_ANCHOR (missing path, missing `#symbol`, or modified anchor when `--workspace` is passed), RESOLVED_CONDITION_ANCHOR (`!` condition anchor whose target path or symbol disappeared when `--workspace` is passed), CONTRADICTION_CANDIDATE (entries in active files or across MEMORY.md and same-project topic files sharing high-IDF technical identifiers with divergent clause-local values or opposite polarity; archives excluded), COLD_ARCHIVE_HOT_LEAK (root index linking archive notes or hot-prefix archive/history filenames), BARE_INDEX_LINK (MEMORY.md `## Index` bullet missing a summary after `[[target]]`), ENTRY_LINE_BLOAT (unexpired non-index active fact over 600 bytes; archives excluded), TOPIC_BLOAT (active topic file over 150 lines or 16 KiB; archive over 400 lines or 48 KiB) and NEAR_DUPLICATE (entries with token Jaccard >= 0.75, at most 50 pairs listed); none changes the exit code.", "警告级复核提示：UNCONFIRMED_HYPOTHESIS（未过期的 `status: hypothesis` 条目）、STALE_HYPOTHESIS（距有效近度日期超过 21 天的未验证假设）、STALE_CODE_ANCHOR（传入 `--workspace` 时路径缺失、符号缺失或锚点代码已变更）、RESOLVED_CONDITION_ANCHOR（传入 `--workspace` 时 `!` 条件锚点目标路径或符号已消失）、CONTRADICTION_CANDIDATE（活跃文件内及 `MEMORY.md` 与同项目活跃主题间共享高区分度技术标识符且在所在子句内出现数值或极性冲突的候选对，排除冷归档）、COLD_ARCHIVE_HOT_LEAK（根索引指向冷归档或活跃文件名命中热前缀 archive/history 陷阱）、BARE_INDEX_LINK（`MEMORY.md` `## Index` 链接缺少摘要）、ENTRY_LINE_BLOAT（活跃层未过期非索引事实超过 600 字节，排除冷归档）、TOPIC_BLOAT（活跃主题超过 150 行或 16 KiB；归档超过 400 行或 48 KiB）、NEAR_DUPLICATE（条目词集 Jaccard >= 0.75，最多列 50 对），均不改变退出码。"),
		},
		Related: []string{"recover", "ui"},
	},
	{
		Name: "dream",
		Usage: []string{
			"memctl dream --prepare [--project KEY] [--max-bytes N] [--include-all-files] [--agent NAME --sid ID] [--json]",
			"memctl dream --propose --stdin",
			"memctl dream --list [--limit N]",
			"memctl dream --show ID",
			"memctl dream --apply ID --patch-hash HASH",
			"memctl dream --prune [--older-than DUR] [--wrote-memory] [--empty-project] [--low-signal] [--all] [--dry-run] [--json]",
		},
		Summary: loc("Prepare, propose, list, show, apply a Dreaming proposal, or prune unconsumed corpus cache.", "准备、提交、列举、查看、应用 Dreaming 提案，或清理未消费语料缓存。"),
		Description: loc(
			"`--prepare` is the local path of the current agent session: it refreshes the calling session digest, sweeps the local host session stores, locks the baseline without needing a remote, runs the same static scan as doctor, returns `MEMORY.md` and project-associated files in full while summarizing other topic files (`--include-all-files` returns all files in full), and returns up to 12 unconsumed session digests of the current project first (preferring sessions with `wroteMemoryInSession == false`; each turn may carry bounded `toolOutcomes` evidence) together with up to 20 `relatedExistingEntries` to check against them, writing the batch as a snapshot. The agent then returns `--propose --stdin`, preferably with structured `operations[]` (`append_entry`, `replace_entry`, `delete_entry`, `archive_entries`, supporting `targetEntryIds` multi-target consolidation and lossless archiving, optional `sessionIndices` on `replace_entry`, and `detailLines`) that memctl applies to the baseline itself, or with the new facts and the whole target files; `reviewedSessionIndices` can also mark reviewed sessions that yielded no new facts as consumed (either alongside `operations[]`/`files[]` or alone as a review-only proposal). memctl validates the session indices (or baseline target provenance when `sessionIndices` is omitted on `replace_entry`), assembles the authoritative `[source: ...; added: ...]` line itself, compares it byte for byte against those files, and persists a ready `local-agent` proposal. `--list` prints persisted proposals. `--show` prints one. `--apply` applies exactly the reviewed proposal whose patch hash matches; it does not call the model again, and a stale baseline is rejected. `--prune` deterministically deletes unconsumed digests in `$STATE/repos/<repoId>/cache/corpus/` matching the supplied filters (requiring at least one filter, preserving consumed audit records, and never touching the main repository). Six modes are mutually exclusive; only `--apply` writes the main repository, and only after the user confirms.",
			"`--prepare` 是本地当前 Agent 会话路径：刷新调用会话自身的摘要、补扫本机宿主会话目录、在不依赖远端的前提下固定基线、执行与 `doctor` 相同的静态扫描，默认完整返回 `MEMORY.md` 与当前项目关联主题文件（其余主题文件只返回标题与行数摘要，传入 `--include-all-files` 可返回全库正文），并按当前项目优先返回最多 12 个未消费的会话摘要（同项目桶内优先选取 `wroteMemoryInSession == false` 的会话；回合可附带有界的 `toolOutcomes` 工具结果证据）和最多 20 条待核验的 `relatedExistingEntries`，同时把本批会话写成快照。当前 Agent 接着用 `--propose --stdin` 提交，优先使用由 memctl 自行作用到基线的结构化 `operations[]`（`append_entry`、`replace_entry`、`delete_entry`、`archive_entries`，支持 `targetEntryIds` 多条目归并与无损冷归档、`replace_entry` 省略 `sessionIndices` 继承基线来源以及 `detailLines` 详情子行），也可提交新事实与整份目标文件；还可传入 `reviewedSessionIndices` 将已审阅但无新产出的会话一并标为已消费（可与 `operations[]`/`files[]` 联用，或单独提交纯审阅提案）。memctl 校验会话下标（或校验基线目标来源）、自行拼装权威的 `[source: ...; added: ...]` 行并与这些文件逐字比对，然后保存 `local-agent` 的 `ready` 提案。`--list` 列出已保存提案，`--show` 查看单个提案。`--apply` 只应用 patch hash 匹配的已审阅提案，不重新调用模型，旧基线会被拒绝。`--prune` 按指定筛选条件确定性清理 `$STATE/repos/<repoId>/cache/corpus/` 中尚未消费的会话摘要（至少需指定一个筛选条件，保留已消费审计记录，不修改主仓库）。六种模式互斥，只有 `--apply` 写主仓库，而且必须由用户确认。",
		),
		Flags: []helpItem{
			{Name: "--prepare", Description: loc("Print the local prepare bundle: baseline, static findings, memory files and up to 12 unconsumed session digests. Does not need a remote.", "输出本地准备包：基线、静态诊断、记忆文件与最多 12 个未消费会话摘要。不要求远端。")},
			{Name: "--propose", Description: loc("Read the structured proposal from stdin and persist a ready local-agent proposal. The input always comes from stdin; --stdin documents that intent.", "从 stdin 读取结构化提案并保存 `local-agent` 的 `ready` 提案。输入始终来自 stdin，`--stdin` 只用于标明意图。")},
			{Name: "--stdin", Description: loc("Read the propose input as JSON from stdin instead of a file or a terminal prompt.", "以 JSON 从 stdin 读取提案输入，不读取文件，也不等待终端输入。")},
			{Name: "--project", Value: "KEY", Description: loc("Only with --prepare. Select one project by its cwdBase name or full cwdKey. A name shared by two projects is rejected with the candidate cwdKeys.", "只用于 `--prepare`。按 `cwdBase` 名称或完整 `cwdKey` 选择单个项目；名称对应多个项目时拒绝并列出候选 `cwdKey`。")},
			{Name: "--max-bytes", Value: "N", Description: loc("Only with --prepare. Cap the total bytes of returned session digests; a value above 96 KiB is clamped to it, and the default is 96 KiB.", "只用于 `--prepare`。限制返回会话摘要的累计字节数，超过 96 KiB 的值按 96 KiB 处理，默认 96 KiB。")},
			{Name: "--include-all-files", Description: loc("Only with --prepare. Return full content for every managed memory file instead of summarizing non-project topic files.", "只用于 `--prepare`。返回全部受管记忆文件的完整正文，而不对非当前项目主题文件做目录摘要折叠。")},
			{Name: "--agent", Value: "NAME", Description: loc("Only with --prepare. Session identity used to refresh the calling session digest. Resolved from the hook environment when omitted.", "只用于 `--prepare`。用于刷新调用会话摘要的会话身份，省略时按 Hook 环境解析。")},
			{Name: "--sid", Value: "ID", Description: loc("Only with --prepare. Session id used to refresh the calling session digest. Resolved from the hook environment when omitted.", "只用于 `--prepare`。用于刷新调用会话摘要的会话 ID，省略时按 Hook 环境解析。")},
			{Name: "--list", Description: loc("List persisted proposals by createdAt descending. Ready proposals include derived `headDrifted: true` when baseHead no longer matches repository HEAD, and `targetDrifted: true` when any target file drifted incompatibly.", "按创建时间倒序列出已保存提案。当 `ready` 提案的 `baseHead` 与当前仓库 `HEAD` 不一致时只读派生 `headDrifted: true`，目标文件存在不可合并漂移时派生 `targetDrifted: true`。")},
			{Name: "--limit", Value: "N", Description: loc("Only with --list. Page size; default 50, maximum 200.", "只用于 `--list`。分页大小，默认 50，最多 200。")},
			{Name: "--show", Value: "ID", Description: loc("Print a persisted proposal as JSON.", "以 JSON 输出已保存的提案。")},
			{Name: "--apply", Value: "ID", Description: loc("Apply a reviewed proposal through the managed transaction.", "通过受管事务应用已审阅的提案。")},
			{Name: "--patch-hash", Value: "HASH", Description: loc("Fixed diff hash from --show. Required with --apply.", "来自 `--show` 的固定 Diff 哈希。与 `--apply` 一起使用时必填。")},
			{Name: "--prune", Description: loc("Deterministically prune unconsumed digests from the local corpus cache. Requires at least one filter (--older-than, --wrote-memory, --empty-project, --low-signal, or --all); bare --prune returns INVALID_ARGUMENT.", "确定性清理本地语料缓存中未消费的会话摘要。至少需指定一个筛选条件（`--older-than`、`--wrote-memory`、`--empty-project`、`--low-signal` 或 `--all`）；无筛选条件时返回 `INVALID_ARGUMENT`。")},
			{Name: "--older-than", Value: "DUR", Description: loc("Only with --prune. Match unconsumed digests at least DUR old (e.g. `7d`, `24h`); intersected with any category filter.", "仅用于 `--prune`。匹配距今不少于 DUR（如 `7d`、`24h`）的未消费摘要；与类别筛选条件取交集。")},
			{Name: "--wrote-memory", Description: loc("Only with --prune. Match unconsumed digests whose session already wrote memory (`wroteMemoryInSession == true`).", "仅用于 `--prune`。匹配会话内已写过记忆（`wroteMemoryInSession == true`）的未消费摘要。")},
			{Name: "--empty-project", Description: loc("Only with --prune. Match unconsumed digests without a resolved project root (`cwdBase` or `cwdKey` empty).", "仅用于 `--prune`。匹配缺少项目归属（`cwdBase` 或 `cwdKey` 为空）的未消费摘要。")},
			{Name: "--low-signal", Description: loc("Only with --prune. Match unconsumed <= 1 turn, zero-tool, zero-outcome digests that did not write memory.", "仅用于 `--prune`。匹配不超过 1 回合、无工具调用、无 `toolOutcomes` 且未写记忆的未消费摘要。")},
			{Name: "--all", Description: loc("Only with --prune. Match all unconsumed digests (consumed audit tombstones remain preserved).", "仅用于 `--prune`。匹配全部未消费摘要（已消费审计记录仍保留）。")},
			{Name: "--dry-run", Description: loc("Only with --prune. Report matched counts and IDs without deleting any files.", "仅用于 `--prune`。仅返回命中计数与摘要 ID，不删除文件。")},
			{Name: "--json", Description: loc("Print JSON. Every mode already prints JSON; the flag documents the intent.", "输出 JSON。各模式本来就输出 JSON，该选项只用于表明意图。")},
		},
		Input: []localizedText{
			loc("`--propose` reads `DreamProposeInput` as JSON from stdin, bounded to 8 MiB: `baseHead`, `baseRevision`, optional `reviewedSessionIndices` (session indices reviewed with no new facts to mark consumed on apply), and either `operations` (at most 30 structured changes: `append_entry` with `path`, `fact`, `sessionIndices` and optional `heading`, `detailLines`, `until`, `kind`, `status`, `anchors`, `indexSummary`; `replace_entry` with `path`, `fact`, optional `sessionIndices`, `heading`, `detailLines`, `until`, `kind`, `status`, `anchors`, `verified`, `reclassifyEventReason`, `userExplicitDirective`, `indexSummary`, and either `targetEntryId`/`targetRawLine` or `targetEntryIds`; `delete_entry` with `path`, `targetEntryId` or `targetRawLine` and optional `reason`; `archive_entries` with archive `path`, `targetEntryIds`, and optional `heading`, moving up to 200 entries per proposal verbatim), `newMemories` (at most 30 candidates with `kind`, `targetPath`, `fact`, `sessionIndices`, optional `until` and `rationale`) plus `files` (the whole target content of every create or update), or `reviewedSessionIndices` alone for a review-only proposal. `operations` combined with `files` or `newMemories` is INVALID_ARGUMENT. Unknown fields are rejected.", "`--propose` 从 stdin 读取 JSON 形式的 `DreamProposeInput`，上限 8 MiB：`baseHead`、`baseRevision`、可选的 `reviewedSessionIndices`（已审阅但无新产出的会话下标，在应用时一并标为已消费），以及 `operations`（最多 30 条结构化变更：`append_entry` 含 `path`、`fact`、`sessionIndices` 与可选的 `heading`、`detailLines`、`until`、`kind`、`status`、`anchors`、`indexSummary`；`replace_entry` 含 `path`、`fact`、可选的 `sessionIndices`、`heading`、`detailLines`、`until`、`kind`、`status`、`anchors`、`verified`、`reclassifyEventReason`、`userExplicitDirective`、`indexSummary`，以及 `targetEntryId`/`targetRawLine` 或 `targetEntryIds`；`delete_entry` 含 `path`、`targetEntryId` 或 `targetRawLine` 与可选的 `reason`；`archive_entries` 含冷归档路径 `path`、`targetEntryIds` 与可选 `heading`，单提案最多无损迁移 200 条），`newMemories`（最多 30 条候选，含 `kind`、`targetPath`、`fact`、`sessionIndices`、可选的 `until` 与 `rationale`）加 `files`（每个新增或更新目标的完整内容），或单独提交 `reviewedSessionIndices` 作为纯审阅提案。`operations` 与 `files` 或 `newMemories` 同时提交时返回 `INVALID_ARGUMENT`。未知字段会被拒绝。"),
		},
		Output: []localizedText{
			loc("the prepare bundle for --prepare; JSON proposal for --propose or --show; `{proposals}` for --list; the apply result for --apply; or `{scanned, matched, removed, dryRun, removedIds?}` for --prune.", "`--prepare` 输出准备包，`--propose` 与 `--show` 输出 JSON 提案，`--list` 输出 `{proposals}`，`--apply` 输出应用结果，`--prune` 输出 `{scanned, matched, removed, dryRun, removedIds?}`。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Proposal prepared, proposed, listed, shown, applied, or corpus cache pruned.", "提案已准备、提交、列举、查看、应用，或语料缓存已清理。")},
			{Code: 1, Meaning: loc("UNSUPPORTED, NO_REPO, dirty repository, PROPOSAL_STALE, INVALID_ARGUMENT, DELETION_DEFERRED, EVENT_PROTECTED or invalid apply.", "UNSUPPORTED、NO_REPO、仓库脏、PROPOSAL_STALE、INVALID_ARGUMENT、DELETION_DEFERRED、EVENT_PROTECTED 或应用无效。")},
			{Code: 2, Meaning: loc("No mode, multiple modes, a mode-specific flag used outside its mode, missing --patch-hash, invalid --older-than, non-positive --limit or --max-bytes, or unknown argument.", "没有提供模式、同时提供多个模式、模式专用选项用在了其他模式、缺少 `--patch-hash`、`--older-than` 无效、`--limit` 或 `--max-bytes` 非正数或存在未知选项。")},
		},
		Examples: []helpExample{
			{Command: "memctl dream --prepare --json", Note: loc("Collect the current project's sessions for a local proposal; no remote needed.", "为本地提案收集当前项目的会话，不需要远端。")},
			{Command: "memctl dream --propose --stdin < proposal.json", Note: loc("Submit structured operations[] (or the distilled facts and target files); memctl assembles the source line.", "提交结构化 `operations[]`（或提炼事实与目标文件）；`source` 行由 memctl 拼装。")},
			{Command: "memctl dream --list --limit 20", Note: loc("List the persisted proposals before choosing one to apply.", "列出已保存提案，再决定应用哪一个。")},
			{Command: "memctl dream --apply PROPOSAL_ID --patch-hash HASH", Note: loc("Apply exactly the reviewed proposal.", "仅应用已审阅的提案。")},
			{Command: "memctl dream --prune --wrote-memory --low-signal --older-than 7d --dry-run --json", Note: loc("Preview pruning low-value unconsumed digests older than 7 days without modifying the memory repository.", "预览清理超过 7 天的已写记忆或低信号未消费摘要，不修改主记忆仓库。")},
		},
		Notes: []localizedText{
			loc("The local path needs no model API key: the current agent session is the model. Its prepare bundle carries session digests into that session's context, so only start it when that transfer is acceptable.", "本地路径不需要模型 API Key，当前 Agent 会话就是模型。准备包会把会话摘要送入该会话的上下文，仅在你接受这一传输时使用。"),
			loc("`newMemories[].fact` must not contain a `[source:` or `[added:` annotation: the source line is always assembled by memctl from `sessionIndices` and compared byte for byte with `files[]`.", "`newMemories[].fact` 不得包含 `[source:` 或 `[added:` 尾注：`source` 行总是由 memctl 按 `sessionIndices` 拼装，并与 `files[]` 逐字比对。"),
			loc("A target file whose parent directory is not in the repository baseline is refused with NOT_FOUND while it is still a proposal: memctl never creates directory structure while holding the lock.", "目标文件的父目录不在仓库基线中时直接返回 `NOT_FOUND`，不推迟到 `apply`：memctl 不在持锁期间创建目录结构。"),
			loc("A newly created topic file must be linked from MEMORY.md in the same files[]. A new dangling link or an unreachable file is refused with UNSUPPORTED; a MEMORY.md above 100 lines only adds a warning.", "新建主题文件必须在同一份 `files[]` 中补上 `MEMORY.md` 索引链接；新出现的断链或不可达文件返回 `UNSUPPORTED`，`MEMORY.md` 超过 100 行只追加警告。"),
			loc("With `operations[]`, memctl assembles every `[source: ...; added: ...]` suffix from `sessionIndices` (or inherits baseline sources and newest `added` date when `replace_entry` omits `sessionIndices`), appends a missing `- [[target]]` index line for a new active topic file under MEMORY.md `## Index` itself (skipping archive paths), and resolves `replace_entry` / `delete_entry` / `archive_entries` against baseline entries (NOT_FOUND when missing, INVALID_ARGUMENT when ambiguous). `replace_entry` also supports `targetEntryIds` to consolidate entries across baseline Markdown files and `detailLines` (up to 20 lines, 2048 bytes total; omitting preserves the primary target's details in place, `[]` clears them, non-empty replaces them). Passing `verified: true` on `replace_entry` preserves the baseline `added` date and stamps `verified: YYYY-MM-DD` (while `anchors` inherits baseline anchors when omitted or replaces them when provided). `archive_entries` moves `event`, `state` or `procedural` entries verbatim to `notes/archive-*.md` or `notes/daily-work-log-YYYY-wNN.md` (up to 200 entries per proposal) and inserts `历史归档：[[<target>]]` on each active non-MEMORY.md source file that lacks a link to the archive. Replacing, deleting or archiving an expired entry inside its 30-day hidden period is DELETION_DEFERRED. `kind` and `status` are optional (`state`, `event`, `procedural`; `verified`, `hypothesis`), and `replace_entry` keeps the primary target's values when they are omitted. A proposal that deletes or rewrites a `kind: event` entry, through either channel, is EVENT_PROTECTED; moving it unchanged to another file (via `archive_entries` or `files[]`) is allowed. `delete_entry` removes the entry's indented detail lines with it.", "使用 `operations[]` 时，memctl 按 `sessionIndices` 拼装全部 `[source: ...; added: ...]` 尾注（`replace_entry` 省略 `sessionIndices` 时继承基线目标的来源与最新 `added` 日期），为新活跃主题文件在 `MEMORY.md` 的 `## Index` 末尾自动补齐缺失的 `- [[target]]` 索引行（冷归档路径自动跳过），并要求 `replace_entry` / `delete_entry` / `archive_entries` 在基线中准确解析目标条目（找不到返回 `NOT_FOUND`，有歧义返回 `INVALID_ARGUMENT`）。`replace_entry` 支持用 `targetEntryIds` 跨基线 Markdown 文件归并条目，也支持通过 `detailLines` 管理最多 20 行、2048 字节的缩进详情子行（省略保留主目标原详情，`[]` 清空，非空替换）；传入 `verified: true` 时保留基线 `added` 日期并盖章 `verified: YYYY-MM-DD`（`anchors` 省略则继承基线锚点，传入则替换）。`archive_entries` 将 `event`、`state` 或 `procedural` 条目逐字节原样移至 `notes/archive-*.md` 或 `notes/daily-work-log-YYYY-wNN.md`（单提案最多 200 条），并在尚无对应链接的活跃非 `MEMORY.md` 源文件顶部自动插入 `历史归档：[[<target>]]`。替换、删除或归档仍处于 30 天隐藏期的到期条目返回 `DELETION_DEFERRED`。`kind` 与 `status` 可选（`state`、`event`、`procedural`；`verified`、`hypothesis`），`replace_entry` 省略时沿用主目标条目的取值。任一通道删除或改写 `kind: event` 条目均返回 `EVENT_PROTECTED`；通过 `archive_entries` 或 `files[]` 将其原样迁移到其他文件不受限制。`delete_entry` 连同条目的缩进详情子行一并删除。"),
			loc("None of the local modes writes the main repository. Only `--apply`, from the CLI or the Web UI, commits a reviewed proposal.", "本地各模式都不写主仓库。只有 CLI 或 Web UI 触发的 `--apply` 才会提交已审阅提案。"),
			loc("There is no combined generate-and-apply switch. Apply always names a persisted proposal and hash.", "没有「重新生成并自动应用」的组合开关；应用时必须指定已保存的提案 ID 和哈希。"),
		},
		Related: []string{"doctor", "ui", "init"},
	},
	{
		Name: "install",
		Usage: []string{
			"memctl install [agent...]",
			"memctl install --all",
			"memctl install <agent> --dry-run",
			"memctl install --status",
		},
		Summary: loc("Inspect or install agent hook configurations.", "查看或安装 Agent Hook 配置。"),
		Description: loc(
			"Detects supported hosts and their plugin versions, then previews or merges managed hooks and configuration into each host's files. It does not access the memory repository, does not require Git or Node.js, and does not change global Git config. `--dry-run` prints the plan without writing; `--status` only probes and reports. `--all` applies to detected hosts and skips missing ones. Explicit agents still produce a plan when the host executable is missing but the target config exists. A host with no lifecycle hook (delta) is detected and reported with its manual steps, and no file is written for it. Installs are backed up, idempotent, serialized by an install lock, and recover an interrupted earlier install before writing.",
			"探测支持的宿主及其插件版本，然后预览计划，或把受管 Hook 与配置合并进各宿主配置文件。不访问记忆仓库，不要求 Git 或 Node.js，不修改全局 Git 配置。`--dry-run` 只输出计划，不写文件；`--status` 只探测并报告。`--all` 只应用到探测到的宿主，跳过缺失的宿主。显式指定的 Agent 即使未在 PATH 中探测到宿主，只要目标配置存在仍会生成计划。没有生命周期 Hook 的宿主（delta）只被探测并列出人工步骤，不为它写任何文件。安装会先备份，幂等执行，用安装锁串行化，并在写入前恢复上一次中断的安装。",
		),
		Arguments: []helpItem{
			{Name: "[agent...]", Description: loc(
				"One or more adapter names: claude-code, codebuddy, codex, grok, antigravity, commandcode, workbuddy, opencode, pi, dsh, omp, delta.",
				"一个或多个适配器名称：claude-code、codebuddy、codex、grok、antigravity、commandcode、workbuddy、opencode、pi、dsh、omp、delta。",
			)},
		},
		Flags: []helpItem{
			{Name: "--all", Description: loc("Install every detected host. Cannot be combined with explicit agent names.", "安装所有探测到的宿主。不能与显式 Agent 名称同时使用。")},
			{Name: "--dry-run", Description: loc("Print the plan and patches without writing.", "只输出计划和补丁，不写文件。")},
			{Name: "--status", Description: loc("Probe and report only; do not write. Cannot be combined with --all, --dry-run or agent names.", "只探测和报告，不写文件。不能与 `--all`、`--dry-run` 或 Agent 名称同时使用。")},
		},
		Output: []localizedText{
			loc("Per-adapter status, detected host version, plugin version, target artifacts and patch previews. With writes, also `applied` or `manual` lines and backup paths.", "每个适配器的状态、探测到的宿主版本、插件版本、目标文件和补丁预览。执行写入时还会输出 `applied` 或 `manual` 行及备份路径。"),
			loc("`--status` ends with one `mcp:` line and one registration command per host, so the memory tools can be registered with the host's own command.", "`--status` 末尾输出一行 `mcp:` 和每个宿主一条注册命令，便于用宿主自己的命令注册记忆工具。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Plan or install completed; unsupported or manual adapters are reported in the output. Exit 0 does not mean every adapter was installed.", "计划或安装已完成；不支持或需人工处理的适配器会在输出中报告。退出码 0 不表示每个适配器都已安装。")},
			{Code: 1, Meaning: loc("Configuration, IO, revision mismatch or recovery failure.", "配置、IO、修订不匹配或恢复失败。")},
			{Code: 2, Meaning: loc("No agent or --all, incompatible flags, or unknown adapter.", "缺少 Agent 参数和 `--all`、选项组合不兼容，或适配器名称未知。")},
		},
		Examples: []helpExample{
			{Command: "memctl install --status", Note: loc("Read-only probe of every adapter.", "只读探测所有适配器。")},
			{Command: "memctl install claude-code --dry-run", Note: loc("Preview one host's merged configuration.", "预览单个宿主的合并配置。")},
			{Command: "memctl install claude-code", Note: loc("Apply the previewed configuration.", "应用预览过的配置。")},
			{Command: "memctl install --all", Note: loc("Apply to every detected host; missing hosts are skipped.", "应用到所有探测到的宿主，跳过缺失宿主。")},
		},
		Notes: []localizedText{
			loc("Adapter status values: configured, needs_attention, not_installed, unsupported. An unsupported adapter is reported, not treated as success.", "适配器状态值：configured、needs_attention、not_installed、unsupported。unsupported 只报告，不视为成功。"),
			loc("Run --dry-run first when a user configuration already exists, then apply the same agent to avoid surprise changes.", "用户配置已存在时，先运行 `--dry-run` 确认改动，再对同一 Agent 执行安装。"),
			loc("The DSH native plugin is installed by DSH Plugin Manager. install only probes it and never writes the DSH profile.", "DSH 原生插件由 DSH Plugin Manager 安装。`install` 只探测，不写 DSH profile。"),
			loc("The pi native plugin is installed through `pi install`. install only probes it; it never writes hooks.yaml unless legacy agent-memory-* entries already exist.", "pi 原生插件通过 `pi install` 安装。`install` 只探测；只有旧 agent-memory-* 条目已存在时才继续更新 hooks.yaml。"),
			loc("OMP loads the same memctl-pi package through `omp plugin install`; install only probes the linked package under ~/.omp/plugins/node_modules and never runs the host.", "OMP 通过 `omp plugin install` 加载同一份 memctl-pi 包；`install` 只探测 `~/.omp/plugins/node_modules` 下的链接包，绝不执行宿主命令。"),
			loc("The `mcp:` block only probes the running binary and prints registration actions for each host; memctl never runs a host's `mcp add` and never edits host MCP configuration. When the binary cannot answer `mcp`, it reports `mcp: unavailable` and prints no commands.", "`mcp:` 块只探测当前二进制并输出各宿主的注册动作；memctl 不运行宿主的 `mcp add`，也不修改宿主 MCP 配置。二进制无法响应 `mcp` 时输出 `mcp: unavailable`，不输出注册命令。"),
		},
		Related: []string{"dsh", "pi", "mcp", "start", "context"},
	},
	{
		Name: "dsh",
		Usage: []string{
			"memctl dsh plugin-path",
			"memctl dsh plugin-dir",
		},
		Summary: loc("Print the embedded memctl-dsh plugin path.", "输出内嵌 memctl-dsh 插件路径。"),
		Description: loc(
			"Writes the embedded memctl-dsh plugin as a tarball or an unpacked directory under AGENT_MEMORY_STATE/dsh/ and prints its absolute path. It only writes the state directory: it does not run npm, access the network, or modify a DSH profile. Paste the path into the DSH plugin dialog or pass it to `dsh plugin add`.",
			"把内嵌的 memctl-dsh 插件以 tarball 或解包目录的形式写到 `AGENT_MEMORY_STATE/dsh/` 下，并输出绝对路径。只写状态目录，不运行 npm、不访问网络、不修改 DSH profile。把该路径粘贴到 DSH 插件对话框，或传给 `dsh plugin add`。`plugin-path` 与 `plugin-dir` 互斥，必须且只能提供其中一个。",
		),
		Arguments: []helpItem{
			{Name: "plugin-path", Description: loc("Write and print the absolute .tgz path. Exactly one of plugin-path or plugin-dir is required.", "写入并输出绝对 .tgz 路径。")},
			{Name: "plugin-dir", Description: loc("Write and print the absolute directory path. Exactly one of plugin-path or plugin-dir is required.", "写入并输出绝对目录路径。")},
		},
		Output: []localizedText{
			loc("One absolute path line.", "一行绝对路径。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Path written and printed.", "路径已写入并输出。")},
			{Code: 1, Meaning: loc("The state directory could not be written or the embedded source is invalid.", "无法写入状态目录或内嵌源无效。")},
			{Code: 2, Meaning: loc("Missing or unknown subcommand.", "缺少子命令或子命令未知。")},
		},
		Examples: []helpExample{
			{Command: "memctl dsh plugin-path", Note: loc("Offline tarball for the DSH add-plugin dialog.", "用于 DSH 添加插件对话框的离线 tarball。")},
			{Command: "memctl dsh plugin-dir", Note: loc("Unpacked directory form.", "解包目录形式。")},
		},
		Notes: []localizedText{
			loc("The native plugin is the supported DSH integration. `install --status` reports its detection state.", "原生插件是受支持的 DSH 接入方式；`install --status` 报告其探测状态。"),
		},
		Related: []string{"install"},
	},
	{
		Name:  "pi",
		Usage: []string{"memctl pi plugin-dir"},
		Summary: loc(
			"Print the embedded memctl-pi local package directory.",
			"输出内嵌 memctl-pi 的本地包目录。",
		),
		Description: loc(
			"Writes the embedded memctl-pi extension to AGENT_MEMORY_STATE/pi/ and prints its absolute path. It only writes the state directory: it does not run npm, access the network, or modify pi settings. Pass the path to `pi install <absolute dir>`; the directory is stable across upgrades and must stay readable.",
			"把内嵌的 memctl-pi 扩展写到 `AGENT_MEMORY_STATE/pi/`，并输出绝对路径。只写状态目录，不运行 npm、不访问网络、不修改 pi 设置。把该路径传给 `pi install <绝对目录>`；该目录在升级后保持稳定，并且必须保持可读。",
		),
		Arguments: []helpItem{
			{Name: "plugin-dir", Description: loc("Write and print the absolute local package directory.", "写入并输出本地包目录的绝对路径。")},
		},
		Output: []localizedText{
			loc("One absolute path line.", "一行绝对路径。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Directory written and printed.", "目录已写入并输出。")},
			{Code: 1, Meaning: loc("The state directory could not be written or the embedded source is invalid.", "无法写入状态目录或内嵌源无效。")},
			{Code: 2, Meaning: loc("Missing or unknown subcommand.", "缺少子命令或子命令未知。")},
		},
		Examples: []helpExample{
			{Command: "memctl pi plugin-dir", Note: loc("Print the offline local package directory.", "输出离线本地包目录。")},
			{Command: "pi install /absolute/path", Note: loc("Install the printed directory through pi.", "通过 pi 安装输出的目录。")},
		},
		Notes: []localizedText{
			loc("The npm package `memctl-pi` is the primary channel; this directory is the offline fallback. pi does not install a tarball path.", "npm 包 `memctl-pi` 是主通道；该目录是离线备用。pi 不接受 tarball 路径作为安装输入。"),
			loc("`install pi` only probes the native plugin and never writes hooks.yaml. Existing legacy agent-memory-* entries are kept and reported.", "`install pi` 只探测原生插件，不写 hooks.yaml。已有的旧 agent-memory-* 条目会保留并报告。"),
		},
		Related: []string{"install"},
	},
	{
		Name:    "update",
		Usage:   []string{"memctl update [--check]"},
		Summary: loc("Update memctl from GitHub Releases.", "从 GitHub Releases 更新 memctl。"),
		Description: loc(
			"Queries the latest release of gray0128/memctl, selects the asset for the current platform, downloads SHA256SUMS, verifies the selected asset's SHA-256, and atomically replaces the running binary after a successful check. `--check` only reports. It does not access the memory repository, Git, Node.js or credentials, and it does not execute the downloaded binary or restart the process. Supported platforms are darwin/arm64, darwin/amd64, linux/amd64 and windows/amd64; Windows in-place replacement returns UNSUPPORTED, while --check still works.",
			"查询 gray0128/memctl 的最新 Release，选择当前平台的资产，下载 SHA256SUMS，校验所选资产的 SHA-256，校验通过后原子替换当前二进制。`--check` 只报告，不写文件。不访问记忆仓库、Git、Node.js 或凭据，不执行下载的二进制，也不自动重启。支持的平台为 darwin/arm64、darwin/amd64、linux/amd64 和 windows/amd64；Windows 的就地替换返回 UNSUPPORTED，但 `--check` 仍然可用。",
		),
		Flags: []helpItem{
			{Name: "--check", Description: loc("Only report current and latest versions; never write the binary.", "只报告当前和最新版本，不写二进制。")},
		},
		Output: []localizedText{
			loc("`current:`, `latest:` and one of `updated:`, `update available` or `up to date`.", "`current:`、`latest:`，以及 `updated:`、`update available` 或 `up to date` 之一。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("Updated, or already up to date.", "已更新或已是最新版本。")},
			{Code: 1, Meaning: loc("Network, checksum, asset, permission or unsupported-platform failure. The current binary is unchanged.", "网络、校验和、资产、权限或平台不支持导致失败。当前二进制保持不变。")},
			{Code: 2, Meaning: loc("Unknown flag or unexpected argument.", "存在未知选项或多余参数。")},
		},
		Examples: []helpExample{
			{Command: "memctl update --check", Note: loc("Read-only version check.", "只读版本检查。")},
			{Command: "memctl update", Note: loc("Download, verify and replace, then restart memctl.", "下载、校验并替换；重启 memctl 后生效。")},
		},
		Notes: []localizedText{
			loc("The running process keeps using the old image until restart. memctl does not restart itself.", "正在运行的进程在重启前仍使用旧映像；memctl 不自动重启。"),
		},
		Related: []string{"version"},
	},
	{
		Name:    "ui",
		Usage:   []string{"memctl ui [--port N] [--no-open] [--readonly]"},
		Summary: loc("Serve the embedded local Web UI.", "启动内嵌本地 Web UI。"),
		Description: loc(
			"Serves the embedded Web UI on 127.0.0.1 only, default port 18420, with a per-start session token and Host/Origin checks. The process runs until SIGINT or SIGTERM. `--port 0` binds an ephemeral loopback port; `--no-open` skips opening a browser; `--readonly` rejects every write request on the server, including sync, install and Dreaming actions, instead of only hiding buttons. The memory repository must already exist.",
			"只在 127.0.0.1 上提供内嵌 Web UI，默认端口 18420，每次启动生成新的 Session Token，并校验 Host 和 Origin。进程持续运行，直到收到 SIGINT 或 SIGTERM。`--port 0` 绑定临时回环端口；`--no-open` 不自动打开浏览器；`--readonly` 在服务端拒绝所有写请求（包括同步、安装和 Dreaming），而不只是隐藏按钮。记忆仓库必须已存在。",
		),
		Flags: []helpItem{
			{Name: "--port", Value: "N", Description: loc("Loopback port from 0 to 65535. Default 18420; 0 selects an ephemeral port.", "回环端口，取值 0 至 65535。默认 18420；0 表示临时端口。")},
			{Name: "--no-open", Description: loc("Do not open a browser automatically.", "不自动打开浏览器。")},
			{Name: "--readonly", Description: loc("Reject all write requests on the server.", "在服务端拒绝所有写请求。")},
		},
		Output: []localizedText{
			loc("`memctl ui: serving http://<addr>/ (read-only: <bool>)` and browser-open diagnostics on stderr.", "`memctl ui: serving http://<addr>/ (read-only: <bool>)` 与浏览器打开诊断信息都写入 stderr。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("The server shut down cleanly after SIGINT or SIGTERM.", "收到 SIGINT 或 SIGTERM 后正常关闭。")},
			{Code: 1, Meaning: loc("The address is in use, the repository is missing, or the server failed.", "地址被占用、仓库缺失或服务失败。")},
			{Code: 2, Meaning: loc("Invalid port or unknown flag.", "端口无效或存在未知选项。")},
		},
		Examples: []helpExample{
			{Command: "memctl ui --no-open", Note: loc("Serve on the default port without opening a browser.", "使用默认端口启动，不打开浏览器。")},
			{Command: "memctl ui --port 0 --no-open", Note: loc("Bind an ephemeral port and print the URL.", "绑定临时端口并输出 URL。")},
			{Command: "memctl ui --readonly", Note: loc("Serve a read-only console.", "启动只读控制台。")},
		},
		Notes: []localizedText{
			loc("The UI binds loopback only and does not load external CDN assets. It is not a multi-user authentication system.", "Web UI 只绑定回环地址，不加载外部 CDN 资源；它不是多用户认证系统。"),
		},
		Related: []string{"doctor", "write"},
	},
	{
		Name:    "mcp",
		Usage:   []string{"memctl mcp [--agent NAME] [--sid ID]"},
		Summary: loc("Serve the memory tools over the Model Context Protocol.", "以 Model Context Protocol 提供记忆工具。"),
		Description: loc(
			"Serves eight tools over newline-delimited JSON-RPC 2.0 on stdin and stdout: memory_entries searches stored entries by keyword (with tier `scope` and default compact metadata filtering; pass `includeRaw: true` for lossless entries), memory_read returns one file (default metadata-filtered without `fileRevision`; pass `includeRaw: true` for lossless `rawContent` and `fileRevision`), memory_append appends one single-line entry inside the repository lock and idempotently maintains MEMORY.md ## Index for active non-MEMORY.md files without requiring a fileRevision baseline, memory_replace edits one entry in place by entryId or targetRawLine, memory_delete removes one entry and its detailLines (without exposing forceDeleteEvent), memory_write applies one whole-file managed write, and memory_dream_prepare and memory_dream_propose drive local interactive Dreaming. The two read-only tools declare annotations, so a host that trusts them stops confirming every read. A host starts this process as an MCP server child, so the tools run with the host's file permissions instead of the agent's bash sandbox. Storage, locking, Git commits and background synchronization still go through the same application transaction as `read`, `add`, `replace`, `rm` and `write`.",
			"在标准输入输出上以单行 JSON-RPC 2.0 提供八个工具：memory_entries 按关键词检索已存条目（支持 `scope` 层级过滤与默认紧凑元数据过滤，传 `includeRaw: true` 返回无损条目），memory_read 读取单个文件（默认过滤 Markdown 元数据并省略 `fileRevision`，传 `includeRaw: true` 返回无损 `rawContent` 与 `fileRevision` 基线），memory_append 在仓库锁内无基线追加单条记忆并为活跃的非 MEMORY.md 文件同事务幂等维护 ## Index，memory_replace 按 entryId 或 targetRawLine 原位替换单条记忆，memory_delete 删除单条记忆及其 detailLines（不开放 forceDeleteEvent），memory_write 执行整文件受管写入，memory_dream_prepare 与 memory_dream_propose 驱动本地交互式整理。两个只读工具声明注解，信任注解的宿主不再逐次确认读取。宿主以 MCP server 子进程方式启动该命令，因此工具使用宿主的文件权限，而不是 Agent 的 bash 沙箱。存储、锁、Git 提交与后台同步仍走与 `read`、`add`、`replace`、`rm`、`write` 相同的应用事务。",
		),
		Flags: []helpItem{
			{Name: "--agent", Value: "NAME", Description: loc("Agent name recorded on every write. Falls back to AGENT_MEMORY_AGENT, then unknown.", "每次写入记录的 Agent 名称。依次回退到 AGENT_MEMORY_AGENT 和 unknown。")},
			{Name: "--sid", Value: "ID", Description: loc("Session id recorded on every write. Falls back to AGENT_MEMORY_SID; a missing value is not invented.", "每次写入记录的会话 id。回退到 AGENT_MEMORY_SID；缺失时不伪造。")},
		},
		Output: []localizedText{
			loc("stdout carries only JSON-RPC responses, one per line. Diagnostics go to stderr and never include memory text or tool arguments.", "stdout 只输出 JSON-RPC 响应，每行一条。诊断信息写入 stderr，不包含记忆正文或工具参数。"),
		},
		ExitCodes: []helpExit{
			{Code: 0, Meaning: loc("stdin closed or the process was interrupted.", "stdin 结束或进程被中断。")},
			{Code: 1, Meaning: loc("The configuration could not be loaded.", "无法加载配置。")},
			{Code: 2, Meaning: loc("Unknown argument or a flag without a value.", "存在未知参数或选项缺少取值。")},
		},
		Examples: []helpExample{
			{Command: "memctl mcp --agent dsh", Note: loc("Start the MCP server; the host speaks the protocol on stdin and stdout.", "启动 MCP server，由宿主在标准输入输出上使用协议。")},
			{Command: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, Note: loc("One request line; tools are memory_entries, memory_read, memory_append, memory_replace, memory_delete, memory_write, memory_dream_prepare and memory_dream_propose.", "一行请求；工具为 memory_entries、memory_read、memory_append、memory_replace、memory_delete、memory_write、memory_dream_prepare 与 memory_dream_propose。")},
		},
		Notes: []localizedText{
			loc("Tool failures return isError with the same `CODE: message` text as the CLI, so a model can act on REVISION_MISMATCH or BUSY.", "工具失败返回 isError，文本与 CLI 的 `CODE: message` 一致，使模型可以处理 REVISION_MISMATCH 或 BUSY。"),
			loc("Register this command in the host's MCP configuration. `install` only probes and plans; it does not run a host's own mcp add command.", "在宿主的 MCP 配置中注册该命令。`install` 只探测并生成计划，不运行宿主自己的 mcp add 命令。"),
		},
		Related: []string{"entries", "read", "add", "replace", "rm", "write", "install"},
	},
}

// helpCommandNames returns the catalog names in declaration order.
func helpCommandNames() []string {
	names := make([]string, 0, len(helpCommandData))
	for _, command := range helpCommandData {
		names = append(names, command.Name)
	}
	return names
}

func lookupHelpCommand(name string) (helpCommand, bool) {
	for _, command := range helpCommandData {
		if command.Name == name {
			return command, true
		}
	}
	return helpCommand{}, false
}
