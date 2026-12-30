# 21. 条目级写原语、一等冷归档与检索分层演进方案

> 图位置：本文是针对 `memctl v0.20.0` 并基于分场景记忆整理调研报告 [RES-20261224-MEMORY-CURATION](../research/converted/2026-12-24-memory-curation-methodology.md)（`v1.0`）制定的内核架构演进方案。按 [方案索引](./README.md) 的规范图规则，本文不进入 spec 图（不添加 frontmatter）。Wave 1a–3 代码实现及 [01](./01-architecture-and-modules.md)、[02](./02-domain-models-and-contracts.md)、[03](./03-workflows-and-dataflows.md)、[04](./04-ui-and-cli-specification.md)、[05](./05-validation-and-delivery.md)、[09](./09-mcp-memory-tools.md)、[10](./10-memory-lifecycle.md)、[12](./12-session-corpus-dreaming.md) 与配套双 Skill 契约已于本地工作树同步完成（已完成 Layer A/B 端到端验收，待复审与提交）。
>
> 证据等级标记：`【已证实】` 表示已核对本仓 `memctl v0.20.0` 确切源码行号、生产记忆库只读统计或公开一手研究数据；`【工程推演】` 表示基于源码约束与实证定律导出的架构设计；`【已锁定裁决】` 表示已于 2026-12-24 确认定稿的边界阈值与接口形态（`OD-01` 至 `OD-03` 无未决阻塞项）。

## 1. 核心判断与问题重构

### 1.1 生产腐化实证与根因重定位 `【已证实】`

对多项目真实生产记忆库（`64` 个可达 Markdown 文件、`588,864 B`、`707` 条非索引业务条目）的只读体检表明，长期记忆退化的主要推手并非上下文窗口不足，而是新旧值并存引发的前摄干扰（Proactive Interference）与热区低密度膨胀：

1. **`kind: event` 单向棘轮膨胀**：`707` 条业务条目中 `kind: event` 高达 `334` 条（占 `47.2%`），触发 `5` 个 `TOPIC_BLOAT` 告警，最大单文件仅 `71` 行却达 `74,709 B`（`73.0 KiB`）。
2. **顶层单行失控与缩进子块闲置**：条目字节数 `P50 = 491 B`、`P95 = 1,602 B`、最大 `2,784 B`，超过 `600 B` 的条目达 `293` 条（占 `41.4%`），而使用缩进子块 `DetailLines` 的仅 `42` 条（占 `5.9%`）。
3. **同主题新旧状态并存**：全库检出 `358` 对 `CONTRADICTION_CANDIDATE`，均源于状态变更时追加新条目而未原地替换或移除旧条目。
4. **冷归档热泄漏与生命周期元数据闲置**：`MEMORY.md` 的 `## Index` 出现了冷归档裸链接；`until`、`verified`、`status: hypothesis` 在存量业务条目中的使用数均为 `0`，显式 `anchors` 仅 `40` 条（占 `5.7%`）。

配套技能 `skills/memctl-curation/` 通过外置 Python 脚本在下游整理阶段缓解了存量问题，但日常 `99%` 的记忆写入只经过会话启动注入的 24 行 [`internal/assets/INSTRUCTIONS.md`](../internal/assets/INSTRUCTIONS.md) 与 `memctl add` / MCP `memory_append`，不会加载整理技能。只要 Go 内核上游写原语仍保持「免基线追加单行只需 1 次调用，而原地替换旧状态、删除完结待办或写入缩进步骤必须整文件读取并整文件覆盖」的阻力倒挂，生产库就会持续制造新的矛盾对与超长单行。

### 1.2 六大内核结构性差距总表 `【已证实】`

| 编号 | 优先波次 | 内核差距摘要 | 确切源码定位 | 造成的实际问题 |
| --- | :---: | --- | --- | --- |
| `G-01` | `Wave 1 (P0)` | 日常写通道缺条目级替换/删除与 `detailLines`，且锁内盲追加无冲突反馈 | [`internal/app/entries.go`](../internal/app/entries.go)（第 `69`–`299`、`353`–`445` 行）、[`internal/mcp/tools.go`](../internal/mcp/tools.go)（第 `337`–`396` 行）、[`internal/syncer/automerge.go`](../internal/syncer/automerge.go)（第 `174`–`201` 行） | `PatchEntry` / `DeleteEntry` 仅暴露给 Web REST；Agent 为避开整文件 `read + write`，倾向用 `add` 只增不改并把多步命令塞进单行 `--fact`；`automerge.go` 的 `parseAddedBulletLines` 遇到缩进子行直接放弃自动合并 |
| `G-02` | `Wave 1 (P0)` | 冷归档缺乏一等领域模型，BM25 零降权且 `--project` 检索归档召回归零 | [`internal/vault/search.go`](../internal/vault/search.go)（第 `472`–`492`、`661`–`696` 行）、[`internal/vault/project.go`](../internal/vault/project.go)（第 `11`–`63` 行）、[`internal/app/readsvc.go`](../internal/app/readsvc.go)（第 `902`–`917` 行） | `RankEntries` 不区分活跃条目、未确认假设与冷归档，归档旧事件在全局搜索中与现行状态同权竞争 Top-15；而按 `notes/archive-<slug>-p<N>.md` 命名且移出根索引后，`entries --project <repo>` 因不命中 `IsProjectNotePath` 与根索引标签，无法搜到该项目冷归档 |
| `G-03` | `Wave 1 (P0)` | `operations[]` 不支持冷归档免挂根索引与 `kind: event` 无损移卷 | [`internal/dream/operations.go`](../internal/dream/operations.go)（第 `315`–`320`、`361`–`366`、`941`–`987` 行）、[`internal/dream/propose.go`](../internal/dream/propose.go)（第 `747`–`763` 行） | `operations[]` 触碰 `event` 即报 `EVENT_PROTECTED` 且新建文件强制写入根索引，而 `files[]` 禁止无新会话时浓缩 `factText`，迫使一次项目整理拆成两轮提案与两次人工 `--apply` |
| `G-04` | `Wave 2 (P1)` | `SessionStart` 热注入混入未确认假设、忽略失锚降级并剥离 `DetailLines` | [`internal/app/session.go`](../internal/app/session.go)（第 `484`–`598` 行） | `status: hypothesis` 直接进入所有后续会话系统前缀引发自我强化；`countStaleExplicitAnchors` 漏检 `#Symbol` 与反引号路径且对已失锚条目照常置顶注入；`procedural` 条目丢失缩进步骤且无省略提示 |
| `G-05` | `Wave 2 (P1)` | `ApplyDream` 强制校验整库 `BaseRevision`，跨项目无头整理丢失目标工作区 | [`internal/app/dreamapply.go`](../internal/app/dreamapply.go)（第 `140`–`171` 行）、[`internal/dream/local.go`](../internal/dream/local.go)（第 `300`、`533`–`548` 行）、[`internal/dream/related.go`](../internal/dream/related.go)（第 `147`–`195` 行） | 多机拓扑下任一机器对项目 B 执行 `memctl add`，即导致项目 A 待审提案报 `PROPOSAL_STALE` 作废；`dream --prepare --project <other>` 仅看当前进程 `cwd`，使后台跨项目整理无法检出 `STALE_CODE_ANCHOR` |
| `G-06` | `Wave 3 (P2)` | 确定性防腐规则滞留外部 Python 脚本，`doctor` 缺跨文件矛盾与条件锚点检查 | [`internal/doctor/antirot.go`](../internal/doctor/antirot.go)（第 `450`–`512` 行）、[`internal/doctor/doctor.go`](../internal/doctor/doctor.go)（第 `483`–`499` 行） | `ContradictionCandidates` 仅扫描单文件内部，漏检 `MEMORY.md` 与 `notes/*` 跨文件冲突；`COLD_ARCHIVE_HOT_LEAK`、`BARE_INDEX_LINK`、`ENTRY_LINE_BLOAT` 未进入原生 `doctor` 与 `propose` 守卫 |

