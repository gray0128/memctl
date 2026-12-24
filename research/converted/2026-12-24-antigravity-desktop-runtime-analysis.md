# Antigravity Desktop 真实项目会话下 `memctl` 运行情况分析

> 报告编号：`RES-20261224-AGY-RUNTIME`（`v1.1`）
> 状态：`Converted`（`OD-01` 至 `OD-04` 与 `C-01` 至 `C-06` 的 Wave 1–3 代码实现与 `docs/02/03/04/05/09/10/12`、`SKILL.md`、CLI 帮助已于 `T149` 落地并完成验证；本机 `~/.agent-memory/bin/memctl` 与 `~/.gemini/config/hooks.json` 升级待负责人确认后执行）
> 分析窗口：`2026 年 12 月 23 日 11:00` 至 `2026 年 12 月 24 日 09:58 CST`（UTC+8）
> 运行基线：`memctl v0.19.1`、`darwin/arm64`、Antigravity Desktop
> 证据分级：`【已证实】` 表示已核对真实会话、缓存、Git 记录、宿主二进制协议定义或源码行号；`【推断】` 表示基于代码与现象推导但未单独复现；`【待确认】` 表示需补充宿主行为或业务裁决。

## 1. 核心结论

`memctl v0.19.1` 在高并发多智能体桌面研发场景下，**事务安全面与进程稳定性表现可靠**：全量 `52` 个会话中非受管违规直写为 `0` 次，长驻 MCP 进程下 `<defunct>` 僵尸子进程为 `0` 个，跨会话并发写入 `REVISION_MISMATCH` 乐观锁拦截、`EVENT_PROTECTED` 守卫与远端同步均正常收敛【已证实】。

但在**读取自动注入面、多智能体 Hook 触发粒度、离线补扫归属、MCP 输出体积控制与本地遥测归因**五个维度存在结构性失配【已证实】：

- 项目级记忆自动预加载命中率为 `0%`（`0 / 52`），且专属主题文件链接被折叠进省略提示。
- Antigravity 离线补扫（`sniffAntigravityStore`）工作目录识别率为 `0%`（`0 / 52`），一旦实时 Hook 漏跑或缓存清空即丢失全部桌面会话。
- `78.8%`（`41 / 52`）的非主会话（子智能体与工作流节点）空转消耗上下文注入与仓库锁，叠加快频 `PostInvocation` Hook 使 `56.6%`（`30 / 53`）的 `SessionStart` 遭遇 `sync=busy` 锁冲突，并向语料池写入 `56.0%`（`14 / 25`）的机器派生噪声。
- `100%`（`7 / 7`）的 `memory_entries` MCP 检索与 `64.7%`（`11 / 17`）的 `memory_read` 超出宿主内联输出阈值并触发转存文件截断。
- `100%`（`239 / 239`）的近两日遥测事件缺失 `sidHash`，且内部 `app` 读取占 `79.4%`（`158 / 199`），导致 `queryReformulationRate` 恒为 `0` 且 `searchToReadRate` 出现跨会话伪关联。

本文基于 `<workspace>/ConfigurationTool` 项目的实测数据、宿主协议核验与源码定位，给出按 `P0`、`P1`、`P2` 排序的定稿治理规格、次生实施边界校准（`C-01` 至 `C-06`）及已锁定裁决（`OD-01` 至 `OD-04`）。

## 2. 样本基线与接入拓扑【已证实】

### 2.1 宿主配置形态

- **Hook 配置（`~/.gemini/config/hooks.json`）**：`agent-memory` 下同时挂载 `SessionStart`（`"$HOME/.agent-memory/bin/memctl" start --agent antigravity --stdin --agy`）、`PostInvocation`（`"$HOME/.agent-memory/bin/memctl" sync --agent antigravity --stdin --agy`）与 `Stop`（同 `PostInvocation`），三者超时均为 `30 s`；同文件另挂载其他工具的 `Stop` 钩子（显式输出 `{"decision":""}`）。
- **MCP 配置（`~/.gemini/config/mcp_config.json`）**：以全局 stdio 模式运行 `memctl mcp --agent antigravity`（长驻单进程，无 `--sid` 启动参数）。
- **二进制一致性**：`~/.agent-memory/bin/memctl` 与 `~/.local/bin/memctl`（软链接至前者）均为 `memctl v0.19.1`。

### 2.2 会话样本分层

样本取自 `~/.gemini/antigravity/conversation_summaries.db` 中 `workspace_uris` 匹配 `<workspace>/ConfigurationTool` 的全部 `52` 个会话，`52 / 52` 均存在完整的 `transcript.jsonl` 与 `transcript_full.jsonl`。另有 `2` 个跨工作区试用会话仅在对话正文中提及该项目，已按工作区边界剔除出统计基线（未计入下表）。

