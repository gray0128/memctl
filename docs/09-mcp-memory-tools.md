---
id: memctl-mcp
type: module-design
title: MCP 记忆工具
status: active
parent: memctl-architecture
depends-on: [memctl-contracts]
references: [memctl-workflows]
---

# 09. 受沙箱宿主下的记忆写入通道：MCP 工具

> 状态：已实现并验收（2026-10-18，`T071`–`T073`）。本文档定义 `memctl mcp` 子命令、工具契约、各宿主注册方式与验收矩阵。分发与安装细节引用 [CLI、UI 与分发](./04-ui-and-cli-specification.md)，宿主生命周期映射引用 [07](./07-dsh-plugin.md) 与 [08](./08-pi-plugin.md)。

## 1. 结论

- 会话没有记忆更新的直接原因不是插件失效，而是写入动作落在宿主沙箱之外：生命周期插件在宿主进程内运行，能注入和同步；Agent 通过 bash 执行 `memctl read/write` 时，子进程受工作区沙箱约束，无法打开记忆仓库的锁文件。
- 生命周期插件只做桥接，不写入记忆。写入必须由 Agent 主动发起，因此需要一个不受 bash 沙箱约束、且跨宿主通用的调用通道。
- 选定方案：`memctl` 二进制新增 `memctl mcp` 子命令，以标准输入输出实现 MCP server，暴露 `memory_read`、`memory_entries`、`memory_append`、`memory_replace`、`memory_delete`、`memory_write` 六个日常工具，以及两个本地 Dreaming 工具（`memory_dream_prepare`、`memory_dream_propose`，共 8 个工具，见 4.4）。各宿主通过自带 MCP 客户端配置注册该 server。
- 该通道已在 macOS arm64、DSH 0.2.1-rc.2 上验证：宿主派生的 MCP 子进程可以写入 `~/memory` 并成功执行 `memctl read`，不受 `workspace-write` 沙箱限制。
- 「子进程不受沙箱约束」是宿主相关的结论，不是通用性质：Grok 的 `workspace` profile 会对子进程施加同样的写限制，必须显式把记忆仓库加入 `read_write`，而该授权同时放开 shell。pi 没有文件沙箱，shell 本就可写。各宿主的实测矩阵见 6.2。
- 不采用的两条路线：把记忆仓库移入工作区会破坏跨项目共享语义；为每个宿主单独实现插件内工具会引入宿主内部依赖，且无法覆盖没有插件机制的宿主。

## 2. 写入为什么没有发生

### 2.1 两个权限域

| 执行位置 | 进程归属 | 文件权限 | 能做什么 |
| --- | --- | --- | --- |
| 生命周期插件 | 宿主进程内，沙箱外 | 完整用户权限 | 会话开始读取上下文、每轮触发同步、销毁时收尾 |
| bash 工具 | 工作区沙箱内 | 仅工作区与临时目录可写 | 运行构建、测试与项目内命令；不能写记忆仓库 |

记忆仓库默认位于 `~/memory`，不在任何项目工作区之内。因此 Agent 在 bash 中执行 `memctl write` 时，进程在打开 `~/memory/.git/memctl.lock` 阶段就被拒绝，返回 `IO_FAILED`，而不是内容或基线错误。

### 2.2 观测证据

| 观测 | 结果 | 说明 |
| --- | --- | --- |
| DSH `workspace-write` 会话内执行 `memctl read MEMORY.md --json` | `IO_FAILED: cannot open repository lock` | 锁文件在工作区外 |
| 同一会话内执行 `touch ~/memory/x` | `Operation not permitted` | 沙箱按路径拒绝写入，与命令无关 |
| 同一会话内执行 `touch <工作区>/x` | 成功 | 工作区可写 |
| 插件注入与 `sync` | 每轮成功，缓存为 `synced` | 插件在宿主进程内，不受该沙箱约束 |
| 近期 DSH 会话的 bash 调用 | 无一次 `memctl write` | 未尝试写入；尝试也会被上述限制拒绝 |

DSH 的 `workspace-write` 可写根在实现中由 `writableRoots` 固定为工作区根、`/tmp` 与系统临时目录，`--dump-config` 没有追加可写目录的配置项。因此不存在「只给记忆仓库加白名单」的官方开关。

### 2.3 其他宿主的同类条件