### 1.3 演进边界（采纳项与明确拒绝项） `【工程推演】`

| 维度 | 本方案采纳项 | 明确拒绝项与理由 |
| --- | --- | --- |
| 存储与格式 | 保持 Markdown + Git 为唯一事实来源，所有新增能力建立在既有单行 bullet、缩进 `DetailLines` 与开放行尾元数据之上，存量文件 `100%` 无损兼容 | 拒绝引入 SQLite 边车、向量数据库、自定义 YAML Frontmatter 必填头或后台常驻守护进程 |
| 日常写入原语 | 在 CLI 与 MCP 对等补齐按 `entryId` 定位的锁内原位替换、条目删除与 `add --detail`，并在 `add` 返回体中附带同文件冲突候选提示 | 拒绝在写时由 `memctl` 内置调用大模型做自动合并；拒绝因启发式极性检测直接硬阻断合法 `add` 请求 |
| 冷归档与检索 | 在 `internal/vault` 建立基于路径规则与一跳入链继承的一等冷归档语义，在 `RankEntries` 落地确定性层级乘数并提供 `--scope` 过滤 | 拒绝要求用户在每条归档条目手写冗余 `tier: archive` 元数据；拒绝默认在无 `--scope` 查询中彻底屏蔽归档历史 |
| 提案与事件保护 | 在 `operations[]` 新增无损跨文件归档操作 `archive_entries`，并将 `ApplyDream` 改为受影响文件级基线校验加根索引幂等合并 | 拒绝向 MCP 暴露 `memory_dream_apply` 或 `--force-delete-event`；人工确认仍是批量删除与提案落地的唯一入口 |
| 元数据防抖 | 保持 `verified: true` 语义简洁，仅在技能与帮助文案说明复核时机 | 拒绝调研报告第 7.3 节「`verified: true` 14 天内核防抖提示」：生产库 `verified` 实测存量为 `0 / 707`，在零采纳特性上增加时间分支属过度设计 |

---

## 2. Wave 1（P0）：条目级原位写原语、写时冲突暴露与一等冷归档模型

Wave 1 聚焦阻断腐化增量并建立单通道无损归档，覆盖 `G-01`、`G-02`、`G-03`。

### 2.1 `add` / `memory_append` 增强：缩进子块、行长守卫与写时冲突反馈

#### 1. 支持 `detailLines` 块级追加与自动变基重放

1. **输入扩展**：
   - `app.AppendEntryRequest` 新增 `DetailLines []string`。
   - CLI `memctl add <path>` 新增可重复参数 `--detail <line>`（按传入顺序组成子行数组）。
   - MCP `memory_append` 新增可选字段 `detailLines`（`string[]`）。
2. **校验与格式化**：
   - 复用 `vault.MaxDetailLines = 20` 与 `vault.MaxDetailBytes = 2048` 上限；任一子行含换行符、为空白行、含 `ExpiredFactPlaceholder`、含未脱敏凭据或命中 `ContainsSuspiciousInstruction` 时返回 `INVALID_ARGUMENT`，超出 `20` 行或 `2,048 B` 返回 `LIMIT_EXCEEDED`。
   - 服务端自动剥离尾部空白，并对未以至少 2 个空格或 1 个 Tab 开头的子行统一补齐 `"  "` 前缀，紧跟在拼装好的顶层 `- <fact> [...]` 行下方写入目标小节末尾。
3. **并发变基自动合并同步升级**：
   - 修改 [`internal/syncer/automerge.go`](../internal/syncer/automerge.go) 的 `parseAddedBulletLines` 与 `tryAutoMergeAppend`：将紧跟在 `- ` 顶层行之后的连续缩进行（`vault.IsDetailIndent`）与顶层 bullet 绑定为同一个条目块（entry block）参与去重和按小节末尾重放，确保多机并发 `memctl add --detail` 在 `git rebase` 时不会退化为人工冲突。
4. **内嵌 `INSTRUCTIONS.md` 同步更新**：
   - 更新 [`internal/assets/INSTRUCTIONS.md`](../internal/assets/INSTRUCTIONS.md) 的 `## Writing` 段，明确写出 `--detail` / `detailLines` 与 `replace` / `rm`（`memory_replace` / `memory_delete`），总体积继续严控在 `<= 30` 行且 `<= 1,500 B` 硬预算内。

#### 2. 顶层单行 `fact` 分级长度守卫

解析与读取层（`vault.ParseFile`、`app.ReadFile`）对历史存量超长行保持 `100%` 无损读取；写时守卫仅作用于新写入与改写入口（`AppendEntry`、`ReplaceEntry`、`ProposeLocal` 的 `operations[]` 与 `newMemories[]`）：