| 会话分层 | 判定条件（`conversation_summaries.db`） | 会话数 | 占比 | `cache/sessions` 覆盖 | `cache/corpus` 覆盖 | 会话内 `memctl` 调用（MCP + CLI） |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| 交互主会话（Interactive Root） | `nesting_depth = 0` 且 `agent_name = ""` | `11` | `21.2%` | `11 / 11`（`100%`） | `11 / 11`（`100%`） | `45` 次 MCP + `20` 次 CLI |
| 工作流派生会话（Workflow `self`） | `nesting_depth = 0` 且 `agent_name = "self"` | `14` | `26.9%` | `14 / 14`（`100%`） | `14 / 14`（`100%`） | `0`（`0%`） |
| 委派子智能体会话（Subagent） | `nesting_depth = 1`（`21` 类角色） | `27` | `51.9%` | `27 / 27`（`100%`） | `0 / 27`（`0%`） | `0`（`0%`） |
| **合计** | `workspace_uris` 匹配 `ConfigurationTool` | **`52`** | **`100%`** | **`52 / 52`（`100%`）** | **`25 / 52`（`48.1%`）** | **`65` 次工具步骤** |

说明：`52` 个会话共触发 `53` 次 `SessionStart` 注入（其中主会话 `2f6ea809` 在 `step_index = 1` 记录了 `2` 条注入消息）。所有 `11` 个主会话的语料摘要中，`10 / 11` 提取到非空 `toolOutcomes`（仅 `45896fd6` 为 `0` 条），`10 / 11` 正确标记 `wroteMemoryInSession = true`（仅 `e6257f41` 未写入记忆）。

## 3. 已验证运行正常的能力【已证实】

1. **受管写入纪律与远端同步收敛（`100%` 合规）**：全量 `52` 个会话共发起 `26` 次写入操作，其中 `24` 次成功提交至 `~/memory`（MCP `memory_append` `18` 次、CLI `memctl add` `4` 次、MCP `memory_write` `2` 次），`2` 次被守卫拦截（下文第 3 条）；针对 `~/memory` 的 `read_file`、`edit_file`、`write_file` 与裸 `git` 违规直写为 `0` 次。`cache/sync.json` 最终收敛为 `remoteState: "synced"`、`localState: "clean"`、`aheadCount: 0`、`behindCount: 0`。
2. **长驻 MCP 进程无僵尸子进程残留**：检查运行中的 `memctl mcp --agent antigravity`（及同机 `opencode`、`dsh` 的 `memctl mcp` 进程），进程表中 `<defunct>` 子进程数量为 `0`，证实 `v0.18.1` 在 [`internal/syncer/spawn_unix.go`](../../internal/syncer/spawn_unix.go) 增加的后台 `cmd.Wait()` 回收逻辑在真实桌面长周期下有效。
3. **跨会话并发写 CAS 乐观锁与 `EVENT_PROTECTED` 守卫生效**：`2026 年 12 月 24 日 09:56`，两个并行主会话 `47b66c76` 与 `026be9f6` 基于同一 `fileRevision`（`sha256:bc3fc99d…`）整文件修改 `notes/maint-hmi-configuration-tool.md`；`47b66c76` 于 `09:56:15` 先行提交，`026be9f6` 在 `9 s` 后（`09:56:24` 至 `09:56:26`）调用 `memory_write` 被 `REVISION_MISMATCH` 准确拒绝，随后重读新基线（`sha256:d91798be…`）合并双方修改并于 `09:58:24` 提交成功，未发生静默覆盖。此外，主会话 `d438078d` 在 Step 192 尝试用 `memctl write` 改写 `kind: event` 条目时，被 `EVENT_PROTECTED`（退出码 `1`）准确拦截。
4. **锁忙无锁快照回退与实时 Hook 字段传入验证**：尽管 `30 / 53`（`56.6%`）次 `SessionStart` 遭遇仓库锁占用并降级为 `sync=busy`，无锁 Git 提交树快照读取全部成功完成注入（`transcript_full.jsonl` 实测最小 `9,744 B`、均值 `10,308 B`、最大 `10,399 B`、累计 `546,361 B`），`0` 次阻塞宿主启动。结合语料摘要产物与宿主 Hook 协议（camelCase `protojson`），证实 Antigravity Desktop 已在 Hook `stdin` 中实时传入 `conversationId`、`transcriptPath`、`cwd` 与 `workspacePaths`，澄清了 [`docs/STATUS.md`](../../docs/STATUS.md) 中关于「`antigravity` Hook `transcript_path` 实时传入」的未验证项。
5. **检索耗时稳定且 `126.0 s` 慢读已证伪**：近两日（`2026-12-23` 至 `2026-12-24`）服务端遥测记录 `40` 次检索（MCP `20` 次、CLI `20` 次），耗时为 `min = 116 ms`、`P50 = 136 ms`、`P95 = 304 ms`、`max = 1,231 ms`，零命中率仅 `2.5%`（`1 / 40`）。主会话 `026be9f6` Step 191 的 `memory_read` 表面记录耗时 `126.0 s`（`09:51:30` 至 `09:53:36`）；核对同批次并行工具 Step 188 至 Step 193 时间戳后证实，该回合同时并行发出 `9` 处大文本替换的 `edit_file`（至 `09:53:25` 启动、`09:53:36` 全部结束，流式生成跨度 `115 s`），宿主在整批工具完成后统一写入 `Completed At: 09:53:36`，并非 `memctl` 读取慢。

