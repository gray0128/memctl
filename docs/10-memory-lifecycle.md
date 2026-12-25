---
id: memctl-memory-lifecycle
type: module-design
title: 记忆更新与过期
status: active
parent: memctl-contracts
---

# 10. 记忆更新与过期：调研结论与生命周期规则

> 状态：调研与阶段 I 实现已完成（`T094`、`T138`、`T144`），Wave 3 防腐机制已在当前工作区落地（尚未提交，待维护者审阅）。`until` 解析、读取期隐藏（含 `DetailLines` 隐藏与占位符写回还原）、30 天删除闸门（`DELETION_DEFERRED`）、可选 `kind: state|event|procedural`（含 `kind: event` 代码级防删改守卫 `EVENT_PROTECTED`）、`status: verified|hypothesis`（含 `UNCONFIRMED_HYPOTHESIS` 与 21 天 `STALE_HYPOTHESIS` 提醒）、写时相对时间词守卫（`CheckRelativeTime`）、代码锚点 `anchors`（`STALE_CODE_ANCHOR`）、核验续期 `verified` 与高 IDF 矛盾聚类（`CONTRADICTION_CANDIDATE`）均已实现。本文档只定义记忆的更新、过期与删除规则；文件格式、写入事务与接口仍以 [02](./02-domain-models-and-contracts.md) 与 [03](./03-workflows-and-dataflows.md) 为准。

## 1. 结论

- 记忆按内容类型分三档处理：状态型就地改写或删除，事件型追加保留，有时效型带到期元数据。
- `MEMORY.md` 只保留索引与跨项目偏好；项目与主题事实一律写入 `notes/`，避免入口文件随单个项目增长。
- 默认删除过期记忆，但删除只作用于「注入与检索可见的当前内容」。历史由 Git 提交保存，不写进记忆正文。
- 不默认保留完整时间线。`MEMORY.md` 每轮注入，时间线会持续抬高每轮 Token 成本，并让模型同时读到互相矛盾的旧值。
- 同一事实不得有两条并存。更新是替换，不是追加一条「现在改为……」。
- 同一事实只在一处定义，其余位置用 `[[path]]` 链接指向它。链接的目标可以是任意受管文件：主题文件之间同样互链，不把条目正文复制到第二个文件。
- 删除是破坏性操作。经 Dreaming 或 UI 发起时，必须出现在固定 Diff 里由用户确认，沿用已有的 `proposalId + patchHash` 流程。

判据：一次读取时，模型只应看到「当前成立的事实」；任何「当时成立」的信息必须能从 Git 或条目元数据单独查出来。

## 2. 调研结论

下表是本次调研的来源与观察，用于支撑第 1 节的规则。结论按项目归类，不构成对实现质量的评价。