- **软警告阈值（`MaxRecommendedFactBytes = 600`）**：当 `len(factText) > 600` 且未超硬上限时，提交正常完成，在返回结构的 `warnings[]` 中追加提示：`fact is <N> bytes (> 600 B recommended); move multi-step commands or details into detailLines`。
- **`kind: event` 硬上限（`MaxEventFactBytes = 600`）**：当显式指定 `kind == "event"` 且 `len(factText) > 600` 时，返回 `LIMIT_EXCEEDED`，提示事件条目仅记录已封板里程碑结论，详细过程应拆入关联 `procedural`/`state` 条目或代码仓文档。
- **常规条目硬上限（`MaxFactBytes = 1200`）`【已锁定裁决：OD-01】`**：当 `kind` 为 `state`、`procedural` 或未显式声明（默认按 `state` 处理）且单行 `len(factText) > 1200` 时，返回 `LIMIT_EXCEEDED`，强制调用方提炼顶层三要素结论并将步骤拆入 `detailLines`（额外享有 `2,048 B` 容量）。

#### 3. 锁内写时同文件冲突与近似重复即时反馈（Ingest Conflict Feedback）

在 `AppendEntry` 持锁完成目标文件写入规划后、返回 `AppendEntryResult` 前，复用 `doctor` 包的词集 Jaccard 与高 IDF 标识符极性/数值提取器，仅将本次新增条目与同文件内其余未到期非索引条目做一次内存比对（单文件通常 `< 150` 条，无额外磁盘 I/O）：

- `AppendEntryResult` 新增可选字段：
  - `Warnings []string`（`json:"warnings,omitempty"`）
  - `ConflictCandidates []ConflictCandidateDTO`（`json:"conflictCandidates,omitempty"`），每项包含 `{entryId, filePath, lineNumber, factText, kind, reason}`（`reason` 取 `"near_duplicate"` 或 `ContradictionCandidates` 的具体分歧原因如 `"port divergence"`、`"polarity opposition"`，最多返回前 `5` 条）。
- CLI 纯文本模式在 `indexUpdated:` 行后对每条候选输出一行 `warning: potential conflict with <entryId> (<filePath>:<lineNumber>, <reason>)`；CLI `--json` 与 MCP `memory_append` 原样序列化上述字段，使 Agent 可在同一回合立即评估并调用 `replace` / `rm` 合并旧状态。

### 2.2 条目级原位替换与删除原语（CLI + MCP）

在保留 Web REST 既有 `PATCH /api/v1/entries/{id}` 与 `DELETE /api/v1/entries/{id}`（强校验 HTTP `If-Match`）不变的前提下，新增面向 Agent 的锁内条目级应用接口，消除「为改一行必须先整文件 `read` 再整文件 `write`」的摩擦。

#### 1. 应用层契约（`app.ReplaceEntry` 与 `app.RemoveEntry`）

| 接口 | 请求关键字段 | 锁内定位、元数据拼装与安全守卫 | 返回结构 |
| --- | --- | --- | --- |
| `app.ReplaceEntry` | `FilePath`（必填）、`EntryID` 或 `TargetRawLine`（二选一必填）、`ExpectedRevision?`（可选单文件基线）、`FactText`（必填）、`DetailLines`（`nil` 保留原值 / 非 `nil` 空切片清空 / 非空切片替换）、`Until`（`nil` 保留 / `""` 清空 / `YYYY-MM-DD` 设置）、`Kind?`、`Status?`、`Anchors`（三态同 `DetailLines`）、`Verified`（`bool`）、`Agent`、`SessionID`、`SessionOrigin`、`Device` | 1. 持排他锁读取 `FilePath` 最新内容（若传 `ExpectedRevision` 则校验文件级 CAS）；<br>2. 按 `EntryID`（内容哈希天然防并发篡改同一行）或唯一匹配的 `TargetRawLine`（命中多行报 `INVALID_ARGUMENT`，未命中报 `NOT_FOUND`）定位目标条目；<br>3. 拦截对 `kind: event` 条目的修改（返回 `EVENT_PROTECTED`）及对未满 30 天隐藏期到期条目的修改（返回 `DELETION_DEFERRED`）；<br>4. 校验 `CheckRelativeTime`、行长守卫、凭据与可疑指令；<br>5. **保留原条目 `added` 日期**，将当前会话 `sourceURI` 去重追加至原 `source` 列表末尾；`Kind`/`Status` 缺省继承原条目值；`Verified == true` 时写入 `verified: <today>`；<br>6. 原位替换顶层行与 `DetailLines` 子块，生成 `operation: "replace"` 提交并触发尽力后台同步 | `ReplaceEntryResult`：`{Entry: MemoryEntryDTO, Result: MutationResult, Warnings?, ConflictCandidates?}` |
| `app.RemoveEntry` | `FilePath`（必填）、`EntryID` 或 `TargetRawLine`（二选一必填）、`ExpectedRevision?`、`Reason?`、`ForceDeleteEvent`（`bool`，仅 CLI 开放）、`Agent`、`SessionID`、`SessionOrigin`、`Device` | 1. 持排他锁读取并按 `EntryID` 或唯一 `TargetRawLine` 定位条目；<br>2. 校验 30 天到期删除闸门（未满期返回 `DELETION_DEFERRED`）；<br>3. 若目标为 `kind: event` 且 `ForceDeleteEvent == false`，返回 `EVENT_PROTECTED`；<br>4. 连带该条目的 `DetailLines` 整块物理移除（不遗留悬空缩进行污染上方条目），生成 `operation: "rm"` 提交（`Reason` 非空且单行无控制字符时记入提交说明 `Reason:` trailer）并触发尽力后台同步 | `MutationResult` |

#### 2. CLI 命令扩展

| 命令 | 参数 | 输出与退出码 |
| --- | --- | --- |
| `memctl replace <path>` | `--id ENTRY_ID \| --target-line RAW_LINE`（二选一必填）、`--fact TEXT`（必填）、`[--detail LINE ... \| --clear-details]`、`[--until YYYY-MM-DD \| --clear-until]`、`[--kind state\|procedural\|event]`、`[--status verified\|hypothesis]`、`[--anchors LIST \| --clear-anchors]`、`[--verified]`、`[--base FILE_REV]`、`[--agent NAME]`、`[--sid ID]`、`[--json]` | 默认输出 `transaction:`、`commit:`、`revision:`、`sync:`、`file:`、`line:`、`id:` 七行（及可选 `warning:` 行）；`--json` 输出 `{transaction, commit, revision, sync, entry, warnings?, conflictCandidates?}`；基线目标自身已为 `kind: event` 时返回 `EVENT_PROTECTED`（退出码 `1`），将草案封板设为 `kind: event` 时同步受 `MaxEventFactBytes = 600` 约束；成功退出 `0`，契约错误退出 `1`，参数用法错误退出 `2` |
| `memctl rm <path>` | `--id ENTRY_ID \| --target-line RAW_LINE`（二选一必填）、`[--reason TEXT]`、`[--base FILE_REV]`、`[--force-delete-event]`、`[--agent NAME]`、`[--sid ID]`、`[--json]` | 默认输出 `transaction:`、`commit:`、`revision:`、`sync:` 四行；`--json` 输出 `{transaction, commit, revision, sync, changedFiles}`；未带 `--force-delete-event` 删除 `kind: event` 返回 `EVENT_PROTECTED`（退出码 `1`） |