## 4. 实测暴露的 8 项缺陷与运行瓶颈【已证实】

### 4.1 问题总表

| 编号 | 级别 | 问题摘要 | 核心实测指标 | 主要源码位置 |
| --- | :---: | --- | --- | --- |
| `P0-1` | `P0` | 项目级记忆自动注入命中率为 `0%` 且索引行被折叠 | `0 / 52` 会话注入项目面板；第 42 行索引被隐藏 | [`internal/vault/project.go`](../../internal/vault/project.go) |
| `P0-2` | `P0` | 离线补扫（`sniffAntigravityStore`）`cwd` 识别率为 `0%` | `0 / 52` 份真实转录前 `400` 行命中 `cwd` | [`internal/corpus/antigravity.go`](../../internal/corpus/antigravity.go) |
| `P0-3` | `P0` | `PostInvocation` 与多智能体无隔离触发 Hook 风暴 | `78.8%` 非主会话空转注入；`56.6%` 锁忙；`56.0%` 语料噪声 | [`internal/assets/adapters/antigravity/hooks.json`](../../internal/assets/adapters/antigravity/hooks.json) |
| `P1-1` | `P1` | 本地遥测 `100%` 缺 `sidHash` 且内部读虚高 `4.9` 倍 | `239 / 239` 无 `sidHash`；`app` 读占 `79.4%` | [`internal/state/telemetry.go`](../../internal/state/telemetry.go) |
| `P1-2` | `P1` | MCP 检索与读取响应体膨胀触发转存截断 | `memory_entries` `7 / 7`、`memory_read` `11 / 17` 转存文件 | [`internal/mcp/tools.go`](../../internal/mcp/tools.go) |
| `P1-3` | `P1` | `kind: event` 滥用与不可改守卫导致单主题文件膨胀 | `35,574 B`（超阈值 `2.17` 倍），`20 / 23` 条为 `event` | [`internal/app/entries.go`](../../internal/app/entries.go)、[`internal/app/session.go`](../../internal/app/session.go) |
| `P1-4` | `P1` | `doctor --workspace` 跨项目锚点误报风暴 | `81 / 81` 条 `STALE_CODE_ANCHOR` 均为他仓假阳性 | [`internal/doctor/antirot.go`](../../internal/doctor/antirot.go) |
| `P2-1` | `P2` | `sid` 传完整 URI 双重转义与陈旧提案遮蔽提示 | `1` 条畸形 `source`；`2` 份 `66` 天前 `ready` 提案 | [`internal/hookio/hookio.go`](../../internal/hookio/hookio.go)、[`internal/app/session.go`](../../internal/app/session.go) |

### 4.2 逐项证据、根因与业务代价

#### `P0-1` 项目级记忆自动注入命中率 `0%`，专属索引行被折叠

- **实测证据**：全部 `52` 个会话（`53` 次 `SessionStart` 注入）中，`----- CURRENT PROJECT MEMORY (ConfigurationTool) -----` 出现 `0` 次；`MEMORY.md` 第 42 行 `- [[notes/maint-hmi-configuration-tool]]` 因排在无关索引前 `20` 条之后，在注入视图中被折叠进 `[+17 other project topics omitted]`。主会话不知晓专属主题文件已存在，每轮被迫额外调用 `memory_entries` 盲搜。
- **源码根因**：[`internal/vault/project.go`](../../internal/vault/project.go) 第 11 至 60 行的 `IsProjectNotePath` 与 `MatchIndexLine` 仅在「文件名词干等于 `<cwdBase>` 或以 `<cwdBase>-` 开头」或「索引行显式标注 `[project: <cwdBase>]`」时判定归属当前项目。当 Agent 以业务领域名创建 `notes/maint-hmi-configuration-tool.md`（词干前缀为 `maint-hmi-`）时，自动追加到 `MEMORY.md` `## Index` 的链接缺少 `[project: ConfigurationTool]` 标签，且 CLI `memctl add` 与 MCP `memory_append` 均未提供 `project` 参数登记映射关系。
- **业务代价**：项目核心约束与架构决策无法随会话启动自动进入上下文，既增加首轮检索开销，也提高遗漏历史纠正的风险。

#### `P0-2` Antigravity 离线补扫（`sniffAntigravityStore`）`cwd` 识别率为 `0%`