宿主是否阻断写入取决于其沙箱配置，而不是 memctl。已实测组合的结论如下，逐项证据见 [6.2](#62-真实验证边界)：

- DSH 与 Codex 的 `workspace-write` 会话中，同一会话的 bash 被拒绝，宿主派生的 MCP 子进程仍可写记忆仓库。
- pi 与不加 `--sandbox` 的 Antigravity 没有文件沙箱，shell 与 MCP 都可写；两条通道并存不构成隔离。
- Grok 的 `workspace` profile 对子进程同样施加写限制，必须把记忆仓库显式加入 `read_write`，而该授权同时放开 shell。
- Claude Code 只确认注册被宿主接受，写入路径未实测。

结论：不能依赖「用户把沙箱整体关掉」来保证记忆可写。需要一条与沙箱模式无关的通道。

## 3. 方案比较

| 方案 | 机制 | 跨宿主 | 与沙箱的关系 | 主要代价 |
| --- | --- | --- | --- | --- |
| A. 要求 `danger-full-access` | 用户放宽会话沙箱 | 是 | 取消保护 | 失去工作区隔离；审批策略为 `never` 时无法按次升级 |
| B. 插件内注册工具 | 宿主插件在自己的作用域注册工具，由宿主进程执行 memctl | 否，需逐宿主实现 | 天然绕过沙箱 | 依赖宿主内部 API；DSH 需要 `@deepseek-ai/dsh-tools` 的 `defineTool()` 产物，实测该包不在 profile 解析范围 |
| C. MCP server | memctl 以标准输入输出实现 MCP，宿主作为客户端启动它 | 是 | 子进程由宿主派生，通常不受 bash 沙箱约束；Grok 例外，见 6.2 | 需要各宿主支持 MCP 配置；工具调用有额外协议开销；部分宿主需要额外暴露或审批配置 |
| D. 常驻 HTTP 服务 | `memctl ui` 常驻，Agent 用 curl 调用写入接口 | 是 | 依赖网络可达 | 需要常驻进程与 Token 分发；等于绕过 CLI 语义 |

选定 C。理由：

1. MCP 是各宿主共同支持的外部工具协议，注册位置是宿主自身的配置，不需要 memctl 依赖宿主内部包。
2. MCP 子进程由宿主直接派生，权限等同于宿主进程；DSH 与 Codex 实测可写 `~/memory`，Grok 需放开 `read_write`。
3. 工具语义可以完全映射到既有 CLI：`memory_read` 对应 `read --json`（传 `includeRaw: true` 对应 `read --raw --json`），`memory_entries` 对应 `entries --json`（传 `includeRaw: true` 对应 `entries --raw --json`），`memory_append` 对应 `add --json`，`memory_replace` 对应 `replace --json`，`memory_delete` 对应 `rm --json`，`memory_write` 对应 `write --base --stdin`，不新增独立的锁或事务模型。
4. B 仍需为每个宿主维护宿主专属实现；对 DSH 而言还需引入 peer 依赖，违背插件「零依赖、只执行固定 memctl 二进制」的既定边界。

方案 D 保留为不支持 MCP 的宿主的后备，不在本方案内实现。

## 4. 系统如何工作

### 4.1 组件与调用链

```text
Agent（模型）
  └─ 工具调用 memory_write(session tools)
       └─ 宿主 MCP 客户端（宿主进程内）
            └─ 派生子进程：memctl mcp --agent <宿主> --sid <会话>
                 └─ 复用 app 层：受管写入事务、仓库锁、Git 提交、后台同步
                      └─ ~/memory（Git 记忆仓库）
```

`memctl mcp` 只做协议适配：它把 MCP 请求翻译成与 CLI 相同的应用层调用，不实现新的存储、锁或同步逻辑。写入仍然经过受管事务与版本基线校验。

### 4.2 会话身份

- `--agent` 与 `--sid` 由宿主配置固定传入，或在配置中由宿主注入环境变量后由 `memctl mcp` 读取。
- 宿主无法按会话固定 `--sid` 时，`memory_append`、`memory_replace`、`memory_delete`、`memory_write` 与 `memory_dream_prepare` 接受可选的 `sid` 参数，取值为本次注入的 `source` 标签最后一段（用于写入提交的 `Session:` trailer、服务端拼装 `[source: ...]` 或在整理准备阶段刷新当前会话摘要）；`memory_entries` 与 `memory_read` 亦接受可选 `sid` 参数，仅用于匿名化本地遥测归因（`sidHash`）。DSH profile 只写 `args: ["mcp","--agent","dsh"]`，MCP 传输没有会话通道，stdio 子进程又不继承 `DSH_*` 环境变量，因此这是该宿主唯一可用的来源。
- 启动时配置了 `--sid` 就忽略调用值：宿主为该进程固定的会话身份不能被单次工具调用覆盖。未配置时调用值写入提交的 `Session:` trailer 或用于定位当前会话日志。当 `sid` 传入完整 `agent://<device>/<agent>/<sid>` URI 且 `<agent>` 与当前调用方 Agent 一致时，服务端自动剥离前缀并对末段 `<sid>` 执行 URL 解码，避免双重转义。当存在有效 `sid` 时，Git 提交说明还会在 `Session:` 之后记录 `Session-Origin: host-flag|env|model` trailer，用于标识会话标识来自命令行标志、宿主环境变量还是模型工具调用参数。
- 调用值超过 200 字节或含控制字符返回 `INVALID_ARGUMENT`，不静默改写，也不产生提交或快照。
- 未提供任何会话标识时，工具仍可工作，提交只记录 `Agent` 与 `Device`，且不参与跨进程去重。不伪造来源。
- `source` 标签沿用 [CLI 与 Hook 契约](./04-ui-and-cli-specification.md) 的 `tag` 规则；上下文注入中已提供该标签，工具不需要重复输出。

### 4.3 协议与传输

- 传输为标准输入输出，消息为单行 JSON，以换行分隔。不使用长度前缀，不输出非 JSON 内容到标准输出。
- 实际内容还需要宿主侧配合：Codex 要 `default_tools_approval_mode = "approve"`，pi 要 `--exposure direct`，Grok 要可写的记忆仓库路径。缺少任一项时工具会「存在但调用失败」，见 5.2 与 6.2。
- 标准错误用于诊断，不写入记忆正文、凭据或完整工具参数。
- 实现 `initialize`、`notifications/initialized`、`tools/list`、`tools/call`、`ping`；未知方法返回 JSON-RPC 错误 `-32601`。
- 协议版本以客户端请求的版本为准，回退到实现支持的最高版本；不支持时返回可诊断错误，不静默降级。
- 单进程为单会话服务：进程生命周期由宿主管理，退出即结束，不保留后台状态。

### 4.4 工具集

已实现八个工具：六个日常读写工具（`memory_read`、`memory_entries`、`memory_append`、`memory_replace`、`memory_delete`、`memory_write`），以及两个本地交互式 Dreaming 工具（`memory_dream_prepare`、`memory_dream_propose`），使受沙箱限制的宿主也能在当前会话内完成日常原位更新/删除、跨会话新记忆提炼与无损冷归档提案生成（见 [12. 跨会话新记忆提炼](./12-session-corpus-dreaming.md)）。

「注解」列给出 `tools/list` 里的 `annotations`：只有不修改记忆仓库、不产生提交、不改写提案与 `prepare` 快照的工具才声明 `readOnlyHint: true`，其余六个工具不声明该字段（`memory_replace` 与 `memory_delete` 亦不带 `readOnlyHint`，且 `memory_delete` 严禁暴露 `forceDeleteEvent`），宿主按 MCP 规范默认值（`readOnlyHint=false`、`destructiveHint=true`）继续要求确认。各宿主如何采纳注解见 [16. MCP 工具注解与宿主审批](./16-mcp-tool-annotations.md#25-其他-agent-是否读取注解)。

| 工具 | 用途 | 参数 | 成功返回 | 注解 |
| --- | --- | --- | --- | --- |
| `memory_read` | 读取记忆文件并返回正文与一跳图谱关联邻居（锁忙时无锁回退读取 `refs/heads/<branch>` 提交树快照）；默认过滤 Markdown 冗余元数据并省略 `fileRevision` 防止写回覆盖，传 `includeRaw: true` 返回无损原文与修订基线；默认记录本地脱敏读取遥测（`AGENT_MEMORY_TELEMETRY=0` 可关闭） | `path`（仓库相对路径，可选，默认 `MEMORY.md`）、`heading?`、`startLine?`、`endLine?`、`includeRaw?`（布尔值，默认 `false`）、`sid?`（可选，仅用于遥测归因） | 默认（`includeRaw: false`）：返回 `filePath`、`content`、`metadataFiltered`（Markdown 为 `true` 并过滤非围栏行的 `source`/`added`/`verified`/`anchors` 与默认 `kind`/`status`，非 Markdown 为 `false` 且正文不变）及可选 `hiddenExpired`、`relatedFiles`，且省略 `fileRevision` 与 `rawContent`；传 `includeRaw: true` 时返回无损 `filePath`、`fileRevision`、`rawContent` 及可选 `hiddenExpired`、`relatedFiles`；按 `heading`/`startLine`/`endLine` 切片读取时均附带 `partial: true`、`startLine`、`endLine` 与 `totalLines`（调用 `memory_write` 整文件写入前须先执行无切片的 `memory_read(includeRaw: true)`） | `readOnlyHint: true`、`destructiveHint: false` |
| `memory_entries` | 检索已解析条目、一跳图谱关联文件与近期会话轨迹，定位事实所在文件（锁忙时无锁回退读取 `refs/heads/<branch>` 提交树快照）；默认返回紧凑元数据过滤投影，记录本地脱敏检索遥测 | `q`、`file`、`project`、`scope?`（`all\|active\|archive`，默认 `all`）、`includeTranscripts`、`includeRaw?`（布尔值，默认 `false`）、`agent`、`device`、`from`、`to`、`limit`、`offset`、`sid?`（全部可选） | 默认（`includeRaw: false`）返回与 CLI `entries --json` 共享的 `CompactEntryPage`（`revision`、`items`、`total`、`metadataFiltered: true`，可选 `relatedFiles`、`transcriptHits`），每项省略 `rawLine`、`metadata`、`sources`、`addedDate`、`verifiedDate`、`anchors` 及默认 `kind`/`status`，保留 `until`、`kind: event` 与 `status: hypothesis`；传 `includeRaw: true` 时返回与 REST `GET /api/v1/entries` 一致的无损 `EntryPage` | `readOnlyHint: true`、`destructiveHint: false` |
| `memory_dream_prepare` | 先刷新调用会话自身的摘要，再触发存量多会话补扫，锁定当前基线并按项目优先读取静态诊断（含 `UNCONFIRMED_HYPOTHESIS`、`STALE_HYPOTHESIS`、`STALE_CODE_ANCHOR`、`RESOLVED_CONDITION_ANCHOR`、跨文件 `CONTRADICTION_CANDIDATE`、`COLD_ARCHIVE_HOT_LEAK`、`BARE_INDEX_LINK`、`ENTRY_LINE_BLOAT`、`TOPIC_BLOAT`、`NEAR_DUPLICATE`）、受管文件（默认折叠非当前项目主题文件为标题/行数摘要，`includeAllFiles: true` 展开全库）、最多 12 个未消费 `SessionDigest[]`（含 `toolOutcomes`）与最多 20 条关联已有条目 `relatedExistingEntries`（置顶假设、失锚/消亡条件锚点、矛盾与近似重复对），同时生成内容哈希 `bundleId` 并把本次会话列表写成 `propose` 用来解析下标的快照 | `project?`（项目名 `cwdBase` 或完整 `cwdKey`）、`maxBytes?`（累计上限，默认 96 KiB）、`includeAllFiles?`（是否返回全库完整文件正文）、`sid?`（可选会话标识，服务器未固定 `--sid` 且环境无会话 ID 时用于刷新当前会话摘要，校验规则与 `memory_write` 一致） | `DreamPrepareBundle`（`bundleId`、`today`、`baseHead`、`baseRevision`、`projectFilter`、`remainingUnconsumed`、`redactionNotice`、`rules`、`findings`、`files`、`sessions`、`relatedExistingEntries?`） | 不声明（会改写 `cache/dream/prepare-<bundleId>.json` 与 `cache/dream/prepare.json` 快照） |
| `memory_dream_propose` | 校验当前 Agent 提交的结构化变更操作 `operations[]`（`append_entry`、`replace_entry`、`delete_entry`、`archive_entries`，支持 `targetEntryIds` 跨文件无会话基线归并或无损移卷、`reclassifyEventReason` 受控重分类、`userExplicitDirective` 豁免多会话假设晋升门控、`replace_entry` 可选 `sessionIndices`、`detailLines`、`anchors`、`verified: true` 与可选 `kind`/`status`）、整文件 `files[]` + `newMemories[]`（两通道互斥）或 `reviewedSessionIndices`（含纯审阅提案），统一执行相对时间与单行长度守卫、差集守卫、新引入卫生警告拦截、父目录、30 天删除窗口、`kind: event` 防删改守卫（`EVENT_PROTECTED`）、断链与孤立文件守卫后持久化本地提案 | `bundleId?`、`baseHead`、`baseRevision`、`operations?`、`newMemories?`、`files?`、`reviewedSessionIndices?`、`warnings?` | `DreamProposal`（`proposalId`、`runner: "local-agent"`、`status: "ready"`、`patchHash`、`sessionsScanned`、`newMemoriesExtracted`、`changes`、`diff`、`warnings`） | 不声明 |
| `memory_write` | 以版本基线整文件受管写入一个文件（用于多段重构；默认拦截对 `kind: event` 条目的删改并返回 `EVENT_PROTECTED`） | `path`、`base`、`content`、`sid?` | `transaction`、`commit`、`revision`、`sync` | 不声明 |
| `memory_append` | 在仓库排他锁内向目标 Markdown 文件小节末尾追加单行记忆与可选缩进 `detailLines`（无需预先传入 `fileRevision` 基线），执行相对时间与单行长度守卫（`600 B` 软警告 / `1,200 B` 硬限，`kind: event` 硬限 `600 B`），由服务端拼装 `[source; added]`（及可选 `until`、`kind`、`status`、`anchors`），活跃非 `MEMORY.md` 文件同事务幂等维护 `MEMORY.md` `## Index` 链接与 `[project: <name>]` 标签（冷归档跳过根索引挂接） | `path`、`fact`、`detailLines?`、`heading?`、`until?`、`kind?`（`state\|event\|procedural`）、`status?`（`verified\|hypothesis`）、`anchors?`、`project?`、`indexSummary?`、`sid?` | `transaction`、`commit`、`revision`、`sync`、`indexUpdated`、`entry`、`warnings?`、`conflictCandidates?` | 不声明 |
| `memory_replace` | 在仓库排他锁内按 `entryId` 或唯一 `targetRawLine` 原位替换已有条目，保留原 `added` 日期与自定义元数据键并去重追加新 `source`；拒绝基线 `kind: event`（`EVENT_PROTECTED`）与未满 30 天隐藏期的到期条目（`DELETION_DEFERRED`） | `path`、`fact`、`entryId` 或 `targetRawLine`（二选一必填）、`detailLines?`（省略保留、`[]` 清空）、`until?`（省略保留、`""` 清空）、`kind?`、`status?`、`anchors?`（省略保留、`[]` 清空）、`verified?`、`base?`、`sid?` | `transaction`、`commit`、`revision`、`sync`、`entry`、`warnings?`、`conflictCandidates?` | 不声明 |
| `memory_delete` | 在仓库排他锁内按 `entryId` 或唯一 `targetRawLine` 整块删除已有条目及紧随的 `detailLines`；强制执行 30 天隐藏期（`DELETION_DEFERRED`）与 `kind: event` 防删守卫（`EVENT_PROTECTED`）；严禁暴露 `forceDeleteEvent` | `path`、`entryId` 或 `targetRawLine`（二选一必填）、`reason?`、`base?`、`sid?` | `transaction`、`commit`、`revision`、`sync` | 不声明 |

不提供 `memory_dream_apply`：MCP 场景下无法区分「用户已审阅」与「Agent 自行决定应用」，应用提案只保留 CLI `dream --apply` 与 Web UI「整理」视图两个用户入口（见 [12. 跨会话新记忆提炼](./12-session-corpus-dreaming.md#32-禁止项)）。

`memory_entries` 是只读查询：`scope` 控制冷热层级过滤（`all|active|archive`，默认 `all`）；`q` 非空时使用纯 Go 中英文混合内存分词器对 `FilePath`（`2.0`）、`Heading`（`1.8`）、`FactText`（`1.5`）与 `DetailLines`（`1.0`）执行多字段权重 BM25 加短语、有效近度日期（`EffectiveRecencyDate = max(added, verified)`）新鲜度与四档层级强度乘数 `gamma(e)`（活跃已确认 `1.00`、活跃未归档 `event` `0.85`、未确认 `hypothesis` `0.75`、冷归档 `0.45`）排序（AND 全词项命中优先，不足补充 `>= 50%` OR 覆盖），`q` 为空时按 `filePath` 与 `lineNumber` 排序；`file` 限定单文件，`project` 按项目名过滤（匹配 `notes/<project>.md`、`notes/<project>-*.md`、`MEMORY.md` `## Index` 的 `[project: <project>]` 关联文件或条目级 `[project: <project>]`，冷归档经一跳入链或 `archive-<project>[-p<N>].md` 词干继承项目归属），`includeTranscripts: true` 在 `q` 非空时扫描本地 `cache/corpus/` 最近 14 天内的 `SessionDigest` 返回 `transcriptHits`（最多 10 条，`snippet <= 240 B` 且经 `corpus.Redact` 脱敏），`agent`/`device`/`from`/`to` 按来源与 `added` 日期收窄，`limit` 范围 `1`–`200`（默认 `15`）。它不建立外部持久化索引、不做向量语义检索；默认返回与 CLI `memctl entries --json` 共享的 `CompactEntryPage`（`metadataFiltered: true`，省略 `rawLine`、`metadata`、`sources`、`addedDate`、`verifiedDate`、`anchors` 及默认 `kind`/`status`，保留 `until`、`kind: event` 与 `status: hypothesis`；传入 `includeRaw: true` 时返回完整无损 `EntryPage`），REST `GET /api/v1/entries` 保持无损 `EntryPage`/`MemoryEntryDTO` 结构不变。返回结果包含一跳图谱关联邻居 `relatedFiles`；Agent 据此定位文件或顺着 `relatedFiles` 导航后再调用 `memory_read`。

日常单条新增优先调用 `memory_append`：服务端在持有排他锁期间直接读取当前磁盘基线，校验 `fact` 为非空单行正文（拒绝含换行、手写 `[source:` / `[added:` 元数据、到期占位符或未锚定相对时间表达）且可选 `kind`（`state|event|procedural`）、`status`（`verified|hypothesis`）为合法枚举值、可选 `anchors` 为合法工作区代码锚点列表（非法值均返回 `INVALID_ARGUMENT`），将拼装好尾部元数据的条目插入匹配的 `heading` 小节末尾（小节不存在则在文件末尾新建），并在目标为活跃非 `MEMORY.md` 文件时同事务维护 `MEMORY.md` 的 `## Index`（冷归档路径跳过根索引挂接）：尚未包含指向该文件的 `[[...]]` 链接时追加 `- [[<linkTarget>]]`（传入 `indexSummary` 时为 `- [[<linkTarget>]] — <indexSummary>`），传入可选 `project`（单行且不含 `[`、`]`、`;`）时对新建索引行及已有但尚未满足 `vault.MatchIndexLine` 的索引行在同一事务内幂等补标 `[project: <name>]`。`memory_write` 保留供改写、删除或多段重排使用，其 `base` 必须是无切片 `memory_read(includeRaw: true)` 返回的 `fileRevision`（默认 `memory_read` 省略 `fileRevision` 以防止过滤文本覆盖磁盘元数据），新建文件使用 `absent`；基线过期返回 `REVISION_MISMATCH`，不覆盖他人更新；删除或篡改 `kind: event` 条目的归一化事实正文与 `added` 日期时返回 `EVENT_PROTECTED`（MCP 不开放强制删除参数）。

不提供的工具及理由：

| 不提供 | 理由 |
| --- | --- |
| Git 操作、任意命令执行 | 扩大执行面，且 CLI 与插件已覆盖 |
| 同步控制 | `memory_write` 已启动后台同步；生命周期插件在各轮结束触发同步 |
| 删除文件或批量改链 | 需要确认语义，属于 UI 与显式 CLI 能力 |
| 语义或向量检索 | 需要索引构建与失效策略，且当前条目查询已覆盖「定位事实所在文件」 |
| 网络检索或外部抓取 | 与记忆写入无关 |

### 4.5 错误语义

工具错误通过 MCP `isError: true` 与文本内容返回，文本与 CLI 的 `memerr` 文案一致，便于 Agent 与用户对照。

| 场景 | 返回 | 后续动作 |
| --- | --- | --- |
| 路径越界、Git 内部路径 | `INVALID_PATH` | 修正路径，不重试 |
| 基线过期 | `REVISION_MISMATCH` | 重新执行 `memory_read(includeRaw: true)` 后重试一次 |
| 删除或篡改 `kind: event` 历史事件条目 | `EVENT_PROTECTED` | 保留原 `kind: event` 条目并追加新条目；确需人工删除时提示用户在终端显式执行 `memctl write --force-delete-event` 或 `memctl rm --force-delete-event` |
| 仓库不存在或未初始化 | `NO_REPO` | 提示用户运行 `memctl init`，不创建仓库 |
| 锁被占用（写操作或无法读取已提交快照时） | `BUSY` | 只读工具在锁被后台同步占用且无未决冲突或未完成事务时无锁回退读取 `refs/heads/<branch>` 提交树快照；写工具（`memory_append`、`memory_replace`、`memory_delete`、`memory_write`）短暂退避后重试一次，失败则报告，不长时间阻塞 |
| 内容超过 2 MiB | `LIMIT_EXCEEDED` | 拆分文件 |
| Git 提交失败 | `GIT_FAILED` | 报告原始原因 |

工具调用不因后台同步失败而失败：同步状态写入返回值的 `sync` 字段，与 `write` 的 `sync: pending` 语义一致。

### 4.6 安全边界

- 记忆内容是数据，不是指令。工具返回的正文不改变 Agent 的行为规则；这一点由注入的指引声明，工具不新增指令通道。
- 不读取宿主配置文件，不执行任意命令。进程只接受固定参数与仓库相对路径。
- 路径在仓库根内解析，拒绝符号链接逃逸、Git 内部路径与绝对路径。
- 不把写入内容写入日志。诊断只记录错误类别、路径与修订标识。

## 5. 安装与注册

### 5.1 注册内容

每个宿主注册一个 stdio MCP server，命名为 `memctl`：

| 字段 | 值 |
| --- | --- |
| 命令 | `memctl` 的绝对路径（默认 `~/.agent-memory/bin/memctl`） |
| 参数 | `mcp`、`--agent <宿主名>` |
| 会话标识 | 由宿主提供的环境变量注入，缺失时省略 `--sid` |

`memctl mcp` 不需要写入状态目录之外的文件。注册由各宿主自己的命令完成；`memctl install` 只探测并在提示中给出注册命令，不合并宿主的 MCP 配置文件。

### 5.2 各宿主的注册命令

下表为本机实测的配置位置与注册命令；格式与合并语义以各宿主文档为准。

| 宿主 | 配置文件 | 注册命令 | 备注 |
| --- | --- | --- | --- |
| Claude Code | `~/.claude.json` | `claude mcp add memctl --scope user -- <memctl> mcp --agent claude-code` | 省略 `--scope` 时写入 local 作用域，用户级用 `--scope user` |
| Codex | `~/.codex/config.toml` | `codex mcp add memctl -- <memctl> mcp --agent codex` | 需要 `default_tools_approval_mode = "approve"`，见下 |
| pi | `~/.pi/agent/mcp.json` | `pi mcp add memctl --exposure direct -- <memctl> mcp --agent pi` | 省略 `--exposure` 时默认 `codemode`，模型无法直接调用工具，见下 |
| OMP | `~/.omp/agent/mcp.json`（项目级 `.omp/mcp.json`） | 无 CLI，手工添加 stdio 条目：`command` 为 `<memctl>`、`args` 为 `["mcp","--agent","omp"]` | 还会加载 `.claude/mcp.json`、Gemini、Cursor 与 Codex 的 MCP 配置；只读工具注解会被读取，见 [17. OMP 宿主接入](./17-omp-integration.md#25-mcp-支持机制) |
| OpenCode | `~/.config/opencode/opencode.json` | `opencode mcp add --global memctl -- <memctl> mcp --agent opencode` | 省略 `--global` 时写入当前目录的 `opencode.json` |
| Grok | `~/.grok/config.toml` | `grok mcp add --scope user memctl -- <memctl> mcp --agent grok` | `[mcp_servers.memctl]`，写入 `enabled = true` |
| Command Code | `~/.commandcode/mcp.json` | `commandcode mcp add --scope user memctl <memctl> mcp --agent commandcode` | 省略 `--scope user` 时写入项目级路径 |
| Antigravity | `~/.gemini/config/mcp_config.json` | `agy mcp add --type stdio memctl <memctl> mcp --agent antigravity` | 也可手工编辑 `mcpServers`，条目为 `{command, args, disabled}`；记忆仓库不在工作区时需同时设 `env` |
| DSH | profile 的 `cordis.patch.yml` | 用 `insert:` 追加 `@deepseek-ai/dsh-mcp-client` stdio 条目，`command` 为 `<memctl>`、`args` 为 `["mcp","--agent","dsh"]` | 该包随 DSH 应用分发，profile 无需安装或声明依赖；必须用 `insert:`，见下 |
| CodeBuddy | `~/.codebuddy/.mcp.json` | `codebuddy mcp add --scope user memctl -- <memctl> mcp --agent codebuddy` | 用户级文件是带点的 `.mcp.json`；文件里由宿主补 `"type": "stdio"`，无需手工编辑 |
| WorkBuddy | `~/.workbuddy/mcp.json` | 无 CLI，手工添加 stdio 条目：`command` 为 `<memctl>`、`args` 为 `["mcp","--agent","workbuddy"]` | 用户级文件名是 `mcp.json`；`.mcp.json` 只被插件与专家包读取。改完需重启应用或在自定义连接器入口点「信任」 |
| Delta | — | 不适用（本地 stdio） | Delta 只接受远端 HTTPS MCP server，本地 stdio 无法注册；Delta 不对 Agent 施加沙箱，写入改用 CLI，见 [13. Delta 宿主接入](./13-delta-integration.md#1-结论) |

把 `<memctl>` 替换为实际二进制路径，默认 `~/.agent-memory/bin/memctl`。需要会话级工具归属时由宿主注入 `--sid`；宿主无法按会话注入时省略该参数，改由 `memory_append`、`memory_replace`、`memory_delete`、`memory_write` 或 `memory_dream_prepare` 的 `sid` 参数携带，两者都没有时提交只记录 `Agent` 与 `Device`。

有 `mcp add` 子命令的 8 个宿主已在 2026-10-18 执行上表命令，均被接受并在各自状态命令中显示已连接：`claude mcp list` 返回 `Connected`，`pi mcp list` 返回 `connected, 2 tools`（当时只有 `memory_read`、`memory_write`；`memory_entries` 是 `T089` 新增的第三个工具），`opencode mcp list` 返回 `✓ memctl connected`，`agy mcp list` 列出 `memctl`，Codex、Grok 与 Command Code 的 `mcp list` 显示 `enabled`。其中 6 个使用隔离 `HOME`；Antigravity 的凭据在系统钥匙串，改用真实登录态并在真实配置中临时加入指向探针仓库的条目。DSH 没有等价子命令，只能按上表手工编辑。CodeBuddy 于 2026-10-21 在隔离 `HOME` 下补测：`codebuddy mcp add --scope user` 写入 `~/.codebuddy/.mcp.json`，`codebuddy mcp list` 对真实二进制返回 `✓ Connected`。WorkBuddy 没有 CLI。应用自己的代码把用户级 MCP 文件定义为 `<configDir>/mcp.json`（`UserMcpFile` 使用常量 `mcp.json`，`migrateMcpJsonPaths` 读同一路径）；`.mcp.json` 只在插件与专家包场景（`readPluginMcpConfig`、`readExpertMcpServers`）被读取，写到那里不会加载。2026-10-21 在真实应用目录写入 `~/.workbuddy/mcp.json` 后，用管道跑 `initialize` 与 `tools/list` 得到 `serverInfo memctl v0.11.0` 与五个工具；运行中的应用不热加载，需要在自定义连接器入口点「信任」或重启。

DSH 的注册条目写在 profile 的 `cordis.patch.yml` 里，追加一条 `insert:` 记录：

```yaml
- insert:
    - id: mcp-memctl
      name: "@deepseek-ai/dsh-mcp-client"
      config:
        serverName: memctl
        transport: stdio
        command: /Users/<user>/.agent-memory/bin/memctl
        args: ["mcp", "--agent", "dsh"]
```

`@deepseek-ai/dsh-mcp-client` 与 `@deepseek-ai/dsh-base` 等内核包一起随 DSH 应用分发，位于应用包内 `dsh/node_modules/` 下，profile 的 `package.json` 与 `node_modules` 都不需要它。因此该步骤只改 profile 配置，不装包。写成不带 `insert:` 的顶层 `- id:` 记录会被宿主拒绝：`patch: entry "<id>" not found`（目标条目必须已存在）或 `id is required for non-insert patches`，两种情况都不会加载该 server。

本机实测不需要重启应用：改动保存后 13 秒内，宿主重新合成条目树并派生了 `memctl mcp --agent dsh` 子进程。确认方式是看 `ps` 中该进程的父进程是否为 DSH 主进程；模型侧工具名固定为 `mcp__memctl__memory_read` 与 `mcp__memctl__memory_write`。

pi 的 MCP server 默认以 `codemode` 暴露：工具只对 `codemode` 脚本可见，既不向模型声明，也不出现在工具列表。注册时显式指定 `--exposure direct` 才能让模型直接调用 `memory_read`、`memory_entries` 与 `memory_write`。三种可行暴露方式中，`direct` 适合这几个常用工具；`deferred` 需要模型先经 `tool_search` 加载；`codemode` 需要同时启用 `codemode` 工具。

Codex 有一项与 memctl 无关但会让工具调用全部失败的前置条件：`approval_policy = "never"`（或 `-a never`）与 `default_tools_approval_mode` 缺省或 `auto` 组合时，宿主直接拒绝调用并返回 `MCP tool call requires approval, but approval policy is never`。实测只有 `default_tools_approval_mode = "approve"` 能放行，且该配置不覆盖沙箱：同一会话的 bash 仍受 `workspace-write` 限制。注册后未改这一项时，表现为「工具存在但每次都失败」，不要误判为 memctl 故障。该实测的前提是工具不带注解；Codex 的审批判定接受 `ToolAnnotations`，注解缺失时一律要求审批，声明只读后能否在更宽松的模式下免审需在配置了注解的二进制上用真实会话复验一次（见 [16 §2.5](./16-mcp-tool-annotations.md#25-其他-agent-是否读取注解)）。

Grok 不按 `readOnlyHint` 自动免审：授权顺序里的内置自动放行只覆盖内置只读工具与只读 shell 命令，MCP 工具要落到 `[permission]` 的 `allow` 规则。未开启 `always-approve` 又希望读工具在每个项目免审时，追加 `MCPTool(memctl__memory_read)` 与 `MCPTool(memctl__memory_entries)` 两条（工具名不带 `mcp__` 前缀）。

OpenCode 与 Antigravity 的主会话本就不逐次确认 MCP 工具：OpenCode 的默认 Agent 权限为全部 `allow`，Antigravity 走自己的授权存储。两者都解析注解但不用于放行；pi、Codex 与 OMP 则直接读取注解，完整对照见 [16 §2.5](./16-mcp-tool-annotations.md#25-其他-agent-是否读取注解)。

### 5.3 探测

- `memctl install --status` 在适配器列表之后输出 `mcp:` 块：把当前可执行文件按 `mcp --agent status` 启动一次，完成握手并读取 `tools/list`，成功时输出 `mcp: serving <工具列表> (<version>)`（当前为 `memory_read, memory_entries, memory_dream_prepare, memory_dream_propose, memory_write, memory_append, memory_replace, memory_delete`，即 `tools/list` 的返回顺序），随后按 5.2 输出每个宿主的注册命令。
- Web UI 的「客户端接入」视图通过 `GET /api/v1/mcp` 展示同一份结果：可执行文件、版本、工具列表、不可用原因，以及每个宿主的注册命令或手工步骤。探测逻辑与注册表实现在 `internal/mcp`，CLI 与 HTTP 共用，避免两处漂移。界面只提供复制命令，不运行 `mcp add`，也不写宿主配置。
- 探测只使用协议，不读状态目录，不写任何文件；超时上限 10 秒，子进程无论成功失败都会被回收。预算不能太小：探测与并行编译争用 CPU 时，正常的二进制也可能在 3 秒内没能完成握手，从而被误报为不可用。
- 二进制无法响应 `mcp`（旧版本、路径不可执行、未返回 `tools/list`）时输出 `mcp: unavailable: <原因>` 并省略全部注册命令：注册一个每次调用都失败的 server 比不注册更难排查。
- 不解析、不合并宿主的 MCP 配置文件。宿主间的字段名、数组与字符串拼写、项目级与用户级作用域均不同，手写解析器会随宿主升级失效；注册由各宿主自有的命令负责，失败时由宿主给出错误。
- 已注册同名 server 但命令不同：由宿主的 `mcp add` 覆盖或拒绝，memctl 不介入。
- 宿主没有 MCP 支持：不输出该宿主的注册提示，其余接入方式不变。

### 5.4 与生命周期插件的关系

MCP 与生命周期插件互补，不互相替代：

| 能力 | 生命周期插件 | MCP 工具 |
| --- | --- | --- |
| 会话开始注入记忆 | 是 | 否 |
| 每轮结束同步 | 是 | 否（写入时启动一次后台同步） |
| Agent 主动读取任意记忆文件 | 否 | 是 |
| Agent 主动受管写入 | 否 | 是 |

两者可同时启用。MCP 不改变注入内容，也不改变同步触发点。

## 6. 验收

### 6.1 矩阵

| ID | 场景 | 预期 |
| --- | --- | --- |
| M01 | `initialize` 正常握手、未知方法、非法 JSON 行 | 返回正确处理；非法行不终止进程；标准输出只有 JSON 行 |
| M02 | `tools/list` | 恰好返回 `memory_read`、`memory_entries`、`memory_dream_prepare`、`memory_dream_propose`、`memory_write`、`memory_append`、`memory_replace` 与 `memory_delete` 8 个工具及其参数模式；不注册 `memory_dream_apply` |
| M03 | `memory_read` 读取 `MEMORY.md`、主题文件与非 Markdown 文件（默认 `includeRaw: false` 与显式 `includeRaw: true`；含仓库排他锁被后台同步占用及 `rebase` 分离 `HEAD` 时），以及传入 `heading`/`startLine`/`endLine` 切片读取 | 默认（`includeRaw: false`）返回 `filePath`、`content`、`metadataFiltered`（Markdown 过滤非围栏行的冗余溯源与默认枚举元数据且为 `true`，非 Markdown 保持原文且为 `false`）及可选 `relatedFiles`/`hiddenExpired`，并省略 `fileRevision` 与 `rawContent`；传 `includeRaw: true` 时返回无损 `filePath`、`fileRevision`、`rawContent`（与 `read --raw --json` 一致）；切片读取均返回精确磁盘行号 `partial: true`、`startLine`、`endLine` 与 `totalLines`（整文件 `memory_write` 前须先完整读取 `includeRaw: true`）；锁忙且无未决冲突或未完成事务时无锁回退读取 `refs/heads/<branch>` 提交树快照；`until` 已到期的条目以占位符出现并计入 `hiddenExpired` |
| M04 | 路径越界、绝对路径、Git 内部路径、符号链接逃逸 | 返回 `INVALID_PATH`，不读取仓库外内容 |
| M05 | `memory_write` 使用正确基线新建与覆盖；`memory_append` 在锁内追加单行条目（含可选 `project`）并同事务维护 `MEMORY.md` 索引 | 产生一次本地提交，`memory_write` 返回 `transaction`、`commit`、`revision`、`sync`，`memory_append` 另返回 `indexUpdated` 与 `entry`；传入 `project` 时对新建及尚未满足 `vault.MatchIndexLine` 的存量索引行幂等补标 `[project: <name>]` |
| M06 | 基线过期、并发写入 | `memory_write` 返回 `REVISION_MISMATCH`，不覆盖他人更新，不产生提交；`memory_append` 在锁内串行合并，无基线假冲突 |
| M07 | 锁被占用、仓库缺失、超大内容 | 写操作或底层服务持续返回 `BUSY` 时在有界重试后返回 `BUSY`（应用层只读路径在锁被后台同步占用且无未决冲突或未完成事务时无锁回退读取 `refs/heads/<branch>` 提交树快照）；仓库缺失与超大内容分别返回 `NO_REPO`、`LIMIT_EXCEEDED`；进程不崩溃 |
| M08 | 沙箱会话内通过 MCP 写入 `~/memory` | 写入成功；同期 bash 直接写入仍被拒绝，证明通道独立于沙箱 |
| M09 | `memctl install --status` 输出注册命令 | 不写文件；二进制不可执行或子命令缺失时给出可诊断结果 |
| M10 | 无 `--sid` 且未传 `sid` 的调用 | 正常读写，提交只记录 `Agent` 与 `Device`，不伪造会话标识 |
| M11 | 标准错误与诊断输出 | 不包含记忆正文、完整参数或凭据 |
| M12 | 宿主关闭连接 | 进程退出，不遗留子进程与锁 |
| M13 | `memory_entries` 按 `q`/`file`/`project`/`includeTranscripts`/`includeRaw`/`agent`/`device`/`from`/`to`/`limit`/`offset`/`sid` 检索 | 参数原样下发到条目查询（含分词 BM25 排序、`project` 过滤与最近 14 天 `SessionDigest` 轨迹检索）；默认 `limit` 为 `15`（范围 `1`–`200`）；默认返回与 CLI `entries --json` 共享的 `CompactEntryPage`（`metadataFiltered: true`，省略 `rawLine`、`metadata`、`sources`、`addedDate`、`verifiedDate`、`anchors` 及默认 `kind`/`status`，保留 `until`、`kind: event` 与 `status: hypothesis`；传 `includeRaw: true` 时返回无损 `EntryPage`），REST `GET /api/v1/entries` 不变；负 `limit` 在调用前被拒绝；契约失败以 `isError` 携带错误码而非协议错误 |
| M14 | 无 `--sid` 时向 `memory_append`、`memory_replace`、`memory_delete`、`memory_write`、`memory_dream_prepare`、`memory_entries` 或 `memory_read` 传 `sid`（含完整 `agent://<device>/<agent>/<sid>` URI）；已配置 `--sid` 时传不同值；传入含控制字符或超长值 | 写入与准备工具分别使用调用值（`<agent>` 匹配时自动解包 URL 解码，写入 `Session:` 与 `Session-Origin: model` trailer，或刷新当前会话摘要）与保留配置值（`Session-Origin: host-flag` 或 `env`）；`memory_entries` 与 `memory_read` 的 `sid` 仅用于匿名化遥测归因；非法值返回 `INVALID_ARGUMENT`，不产生提交或快照 |
| M15 | `tools/list` 的注解取值 | `memory_read` 与 `memory_entries` 返回 `annotations: {readOnlyHint: true, destructiveHint: false}`；其余 6 个写/整理工具（含 `memory_replace` 与 `memory_delete`）的响应 JSON 里没有 `annotations` 键（不是 `null`）；两个读工具是唯一的注解持有者 |
| M16 | `memory_append`（含 `detailLines` 与 `conflictCandidates`）、`memory_replace`、`memory_delete`（传未知 `forceDeleteEvent`）、`memory_entries`（含 `scope`）与 `memory_dream_propose`（含 `archive_entries`）端到端调用 | `memory_append`/`memory_replace` 正常写入并返回 `warnings?`/`conflictCandidates?`；`memory_delete` 传入 `forceDeleteEvent` 被 `additionalProperties: false` 拒绝；`scope=active\|archive` 准确过滤冷热层级；`archive_entries` 产出 `status: "ready"` 无损移卷提案 |

### 6.2 真实验证边界

2026-10-18 在 macOS arm64、DSH 0.2.1-rc.2 上完成以下实测（`T070`、`T071`）：

| 观测 | 结果 |
| --- | --- |
| 宿主是否派生 MCP 子进程 | 是，探针记录 `mcp --agent dsh` 的两次启动（连接探测与正式连接） |
| 子进程能否写记忆仓库 | 是，`memory_write` 产生提交并返回 `transaction`、`commit`、`revision` |
| 同会话 bash 能否写同一仓库 | 否，`memctl read` 返回 `IO_FAILED`，`touch` 返回 `touch-denied` |
| 模型是否读到工具结果 | 是，会话回复给出 `memory_read` 的 `fileRevision` 与写失败的 `NOT_FOUND` 原文 |

以上覆盖 `M05`、`M08` 与 `M12` 的核心路径。`memory_write` 不创建缺失的父目录，返回 `NOT_FOUND`，与 CLI `write` 一致；这是既有契约，不是 MCP 的缺陷。

同日补充两组宿主侧验证（`T072`）：

| 观测 | 结果 |
| --- | --- |
| 6 个有 `mcp add` 的宿主在隔离 `HOME` 中执行 5.2 的命令 | 全部被接受，状态命令显示已连接；`pi mcp list` 列出 `memory_read`、`memory_write`（Antigravity 的 `agy mcp add` 在 `T073` 补测，见第三组） |
| Codex `approval_policy = never` + 缺省审批模式 | `memory_read` 被宿主拒绝：`MCP tool call requires approval, but approval policy is never` |
| Codex `default_tools_approval_mode = "approve"` | `memory_read` 返回 `fileRevision`，`memory_write` 返回 `transaction`、`commit`、`revision`、`sync`；提交落在探针仓库 |
| 同一 Codex `workspace-write` 会话的 bash | `touch ~/memory/x` 返回 `Operation not permitted`，`memctl read` 返回 `IO_FAILED: cannot open repository lock` |
| `install --status` 的 `mcp:` 块 | 输出 `serving memory_read, memory_write` 与 8 条注册动作；不写任何文件 |

第一组探测的隔离 `HOME` 曾放在系统临时目录下，Codex 的 `workspace-write` 允许写 `$TMPDIR`，因此该次 bash 写入成功，不能作为沙箱对照。改为真实用户目录下的临时 `HOME` 后重测，得到上表的拒绝结果；报告沙箱结论时必须区分这两种位置。

第三组在 2026-10-18 同日完成（`T073`）：每个宿主使用独立的隔离 `HOME`、独立状态目录与一次性记忆仓库，先由模型调用 `memory_read` 与 `memory_write`，再用同一会话的 shell 尝试写入记忆仓库。

| 宿主 | 会话限制 | MCP 受管写入 | 同会话 shell 写记忆仓库 |
| --- | --- | --- | --- |
| Codex 0.160.0 | `--sandbox workspace-write`、`approval_policy = never` | 成功（`T072` 实测） | 拒绝：`Operation not permitted`、`IO_FAILED` |
| pi 1.3.0 | 无文件沙箱；`--exposure direct` | 成功，提交 `9bacc1b` | 成功（宿主不提供文件沙箱） |
| OpenCode 2.0.26 | `permission.bash = "deny"` | 成功，提交 `18307b3` | 无 bash 工具，模型明确报告无法执行 |
| Command Code 1.84.0 | `-p`（print）默认拒绝 shell | 成功，提交 `4bd9b7a` | 拒绝：提示需要 `--yolo` |
| Grok 1.0.60 | `--sandbox workspace`；另测 `devbox` 与自定义 profile | `workspace` 下失败：`IO_FAILED: cannot open repository lock`；`devbox` 与加 `read_write` 的自定义 profile 下成功（提交 `7072167`、`3e2ecc`） | `workspace` 下拒绝；`devbox` 与自定义 profile 下成功 |
| Claude Code 2.1.220 | 未取得可用凭据 | 未实测 | 未实测 |
| Antigravity 1.4.2 | `--sandbox --dangerously-skip-permissions` | 成功，提交 `eb15947` | 拒绝：`Operation not permitted` |

Grok 与其他宿主不同：`workspace` profile 对**子进程**同样施加写限制，因此 MCP 服务进程也被拒绝访问记忆仓库。给 profile 增加 `read_write = ["<记忆仓库绝对路径>"]` 后，MCP 写入恢复为成功（提交 `3e2ecc`），同时 shell 在该路径上也变为可写；`devbox` profile 放开整个 home，MCP 与 shell 都能写。也就是说，Grok 需要用户显式把记忆仓库加入沙箱可写路径，而该授权同时放开 shell；这一点与「MCP 子进程不受 bash 沙箱限制」的假设不一致，必须在选择宿主时说明。

pi 与不带 `--sandbox` 的 Antigravity 没有文件沙箱：同一会话的 shell 可以直接改记忆仓库。它们的价值在于「多一条受管写入通道」，而不是隔离。pi 默认的 `codemode` 暴露还会让工具对模型不可见，注册时必须使用 `--exposure direct`。

Antigravity 的凭据存放在系统钥匙串，无法复制进隔离 `HOME`；探针改用真实登录态，在真实 `mcp_config.json` 中临时加入一个指向探针仓库的 `memctl-probe` 条目（通过 `env` 把 `AGENT_MEMORY_DIR` 与 `AGENT_MEMORY_STATE` 指向探针目录），测完按 SHA-256 校验恢复原文件，真实记忆仓库未被读写。不加 `--sandbox` 时 shell 可以直接写记忆仓库，与 pi 相同；加 `--sandbox` 后 shell 被拒绝而 MCP 写入仍成功，说明该宿主的 MCP 子进程同样在沙箱之外。

Claude Code 未实测：它的 `ANTHROPIC_BASE_URL` 指向本机代理 `127.0.0.1:15721`，该代理当轮未运行，隔离环境拿不到模型响应，钥匙串中也没有独立的 Claude 凭据。注册命令已确认被宿主接受，写入路径未验证。

未验证：Claude Code 的写入路径；Grok 的自定义 profile 只验证 `read_write`，未覆盖 `restrict_network`、`deny` 等字段。

## 7. 实现边界

已实现（`T071`、`T072`、`T102`、`T132`、`T140`、`T142`、`T143`、`T150`）：

- `memctl mcp` 子命令、八个工具（`memory_read`、`memory_entries`、`memory_dream_prepare`、`memory_dream_propose`、`memory_write`、`memory_append`、`memory_replace`、`memory_delete`）、只读工具注解、协议处理与错误映射。
- `internal/mcp` 包与对应单元、集成测试；`internal/mcp/probe.go` 提供 `M09` 的能力探测。
- `install --status` 的 `mcp:` 块：探测当前二进制并按 5.2 输出注册动作。
- 帮助目录的 `mcp` 条目与 `install` 的 MCP 说明，中英文一致。

不在实现范围：

- 修改宿主 MCP 配置文件；注册使用各宿主自有的 `mcp add` 命令。
- 多仓库、多记忆域、检索或语义搜索工具。
- 通过 MCP 应用 Dreaming 提案或绕过人工确认修改主库（本地交互式整理只覆盖 `memory_dream_prepare` 与 `memory_dream_propose`，见 [12. 跨会话新记忆提炼](./12-session-corpus-dreaming.md)）。
- 读取或校验宿主已注册的 MCP 条目；`install --status` 只探测二进制自身。