#### 3. MCP 工具集扩展（分立 8 工具契约）`【已锁定裁决：OD-02】`

`memctl mcp` 在既有 6 个工具基础上分立新增 `memory_replace` 与 `memory_delete`（共 8 个 MCP 工具，与 CLI `replace` / `rm` 一一对称；两者均会修改仓库，不声明 `readOnlyHint` 注解；MCP 层严禁暴露 `forceDeleteEvent` 参数）：

- **`memory_replace`**：必填 `path`、`fact`，以及 `entryId` 或 `targetRawLine` 之一；可选 `detailLines`（`string[]`，传 `[]` 清空，省略保留）、`until`（`string`，传 `""` 清空，省略保留）、`kind`（`"state" | "procedural" | "event"`，基线目标已为 `event` 时仍拒绝并返回 `EVENT_PROTECTED`）、`status`（`"verified" | "hypothesis"`）、`anchors`（`string[]`，传 `[]` 清空，省略保留）、`verified`（`boolean`）、`base`（可选 `fileRevision`）、`sid`。返回 `{transaction, commit, revision, sync, entry, warnings?, conflictCandidates?}`。
- **`memory_delete`**：必填 `path`，以及 `entryId` 或 `targetRawLine` 之一；可选 `reason`、`base`、`sid`。返回 `{transaction, commit, revision, sync}`。

### 2.3 一等冷归档层（First-Class Archive Tier）与 BM25 检索强度梯度

#### 1. 领域判定函数 `vault.IsArchiveNotePath`

在 [`internal/vault/project.go`](../internal/vault/project.go)（或新文件 `internal/vault/tier.go`）定义纯函数确定性分层，与存量生产记忆库命名完全兼容：

- **冷归档层（`TierArchive`）**：满足以下任一规范化相对路径的受管 Markdown 文件：
  1. `notes/archive-*.md` 或 `notes/archive-*.markdown`（项目与专题冷归档分卷，如 `notes/archive-memctl-p1.md`）；
  2. `notes/daily-work-log-YYYY-wNN[a-z]?.md`（按周封卷的工作日志归档，如 `notes/daily-work-log-2026-w51.md`）。
- **活跃层（`TierActive`）**：`MEMORY.md` 及除 `TierArchive` 以外的所有受管 Markdown 主题文件。
- `MemoryFileDTO` 新增只读布尔或枚举字段 `tier: "active" | "archive"`（`MEMORY.md` 保持 `tier: "active"`），供 Web UI 图谱与文件列表视觉区分冷热节点。

#### 2. 四项内核行为收敛

1. **启动热注入物理隔离**：
   - `vault.IsProjectNotePath(relPath, project)` 首行短路：凡 `vault.IsArchiveNotePath(relPath)` 为真一律返回 `false`。
   - [`buildProjectMemorySectionWithAnchors`](../internal/app/session.go) 在拼装 `targetFiles` 时二次过滤 `vault.IsArchiveNotePath(rel)`，确保即便用户误在 `MEMORY.md` `## Index` 为归档文件打上 `[project: <repo>]`，冷归档也绝不倒灌进 `SessionStart` 热前缀。
2. **根索引免自动挂接**：
   - `app.AppendEntry` 与 `dream.linkAppendedFiles` 当目标路径满足 `vault.IsArchiveNotePath(relPath)` 时，自动跳过向 `MEMORY.md` `## Index` 追加链接的步骤。
3. **基于一跳入链图谱的项目归属继承（修复 `--project` 归档零召回）**：
   - 在 [`internal/app/readsvc.go`](../internal/app/readsvc.go) 的 `filterAndRankEntries` 与 [`internal/dream/local.go`](../internal/dream/local.go) 的 `bundleFiles` 中，当按 `project` 过滤文件集合时，一个冷归档文件 `archPath` 被判定归属 `project` 当且仅当满足以下任一条件：
     - **一跳入链继承（主路径）**：`scan.backlinkPaths[archPath]` 中存在任意活跃文件 `srcPath` 归属该 `project`（即 `srcPath` 命中 `IsProjectNotePath(srcPath, project)` 或 `projectFiles[srcPath]` 为真，例如 `notes/maint-hmi-configuration-tool.md` 顶部链接了 `[[notes/archive-maint-hmi-p1]]`）；
     - **词干前缀回退**：`archPath` 词干匹配 `archive-<project>` 或 `archive-<project>-p<N>`（大小写不敏感）。
   - 该机制无需在归档条目上重复书写 `project` 元数据，也无需污染 `MEMORY.md` `## Index`，直接利用内存已建好的双向链接图谱恢复 `entries --project <name>` 对历史归档的深搜可达性。
4. **`TopicBloat` 冷热差异化阈值**：
   - [`doctor.TopicBloat`](../internal/doctor/doctor.go) 按层级分档：活跃主题文件保持 `MaxTopicLines = 150`、`MaxTopicBytes = 16 * 1024`（`16 KiB`）；冷归档文件（`vault.IsArchiveNotePath(rel)`）放宽至 `MaxArchiveTopicLines = 400`、`MaxArchiveTopicBytes = 48 * 1024`（`48 KiB`），消除为躲避 `16 KiB` 告警而拆出大量碎片分卷的维护负担。

#### 3. BM25 检索强度乘数 $\gamma(e)$ 与 `--scope` 过滤 `【已锁定裁决：OD-03】`

修正 [`internal/vault/search.go`](../internal/vault/search.go) 中「冷归档旧事件与活跃状态同权竞争」的缺陷，将调研报告第 2.1 节的失用新理论（Bjork & Bjork 检索强度 $R_i$ 梯度）落为确定性评分代码：