- **实测证据**：按 [`internal/corpus/antigravity.go`](../../internal/corpus/antigravity.go) 第 133 至 156 行 `antigravityCwd` 与第 228 至 239 行 `sniffAntigravity` 的规则扫描全部 `52` 份真实 `transcript.jsonl` 的前 `400` 行，工作目录检出数为 `0 / 52`（`0.0%`）。当前 `cache/corpus/` 中的 `25` 份摘要完全依赖实时 Hook 从 `stdin` 取得的 `cwd`（[`internal/cli/corpus.go`](../../internal/cli/corpus.go) 第 97 至 111 行）。
- **源码根因**：Antigravity Desktop 现行 `run_command` 工具参数已不再携带 `Cwd`，且 `Command Working Directory:` 仅出现在系统提示词中而不写入 `transcript.jsonl` 事件流，使 `antigravityCwd` 的两条提取分支在桌面端全部失效。
- **业务代价**：一旦本地缓存被清理或某次实时 Hook 超时漏跑，`dream --prepare` 调用 [`sniffAntigravityStore`](../../internal/corpus/backfill.go)（第 763 行）时会将所有 Antigravity Desktop 会话记入 `SkippedProject` 丢弃，无法事后补扫。

#### `P0-3` 多智能体与 `PostInvocation` Hook 风暴

- **实测证据**：
  1. `41` 个非主会话（`27` 个子智能体 + `14` 个工作流 `self` 会话）累计注入约 `422,628 B`（按单次均值 `10,308 B × 41` 估算，占总注入字节 `546,361 B` 的 `77.4%`），但会话内 `memctl` 读写调用为 `0` 次，未达到验收项 `H10`「子代理不重复注入/同步」的要求。
  2. [`internal/assets/adapters/antigravity/hooks.json`](../../internal/assets/adapters/antigravity/hooks.json) 同时绑定了 `PostInvocation` 与 `Stop`。在 Antigravity 中，`PostInvocation` 在**每次工具调用轮次结束时**触发（`52` 个会话累计超过 `4,850` 步），使 `memctl sync` 在单个任务内反复重扫整份 `transcript.jsonl`（最大约 `966 KB`）、遍历 `311` 个缓存文件执行 `cache.Prune`，并派生后台 `git fetch` 子进程，与并行子智能体叠加导致 `30 / 53`（`56.6%`）次 `SessionStart` 撞锁降级为 `sync=busy`。此外，`Stop` 分支输出 `{}` 而非宿主规范要求的 `{"decision":""}`。
  3. `run_workflow` 启动的 `14` 个 `self` 派生会话在 `transcript.jsonl` 中被宿主标记为 `source: "USER_EXPLICIT"`，绕过 [`internal/corpus/antigravity.go`](../../internal/corpus/antigravity.go) 第 53 行的过滤条件进入 `cache/corpus/`，占该项目 `25` 份未消费语料的 `56.0%`（`14 / 25`）。
- **业务代价**：无效上下文消耗显著抬高 Token 成本，频繁后台同步加剧锁竞争，自动化工作流指令污染离线 Dreaming 语料池。

#### `P1-1` 本地遥测 `100%` 缺失 `sidHash` 且内部读取虚高 `4.9` 倍

- **实测证据**：`2026-12-23` 至 `2026-12-24` 共 `239` 条遥测事件中，`239 / 239`（`100%`）缺失 `sidHash`；`199` 次 `read` 事件中 `channel: "app"` 占 `158` 次（`79.4%`，其中读取 `MEMORY.md` 达 `99` 次），真实 MCP 读取仅 `41` 次（总读数是真实 MCP 读数的 `4.9` 倍）。7 天窗口（`2026-12-17` 至 `2026-12-24`）的 `memctl doctor --telemetry --json` 共记录 `98` 次检索、`905` 次读取，输出 `queryReformulationRate: 0`、`searchToReadRate: 0.2347`（`23.5%`）。
- **源码根因**：
  1. 全局 stdio MCP 进程启动时无 `--sid`，[`internal/mcp/tools.go`](../../internal/mcp/tools.go) 第 539 行与第 576 行传入空的 `s.session.SessionID`。
  2. [`internal/app/app.go`](../../internal/app/app.go) 第 252 行与第 265 至 285 行的 `recordReadTelemetry` 对所有 `App.ReadFile` 无条件记账，未区分 `SessionStart` 等内部读取与外部检索后精读。
  3. [`internal/state/telemetry.go`](../../internal/state/telemetry.go) 第 469 行计算改写率时要求 `s.ev.SIDHash != ""`，但第 505 行计算 `searchToReadRate` 时仅检查 `if s.ev.SIDHash != reads[k].ev.SIDHash`，当双方均为空字符串时判定相等，将 `60 s` 窗口内任意并发会话或内部 `SessionStart` 读取误计为检索命中精读。
- **业务代价**：无法依托 `doctor --telemetry` 客观评估检索质量与改写摩擦。

#### `P1-2` MCP 检索与读取响应体膨胀触发转存截断

- **实测证据**：主会话发起的 `7` 次 `memory_entries` MCP 调用 `7 / 7`（`100%`）超出宿主内联输出阈值，被转存至临时输出文件（单行 JSON 体积达 `55 KB` 至 `138 KB`）；`17` 次 `memory_read` 中有 `11 / 17`（`64.7%`）触发转存，迫使模型追加 `read_file` 分页阅读，或改用 Shell 执行 `memctl entries … | head -c 600`（产生 `20` 次 CLI 绕行调用）。同时，近两日 `40` 次检索中 `projectFiltered: true` 的使用率为 `0%`（`0 / 40`）。
- **源码根因**：`memory_entries` 默认 `limit = 50`，且 JSON 同时序列化等长的 `rawLine` 与 `factText`，以及语义重复的 `sources[]` 与 `metadata[]`（单条约 `2 KB` 的记忆序列化后膨胀至约 `4.8 KB`）；`memory_read` 不支持按标题小节、行范围或字节上限裁剪读取。
- **业务代价**：每次检索额外增加至少一轮工具往返并浪费上下文窗口。

