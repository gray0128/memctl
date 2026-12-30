---
id: memctl-contracts
type: module-design
title: 模型与契约
status: active
parent: memctl-architecture
---

# 02. 模型与契约

本文定义领域对象与外部协议。字段表是实现依据，不再以缺少关联类型的 Go Struct 片段代替完整契约。文件访问边界见 [架构文档](./01-architecture-and-modules.md#3-仓库路径与信任边界)。

## 1. 修订标识与格式解析

### 1.1 修订标识

| 标识 | 定义 | 用途 |
| --- | --- | --- |
| `repoId` | 见架构中的仓库身份 | 区分本机仓库状态 |
| `fileRevision` | `sha256:` 加文件原始字节和 Git 文件模式的完整 SHA-256；输入采用长度前缀编码 | 检查单文件读取基线 |
| `absent` | 目标路径不存在的固定字面量 | 新建文件的前置条件 |
| `revision` | 仓库 HEAD、受管路径清单及各文件修订的确定性摘要；无 HEAD 时使用明确空值 | 多文件请求、提案和快照的基线 |
| `entryId` | 文件相对路径、归一化 `factText`（`NormalizeFactText`：去首尾空白、折叠连续空白）与 `addedDate`（及同文件同日重复条目的第 2 条起的 0 基序号 `occurrence`）的完整 SHA-256，采用长度前缀编码 | 定位条目；同文件其他行增删不改变该条目的 `entryId` |
| `conflictId` | 随机生成的不可复用快照 ID | 绑定一次冲突阶段 |
| `proposalId` | 随机生成的提案 ID | 查询和确认已生成的整理结果 |

摘要不是授权凭据。`entryId` 按文件路径、归一化事实正文与 `added` 日期计算，不受同文件其他行增删影响；客户端发送条目变更时仍须同时提供 `fileRevision` 或 `baseRevision` 基线，所有校验在取得仓库锁后针对磁盘当前状态执行，不信任 UI 缓存。

快照从同一次受控读取生成。Git 操作或恢复期间返回最近完整快照并标记 `stale: true`；没有完整快照时返回 `BUSY`，不把 rebase 中间树当成当前记忆。

### 1.2 格式保真

解析器识别顶层单行 `- ` bullet、紧随其后的缩进补充行（`detailLines`）、可选行尾元数据和根相对 `[[path]]`。顶层 bullet 后紧邻且以至少 2 个空格（`"  "`）或 1 个 Tab（`"\t"`）缩进的连续行（含缩进的 ```` ``` ```` 或 `~~~` 代码围栏及其内部空行）归入该条目的 `detailLines`（上限 `MaxDetailLines = 20` 行且 `MaxDetailBytes = 2048` 字节）；遇到非围栏空行、ATX 标题或非缩进行即结束该条目块，未闭合或超出上限的代码围栏整段回退为普通行（不拆散围栏），超出上限的后续行亦保持为文件普通行（无损往返）。含到期 `until` 的条目在读取层隐藏时连带隐藏其 `detailLines`，整文件写回含隐藏占位符时原样恢复顶层行与 `detailLines`。

行尾元数据组 `[key: value; ...]` 支持用 `\;` 转义字面量分号或用双引号 `"..."` 包裹含分号的值（解析后的 `Value` 还原转义字符，`Raw` 保留原始字节以支持无损写回）；除 `source`、`added`、`until` 外，支持可选标准键 `kind`（`state | event | procedural`）、`status`（`verified | hypothesis`）、`anchors`（工作区代码锚点列表，逗号分隔 `<relPath>[#<symbol>][@<commit>]` 或带 `!` 前缀的条件存在性锚点 `!<relPath>[#<symbol>][@<commit>]`）与 `verified`（`YYYY-MM-DD` 核验日期，计算有效近度日期 `EffectiveRecencyDate = max(added, verified)`），未声明时默认按 `kind: state` 与 `status: verified` 处理。`memctl add`、`replace`、`memory_append`、`memory_replace` 与 `dream --propose`（`operations[]`、`newMemories[]`）执行写时相对时间词守卫（`CheckRelativeTime`）与单行 `fact` 分级长度守卫（`vault.CheckFactLength`）：行内反引号代码以外的正文若含未锚定绝对日期或版本号的相对时间表达且未传入 `until`，返回 `INVALID_ARGUMENT`；`kind: event` 超过 `MaxEventFactBytes = 600` 字节时返回 `LIMIT_EXCEEDED`，常规条目（`state`、`procedural` 或省略 `kind`）超过 `MaxRecommendedFactBytes = 600` 字节时正常写入并返回软警告 `warnings[]`，超过 `MaxFactBytes = 1200` 字节时返回 `LIMIT_EXCEEDED`（解析与读取层对存量超长行保持无损）。未知元数据保留原文和顺序；一行多个 `[source: ...]` 分别保留。没有元数据的 bullet 是合法记忆，普通段落、代码围栏、缩进和未知格式不自动改写。

Markdown 链接省略 `.md`，其他资产保留扩展名；代码围栏和行内代码中的 `[[...]]` 不作为图谱链接。隐式反引号代码锚点仅接受合法的 7 至 40 位十六进制提交哈希 `@<hex>`，拒绝 `@v2` 等版本标签（如 `Swatinem/rust-cache@v2`、`actions/checkout@v4`）及 `@scope/pkg` 写法，避免误报 `STALE_CODE_ANCHOR`。存在同名歧义时报告诊断，不猜测目标。重命名只修改已解析且解析到该目标的链接字节区间。

会话启动上下文注入（`start` 与 `context`）与面向 Agent 的默认查询路径采用只读元数据投影：单行注入使用 `vault.StripInjectionMetadata(rawLine, stripProject)`，整文件 Markdown 默认读取（CLI `read` / `read --json` 与 MCP `memory_read`）使用 `vault.StripFileInjectionMetadata(content, false)`（逐行处理且按与解析器一致的围栏规则保护代码围栏内文本不被改写，保留精确换行）。该投影剥离机器溯源与审计尾注 `source`、`added`、`verified`、`anchors`（`start`/`context` 的 `## Index` 行在 `stripProject=true` 时同时剥离 `project`，`read`/`memory_read` 保留 `project`），以及默认取值 `kind: state`、`kind: procedural` 与 `status: verified`；保留具有运行时提醒意义的 `until`、非默认 `kind: event`、非默认 `status: hypothesis` 与全部未知或自定义元数据键，且不改动 `[[wikilinks]]`、`[text](url)`、`[expired entry hidden]` 与普通方括号文本。当某行所有尾注均被剥离时移除空方括号并清理前导水平空白。为防止调用方将过滤后的 Markdown 文本写回覆盖磁盘元数据，默认 `read --json` 与 `memory_read` 返回 `content` 与 `metadataFiltered`（非 Markdown 文件不改写正文且 `metadataFiltered: false`）并省略 `fileRevision`；整文件写回前须显式传入 `--raw`（别名 `--include-raw`）或 `includeRaw: true` 获取无损 `rawContent` 与 `fileRevision`。CLI `entries --json` 与 MCP `memory_entries` 默认返回紧凑投影 `CompactEntryPage`（`metadataFiltered: true`），传 `--raw` / `includeRaw: true` 时返回完整无损 `EntryPage`。该投影绝不改写磁盘文件，磁盘 Markdown、Git 历史、显式 `--raw` / `includeRaw: true`、Web UI REST API（`GET /api/v1/files/{path...}` 与 `GET /api/v1/entries`）及 Dreaming 读写均保持 100% 完整无损。

孤立文件统一定义为从 `MEMORY.md` 出发不可达的受管文件，包括与入口断开的环；不是简单的入度为零。根入口自身不作为孤立文件。

## 2. 领域对象

所有时间使用 RFC 3339、日期使用 `YYYY-MM-DD`。可选字段缺失与空字符串不混用；未知计数使用 `null`，不伪装为零。

### 2.1 记忆快照

| 对象 | 必需字段 | 可选字段及说明 |
| --- | --- | --- |
| `VaultSnapshot` | `repoId`, `repoPath`, `revision`, `stale`, `files`, `graph`, `syncState`, `health`, `hiddenExpired` | `entryPoint` 为根文件路径；`hiddenExpired` 为因 `until` 到期而排除的条目总数；未初始化时使用错误响应 |
| `MemoryFile` | `relPath`, `fileRevision`, `kind`, `tier`, `sizeBytes`, `updatedAt`, `editable` | `tier` 取 `active \| archive`（匹配 `notes/archive-<non-empty>.md/.markdown` 或 `notes/daily-work-log-YYYY-wNN[a-z]?.md` 时为 `archive`，`MEMORY.md` 恒为 `active`）；`wikiKey`, `title`, `lineCount`, `indexedInRoot`, `entries`, `outgoingLinks`, `backlinks` |
| `MemoryEntry` | `id`, `filePath`, `fileRevision`, `lineNumber`, `rawLine`, `factText`, `sources`, `metadata` | `detailLines`, `heading`, `addedDate`, `verifiedDate`, `untilDate`, `kind`, `status`, `anchors`, `inlineLinks`；`detailLines` 为紧随顶层 bullet 的缩进子块行数组（最多 20 行且不超过 `2 KiB`）；`kind` 取 `state \| event \| procedural`、`status` 取 `verified \| hypothesis`（仅在合法枚举值时输出）；`verifiedDate` 为 `verified` 日期（与 `addedDate` 取最大值参与新鲜度排序）；`anchors` 为解析后的工作区代码锚点数组（含可选 `!` 前缀条件锚点）；`metadata` 是保序键值数组，不用 map 丢弃重复键（Web UI 与显式 `--raw` / `includeRaw: true` 保持完整无损） |
| `CompactEntryDTO` / `CompactEntryPage` | `revision`, `items`, `total`, `metadataFiltered`（恒为 `true`）；每项含 `id`, `filePath`, `fileRevision`, `lineNumber`, `factText` | 供 CLI `entries --json` 与 MCP `memory_entries` 默认返回的紧凑元数据过滤投影；每项可选字段仅包含 `heading`, `detailLines`, `inlineLinks`, `until`（取自 `metadata` 中 `until` 键去空白后的值）以及非默认 `kind: "event"` 与 `status: "hypothesis"`；默认省略 `rawLine`, `metadata`, `sources`, `addedDate`, `verifiedDate`, `anchors` 及默认 `kind`/`status`；页面可选附带 `relatedFiles`, `transcriptHits` |
| `ConflictCandidateDTO` | `entryId`, `filePath`, `lineNumber`, `factText`, `reason` | `kind?`；`AppendEntry` / `ReplaceEntry` 持锁写入前与同文件其余未到期非索引条目的内存比对提示（最多 `5` 条，`reason` 为 `"near_duplicate"` 或分歧原因） |
| `RelatedFile` | `path`, `relation` | `summary`；一跳图谱关联邻居，`relation` 取 `outgoing \| backlink \| both`，`summary` 取自 `MEMORY.md` `## Index` 的单行简述（排除自环与 `MEMORY.md` 冗余邻居） |
| `TranscriptHit` | `agent`, `sessionId`, `turnIndex`, `snippet`, `score` | `project`, `cwdBase`, `updatedAt`；当 `includeTranscripts` 启用且 `q` 非空时，从本地 `cache/corpus/` 最近 14 天内的 `SessionDigest` 中检索返回（最多 10 条，`snippet` 上限 `240 B` 且经 `corpus.Redact` 脱敏） |
| `SourceRef` | `raw`, `scheme` | `device`, `agent`, `sessionId` 仅在合法 `agent://` 来源可解析时提供 |
| `WikiLink` | `sourceFile`, `lineNumber`, `rawTarget`, `exists` | `resolvedPath` 在无歧义时提供 |
| `KnowledgeGraph` | `nodes`, `edges` | 节点包含路径、类型、`tier`（`active \| archive`）、条目数、是否孤立；边包含起点、目标和是否失效 |

`kind` 为 `entrypoint | markdown | sql | script | other`。非文本文件不提供伪造的 `rawContent`；文本原文由单文件读取接口返回，避免首屏传输全库正文。

### 2.2 同步与恢复

| 对象 | 字段 |
| --- | --- |
| `SyncSummary` | `repoId`, `branch`, `head`, `hasRemote`, `hasUpstream`, `remoteState`, `localState`, `aheadCount`, `behindCount`, `lastAttemptAt`, `lastSuccessAt`, `reasonCode`, `conflictId?`, `operationId?` |
| `OperationState` | `operationId`, `kind`, `owner`, `originalHead`, `targetHead?`, `phase`, `startedAt` |
| `ConflictState` | `conflictId`, `repoId`, `baseRevision`, `originalHead`, `expectedHead`, `upstreamHead`, `replayCommit`, `indexRevision`, `operationId?`, `phase`, `files`, `detectedAt` |
| `ConflictFile` | `path`, `kind`, `base`, `onto`, `replayed` |
| `ConflictSide` | `exists`, `blobId?`, `mode?`, `content?` |
| `MutationResult` | `transactionId`, `revision`, `commit?`, `changedFiles`, `syncState`, `warnings?`；`warnings` 只描述提交之后尽力而为的工作（如本地提案的会话摘要写回被跳过），不表示提交失败 |

`localState` 为 `clean | external_changes | operation_active | recovery_required`。`remoteState` 为 `local_only | pending | running | synced | conflict | failed`。本地提交成功和远端推送成功是两件事；`synced` 只描述最后一次确认时刻，不表示远端从此不再变化。`aheadCount` 与 `behindCount` 在没有上游时为 `null`，不用 `0` 表示未知。

`OperationState.kind` 为 `mutation | rebase | revert`。`owner` 区分本工具创建的操作与外部操作；单凭 PID 或文件存在不能授权自动 abort。状态恢复时核对 Git 实际状态、原始 HEAD 和目标 HEAD。

冲突三方取自失败时未合并索引的 stage 1、2、3，在 abort 之前采集。rebase 的 `onto` 是远端基线及已重放提交，`replayed` 是当前正在重放的本地提交，不使用容易颠倒的 ours/theirs 或「本地最终 HEAD」替代它们。删除用 `exists: false` 表示，不与空文件混淆。二进制、重命名等不支持的冲突返回类型和人工处理提示，不伪造文本三方。

`phase` 为 `captured | resolving`。`expectedHead` 在 captured 阶段等于中止后恢复的原始 HEAD，在 resolving 阶段等于当前停止点的 HEAD；`baseRevision` 同样绑定该阶段实际工作树。`indexRevision` 对冲突时全部索引项的路径、stage、模式和 blob ID 做确定性摘要：captured 阶段用于重建后比对，resolving 阶段用于继续前比对，避免误用第一轮的基线。

旧式 Hook 摘要可继续输出 `ok | local | cached | failed | busy | norepo`；它只用于上下文头部，不用于替代上述结构化状态。`pending` 对应结构化详情，不能映射成 `ok`。除 `context`/`pull` 同会话已同步去重外，当 `start` 命中本机同步新鲜度快速路径（30 秒内已有成功同步且 `HEAD` 未变）或经单飞等待合并复用并发同步刚完成的最新结果时，同样输出 `sync=cached`（对应最新已确认的 `SyncSummary`）。

多工作区会话（`len(distinctRoots) > 1`）不预加载单一首个工作区的全量项目条目正文，改为在注入视图输出紧凑的仅指针索引块 `----- ACTIVE WORKSPACE MEMORY (multi-root: <root1>, <root2>, ...) -----`，列出各关联工作区匹配到的受管主题文件路径及条数供按需读取。

### 2.3 审计、诊断、整理与接入

| 对象 | 字段与语义 |
| --- | --- |
| `AuditCommit` | `hash`, `parents`, `timestamp`, `subject`, `files`, `agent?`, `sessionId?`, `device?`, `alerts`；来源只取自提交说明末尾的 `Agent:`、`Session:`、`Device:` trailer（当存在非空 `Session:` 且已知会话来源渠道时，提交说明还附带 `Session-Origin: host-flag\|env\|model` trailer），缺失时显示「未记录来源」，不根据作者或提交内容推断 |
| `FileDiff` | `path`, `additions`, `deletions`, `patch`, `binary` |
| `DiagnosticIssue` | `code`, `severity`, `filePath?`, `lineNumber?`, `message`, `suggestion`, `autoFixable` |
| `DoctorReport` | `revision`, `checkedAt`, `issues`, `counts`；首版不提供没有计算规则的 0–100 分 |
| `DreamProposal` | `proposalId`, `repoId`, `baseRevision`, `baseHead`, `runner`, `status`, `patchHash?`, `diff?`, `changes?`, `sessionsScanned?`, `newMemoriesExtracted?`, `headDrifted?`, `targetDrifted?`, `warnings`, `createdAt`, `appliedCommit?`, `error?`；新生成提案的 `runner` 固定为 `local-agent`（`deepseek \| minimax \| openai \| anthropic` 仅作历史提案只读展示）；`headDrifted?` 与 `targetDrifted?` 均为只读派生布尔字段（永不持久化至磁盘）：`headDrifted` 在 `status == "ready"` 且 `baseHead != HEAD` 时为 `true`，`targetDrifted` 仅在任一 `changes[].path` 相对其 `change.baseRevision` 发生不可通过根索引 `## Index` 追加行合并消解的实质漂移时为 `true`（`headDrifted: true, targetDrifted: false` 仍可安全应用）；`changes[]` 每项为 `{path, action, baseRevision?, plannedRevision, patch?}`，`action` 为 `create \| update \| delete`，`patch` 是该文件的单文件统一 diff，`diff` 按 `changes[]` 顺序拼接各 `patch` |
| `TelemetrySummary` | `days`, `since`, `until`, `totalSearches`, `totalReads`, `zeroHitSearches`, `zeroHitRate`, `queryReformulationRate`, `searchToReadRate`, `topZeroHitTokens`, `channelCounts`, `hotFilesZeroSearchHits?`, `highReadUnindexedOrUntaggedFiles?`；由 `doctor --telemetry` 只读汇总 `$STATE/repos/<repoId>/telemetry/events-YYYY-MM-DD.jsonl`（保留 30 天），另输出挂载在 `MEMORY.md` 前 20 席但零检索/零读取关联的热文件（`hotFilesZeroSearchHits`）及高频读取（`>= 2` 次）却未建根索引或缺少 `[project:]`/简述的文件（`highReadUnindexedOrUntaggedFiles`） |
| `AdapterStatus` | `agent`, `hostVersion?`, `pluginVersion?`, `configPaths`, `status`, `capabilities`, `reason?` |
| `AdapterInstallPlan` | `agent`, `hostVersion?`, `pluginVersion?`, `status`, `applicable`, `reason?`, `artifacts`；每项为 `{path, format, action, currentRevision?, plannedRevision?, note?, patch?}`，`action` 为 `create \| update \| skip \| manual` |

诊断级别为 `error | warning | info`。`DiagnosticIssue.code` 为 `ENTRY_MISSING`、`FILE_UNREADABLE`、`INVALID_LINK`、`MISSING_LINK`、`AMBIGUOUS_LINK`、`ORPHAN_FILE`、`ENTRY_BLOAT`、`TOPIC_BLOAT`、`NEAR_DUPLICATE`、`UNCONFIRMED_HYPOTHESIS`、`STALE_HYPOTHESIS`、`STALE_CODE_ANCHOR`、`RESOLVED_CONDITION_ANCHOR`、`CONTRADICTION_CANDIDATE`、`COLD_ARCHIVE_HOT_LEAK`、`BARE_INDEX_LINK`、`ENTRY_LINE_BLOAT`、`MISSING_RECOMMENDED_METADATA`、`SUSPICIOUS_INSTRUCTION`、`TRANSACTION_PENDING`、`CONFLICT_PENDING`、`GIT_OPERATION_ACTIVE`、`GIT_UNMERGED_INDEX`、`GIT_INDEX_LOCKED`、`EXPIRED_ENTRY`。死链、不可访问路径、读失败、未完成事务与待解决冲突报告 `error`；同名歧义、与入口断开的孤立文件、入口膨胀（`ENTRY_BLOAT`）、专题文件膨胀（`TOPIC_BLOAT`：活跃主题文件超过 `150` 行或 `16 KiB`，冷归档文件放宽至 `400` 行或 `48 KiB`）、跨条目近似重复（`NEAR_DUPLICATE`：排除 `MEMORY.md` 的 `## Index` 导航行、已到期条目、少于 `5` 个不同分词的短条目以及双端均为 `kind: event` 的历史事件后，按 `FactText` 词项集合 Jaccard 相似度 `>= 0.75` 检出，最多报告 `50` 对）、待复核假设（`UNCONFIRMED_HYPOTHESIS`：未到期条目带 `status: hypothesis`）、假设老化（`STALE_HYPOTHESIS`：未到期 `status: hypothesis` 条目距 `EffectiveRecencyDate` 超过 `21` 天）、代码锚点漂移（`STALE_CODE_ANCHOR`：传入 `--workspace` 或 `dream --prepare` 解析到有效工作区根时，显式 `anchors:` 或安全反引号代码引用的路径缺失、符号缺失或发生 Git 变更；支持多工作区根与共享 `[project: ...]` 映射的兄弟仓库根回查，仅当所有候选工作区根均缺失目标时才报告）、条件锚点已消亡（`RESOLVED_CONDITION_ANCHOR`：带 `!` 前缀的条件锚点 `!<relPath>[#<symbol>]` 所指目标已从当前工作树消失）、冷归档热泄漏（`COLD_ARCHIVE_HOT_LEAK`：`MEMORY.md` `## Index` 直接链接归档文件，或非空文件名匹配热前缀陷阱如 `notes/<project>-*archive*.md` / `notes/<project>-*history*.md`）、裸索引链接（`BARE_INDEX_LINK`：`MEMORY.md` `## Index` 导航行缺少 `— <简述>` 摘要）、顶层单行膨胀（`ENTRY_LINE_BLOAT`：活跃层未到期非索引业务条目单行 `len(FactText) > 600`，排除冷归档层）、高 IDF 矛盾候选（`CONTRADICTION_CANDIDATE`：扫描活跃层文件内的同文件对、`MEMORY.md` 非索引条目与各活跃主题文件间的跨文件对、以及同一项目下活跃主题文件间的跨文件对，要求共享高区分度技术标识符〔排除跨多主题高频泛化词与正文未加反引号的专有名词〕、在共享标识符所在子句内出现数值/端口/版本/路径分歧或正负极性对立且满足最低主题词集重叠度，排除冷归档层、双 `kind: event` 与已标 `NEAR_DUPLICATE` 对，最多 `50` 对）与可疑指令模式报告 `warning`；缺少推荐元数据与已到期的有时效条目报告 `info`。`EXPIRED_ENTRY` 只提示该条目已被读取层隐藏，删除仍需人工确认，不标记 `autoFixable`。可疑指令模式只是需审阅的线索，不把合法 SQL、脚本示例认定为恶意行为。首版只有 `ENTRY_MISSING` 标记 `autoFixable: true`：重建缺失的入口文件不引入新事实。其余诊断需要人工判断，`doctor --fix` 与 `POST /api/v1/doctor:fix` 对没有确定性修复的 `issueCodes` 返回 `UNSUPPORTED`，不猜测修复；空 `issueCodes` 选择当前存在的全部确定性修复。

`DreamProposal.status` 为 `generating | ready | applying | applied | stale | failed`；`DreamProposal.runner` 固定为 `local-agent`（提案由本地当前 Agent 会话或外部调度的本机非交互 Agent CLI 生成，没有内置模型 HTTP 调用；历史 `deepseek | minimax | openai | anthropic` 记录仅作只读展示兼容）。提案在当前进程结束或系统重启后仍可查询；历史 `generating` 中断记录在加载时收敛为 `failed`，不伪造可继续的执行状态。已经应用的提案再次应用返回原 `appliedCommit`，不能重复提交。

`AdapterStatus.status` 为 `unsupported | not_installed | configured | verified | needs_attention`。写入配置只得到 `configured`；只有宿主实测成功才是 `verified`。`AdapterStatus.capabilities` 为该 adapter 当前接入路径的受管能力，取值 `hooks`（命令 Hook 配置）、`config`（宿主功能开关配置）、`plugin`（需随宿主加载的插件文件），按注册顺序去重；原生插件已安装时只报告 `plugin`，旧路径只报告 `hooks`。它只描述本工具维护的对象，不表示宿主已实测可用。宿主没有受管对象时（Delta 没有生命周期 Hook 与本地扩展点），该字段为空列表，不填占位能力；此类 adapter 只探测不写文件，状态为 `configured` 时 `applicable` 为 `false`，人工步骤放在计划文本里。见 [13. Delta 宿主接入](./13-delta-integration.md#5-适配器契约)。

dsh 同时支持原生插件 `memctl-dsh` 和旧 hooks 插件 `dsh-hooks-plugin`。原生插件存在时 `pluginVersion` 取该插件清单的版本，`artifacts` 为空，适配器不写 `hooks.json`；旧插件存在时 `pluginVersion` 取旧插件版本，`artifacts` 保留 `hooks.json` 合并计划。两者同时存在、只存在旧插件且未写配置、或两者都不存在时，状态和可应用性按 [Agent 配置安装](./03-workflows-and-dataflows.md#7-agent-配置安装) 处理；`needs_attention` 不允许被当作已接入。

pi 同时支持原生插件 `memctl-pi` 和旧 `pi-yaml-hooks` + `agent-memory-*` 条目。原生插件通过 npm 清单、`$STATE/pi/package.json` 或 `~/.pi/agent/settings.json` 的本地 `packages` 声明探测；存在时 `pluginVersion` 取原生插件版本，`artifacts` 为空，`capabilities` 为 `[plugin]`。旧路径是否在用由 `hooks.yaml` 中实际的 `agent-memory-*` 条目决定，`pi-yaml-hooks` 包存在但无这些条目时不构成旧接入；旧路径的 `capabilities` 为 `[hooks]`。原生与旧条目同时存在、只有旧条目但缺少旧插件、两者都不存在、pi 版本低于 `0.86.1` 或原生插件版本低于最低支持版本时报告 `needs_attention`；`install pi` 不再默认创建 `hooks.yaml`。

`AdapterInstallPlan.artifacts[].currentRevision` 是预览时读取的配置内容修订，安装请求以它作为配置基线。`AdapterInstallResult` 是 `POST /api/v1/adapters/{agent}/install` 的响应：`dryRun`, `status`: `AdapterStatus`, `plan`: `AdapterInstallPlan`, `applied`: `[{path, action, backupPath?}]`, `manual`: `[{path, action, note?}]`, `skipped`: `[path]`, `recovery?`: `{recovered, restored, removed, skipped}`, `pendingRecovery`；`status` 是本次请求结束后的状态，`plan` 是被应用或将应用的预览。

## 3. 应用与基础设施接口

以下是包级职责契约，不是可独立编译的完整源码。类型在所属领域包定义；调用方通过 `context.Context` 传递取消和截止时间。

| 接口 | 输入 → 输出 | 关键行为 |
| --- | --- | --- |
| `app.ReadFile` | 路径 → 文件、原文、修订 | 有界读取完整版本 |
| `app.Apply` | `MutationRequest` → `MutationResult` | 锁内检查、规划、应用、提交、登记同步；执行 30 天到期删除闸门与 `kind: event` 防删改守卫（未显式设置 `ForceDeleteEvent` 时返回 `EVENT_PROTECTED`） |
| `app.AppendEntry` | `AppendEntryRequest` → `AppendEntryResult` | 持仓库排他锁读取当前磁盘基线，接受可选 `DetailLines`（`<= 20` 行 / `2,048 B`），校验相对时间守卫（`CheckRelativeTime`）与单行长度守卫（`600 B` 软警告 / `1,200 B` 硬限，`kind: event` 硬限 `600 B`），服务端拼装 `[source: ...; added: ...]`（及可选 `until`、`kind`、`status`、`anchors`），插入匹配 `heading` 小节末尾，当目标为活跃非 `MEMORY.md` 文件时同事务幂等维护 `MEMORY.md` 的 `## Index` 链接（冷归档文件跳过根索引挂接）；返回体附带可选 `Warnings` 与同文件 `ConflictCandidates` |
| `app.ReplaceEntry` | `ReplaceEntryRequest` → `ReplaceEntryResult` | 持仓库排他锁按 `EntryID` 或唯一 `TargetRawLine` 原位替换条目（支持可选单文件 `ExpectedRevision`；`DetailLines`/`Until`/`Anchors` 为三态：`nil` 保留、空值清空、非空替换；保留原 `added` 日期并去重追加新 `source`；`Verified: true` 盖章 `verified: <today>`）；拦截 `kind: event`（`EVENT_PROTECTED`）与未满 30 天隐藏期的到期条目（`DELETION_DEFERRED`）；返回可选 `Warnings` 与 `ConflictCandidates` |
| `app.RemoveEntry` | `RemoveEntryRequest` → `MutationResult` | 持仓库排他锁按 `EntryID` 或唯一 `TargetRawLine` 整块删除条目及紧随的 `DetailLines`；校验 30 天隐藏期（`DELETION_DEFERRED`）与 `EVENT_PROTECTED`（仅 CLI 开放 `ForceDeleteEvent`）；可选单行 `Reason` 写入提交说明 `Reason:` trailer |
| `app.DoctorWithOptions` | `doctor.CheckOptions` → `doctor.Report` | 支持可选 `WorkspacePath`、`ExtraWorkspaceRoots` 与 `ResolveExtraRoots`（跨多工作区与共享 `[project: ...]` 兄弟根检查 `STALE_CODE_ANCHOR` 与 `RESOLVED_CONDITION_ANCHOR`）、`AllProjects` 与 `HypothesisStaleDays`（`STALE_HYPOTHESIS`） |
| `corpus.Cache.PruneFiltered` | `PruneOptions` → `PruneResult` | 按时间、已写记忆、无项目归属、低信号或全量条件确定性清理未消费本地语料摘要（支持 `DryRun` 预览，至少需一个筛选条件，保留已消费审计记录，不修改主记忆仓库） |
| `app.TelemetrySummary` | 回溯天数 `days` → `TelemetrySummary` | 从 `$STATE/repos/<repoId>/telemetry/` 只读汇总本地脱敏检索与读取遥测（含 `hotFilesZeroSearchHits` 与 `highReadUnindexedOrUntaggedFiles`） |
| `app.Capture` | 显式确认 → `MutationResult` | 接收外部串行编辑，暂存范围来自预检清单 |
| `syncer.Run` | 已持锁仓库上下文、deadline → `SyncSummary` | 上下文由 app 传入；不嵌套持锁，不反向依赖 app |
| `app.Resolve` | 冲突 ID、阶段结果 → 状态或下一冲突 | 绑定指定重放阶段 |
| `app.Revert` | 提交 hash、仓库基线 → `MutationResult` | 验证父提交数，失败保留恢复信息 |
| `dream.PrepareLocal` | 项目过滤键、字节预算、`includeAllFiles` → `DreamPrepareBundle` | 本地固定基线（跨项目时经 `corpus/projects.json` 自动回查项目工作区根）并返回记忆全文（默认折叠非当前项目主题文件为标题/行数摘要，`includeAllFiles` 展开全库）、静态诊断（含 `UNCONFIRMED_HYPOTHESIS`、`STALE_HYPOTHESIS`、`STALE_CODE_ANCHOR`、`RESOLVED_CONDITION_ANCHOR`、`CONTRADICTION_CANDIDATE`、`COLD_ARCHIVE_HOT_LEAK`、`BARE_INDEX_LINK`、`ENTRY_LINE_BLOAT`、`TOPIC_BLOAT`、`NEAR_DUPLICATE`）、未消费 `SessionDigest[]`、最多 20 条 `relatedExistingEntries`（置顶假设、失锚/消亡条件锚点、矛盾与近似重复对）；不校验远端或工作流前置条件 |
| `dream.ProposeLocal` | `DreamProposeInput`、基线快照 → 本地提案 | 支持结构化 `operations[]`（`append_entry`、`replace_entry`、`delete_entry`、`archive_entries`，单提案归档上限 `MaxArchiveEntriesPerProposal = 200`；支持 `targetEntryIds` 跨文件无会话基线归并、`reclassifyEventReason` 受控事件重分类、`userExplicitDirective` 假设转正门控、`replace_entry` 可选 `sessionIndices`、`detailLines`、`anchors`、`verified: true` 与相对时间/行长守卫）、整文件 `files[]` + `newMemories[]`（互斥），以及 `reviewedSessionIndices`（含纯审阅提案）；统一执行差集守卫、新引入结构卫生警告拦截、父目录校验、30 天删除闸门、`kind: event` 防删改守卫（`EVENT_PROTECTED`）与链接校验后生成 `runner: "local-agent"` 的 `DreamProposal`；确认前不修改主仓库 |
| `dream.Store.List` | 分页上限 → `DreamProposal[]` | 按 `createdAt` 倒序列举已持久化提案；不返回内部应用输入 `planned` 与 `corpusDigests` |
| `adapters.Plan` / `adapters.Apply` | 探测环境、agent → 安装计划 / 安装结果 | 每配置路径独立锁与基线校验；无法安全合并时给人工补丁，不写文件 |
| `app.ApplyDream` | 提案 ID、patchHash → `MutationResult` | 含文件变更时按受影响文件级 `ExpectedRevision` 校验基线（而非整库 `BaseRevision`），`MEMORY.md` 仅新增无冲突 `## Index` 链接行时在锁内幂等合并；纯审阅提案（`len(changes) == 0`）在锁内确认工作树干净且 `baseRevision` 未漂移后直接标为 `applied` 并写回 `consumedBy`，不产生空 Git 提交 |
| `lock.Acquire` | context、资源键 → release 或错误 | 仓库操作使用同一锁；非重入 |
| `git.Inspect` | 仓库 → Git 状态或错误 | 检查索引、rebase、merge、revert、cherry-pick、sequencer 和 Git 锁 |
| `git.CommitPaths` | 字面路径清单、提交元数据 → hash 或错误 | 不扩大暂存范围 |
| `git.Fetch` / `Rebase` / `Continue` / `Abort` / `Push` | 显式 remote/ref/operation → 结果或错误 | 不修改应用状态；是否恢复由应用服务决定 |

`MutationRequest` 包含 `baseRevision?` 和 `changes[]`。每项变化为 `{path, expectedRevision, action, rawContent?}`，`action` 为 `put | delete`，创建时基线为 `absent`。单文件可仅使用文件基线；移动、改链、整理和诊断修复使用仓库基线，服务端重新生成完整受影响清单。不能由客户端指定任意 Git 命令、refspec 或绝对路径。

## 4. REST 契约

### 4.1 公共规则

前缀为 `/api/v1`，JSON 使用 UTF-8。所有 API 请求含 GET 和 SSE 都遵循 [HTTP 安全](./04-ui-and-cli-specification.md#5-http-安全)。JSON Body 未声明的字段返回参数错误，避免拼写错误被静默忽略。

已有文件的 PUT、条目 PATCH/DELETE 使用 `If-Match: "<fileRevision>"`；新建文件使用 `If-None-Match: *`。条目创建使用 Body 中的 `expectedRevision`，目标不存在时为 `absent`。跨文件移动使用 `baseRevision`，同一请求的所有前置条件都通过才修改。

本次设计的默认资源限额为：Hook stdin 1 MiB、单文件文本 2 MiB、单次 JSON 请求 8 MiB、一次变更最多 100 个文件、一次文本变更总量 8 MiB、审计单页默认 50 条且最多 200 条、单次提交 Diff 响应 4 MiB。它们是实现与测试的初始边界，不是实测性能结论；超限明确拒绝，不静默截断后保存。大型文件仍可由 Git 同步。

### 4.2 路由

表中 `GET` 不改变记忆，写入请求共享应用事务。通配参数占据完整路径段，固定动作段可以使用冒号。

| 方法与路径 | 输入 | 输出及行为 |
| --- | --- | --- |
| `GET /api/v1/snapshot` | 无 | `VaultSnapshot` |
| `GET /api/v1/files/{path...}` | 根相对路径 | `{file, rawContent, hiddenExpired, relatedFiles?}`，附带文件 `ETag`；`hiddenExpired` 为本次读取被隐藏的到期条目数；受管 Markdown 文件存在一跳关联邻居时附带 `relatedFiles`（`RelatedFile[]`） |
| `PUT /api/v1/files/{path...}` | 版本头、`{rawContent}` | `MutationResult` |
| `POST /api/v1/files:move` | `{fromPath, toPath, baseRevision}` | `MutationResult`；同一事务内移动文件并只重写已解析到源文件的链接；仅大小写不同的重命名经事务内中间路径完成，拒绝覆盖已有目标 |
| `GET /api/v1/entries` | `q, agent, device, file, project, scope, includeTranscripts, from, to, sort, limit, offset` | `{revision, items, total, relatedFiles?, transcriptHits?}`；默认 50、最多 200 条，变更后重新分页；`scope` 取 `all`（默认）/ `active`（仅活跃层）/ `archive`（仅冷归档层）；`q` 非空时按四字段权重（`FilePath = 2.0`、`Heading = 1.8`、`FactText = 1.5`、`DetailLines = 1.0`）执行内存分词 BM25 加短语与新鲜度排序，并乘以确定性层级权重 `gamma(e)`（活跃已确认 `1.00`、活跃未归档 `event` `0.85`、未确认 `hypothesis` `0.75`、冷归档 `0.45`；`FullMatch` 优先于部分命中），`q` 为空时按 `filePath` 与 `lineNumber` 排序；`sort=added_desc` 时按 `addedDate` 倒序稳定重排（非法 `sort` 值返回 `400 INVALID_ARGUMENT`）；`project` 匹配 `notes/<project>.md`、`notes/<project>-*.md`、`MEMORY.md` `## Index` 的 `[project: <project>]` 关联文件、条目级 `[project: <project>]`，以及经一跳入链或 `archive-<project>[-p<N>].md` 命名归属的冷归档文件；`includeTranscripts=true\|1` 且 `q` 非空时扫描最近 14 天内的 `SessionDigest` 返回 `transcriptHits`（非法布尔值返回 `400 INVALID_ARGUMENT`） |
| `POST /api/v1/entries` | `{filePath, heading?, factText, sources?, expectedRevision}` | `{entry, result: MutationResult}` |
| `PATCH /api/v1/entries/{id}` | 版本头、`{filePath, factText, moveToFilePath?, baseRevision?}` | `{entry, result}`；原位修改时只替换顶层 bullet 行并保留 `detailLines`；跨文件移动时要求仓库基线，连带 `detailLines` 整块迁往目标文件（目标不存在时创建该文件），源文件只移除该条目块并保留其余内容与元数据；修改 `kind: event` 条目的归一化事实正文返回 `409 EVENT_PROTECTED`（原样跨文件移动允许） |
| `DELETE /api/v1/entries/{id}` | 版本头、`?filePath=&forceDeleteEvent=` | `MutationResult`；连带 `detailLines` 整块删除；目标为 `kind: event` 且未显式携带 `forceDeleteEvent=true` 时返回 `409 EVENT_PROTECTED` |
| `POST /api/v1/sync` | 无 | 202、`SyncSummary`；完整双向同步，通过 snapshot 查询后续状态 |
| `GET /api/v1/conflict` | 无 | `ConflictState`，无冲突时 204 |
| `POST /api/v1/conflict:resolve` | `{conflictId, baseRevision, resolvedFiles}` | 状态及可能出现的新冲突；不保证一轮完成 |
| `POST /api/v1/conflict:abort` | `{conflictId}` | 中止本工具拥有的解决过程，返回恢复后状态 |
| `GET /api/v1/audit` | `limit, agent, before?` | `{commits, nextCursor?}`；只返回提交元数据与文件清单，不含 Diff；游标分页且不返回总数，UI 只能按已访问页编号 |
| `GET /api/v1/audit/{hash}/diff` | 无 | `{hash, files}`，`files` 为 `FileDiff[]`；只读预览该提交的文本改动，二进制文件为 `binary: true` 且 `patch` 为空 |
| `POST /api/v1/audit/{hash}/revert` | `{baseRevision}` | `MutationResult` |
| `GET /api/v1/doctor` | 无 | `DoctorReport` |
| `POST /api/v1/doctor:fix` | `{issueCodes, baseRevision}` | `{report, result}`；仅应用确定性修复 |
| `GET /api/v1/dream` | `limit?` | `{proposals: DreamProposal[]}`；按 `createdAt` 倒序返回已持久化提案，含 `runner: "local-agent"` 的本地提案；只读元数据与 Diff，不含 `planned` 内容 |
| `GET /api/v1/dream/{proposalId}` | 无 | `DreamProposal` |
| `POST /api/v1/dream:apply` | `{proposalId, patchHash}` | `MutationResult` |
| `GET /api/v1/adapters` | 无 | `{adapters: AdapterStatus[]}`；只探测与预览，不写文件 |
| `GET /api/v1/mcp` | 无 | `{executable, available, version?, tools, reason?, registrations: [{agent, command?, instruction?}]}`；探测当前二进制的 MCP 通道并给出每个宿主的注册动作，只读，不写宿主配置 |
| `POST /api/v1/adapters/{agent}/install` | `{dryRun?, expectedConfigRevisions?}` | `AdapterInstallResult`；`dryRun` 只返回计划，实际安装要求每个已存在目标文件的配置基线 |
| `GET /api/v1/events` | Token 请求头 | SSE，客户端使用 fetch 流读取 |

`resolvedFiles` 为 `{path, action: "put" | "delete", rawContent?}[]`，覆盖当前阶段全部冲突文件，且不能包含阶段外路径。不支持的冲突类型返回 `UNSUPPORTED`。`baseRevision` 在初次恢复时绑定原工作树，在后续阶段由新的冲突快照重新提供，不能复用旧阶段请求。

`expectedConfigRevisions` 为 `{<绝对配置路径>: <fileRevision>}`。`dryRun: true` 只返回计划，不执行中断恢复。实际安装先恢复未完成的安装现场，再按最新配置重算计划，对每个 `currentRevision` 非空的目标文件要求 `expectedConfigRevisions` 提供同一修订（缺失返回 `PRECONDITION_REQUIRED`，不一致返回 `REVISION_MISMATCH`），随后按 [Agent 配置安装](./03-workflows-and-dataflows.md#7-agent-配置安装) 写入。本次请求确实恢复了中断现场时，预览基线已被恢复动作取代，该请求不再校验 `expectedConfigRevisions`，而以恢复后的内容重算计划并直接写入，恢复结果在 `recovery` 字段返回。未注册的 `agent` 返回 `UNSUPPORTED`；`--readonly` 下该路由返回 `READ_ONLY`。

### 4.3 错误与部分成功

错误响应为 `{error: {code, message, retryable, transactionId?, recovery?, committedHash?}}`。`message` 不包含完整用户 prompt、Token、凭据或未脱敏 remote URL。

| HTTP | code | 调用方动作 |
| --- | --- | --- |
| 400 | `INVALID_ARGUMENT`, `INVALID_PATH` | 修正参数，不自动重试 |
| 401 | `AUTH_REQUIRED` | 重新打开当前 UI 会话 |
| 403 | `ORIGIN_DENIED`, `READ_ONLY`, `REMOTE_NOT_APPROVED` | 检查访问来源、只读模式或远端授权 |
| 404 | `NOT_FOUND`, `NO_REPO` | 刷新资源或初始化仓库 |
| 409 | `EXTERNAL_CHANGES`, `OPERATION_ACTIVE`, `CONFLICT_STALE`, `CONTENT_CONFLICT`, `PROPOSAL_STALE`, `RECOVERY_REQUIRED`, `DELETION_DEFERRED`, `EVENT_PROTECTED` | 保留用户草稿，按具体状态恢复；`DELETION_DEFERRED` 表示到期条目仍在 30 天隐藏期内，消息给出可删除日期；`EVENT_PROTECTED` 表示 `kind: event` 历史事件条目禁止静默删除或篡改事实正文与 `added` 日期（确需人工清理时须显式使用 `--force-delete-event` 或 `forceDeleteEvent=true`） |
| 412 | `REVISION_MISMATCH` | 重新读取并显示差异，不盲目重发 |
| 413 | `LIMIT_EXCEEDED` | 缩小输入，不能截断替代 |
| 422 | `UNSUPPORTED` | 改用支持的路径或人工处理 |
| 428 | `PRECONDITION_REQUIRED` | 补齐版本条件 |
| 503 | `BUSY`, `NETWORK_UNAVAILABLE` | 稍后显式重试或等待下次 Hook |
| 500 | `GIT_FAILED`, `IO_FAILED` | 读取恢复信息；不自动重复写入 |

内部 Git 错误另区分 `NETWORK_UNAVAILABLE`、`AUTH_FAILED`、`NO_UPSTREAM`、`NON_FAST_FORWARD`、`CONTENT_CONFLICT`、`OPERATION_ACTIVE`、`TIMEOUT`、`GIT_FAILED`。通过退出结果与 Git 实际状态组合判断；未能证明是内容冲突时不生成冲突快照。

文件修改已形成本地提交时，后台推送失败不令写接口返回「保存失败」；返回提交 hash 和 `pending/failed` 远端状态。写入中断且尚不能确认是否提交时返回事务 ID 和恢复指引，不宣称整次操作没有副作用。确认存在重复应用风险时先查询状态，再决定是否重试。

## 5. SSE 与缓存

前端用 `fetch('/api/v1/events', {headers: {'X-Memctl-Token': token}})` 读取 `text/event-stream`，不用不能设置自定义请求头的原生 `EventSource`。解析器处理跨网络块拆分、多行 data、空行分隔和断线重连。

```text
event: vault.updated
data: {"revision":"sha256:...","changedFiles":["MEMORY.md"]}

event: sync.status
data: {"remoteState":"pending","reasonCode":"NETWORK_UNAVAILABLE"}

event: sync.conflict
data: {"conflictId":"...","files":["MEMORY.md"]}

event: dream.updated
data: {"proposalId":"...","status":"ready"}

```

事件只通知失效，不作为事实来源或可靠消息队列。重连后刷新 snapshot，并查询仍在等待的提案。队列溢出或监听事件丢失时发送 `resync.required`，客户端重新读取；服务端不无限缓存事件。

监听器递归登记已有和新建目录，处理 rename、remove、原子替换及 overflow；150ms 防抖只是合并通知的初始参数，不是事务完成信号。仓库写事务结束后主动发送失效通知，不能只等待文件监听。