1. **归档路径词干去噪**：`entrySearchFields` 对 `IsArchiveNotePath(entry.FilePath)` 在构造 `FilePath` 检索字段时剥离固定前缀 `"archive-"` 与分卷尾缀 `"-p<N>"`，既避免搜索 `"archive"` 时全库归档霸榜，又保持真实主题词干的长度归一化准确。
2. **四档检索强度乘数 $\gamma(e)$**：在 `RankEntries` 计算最终 `Score` 时，对基础分 `(bm25Score + phraseBonus + recency)` 乘以确定性层级权重 $\gamma(e)$：
   - 活跃层已确认状态与操作规程（`!IsArchiveNotePath` 且 `Status != "hypothesis"` 且 `Kind != "event"`）：$\gamma = 1.00$
   - 活跃层尚未归档的事件里程碑（`!IsArchiveNotePath` 且 `Kind == "event"`）：$\gamma = 0.85$
   - 活跃层未确认假设（`!IsArchiveNotePath` 且 `Status == "hypothesis"`）：$\gamma = 0.75$
   - 冷归档层条目（`IsArchiveNotePath(entry.FilePath)`）：$\gamma = 0.45$
   - 排序规则保持 `FullMatch`（`100%` 查询词项命中）优先于部分命中，同档内按调整后 `Score` 降序：当活跃层存在覆盖相同查询词的现行契约时，现行契约稳定压制冷归档历史旧值；当仅冷归档包含某历史故障专有词时，冷归档条目仍以 `FullMatch = true` 排在无关活跃条目前方正常召回。
3. **显式检索范围过滤 `scope`**：
   - `app.EntryQuery`、CLI `memctl entries --scope <all|active|archive>`、REST `GET /api/v1/entries?scope=` 与 MCP `memory_entries.scope` 新增可选枚举过滤：
     - `"all"`（默认）：检索活跃层与冷归档层并应用 $\gamma(e)$ 乘数；
     - `"active"`：仅检索 `TierActive` 条目（零归档噪声，供高频核查当前生效约束使用）；
     - `"archive"`：仅检索 `TierArchive` 条目（供历史溯源与事后复盘使用）。

### 2.4 `dream --propose` 单通道无损归档操作 `archive_entries`

在 [`internal/dream/operations.go`](../internal/dream/operations.go) 的 `DreamOperation.Op` 中新增第四种结构化动作 `"archive_entries"`，消除「先跑 Mode A 改状态、再跑 Mode B 整文件搬 `event`」的双波次割裂：

- **输入字段**：
  - `op`: `"archive_entries"`
  - `path`: 目标冷归档路径（必填，必须满足 `vault.IsArchiveNotePath(op.Path)`，否则返回 `INVALID_ARGUMENT`；父目录 `notes/` 必须已存在）
  - `targetEntryIds`: 待归档的基线条目 ID 数组（必填，非空且无重复，单次操作可包含多条，计作 `operations[]` 中的 `1` 条操作，受总提案归档条目上限 `MaxArchiveEntriesPerProposal = 200` 约束）
  - `heading`: 可选目标归档文件内的小节标题（新建归档文件缺省标题时使用 `# <archive-stem>`）
- **服务端组装与守卫语义**：
  1. 跨基线 Markdown 文件解析全部 `targetEntryIds`（允许目标为 `kind: event`、`kind: state` 或 `kind: procedural`；未满 30 天隐藏期的到期条目仍返回 `DELETION_DEFERRED`；禁止与同提案内其他操作修改同一基线行）。
  2. 将命中条目的原始顶层 `RawLine` 连同 `DetailLines` **逐字节原样**从源文件中移除，并按原相对顺序追加至 `op.Path` 对应小节末尾。由于 `(NormalizeFactText, AddedDate, kind: event)` 在同一提案的目标树中一减一增完全守恒，天然通过 `verifyEventsKept` 校验，无需放宽 `EVENT_PROTECTED`。
  3. **自动维护主热文件单向归档链接**：对每个被迁出条目的非入口源文件 `srcRel`，若 `targets[srcRel]` 正文中尚未包含解析到 `op.Path` 的 `[[...]]` 链接，服务端自动在 `srcRel` 首个一级标题下方（无一级标题则在文件顶部）插入或追加导航行 `历史归档：[[<linkTarget>]]`；同时 `linkAppendedFiles` 对 `op.Path` 跳过 `MEMORY.md` `## Index` 挂接，一步同时满足「零 `ORPHAN_FILE`」与「零根索引热泄漏」。

---

## 3. Wave 2（P1）：`SessionStart` 热注入净化与多机 Dream 提案文件级解耦

Wave 2 聚焦提升每次会话启动前缀的信噪比，并消除三机并发日常写入对后台待审整理提案的误杀，覆盖 `G-04` 与 `G-05`。

### 3.1 `SessionStart` 项目热面板净化（`internal/app/session.go`）

1. **未确认假设移出默认热预载**：
   - `buildProjectMemorySectionWithAnchors` 默认跳过 `entry.Status == vault.StatusHypothesis` 的条目，防止单次会话未复现的孤证直接进入后续所有会话的静态前缀；当当前项目存在未到期 `hypothesis` 条目时，改在末尾动态状态区（Volatile Tail，不破坏静态前缀 KV-Cache）输出单行提示：`[agent-memory] project has <N> unconfirmed hypothesis entry/entries; verify or run 'memctl dream --prepare'`。
2. **启动期完整锚点核验与失锚降级标注**：
   - 将启动期轻量探针升级为复用 `doctor` 包同源的当前项目路径 + `#Symbol` 存在性检查（仅做本机工作区 `os.OpenRoot` 文件 `Stat` 与有界符号标识符扫描，**不派生 `git log` 子进程**以严守 Hook 启动延迟预算）。
   - 已被证实路径或符号在当前工作树消失的条目，在项目面板排序中排在有效条目之后，并在注入行首插入醒目标签 `[STALE_ANCHOR: <anchor>]`，提示模型核查当前源码后再采信，不在未确认前静默物理删除。
3. **`procedural` 缩进步骤省略显式导航**：
   - 当注入的项目条目含有非空 `entry.DetailLines` 时，不在热面板盲目展开全部多行脚本挤占预算，而是在该单行末尾附加导航提示（Wave 2 初版为 ` (+<K> detail lines; read <relPath>#L<lineNumber>)`，后续随读时降噪演进精简为紧凑形式 ` (+<K> details, L<line>)`），避免模型误以为顶层摘要即全部命令。