#### `P1-3` `kind: event` 滥用与 `EVENT_PROTECTED` 交互摩擦导致单主题膨胀

- **实测证据**：`notes/maint-hmi-configuration-tool.md` 在 `3` 天内增长至 `35,574 B`（`25` 行、`23` 条单行 bullet，平均每条 `1,546 B`、最长 `2,334 B`，达到 `TOPIC_BLOAT` 阈值 `16,384 B` 的 `2.17` 倍），其中 `20 / 23`（`87.0%`）被标记为 `kind: event`。当方案从 `v1.0` 迭代至 `v1.4` 时，会话 `d438078d` 在 Step 192 尝试合并旧草案遭到 `EVENT_PROTECTED` 拒绝，被迫改为逐版追加 `kind: event` 长段落。
- **业务代价**：过时中间版本（`v1.0` 至 `v1.3`）长期占据 BM25 检索靠前位置；由于 [`internal/app/session.go`](../../internal/app/session.go) 第 626 行排除 `entry.IsEvent()`，即使修复 `P0-1`，夹带在 `event` 条目中的现行约束也无法进入项目预加载面板，且 Dreaming `operations[]` 无法自动归并这些条目。

#### `P1-4` `memctl doctor --workspace` 跨项目锚点误报风暴

- **实测证据**：对 `<workspace>/ConfigurationTool` 执行 `memctl doctor --workspace <path> --json` 返回 `137` 条警告（`0` 条错误），其中 `STALE_CODE_ANCHOR` 占 `81` 条、`CONTRADICTION_CANDIDATE` 占 `51` 条、`TOPIC_BLOAT` 占 `5` 条。逐条核对显示，`notes/maint-hmi-configuration-tool.md` 自身的 `5` 条带 `anchors` 记录为 `0` 误报，全部 `81` 条 `STALE_CODE_ANCHOR` 均源于其他无关项目笔记的路径在当前工作区不存在。
- **源码根因**：[`internal/doctor/antirot.go`](../../internal/doctor/antirot.go) 第 95 行 `StaleCodeAnchors` 无差别遍历记忆仓库内全部 Markdown 文件，未先按目标工作区对应的项目文件集合进行过滤。
- **业务代价**：信噪比为 `0%`，开发者难以发现当前仓库真正失效的代码锚点。

#### `P2-1` `sid` 传完整 URI 引发双重转义与陈旧 `ready` 提案长期遮蔽提示

- **实测证据**：
  1. 主会话 `c6048251` 在 Step 119 按注入指引「Pass `--agent` and `--sid` (`sid` on MCP) from `source tag`」将完整 `agent://<device>/antigravity/<uuid>` 传入 `memory_append.sid`，服务端未剥离 URI 前缀即执行路径转义，生成畸形溯源标签 `[source: agent://<device>/antigravity/agent:%2F%2F…%2F<uuid>]`。
  2. 本机 `proposals/` 目录存有 `12` 份提案，其中 `2` 份创建于 `2026-10-19`（距 `2026-12-24` 已 `66` 天、`baseHead` 早已失效）仍停留在 `status: "ready"`。由于 [`internal/app/session.go`](../../internal/app/session.go) 第 351 行 `if readyCount > 0` 直接短路返回且不校验 `BaseHead` 是否仍匹配当前仓库 `HEAD`，导致全部 `53` 次会话注入恒定提示 `2 ready proposal(s) pending review`，完全遮蔽了后续的 `STALE_CODE_ANCHOR` 与本机 `252` 个 Antigravity 未消费会话的提炼提示。

## 5. 根因治理定稿规格与实施路线

以下规格已融入 `2026 年 12 月 24 日` 锁定的 `OD-01` 至 `OD-04` 全部推荐方案（方案 A）以及本轮对宿主 `agy` 二进制 `hooks_go_proto.HookArgsCommon` 与终端环境变量的核验结果，严格遵循 `memctl`「纯 Go 单二进制、零 CGO SQLite 依赖、Markdown 与 Git 为唯一事实来源」的架构边界，按三波次推进。实施前须按 [开发循环规范](../../docs/06-development-loop.md) 先同步对应 `docs/` 权威契约。

### 5.0 宿主协议一手补证【已证实】