| 项目 | 过期或冲突时的处理 | 历史保存在哪里 |
| --- | --- | --- |
| [Mem0](https://docs.mem0.ai/core-concepts/how-it-works) | 新算法改为单次 ADD-only 提取，不再自动 UPDATE/DELETE；纠正依赖显式 `update` 与 `delete` | [history 接口](https://docs.mem0.ai/api-reference/memory/history-memory)记录 ADD/UPDATE/DELETE 事件与 `old_memory`；正文只保留当前值 |
| [Mem0 过期](https://docs.mem0.ai/platform/features/memory-expiration) | 到期只隐藏、不删除；`decay` 只调整排序；`delete` 才是永久删除 | 三者语义分离：可逆隐藏、排序衰减、永久删除 |
| [Zep 事实](https://help.getzep.com/v4/facts) | 新事实使旧事实失效而非删除，保留 `created_at`、`valid_at`、`invalid_at`、`expired_at` 四个时间戳 | 双时间模型加 episode 原始出处，支持时点查询 |
| [Zep 图构建](https://help.getzep.com/v4/how-graph-creation-works) | 矛盾事实使旧事实失效，不允许互相矛盾的两条并存 | 同上 |
| [Zep 保留策略](https://help.getzep.com/v4/context-retention) | 默认不按时间过期；过期需显式配置 `retain_for`，先 `report_only` 再 `enforce` | 删除永久、无撤销，只保留备份期内副本 |
| [Letta memory block](https://docs.letta.com/guides/agents/memory-blocks) | 更新为整体覆盖，last write wins，不追加 | 历史来自 [MemFS](https://docs.letta.com/concepts/memfs) 的 Git 仓库，每次编辑提交 |
| [LangMem](https://langchain-ai.github.io/langmem/concepts/conceptual_guide/) | 明确二选一：collection 保留全部并可更新删除，profile 只保留当前状态 | 选型取决于是否需要历史 |
| [MemoryBank](https://arxiv.org/abs/2305.10250) | 按艾宾浩斯遗忘曲线，以时间和重要性决定遗忘与强化 | 遗忘是评分机制，不是删除记录 |
| [A-MEM](https://arxiv.org/abs/2502.12110) | 写入即演化：更新笔记属性并重建关联 | 演化过程留在笔记与链接中 |
| [Anthropic memory tool](https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool) | 官方建议删除不再相关的内容，并定期清理长期未访问的文件 | 无内建时间线，依赖文件系统或实现方版本控制 |
| [Cognee forget](https://docs.cognee.ai/core-concepts/main-operations/forget) | 硬删并级联清理派生对象；`memory_only` 保留原始文件以便重建 | 原始文件加可重跑的处理管线 |

两条与本项目直接相关的经验：

- Mem0 从「模型决定 ADD/UPDATE/DELETE」收敛为 ADD-only，理由是让模型把容量用于理解输入而不是与旧状态做 diff。这说明「让模型自动判断该不该删」本身不可靠，删除应有确定性规则或人工确认。
- Zep 强调不能让矛盾的旧事实与新事实并存，否则检索会同时返回两条互相否定的结论。它用失效标记同时满足「不矛盾」和「可追溯」，而本项目用「改写当前条目 + Git 保存历史」达到同样效果。

没有任何一个调研对象默认保留完整时间线：需要历史时，它们要么依赖版本控制，要么依赖结构化时间戳字段，都不把时间线写进每轮加载的正文。

## 3. 记忆分类与处理规则

### 3.1 按内容类型分类

| 类型 | 典型内容 | 写入方式 | 过期处理 |
| --- | --- | --- | --- |
| 状态型（`kind: state` 或省略） | 用户偏好、环境配置、当前角色、项目现状、演进中的方案草案、现行架构、生效约束、命名约定 | 就地改写同一条目，或删除 | 直接改写或删除，不保留旧值 |
| 操作步骤型（`kind: procedural`） | 多步排障配方、构建/验证步骤、带缩进子块（`DetailLines`）的操作指令 | 就地改写或追加带 2 空格缩进子块的条目 | 随流程演进就地改写或删除 |
| 事件型（`kind: event`） | 已封板的发布、合并、故障里程碑，以及已定稿决策及其理由 | 追加带日期的条目，显式标记 `kind: event`，只增不改（单条建议 `<= 600 B`） | 不按时间过期，长期保留；代码级由 `EVENT_PROTECTED` 守卫拦截静默删改 |
| 有时效型 | 试用期、临时约束、截止日期、季节性偏好 | 写入时带 `until: YYYY-MM-DD` | 到期后从注入与检索中隐藏（连带隐藏其 `DetailLines`），隐藏 30 天后再删除 |

分类依据是「事实失效后是否仍需要知道它曾存在」：需要则归为事件型（推荐显式追加 `kind: event`），不需要则归为状态型或操作步骤型。演进中的方案草案、现行架构与生效约束必须使用 `kind: state` 并随迭代原地改写，不得误标为 `kind: event`；`kind: event` 仅限已封板的发布、合并或故障里程碑（受 `EVENT_PROTECTED` 强不可变守卫保护，单条建议不超过 `600 B`）。此外：
- 对当前会话首次观察到、尚未跨会话复现或二次确认的规律，写入时可附加可选 `status: hypothesis`（未声明时默认 `verified`）；未到期的 `status: hypothesis` 条目在 `doctor` 中产生 `UNCONFIRMED_HYPOTHESIS`（`warning`）提醒，距有效近度日期超过 `21` 天（`DefaultHypothesisStaleDays = 21`）时升级为 `STALE_HYPOTHESIS`（`warning`），并在 `dream --prepare` 时优先置顶召回至 `relatedExistingEntries` 供后续会话验证后升级为 `status: verified` 或证伪删除。
- 涉及代码文件、符号或提交的条目可附加可选 `anchors: <relPath>[#<symbol>][@<commit>]`（逗号分隔）；在 `doctor --workspace` 与 `dream --prepare`（解析到有效工作区根时）零模型成本检出缺失路径、缺失符号或变更漂移并输出 `STALE_CODE_ANCHOR`（`warning`）。支持前缀 `!` 的反转存在性条件锚点（如 `anchors: !internal/compat/legacy_shim.go` 或 `anchors: !internal/cli/dream.go#runRemoteWorker`）：语义为仅在目标路径或符号**仍然存在**期间有效；当目标已从当前工作树消失时，输出 `RESOLVED_CONDITION_ANCHOR`（`warning`）并置顶召回至 `relatedExistingEntries` 提示清理。
- **一等冷归档层（`vault.IsArchiveNotePath`）**：匹配 `notes/archive-<non-empty>.md/.markdown` 或 `notes/daily-work-log-YYYY-wNN[a-z]?.md` 的文件归属冷归档层（`tier: "archive"`），其余（含 `MEMORY.md`）为活跃层（`tier: "active"`）。冷归档文件自动跳过 `SessionStart` 热预载与 `MEMORY.md` `## Index` 自动挂接，`TOPIC_BLOAT` 阈值放宽至 `400` 行 / `48 KiB`，`entries --project` 经一跳入链图谱（或 `archive-<project>[-p<N>].md` 词干）继承项目归属，并在 BM25 检索中应用 `gamma = 0.45` 层级乘数（活跃已确认 `1.00`、活跃未归档 `event` `0.85`、未确认 `hypothesis` `0.75`）；误挂根索引或热前缀命名陷阱由 `COLD_ARCHIVE_HOT_LEAK` 检出。
- **写时单行 `fact` 分级长度守卫与假设转正多会话门控**：`memctl add`、`replace`、`memory_append`、`memory_replace` 与 `dream --propose` 对 `kind: event` 执行 `MaxEventFactBytes = 600` 硬拒绝（`LIMIT_EXCEEDED`），对常规条目执行 `> 600 B` 软警告与 `MaxFactBytes = 1200` 硬拒绝（存量读取与解析保持无损）；超过 `600 B` 的活跃层存量条目由 `ENTRY_LINE_BLOAT` 报告（排除冷归档层）。在 `dream --propose` 的 `operations[]` 中，将 `status: hypothesis` 升级为 `status: verified` 要求累计 `source` 跨越至少 `2` 个不同 `sessionId`（`MEMORY.md` 与 `notes/personal-*.md` 要求至少 `2` 个不同日期），或显式声明 `userExplicitDirective: true`。
- 当已有状态型或操作步骤型条目经后续核验确认依然成立时，可通过 `memctl replace --verified`、`memory_replace(verified=true)` 或 `dream --propose` `operations[]` 的 `replace_entry`（传入 `verified: true`）保留原 `added` 日期并写入 `verified: YYYY-MM-DD`，使 `EffectiveRecencyDate = max(added, verified)` 同步刷新检索与注入新鲜度。
- `memctl add`、`replace`、`memory_append`、`memory_replace` 与 `dream --propose`（`operations[]`、`newMemories[]`）执行写时相对时间词守卫（`CheckRelativeTime`）：行内反引号代码以外的正文若含未锚定绝对日期或版本号的相对时间词（如 `昨天`、`今天`、`近期`、`上周`、`yesterday`、`last week`、`recently`）且未传入 `until`，返回 `INVALID_ARGUMENT`。

### 3.2 更新规则

1. 写入位置：`MEMORY.md` 只保留索引与跨项目偏好；项目或主题相关的事实、决策与事件写入 `notes/<topic>.md`，并在索引中列出。入口文件每轮注入，单项目内容不得在其中累积。
2. 更新状态型记忆（含演进中的方案草案、现行架构与生效约束）时，替换原有条目，不新增一条描述变化过程的条目，也不将中间版本逐版追加为 `kind: event`（`kind: event` 仅限已封板的发布、合并或故障里程碑，单条建议 `<= 600 B`）。
3. 同一事实只在一处定义，其余位置用 `[[path]]` 链接：`MEMORY.md` 与 `notes/` 之间不得各存一份，两个主题文件之间同样不得各存一份。已在某个主题文件定义的事实在另一个主题文件里只写指向它的链接，不复制条目正文。链接的目标可以是任意受管文件，不限于入口文件；可达性仍由 [02 §1.2](./02-domain-models-and-contracts.md#12-格式保真) 定义为从 `MEMORY.md` 出发的传递闭包，主题文件互链不改变该定义。
4. 判断某条记忆是否仍然成立时，不能仅凭字符串相似度去重；相似但矛盾的记忆保留来源并提请审阅。
5. 删除条目时，同一提交内更新指向它的 `[[path]]` 链接与 `MEMORY.md` 索引项。

### 3.3 过期规则

1. 过期不改变来源元数据。`source` 与 `added` 在条目存续期间保持原值。
2. 有时效型条目到期后先隐藏而不是删除：注入与检索过滤该条目，正文与 Git 历史保留。
3. 隐藏期为 30 天：到期后满 30 天，才允许由显式动作删除。隐藏期从 `until` 的次日开始计算。
4. 删除动作必须可追溯到发起者（用户、Dreaming 提案或 UI 操作）。
5. 事件型条目没有过期时间，删除只发生在用户明确要求或来源本身被撤回时。

### 3.4 判定与隐藏的落地口径

以下口径是实现与三个读取入口的共同依据，`T094` 已按此实现读取侧，删除侧仍待实现。

- **到期判定**：`until` 是 `YYYY-MM-DD` 本地日期，该日整天仍然可见；从次日本地零点起判为到期。`until` 缺失或不是合法日期时按永不过期处理，不产生诊断错误。
- **过滤位置**：在读取层统一过滤，三个入口看到同一结果。注入（`start`/`context` 与当前项目仪表盘预加载 `CURRENT PROJECT MEMORY`）、`read`/`memory_read`、`entries`/`memory_entries`/`GET /api/v1/entries` 与 Web UI 快照共用同一判定；当仓库排他锁被后台同步占用而无锁回退读取 `refs/heads/<branch>` 提交树快照时，同样经 `projectRead` 与 `vault.EntryExpired` 执行同一到期隐藏投影。
- **`read` 的返回形态**：完整文件读取保留顶层条目行与元数据，把已到期条目的顶层正文替换为固定占位符 `[已过期：…]`、保留其 `until`/`source`/`added` 原文，并同时隐藏紧随其后的缩进子块 `DetailLines`；响应附带 `hiddenExpired` 计数。这样读者知道「这里有一条被隐藏的条目」，写入基线仍是磁盘原文，不会因隐藏而删除数据。
- **结构化读取**：条目列表、快照与 MCP `memory_entries` 直接剔除已到期条目，不返回占位符；快照的 `hiddenExpired` 给出被剔除的总数，用于区分「没有条目」与「被过期隐藏」。
- **写入不变**：隐藏只作用于读取结果。写事务、基线校验、Git 提交与 `doctor` 都按磁盘原文工作；当调用方基于 `read`/`memory_read` 的投影文本整文件写回时，`App.Apply`（`reconcileExpiredWrites`）将与磁盘到期条目投影逐字节匹配的占位符行按磁盘顺序自动还原为顶层原文行及其 `DetailLines` 子块，无法匹配的占位符（捏造、重复、修改元数据或新建文件含占位符）返回 `INVALID_ARGUMENT`。
- **删除入口与 `kind: event` 守卫**：隐藏期满 30 天后，删除仍须经 UI 单条删除、CLI `rm`、整文件受管写入或 Dreaming 提案（固定 Diff 确认），不在读取或注入路径上自动删除。各写入路径共用同一 `expiredRemovals` 闸门：单条删除/替换由 `App.DeleteEntry`、`App.ReplaceEntry` 与 `App.RemoveEntry` 校验，整文件写入（`write`/`memory_write`/`PUT /api/v1/files`）与提案应用（`ApplyDream`）在保存前逐文件比对原文，凡删去或改写隐藏期内的到期条目（含整文件删除）即返回 `DELETION_DEFERRED`（`ApplyDream` 触发时提案保持 `ready`）。同时，显式带 `kind: event` 的历史事件条目受代码级 `EventRemovals` 守卫保护：在 `App.Apply`、`App.DeleteEntry`、`App.PatchEntry`、`App.ReplaceEntry`、`App.RemoveEntry`、`dream.ProposeLocal`（`files[]` 与 `operations[]`）及 `App.ApplyDream` 中，任何删除 `kind: event` 条目或篡改其归一化事实正文、`added` 日期、`kind: event` 标记的操作均返回 `EVENT_PROTECTED`（HTTP `409`）；同一事务或提案内跨文件原样迁移（含 `archive_entries`，事实正文、`added` 日期与 `kind: event` 均不变）予以放行，`replace_entry` 另可通过显式 `reclassifyEventReason` 受控重分类（写入 `[EVENT_RECLASSIFY]` 警告并绑定 `patchHash`）；确需人工删除时，仅允许通过 CLI `memctl write --force-delete-event`、`memctl rm --force-delete-event` 或 `DELETE /api/v1/entries/{id}?filePath=...&forceDeleteEvent=true` 显式覆盖。

## 4. 当前实现边界

下表汇总本文档各项规则的实现状态。

| 能力 | 现状 | 影响 |
| --- | --- | --- |
| 写入时的类型与状态元数据 | 内嵌默认指引注入三要素写法、`--detail`/`detailLines`、`replace`/`rm`、`--status hypothesis`、`--kind event`、状态型改写、事件型追加与禁止 changelog 规则；`add`、`replace`、MCP `memory_append`/`memory_replace` 与 `dream --propose` `operations[]` 支持可选 `kind: state\|event\|procedural`、`status: verified\|hypothesis`、`anchors`（`replace`/`replace_entry` 支持 `verified: true` 保留原 `added` 并盖章 `verified`）、`600 B`/`1,200 B` 分级行长守卫（`kind: event` 硬限 `600 B`）与写时相对时间词守卫（`CheckRelativeTime`）；`replace_entry` 将 `hypothesis` 晋升为 `verified` 须满足跨 `2` 个会话/日期或显式 `userExplicitDirective: true` | 已实现（`T095`、`T144`、`T150`）；未显式标注时默认按 `kind: state`、`status: verified` 处理 |
| `kind: event` 代码级防删改守卫 | `Apply`、`DeleteEntry`、`PatchEntry`、`ReplaceEntry`、`RemoveEntry`、`ProposeLocal` 与 `ApplyDream` 统一拦截对 `kind: event` 条目的删除与事实/`added` 篡改并返回 `EVENT_PROTECTED`（放行同事务或 `archive_entries` 跨文件原样迁移；`replace_entry` 支持显式 `reclassifyEventReason` 受控重分类并绑定 `patchHash`；仅 CLI `write`/`rm --force-delete-event` 与 `DeleteEntry` `forceDeleteEvent=true` 允许显式强制删除） | 已实现（`T144`、`T150`）；防止 Agent 在整文件重写、单条改删或 Dreaming 整理中误删历史决策 |
| `status: hypothesis` 与代码锚点防腐提醒 | `doctor` 与 `dream --prepare` 对未到期 `status: hypothesis` 条目输出 `UNCONFIRMED_HYPOTHESIS`（超过 21 天输出 `STALE_HYPOTHESIS`），`doctor --workspace` 与 `dream --prepare` 对失效 `anchors` 与代码引用输出 `STALE_CODE_ANCHOR`，对目标已消失的 `!` 条件锚点输出 `RESOLVED_CONDITION_ANCHOR`，并输出跨文件 `CONTRADICTION_CANDIDATE`（排除冷归档）、`COLD_ARCHIVE_HOT_LEAK`、`BARE_INDEX_LINK` 与 `ENTRY_LINE_BLOAT`（均为 `warning`）；`prepare` 将假设、失锚与消亡条件锚点置顶召回至 `relatedExistingEntries` 并注入复核任务 | 已实现（`T144`、`T150`） |
| 批量整理入口 | 内嵌默认指引的「Organizing memory」一节要求整理、去重、重构与跨会话提炼先执行 `dream --prepare` → `--propose`，只生成待审阅提案，禁止批量 `memctl write` 与自行 `--apply`；`operations[]` 支持 `archive_entries` 无损迁入冷归档并自动插入 `历史归档：[[<target>]]` | 已实现（`T096`、`T143`、`T150`）；服务端以提案基线、`patchHash` 与守卫校验 |
| 条目级块操作 | `add --detail`/`memory_append`、`replace`/`memory_replace`、`rm`/`memory_delete`、`DELETE /api/v1/entries/{id}`、跨文件 `PATCH /api/v1/entries/{id}` 与 `dream` `delete_entry`/`archive_entries` 连带 `DetailLines` 整块追加、替换、删除或无损迁移；`replace`/`replace_entry` 省略 `detailLines` 时保留、`[]` 清空、非空替换（含跨文件） | 已实现（`T144`、`T150`） |
| 删除动作进入 Dreaming 提案 | 提案 Diff 已包含 `delete` 变更类型与 `delete_entry` 操作 | 删除可在固定 Diff 中由用户确认 |
| 条目级到期元数据 | 解析器读取合法 `until` 为 `UntilDate`，非法值按永不过期处理 | 已实现（`T094`） |
| 读取期隐藏与写回还原 | 注入、`read`/`memory_read`、条目查询与快照统一过滤，`read` 用占位符替换顶层行并隐藏 `DetailLines`，整文件写回自动还原顶层行与 `DetailLines` | 已实现（`T094`、`T138`、`T144`） |
| 删除入口 | 删除或替换一个已到期条目时，隐藏期未满返回 `DELETION_DEFERRED` 并给出可删除日期；满 30 天后按原删除/替换流程执行 | 已实现（`T094`、`T138`、`T150`）；读取路径不会自动删除 |
| 批量清理发起者 | `dream --prepare` 的本地静态扫描区分隐藏期内外，删除进入固定 Diff 由用户确认；`--propose` 与 `--apply` 统一校验 `DELETION_DEFERRED` | 已实现（`T094`、Wave 1）；本地不自动删除 |
| 到期与膨胀诊断 | `doctor` 以 `EXPIRED_ENTRY`（`info`）报告已隐藏条目，以冷热分档 `TOPIC_BLOAT`（活跃 `16 KiB` / 冷归档 `48 KiB`）、`COLD_ARCHIVE_HOT_LEAK`、`BARE_INDEX_LINK`、`ENTRY_LINE_BLOAT`、`NEAR_DUPLICATE`、`UNCONFIRMED_HYPOTHESIS`、`STALE_HYPOTHESIS`、`STALE_CODE_ANCHOR`、`RESOLVED_CONDITION_ANCHOR` 与跨文件 `CONTRADICTION_CANDIDATE`（`warning`）报告各类防腐问题 | 已实现（`T094`、`T144`、`T150`）；不自动修复，不删除 |
| 时间线查询 | `git log -S` 与审计 Diff 接口可回答条目变更历史 | 不需要在正文维护 changelog |

## 5. 禁止项

1. 禁止在 `MEMORY.md` 中维护变更日志或「以前是……现在是……」的对照段落。
2. 禁止把已失效的状态型条目保留为「历史参考」；需要保留的情况必须归入事件型并写明日期。
3. 禁止用自动去重替代事实判断：字符串相同不等于事实相同，字符串不同也不等于事实冲突。
4. 禁止在没有用户确认的情况下批量删除条目；单条删除同样要出现在可复核的变更记录中。
5. 禁止为生命周期机制引入新的必填元数据：`source`、`added`、`until`、`kind`、`status`、`anchors` 与 `verified` 全部保持可选，缺失时分别按永不过期、`kind: state` 与 `status: verified` 处理。

## 6. 验收要点

按下表覆盖生命周期规则的验收场景，编号沿用 [验收与交付](./05-validation-and-delivery.md#2-核心测试矩阵) 的命名习惯。

| 场景 | 预期结果 |
| --- | --- |
| 默认指引注入三类规则与三要素写法 | 会话上下文的 `INSTRUCTIONS` 段含三要素写法、`--status hypothesis`、`--kind event`、状态型改写、事件型追加与禁止 changelog 的规定；`R01` 断言该段标题与关键句 |
| 默认指引注入整理入口规则 | `INSTRUCTIONS` 段含「Organizing memory」标题，以及 `dream --prepare` → `--propose`、只生成待审阅提案与不自行应用的关键句；`R01` 断言 |
| 状态型条目改写 | 文件中只有一条当前事实，旧值只出现在 Git 历史 |
| 事件型条目追加与 `kind: event` 守卫 | 旧条目原样保留，新条目带日期；未经显式强制参数删改 `kind: event` 条目返回 `EVENT_PROTECTED`，跨文件原样迁移放行 |
| `status: hypothesis` 待复核提醒 | 未到期 `status: hypothesis` 条目在 `doctor` 输出 `UNCONFIRMED_HYPOTHESIS`（`warning`），在 `dream --prepare` 置顶召回至 `relatedExistingEntries` 并注入复核任务 |
| 带 `until` 的条目到期 | 注入内容、`read` 与条目查询都不再包含该条目的正文与 `DetailLines`；`read` 保留顶层占位符与元数据并报告 `hiddenExpired`，整文件写回自动还原顶层行与 `DetailLines`；文件内容与 Git 历史不变 |
| `until` 当天 | 该日整天仍可见，次日本地零点起隐藏 |
| 到期条目被显式删除 | 删除进入受管事务，链接与索引同一提交内更新 |
| 隐藏期内删除到期条目 | 返回 `DELETION_DEFERRED`，消息给出可删除日期，文件不变 |
| Dreaming 提案包含删除 | 固定 Diff 展示删除行，未确认时不修改主库 |
| 缺少 `until` 元数据 | 条目按永不过期处理，不产生诊断错误 |
| 相似但矛盾的两条记忆 | 不去重、不静默合并，保留来源并提示审阅 |
| 默认指引注入跨主题互链规则 | `INSTRUCTIONS` 段说明链接目标可以是任意受管文件、主题文件之间同样互链；`R01` 断言该句 |
| 同一事实现于两个主题文件 | 后写入方只保留指向先写入位置的 `[[path]]` 链接，不复制条目正文 |

## 7. 已确认的决策与剩余问题

2026-10-19 由用户确认：

- **隐藏期长度**：30 天。到期后满 30 天才允许删除，删除仍是显式动作。
- **过滤位置**：三个读取入口统一过滤。注入、`read`/`memory_read` 与条目查询/快照使用同一判定；`read` 保留行并用占位符标注，结构化读取直接剔除。
- **事件型条目**（2026-10-27 修订）：一律写入 `notes/`，`MEMORY.md` 只保留索引与跨项目偏好；原「继续留在 `MEMORY.md` 与 `notes/`」的口径作废。理由是入口文件每轮注入，单项目决策在其中累积会把局部成本摊到所有项目。

仍未决：

- 发现层面已有确定性检查：`doctor` 报告 `EXPIRED_ENTRY`（info）与 `MISSING_RECOMMENDED_METADATA`，但「疑似 changelog 条目」仍需先观察真实写入模式，暂不加入。
- 隐藏期满后的删除**闸门**已实现：任何入口删除已到期条目时都必须先满 30 天，否则返回 `DELETION_DEFERRED`。批量清理由 **Dreaming 提案**统一发起（2026-10-19 确认）：worker 的静态候选区分「仍在隐藏期」与「隐藏期已满、可删除」，删除只出现在固定 Diff 中由用户确认。