> **后续演进补充（现行契约见 [02](./02-domain-models-and-contracts.md#12-格式保真)、[03](./03-workflows-and-dataflows.md#3-会话开始与上下文注入) 与 [04](./04-ui-and-cli-specification.md#1-cli-命令)）**：为消除机器 UUID 尾注占比过高与多工作区跨项目误注入，热注入进一步收紧为 `MaxInjectedBytes = 16 KiB`、`MaxUnrelatedIndexLines = 12` 与单项目独立上限 `MaxProjectMemoryBytes = 6 KiB` / `15` 条，注入视图经 `vault.StripInjectionMetadata` 剥离冗余元数据（磁盘原文不变）；多工作区会话自动切换为仅指针 `ACTIVE WORKSPACE MEMORY (multi-root: ...)` 模式；锚点核验升级为 `CheckEntryAnchorsFastMulti`（覆盖全部活跃工作区根及共享 `[project: ...]` 在 `projects.json` 中映射的兄弟根），隐式反引号锚点仅接受 7 至 40 位十六进制 `@<hex>` 提交哈希。

### 3.2 `ApplyDream` 文件级基线校验与根索引幂等合并（`internal/app/dreamapply.go`）

1. **解除无关文件变更的整库锁死**：
   - 当前 `ApplyDream` 将 `plan.BaseRevision`（整库摘要）传给 `a.Apply`，导致任何未触碰提案目标文件的并发 `memctl add` 都会使提案报 `PROPOSAL_STALE`。
   - 改造后：对于含文件变更的提案（`len(plan.Changes) > 0`），`ApplyDream` 不再传整库 `BaseRevision`，改为逐文件严格校验 `plan.Changes` 中每个受影响文件的 `ExpectedRevision`（已由 `PrepareApply` 从提案生成时的单文件 `change.BaseRevision` 精确绑定）。
   - **`MEMORY.md` 索引段安全合并特例**：若提案修改了 `MEMORY.md`，且当前磁盘 `MEMORY.md` 与提案 `change.BaseRevision` 的唯一差异是「其他并发 `memctl add` 在 `## Index` 小节末尾新增了与本提案无冲突的 `[[...]]` 索引行」，`ApplyDream` 在持锁事务内按 `automerge` 同源规则将新增索引行无损并入提案后的 `MEMORY.md` 再提交；若 `## Working preferences` 或同一索引行发生实质冲突，仍按 `PROPOSAL_STALE` 拒绝。
2. **提案漂移状态精细化**：
   - `DreamProposal` 保留 `headDrifted` 兼容展示，新增派生布尔字段 `targetDrifted`（仅当提案某个 `changes[].path` 的当前文件修订偏离 `change.BaseRevision` 且不可经根索引追加合并时为 `true`）；`session.go` 的待审提案提示与 Web UI「整理」视图的「应用」按钮仅在 `targetDrifted == true` 时隐藏或禁用。

### 3.3 跨项目无头整理工作区回查、冲突置顶与受控事件纠偏

1. **`dream --prepare --project <name>` 工作区自动回查**：
   - 在 [`internal/corpus`](../internal/corpus) 的本地缓存元数据（不进 Git、不进模型 `BundleSession` 输出）中保存归一化项目根路径 `projectRoot`（仅本机状态目录可见）；当在任意目录执行 `memctl dream --prepare --project <name>`（含 `scripts/dream-headless.sh --project <name>` 定时巡检）且当前 `cwd` 不属于该项目时，优先从本机最近有效会话记录解析该项目真实工作区路径并执行只读 `STALE_CODE_ANCHOR` 扫描。
2. **冲突与近似重复条目置顶召回**：
   - `relatedExistingEntriesWithStale` 将当前项目（或全库）命中 `CONTRADICTION_CANDIDATE` 与 `NEAR_DUPLICATE` 的基线条目对排在 `STALE_CODE_ANCHOR` 之后、常规会话词频 BM25 召回之前置顶放入 `relatedExistingEntries`（总上限维持 `20` 条，或按需扩至 `24` 条），确保无新会话做纯存量静态消解时无需二次读取即可直接拿到双端 `entryId`。
3. **人工必审提案通道内的误标 `event` 受控重分类**：
   - 仅在 `dream --propose` 的 `operations[]`（MCP 与 CLI 均无法绕过人工 `--apply`）中，允许 `replace_entry` 在显式提供非空 `reclassifyEventReason` 字段且目标 `kind` 设为 `"state"` 或 `"procedural"`（或合并多条同里程碑冗余 `event` 为 1 条 `event`）时，豁免提案生成期的 `EVENT_PROTECTED` 阻断；服务端自动将该操作记入 `DreamProposal.Warnings`（前缀 `[EVENT_RECLASSIFY]`）并在 `ApplyDream` 中仅放行该提案已声明并经 `patchHash` 锁定的事件变更，杜绝被迫退回终端 `--force-delete-event` 整文件盲写。

---

## 4. Wave 3（P2）：原生 `doctor` 防腐规则内聚、条件消亡锚点与隐式习惯门控

Wave 3 将外置 Python 脚本已验证的确定性门禁收归 Go 单二进制，覆盖 `G-06`。

### 4.1 原生 `doctor` 与 `propose` 结构卫生诊断补齐

在 [`internal/doctor`](../internal/doctor) 新增三项 `warning` 级稳定诊断码，并在 `propose` 中拦截提案**新引入**的同类违规（基线既有历史违规不阻塞无关提案）：

1. **`COLD_ARCHIVE_HOT_LEAK`**：`MEMORY.md` 的 `## Index` 直接链接了 `vault.IsArchiveNotePath` 归档文件，或非空文件名匹配 `notes/<known-project>-*archive*.md` / `notes/<known-project>-*history*.md` 热前缀陷阱。
2. **`BARE_INDEX_LINK`**：`MEMORY.md` 的 `## Index` 导航 bullet 缺少 `— <简述>`（或 `- <简述>`）摘要说明，削弱一跳 `relatedFiles.summary` 路由提示能力。
3. **`ENTRY_LINE_BLOAT`**：受管 Markdown 业务条目的顶层单行 `len(FactText) > 600`（`kind: event` 或未拆入 `DetailLines` 的超长行）。
4. **跨文件 `CONTRADICTION_CANDIDATE` 扩展**：`ContradictionCandidates` 在保持同文件扫描的基础上，额外执行**「`MEMORY.md` 非索引全局偏好 vs 各活跃 `notes/*.md`」**以及**「同一 `[project: <repo>]` 绑定的多个活跃主题文件之间」**的跨文件高 IDF 标识符极性/数值冲突检测（排除 `TierArchive` 冷归档文件，避免已归档旧事件与现行热文件反复报假阳性冲突）。

### 4.2 条件触发型前瞻记忆（反转存在性锚点）

不引入新的元数据键，直接扩展 `anchors` 语法支持前缀 `!`（如 `anchors: !internal/compat/legacy_shim.go` 或 `anchors: !internal/cli/dream.go#runRemoteWorker`）：

- 语义：该临时约束或前瞻待办仅在目标路径或符号**仍然存在**期间有效。
- 检测：在 `doctor --workspace` 与 `dream --prepare` 中，当普通锚点缺失时报 `STALE_CODE_ANCHOR`；当带 `!` 前缀的条件锚点目标文件或符号**已从当前工作树消失**时，输出 `RESOLVED_CONDITION_ANCHOR`（`warning`）并置顶召回至 `relatedExistingEntries`，提示将该已完结的临时垫片记忆删除。

### 4.3 隐式习惯多会话晋升校验与热驻留遥测诊断

1. **假设转正来源频次校验**：在 `operations.go` 中，当基线条目为 `status: hypothesis` 且 `replace_entry` 将其升级为 `status: verified` 时，要求合并后的累计 `source` 标签跨越至少 `2` 个不同的 `sessionId`（针对 `MEMORY.md` 或 `notes/personal-*.md` 生活偏好文件要求跨越至少 `2` 个不同日期或显式声明 `userExplicitDirective: true`），否则返回 `INVALID_ARGUMENT`，在结构上防止单次偶发观测被直接转正。
2. **遥测驱动的热驻留密度提示**：`memctl doctor --telemetry` 结合最近 30 天本地检索与读取事件，补充输出两项只读聚合摘要：`hotFilesZeroSearchHits`（挂在 `MEMORY.md` 前 20 席但长期零检索、零读取关联的低频主题）与 `highReadUnindexedOrUntaggedFiles`（高频经 `entries` + `read` 访问但根索引缺 `[project:]` 标签或简述的文件）。

---

## 5. 分波次实施路线、契约同步与验收矩阵

### 5.1 三波次交付边界与依赖

| 波次 | 前置依赖 | 涉及核心源码包 | 单轮可验收交付物 |
| --- | --- | --- | --- |
| **Wave 1a（P0 原语层）** | 本文档审阅确认 | `internal/app`、`internal/cli`、`internal/mcp`、`internal/syncer`、`internal/assets` | `add --detail` / `memory_append.detailLines`、行长分级守卫、写时同文件 `conflictCandidates`、`automerge` 块级重放、`memctl replace` / `memctl rm` 与 `memory_replace` / `memory_delete`、中英/JSON 帮助及 `INSTRUCTIONS.md` 更新 |
| **Wave 1b（P0 归档与检索层）** | Wave 1a | `internal/vault`、`internal/app`、`internal/doctor`、`internal/dream`、`internal/cli`、`internal/mcp`、`web/` | `vault.IsArchiveNotePath`、启动热隔离、根索引免挂接、一跳入链 `--project` 归属继承、BM25 四档检索强度乘数 $\gamma(e)$ 与 `--scope`、归档分卷 `48 KiB` 阈值、`operations[]` 新增 `archive_entries` 及 `search_eval_test.go` 回归验证 |
| **Wave 2（P1 注入与提案解耦层）** | Wave 1b | `internal/app`、`internal/corpus`、`internal/dream`、`internal/server`、`web/` | `SessionStart` 排除 `hypothesis` / 失锚 `[STALE_ANCHOR]` 降级 / `DetailLines` 行数导航、`ApplyDream` 文件级基线与根索引幂等合并（`targetDrifted`）、`--project` 工作区路径回查、冲突对置顶召回与提案内 `reclassifyEventReason` |
| **Wave 3（P2 防腐内聚层）** | Wave 2 | `internal/doctor`、`internal/dream`、`internal/state`、`skills/` | `COLD_ARCHIVE_HOT_LEAK` / `BARE_INDEX_LINK` / `ENTRY_LINE_BLOAT`、跨文件矛盾检测（排除归档层）、`!anchor` 条件消亡探针、假设转正多会话门控、遥测冷热密度摘要及配套双 Skill 精简同步 |

### 5.2 权威契约同步清单

每个波次实施同提交内，必须同步更新以下规范图节点与技能资产（不得留待事后补文档）：

- `docs/02-domain-models-and-contracts.md`：更新 `MemoryFile.tier`、`AppendEntryResult`、`ReplaceEntry` / `RemoveEntry`、`EntryQuery.Scope`、`DreamProposal.targetDrifted`、新增诊断码与 `LIMIT_EXCEEDED` 行长边界。
- `docs/03-workflows-and-dataflows.md`：更新条目级锁内写事务、`automerge` 缩进块合并流程、`archive_entries` 组装与 `ApplyDream` 文件级基线合并流程。
- `docs/04-ui-and-cli-specification.md` 与 `internal/cli/help_data.go`：新增 `replace`、`rm` 命令页，更新 `add`、`entries`、`dream`、`doctor` 参数契约并通过 `R06` 帮助一致性测试。
- `docs/09-mcp-memory-tools.md` 与 `internal/mcp/tools.go`：更新 8 工具清单、`M02` / `M15` 注解测试（确认新增两写工具不带 `readOnlyHint`）。
- `docs/10-memory-lifecycle.md` 与 `docs/12-session-corpus-dreaming.md`：补充一等冷归档层规则、`archive_entries`、`!anchor` 条件前瞻记忆与受控事件重分类契约。
- `skills/memctl/SKILL.md` 与 `skills/memctl-curation/SKILL.md`：日常更新状态优先路由至 `replace`/`rm`（`memory_replace`/`memory_delete`），单项目归档瘦身从「Mode A + Mode B 双波次」收敛为单次 `operations[]`（含 `archive_entries`）提案。

### 5.3 新增与扩展验收场景矩阵

| 验收 ID | 覆盖波次 | 测试场景与故障注入 | 可验证通过标准 |
| --- | :---: | --- | --- |
| `W08` | `Wave 1a` | 调用 `add --detail` 创建多行步骤条目，多机并发 `add --detail` 触发 `rebase` 自动合并；写入 `> 600 B` 与 `> 1,200 B`（及 `kind: event > 600 B`）条目；追加与同文件既有条目端口或极性冲突的新条目 | 子块按 2 空格缩进写入文件且 `automerge` 无冲突合并两个条目块；`601–1,200 B` 常规条目成功并返回 `warnings`，超硬上限返回 `LIMIT_EXCEEDED`；同文件冲突在 `conflictCandidates` 中准确返回旧条目 `entryId` 与原因 |
| `W09` | `Wave 1a` | 调用 CLI `replace`/`rm` 与 MCP `memory_replace`/`memory_delete` 按 `entryId` 或 `targetRawLine` 原位更新状态、增删 `detailLines`、盖章 `verified`、删除待办；并发修改同文件不同条目 vs 同一条目；尝试触碰 `kind: event` 或未满 30 天隐藏期的到期条目 | 原位更新保留原 `added` 并去重追加新 `source`；同文件不同条目并发锁内串行均成功，同一条目二次修改返回 `NOT_FOUND` 不误覆写；`event` 与隐藏期内条目分别返回 `EVENT_PROTECTED`（仅 CLI `rm --force-delete-event` 可强制移除）与 `DELETION_DEFERRED` |
| `F05` | `Wave 1b` | 构造含活跃主题 `notes/svc.md`（根索引标 `[project: my-svc]` 并单向链接 `[[notes/archive-svc-p1]]`）与冷归档 `notes/archive-svc-p1.md`（`30 KiB` 历史 `event`）的仓库，分别执行 `start`、`add notes/archive-svc-p1.md`、`doctor`、`entries --q`（`scope=all\|active\|archive`）与 `entries --project my-svc --q` | `start` 热面板 `0` 条归档泄漏；`add` 归档文件不改写 `MEMORY.md` `## Index`；`30 KiB` 归档不报 `TOPIC_BLOAT`（超 `48 KiB` 才报）；同词命中时活跃 `state` 评分稳定高于归档 `event`（`search_eval_test.go` `MRR@5` 不退化且冲突压制率提升）；`--project my-svc` 经一跳入链成功检索到 `notes/archive-svc-p1.md` |
| `D09` | `Wave 1b` | 在单次 `dream --propose` 的 `operations[]` 中混合提交 `append_entry`、`replace_entry`、`delete_entry` 与 `archive_entries`（含 `20` 条 `kind: event` 迁往新建的 `notes/archive-app-p1.md`）并执行 `--apply` | 单提案生成 `status: "ready"`：源热文件自动补齐 `历史归档：[[notes/archive-app-p1]]`，`MEMORY.md` `## Index` 未混入归档链接，`EventRemovals` 校验通过，一次 `--apply` 原子完成浓缩与分卷且 `doctor` `0` 告警 |
| `M16` | `Wave 1a/1b` | MCP `tools/list` 枚举、`memory_append`（含 `detailLines` 与 `conflictCandidates`）、`memory_replace`、`memory_delete`、`memory_entries`（含 `scope`）及 `memory_dream_propose`（含 `archive_entries`）端到端调用 | `tools/list` 精确暴露 8 个工具且仅 `memory_read`/`memory_entries` 带 `readOnlyHint: true`；`memory_delete` 传未知 `forceDeleteEvent` 字段被 `additionalProperties: false` 拒绝 |
| `H16` | `Wave 2` | 项目含未到期 `status: hypothesis`、函数符号已删除的 `anchors: pkg/a.go#RemovedFn` 条目及带 `3` 行 `DetailLines` 的 `procedural` 条目时运行 `memctl start` | `hypothesis` 不出现在项目面板正文而在尾部输出单行计数；失锚条目排至面板尾部并带 `[STALE_ANCHOR: pkg/a.go#RemovedFn]` 前缀；`procedural` 行尾带 `(+3 detail lines; read ...)` 提示；跨会话静态前缀字节保持稳定 |
| `D10` | `Wave 2` | 生成针对 `notes/proj-a.md` 的待审提案后，另一会话执行 `memctl add notes/proj-b.md --project proj-b`（同时更新了 `MEMORY.md` `## Index`），随后对 `proj-a` 提案执行 `dream --apply` | `dream --list` 显示 `headDrifted: true`、`targetDrifted: false`；`dream --apply` 成功合入 `notes/proj-a.md` 变更并无损保留 `MEMORY.md` 新增的 `proj-b` 索引行，不报 `PROPOSAL_STALE` |
| `R07` | `Wave 3` | 仓库含根索引指向 `notes/archive-*`、无摘要裸索引链接、`750 B` 超长单行、`MEMORY.md` 与 `notes/app.md` 端口冲突、以及工作区已删除 `!internal/old.go` 的条件锚点时运行 `doctor --workspace` | 准确输出 `COLD_ARCHIVE_HOT_LEAK`、`BARE_INDEX_LINK`、`ENTRY_LINE_BLOAT`、跨文件 `CONTRADICTION_CANDIDATE` 与 `RESOLVED_CONDITION_ANCHOR`（且冷归档与活跃文件间的历史差异不误报跨文件冲突） |

### 5.4 已锁定设计裁决（`OD-01` 至 `OD-03`）`【已锁定裁决】`

以下三项边界已于 `2026-12-24` 确认定稿，实施阶段不再留作开放分叉：

| 裁决编号 | 议题 | 已锁定契约 | 工程依据 |
| --- | --- | --- | --- |
| `OD-01` | 顶层单行 `fact` 写时硬上限 | `kind: event` 硬上限 `MaxEventFactBytes = 600`；`state`、`procedural` 及缺省 `kind` 执行 `> 600 B` 软警告 + **`MaxFactBytes = 1200` 硬拒绝（`LIMIT_EXCEEDED`）**；读取与解析层对历史存量超长行保持 `100%` 无损 | 在不破坏任何存量记忆读取与局部编辑的前提下，从写入口结构性终结单行 `2,700 B` 长文滥用，迫使多步命令进入 `detailLines`（额外 `2,048 B`） |
| `OD-02` | MCP 条目级写工具粒度 | 采用语义分立的 **`memory_replace` + `memory_delete`**（`tools/list` 共 8 个工具，与 CLI `replace` / `rm` 对称），不合并为带条件分支的 `memory_patch` | 各工具必填字段固定、无条件依赖（`delete` 无需传空 `fact`），模型工具调用准确率更高，且严禁在 MCP 侧暴露 `forceDeleteEvent` |
| `OD-03` | BM25 冷归档检索强度乘数 | 初始层级乘数定为活跃已确认 `1.00`、活跃未归档事件 `0.85`、未确认假设 `0.75`、**冷归档层 `0.45`**；Wave 1b 以 `internal/vault/search_eval_test.go` 的 `MRR@5` 不退化且新旧冲突硬负例 Top-1 准确率提升为准入门槛，在 `[0.35, 0.55]` 区间内按评测基准固化最终常量 | 用离线确定性检索评测门禁约束排序系数，兼顾「现行契约稳定压制历史旧值」与「仅归档含有的历史故障仍可经 `FullMatch` 准确召回」 |