1. **Hook `stdin` 公共载荷原生包含会话层级字段**：核验 `jetski/hooks_pb/hooks_go_proto.HookArgsCommon` 定义，Antigravity 每次 Hook（`SessionStart`、`Stop` 等）通过 `stdin` 传入的 camelCase JSON 顶层除 `conversationId`、`transcriptPath`、`cwd` 与 `workspacePaths` 外，还原生包含 `parentConversationId`、`rootConversationId`、`agentName` 与 `trajectorySource`。交互主会话满足 `parentConversationId == ""`、`rootConversationId == ""` 或等于 `conversationId`，且 `agentName == ""`；委派子智能体（`invoke_subagent` 等）的 `parentConversationId != ""` 且 `agentName != ""`；`run_workflow` 派生的 `self` 节点虽然 `parentConversationId == ""`，但 `agentName != ""`。无需读取外部 SQLite 文件，仅扩展 [`internal/hookio/hookio.go`](../../internal/hookio/hookio.go) 的 `ReadInput` 即可在 `O(1)` 时间内纯 Go 零依赖识别并跳过非主会话。
2. **终端子进程原生注入会话环境变量**：Antigravity 在 `run_command` 子进程环境中注入 `ANTIGRAVITY_CONVERSATION_ID` 与 `ANTIGRAVITY_ROOT_CONVERSATION_ID`。将 `ANTIGRAVITY_CONVERSATION_ID` 纳入 [`internal/hookio/hookio.go`](../../internal/hookio/hookio.go) 的 `ResolveSIDWithOrigin` 环境解析链（与 `PI_SESSION_ID`、`DELTA_CURRENT_THREAD_ID` 并列），即可让终端内直接执行的 `memctl entries`、`memctl read`、`memctl add`、`memctl write` 自动获得 `Session-Origin: env` 的真实会话归属与遥测 `sidHash`。

### 5.1 Wave 1（`P0` 止血与宿主适配修复）

1. **补齐显式项目归属绑定（解决 `P0-1`，落实 `OD-01` 方案 A）**：在 CLI `memctl add`（`--project`）与 MCP `memory_append`（`project`）增加可选项目参数；新建主题文件写入 `MEMORY.md` `## Index` 时，以及目标文件已存在链接但未满足 `vault.MatchIndexLine` 时（见 `C-02`），均在同一写事务内幂等维护 `[project: <name>]` 标签，保持文件名匹配规则不变。同步在 `1,500 B` 预算内压缩改写内嵌 `INSTRUCTIONS.md`（见 `C-01`），并在 MCP 描述与 `skills/memctl/SKILL.md` 中补全使用指引。涉及：`internal/cli/cli.go`、`internal/mcp/tools.go`、`internal/app/entries.go`、`internal/assets/INSTRUCTIONS.md`。对应验收：`H06`、`M02`（新增显式项目标签回归）。
2. **精简 Antigravity Hook 并原生隔离非主会话（解决 `P0-3`，落实 `OD-02` 方案 A）**：从 [`internal/assets/adapters/antigravity/hooks.json`](../../internal/assets/adapters/antigravity/hooks.json) 移除 `PostInvocation`，仅保留 `SessionStart` 与 `Stop`；扩展 [`internal/hookio/hookio.go`](../../internal/hookio/hookio.go) 解析 `parentConversationId`、`rootConversationId`、`agentName` 并纳入 `ANTIGRAVITY_CONVERSATION_ID`。默认跳过非主会话的 `SessionStart` 全量注入与 `cache/corpus` 入池（支持 `AGENT_MEMORY_INCLUDE_SUBAGENTS=1` 显式开启）；严格遵循宿主 `protojson` 输出契约（见 `C-05`）。涉及：`internal/assets/adapters/antigravity/hooks.json`、`internal/hookio/hookio.go`、`internal/cli/hook.go`、`internal/cli/cli.go`、`internal/cli/corpus.go`。对应验收：`H01`、`H04`、`H06`、`H10`。
3. **修复 `sniffAntigravityStore` 无 `Cwd` 嗅探（解决 `P0-2`）**：严守零 CGO 纯 Go 约束（不引入 SQLite 依赖），在 `sniffAntigravityStore` 与 `antigravityCwd` 中新增回退分支，从 `transcript.jsonl` 内 `read_file`、`edit_file`、`write_file`、`grep_search` 等工具调用的绝对路径参数过滤污染目录后投票推导公共 Git 根目录（见 `C-03`），并补充无 `Cwd` 桌面端转录单测。涉及：`internal/corpus/antigravity.go`、`internal/corpus/backfill.go`。对应验收：`R01` 与离线补扫回归测试。

### 5.2 Wave 2（`P1` 输出体积、遥测准确性与诊断作用域治理）

4. **收敛 MCP 检索响应体积（解决 `P1-2`）**：在不破坏共享 `app.EntryPage` / `MemoryEntryDTO` 的前提下（见 `C-04`），仅在 [`internal/mcp/tools.go`](../../internal/mcp/tools.go) 的 `memoryEntries` 输出层执行精简投影：默认 `limit` 从 `50` 调降至 `15`（保留显式 `1` 至 `200`），默认省略与 `factText` 重复的 `rawLine` 与与结构化字段重复的 `metadata[]`，并提供可选 `includeRaw: true` 按需返回原文，使常规检索响应控制在 `16 KiB` 以内；同步评估为 `memory_read` 增加可选小节或行范围参数。涉及：`internal/mcp/tools.go`。对应验收：`M02` 与 MCP 负载单测。
5. **修复遥测会话归因与内部读取噪声（解决 `P1-1`）**：仅在显式外部通道（`mcp`、`cli`、`web`）记录 `RecordRead`，排除 `PrepareSession`、`AppendEntry` 等内部 `app` 读取；配合 `ANTIGRAVITY_CONVERSATION_ID` 自动归因 CLI 遥测，并在 `memory_entries` 与 `memory_read` 支持可选 `sid` 参数用于遥测哈希归因；修复 [`internal/state/telemetry.go`](../../internal/state/telemetry.go) 第 505 行空哈希匹配缺陷，改为 `if s.ev.SIDHash == "" || s.ev.SIDHash != reads[k].ev.SIDHash`。涉及：`internal/app/app.go`、`internal/mcp/tools.go`、`internal/state/telemetry.go`。对应验收：遥测汇总与空哈希隔离单测。
6. **限定 `doctor --workspace` 锚点检查范围（解决 `P1-4`）**：在 [`internal/doctor/antirot.go`](../../internal/doctor/antirot.go) 的 `StaleCodeAnchors` 中先根据 `workspaceRoot` 的归一化 `cwdBase` 及 `MEMORY.md` `## Index` 的 `ProjectIndexFiles` 过滤出归属当前工作区的主题文件，再校验锚点存在性，消除跨项目假阳性；全库跨仓排查须显式传入开关。涉及：`internal/doctor/antirot.go`、`internal/cli/doctor.go`。对应验收：多项目工作区锚点过滤单测。
7. **校准 `kind: event` 写入指引（解决 `P1-3`，落实 `OD-03` 方案 A）**：维持 `EVENT_PROTECTED` 强不可变守卫，不放宽代码级保护；在 `1,500 B` 预算内精简更新 `INSTRUCTIONS.md`（见 `C-01`），并在 MCP `memory_append` / `memory_write` 工具描述及 `skills/memctl/SKILL.md` 中明确「演进中的方案草案、现行架构与约束必须使用 `kind: state`（随迭代原地更新）；`kind: event` 仅限已封板的发布、合并或故障里程碑，单条建议不超过 `600 B`」。涉及：`internal/assets/INSTRUCTIONS.md`、`internal/mcp/tools.go`、`skills/memctl/SKILL.md`。对应验收：`TestT141EmbeddedInstructionsBudget`、`T144`。

### 5.3 Wave 3（`P2` 溯源容错与陈旧提案收敛）

8. **规范化 `sid` 入参解包（解决 `P2-1` 子项 1）**：在 `hookio` 与 `mcp.sessionForWithOrigin` 边界识别 `agent://<device>/<agent>/<sid>` 形态输入，当 `<agent>` 与当前调用方一致时自动提取并 URL 解码末段 `<sid>`，避免双重转义。涉及：`internal/hookio/hookio.go`、`internal/mcp/tools.go`。对应验收：`H01`、`H02` 与 `URI` 解包单测。
9. **陈旧 `ready` 提案只读跳过与漂移标注（解决 `P2-1` 子项 2，落实 `OD-04` 方案 A）**：`dreamHintWithStaleAnchors` 在读取 `StatusReady` 提案时通过无锁只读 Git 引用核对 `BaseHead` 与当前仓库 `HEAD`（见 `C-06`），基线漂移的提案不计入 `readyCount`，也不主动改写磁盘提案文件；`memctl dream --list` 派生返回 `headDrifted: true` 标示基线已漂移。涉及：`internal/app/session.go`、`internal/app/dream.go`、`internal/dream/dream.go`。对应验收：`H06` 与 Dreaming 列表单测。

### 5.4 次生实施边界校准（`C-01` 至 `C-06`）【已证实】

| 编号 | 约束主题 | 源码依据与强制边界 |
| --- | --- | --- |
| `C-01` | 内嵌 `INSTRUCTIONS.md` `1,500 B` 硬门禁 | [`internal/app/t141_snapshot_session_test.go`](../../internal/app/t141_snapshot_session_test.go) 第 371 至 379 行 `TestT141EmbeddedInstructionsBudget` 强制要求 `<= 30` 行且 `<= 1,500 B`；当前为 `25` 行 / `1,459 B`（仅余 `41 B`）。`OD-01` 与 `OD-03` 的文案更新必须通过精简既有行原地合入，禁止直接追加长句；完整正反例写入 MCP 工具描述与 `skills/memctl/SKILL.md`。 |
| `C-02` | 存量无标签索引行幂等补标 | [`internal/app/entries.go`](../../internal/app/entries.go) 第 256 至 283 行在 `alreadyLinked == true` 时当前直接跳过 `MEMORY.md` 更新。修复存量裸链接（如 `- [[notes/maint-hmi-configuration-tool]]`）时，须在收到非空 `Project` 且已有索引行尚不满足 `vault.MatchIndexLine` 时，于同一写事务内原地补写 `[project: <name>]`（校验单行且不含 `[`、`]`、`;`）。 |
| `C-03` | 离线补扫工具路径推导防污染 | `sniffAntigravityStore` 从工具调用绝对路径参数反推 `cwd` 时，必须先剔除 `IsHostConfigDir`、记忆仓库自身目录、`~/.agents/`、`/tmp/` 与系统临时目录，避免首步读取 `~/memory` 或 `~/.agents/skills` 等自带 `.git` 的目录误判归属，对剩余有效路径按频次投票后再经 `ResolveProjectRoot` 归一。 |
| `C-04` | 共享 `EntryPage` / `MemoryEntryDTO` 兼容保护 | Web REST `GET /api/v1/entries` 与 CLI `memctl entries --json` 共用 `app.EntryPage`（`MemoryEntryDTO`），前端组件依赖 `rawLine` 与 `metadata`。严禁删改共享 DTO 字段；精简投影须仅作用于 [`internal/mcp/tools.go`](../../internal/mcp/tools.go) 的 `memoryEntries` 响应层，并保留 `includeRaw: true` 开关。 |
| `C-05` | Antigravity Hook `protojson` 输出契约区分 | 宿主按严格 `protojson` 解析 `stdout`，未知顶层键会触发解码错误。`start --agy`（`SessionStart`）在非主会话跳过时输出 `{"injectSteps":[]}`；`sync --agy`（`Stop`）无论正常同步还是跳过，统一输出 `{"decision":""}`（匹配 `StopHookResult`）；保留 `AGENT_MEMORY_INCLUDE_SUBAGENTS=1` 作为显式开启子智能体注入与采集的开关。 |
| `C-06` | 无锁校验 `BaseHead` 与只读列表派生标记 | `dreamHintWithStaleAnchors` 在 `SessionStart`（含 `sync=busy` 路径）中核对提案 `BaseHead` 时，必须走无锁只读 Git 引用读取（严禁申请 `.git/memctl.lock`）；`memctl dream --list` 保持磁盘提案文件只读不改写，仅在响应结构中补充布尔派生字段 `headDrifted`。 |

## 6. 已拍板决策记录（`OD-01` 至 `OD-04`）

| 编号 | 决策主题 | 已锁定方案（`2026-12-24` 拍板） | 否决备选及理由 | 涉及模块与契约文档 |
| --- | --- | --- | --- | --- |
| `OD-01` | 主题文件与工作区项目关联方式 | 方案 A：在 `memctl add` 与 `memory_append` 增加可选 `project` 参数，自动维护 `MEMORY.md` `## Index` 的 `[project: <name>]` 标签（含存量裸链接幂等补标），保持文件名规则不变。 | 否决方案 B（放宽 `IsProjectNotePath` 支持后缀匹配）：存在跨项目词干误命中风险。 | `internal/cli`、`internal/mcp`、`internal/app/entries.go`；`docs/04`、`docs/09` |
| `OD-02` | Antigravity 子智能体与 `run_workflow` 派生会话隔离 | 方案 A：移除 `PostInvocation` 并要求 `Stop` 输出 `{"decision":""}`；基于已证实的 `HookArgsCommon`（`parentConversationId`、`rootConversationId`、`agentName`）原生跳过非主会话注入与入池，并将 `ANTIGRAVITY_CONVERSATION_ID` 纳入环境变量 `SID` 解析链（保留 `AGENT_MEMORY_INCLUDE_SUBAGENTS=1` 开关）。 | 否决方案 B（仅注入精简版并按文本特征过滤）：宿主已原生提供精确层级字段【已证实】，无需依赖脆弱文本启发式。 | `internal/assets/adapters/antigravity`、`internal/hookio`、`internal/corpus`、`internal/cli`；`docs/04`、`docs/12` |
| `OD-03` | `kind: event` 守卫在草案迭代期的摩擦处理 | 方案 A：维持 `EVENT_PROTECTED` 强不可变守卫，在 `1,500 B` 预算内精简 `INSTRUCTIONS.md` 并收紧 MCP 工具描述与 Skill 指引，明确演进中状态用 `kind: state`。 | 否决方案 B（允许同 `sid` 在 `24 h` 内改写 `kind: event`）：削弱审计不可变承诺并增加守卫例外复杂度。 | `internal/assets/INSTRUCTIONS.md`、`internal/mcp/tools.go`、`skills/memctl/SKILL.md`；`docs/10` |
| `OD-04` | 陈旧 `ready` 提案的处理策略 | 方案 A：`dreamHintWithStaleAnchors` 无锁读取时跳过 `BaseHead != HEAD` 的提案（不主动改写提案文件），由 `memctl dream --list` 派生标注 `headDrifted: true`。 | 否决方案 B（自动懒更新写回 `status: "stale"`）：只读列表与启动提示路径产生隐式磁盘写副作用，增加并发竞态。 | `internal/app/session.go`、`internal/app/dream.go`、`internal/dream/dream.go`；`docs/03`、`docs/04`、`docs/12` |
