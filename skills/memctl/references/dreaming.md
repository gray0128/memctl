# Dreaming 跨会话提炼与对照纠错细则

本文是 [SKILL.md](../SKILL.md) 第 6 节的按需参考，覆盖本地单轨两阶段 Dreaming 的提炼与纠错规则、结构化提案提交格式、准备包隐私边界、失败处置错误码，以及未消费语料缓存清理。命令参数与退出码以 `memctl help dream` 为准。

## 1. 提炼与纠错规则

只提炼三类高价值新信号，并对照会话轨迹与工作区代码锚点核验既有条目：

- **显式纠正与持久偏好**：用户纠正假设、命名、工具选择或输出风格（例如「发布只推标签，不要在本地运行 `make release`」）。
- **多轮排障结论**：经过排查才定位的非显然事实、模块映射或环境约束。
- **架构决策与有时效约束**：选型理由、迁移结论，或带明确截止日期的临时约束（按所引用会话的 `date` 换算 `until`；正文禁止写裸相对时间词）。
- **对照 `toolOutcomes` 与代码锚点核验旧条目、合并重复项及复核 `status: hypothesis`**：逐条检查 `relatedExistingEntries`（未到期的 `status: hypothesis`、命中 `STALE_CODE_ANCHOR` / `RESOLVED_CONDITION_ANCHOR` 的条目与 `CONTRADICTION_CANDIDATE` 冲突对会优先置顶，同时 `findings` 会报告超过 21 天未验证的 `STALE_HYPOTHESIS`）。若真实命令输出或当前工作区代码证明某条旧记录有误或锚点失效，使用 `replace_entry` 就地修正（仍有效但代码已变动时传入 `"verified": true` 与更新后的 `anchors`），或使用 `delete_entry` 整块删除（`!anchor` 目标消失触发 `RESOLVED_CONDITION_ANCHOR` 时同理清理已完结的临时约束；`kind: event` 禁止删改，仅冷归档移卷或填写 `reclassifyEventReason` 重分类误标项除外）。若跨文件存在多条冗余状态条目可静态整合，使用 `replace_entry` 传入 `targetEntryIds` 数组将多个基线条目合并为一条（单条防腐修正、核验续期与 `targetEntryIds` 多条目静态归并，只要目标基线条目自带 `source` 元数据，均允许省略 `sessionIndices`）。若 `status: hypothesis` 得到证实，使用 `replace_entry` 传入 `"status": "verified"` 升级（默认须跨至少 2 个不同会话，`MEMORY.md` 与 `notes/personal-*.md` 还须跨至少 2 个不同日期；仅当用户在会话中下达了明确全局指令时可传入 `"userExplicitDirective": true` 单会话直接转正），证伪则删除。

跨会话频次门控：用户明说的全局规则、显式纠正、已验证的根因，可以从单个会话提炼或修正（`sessionIndices` 长度 $\ge 1$）；只是从交互中观察到的隐式倾向，必须在至少 2 个不同会话中重复出现才可提炼，`sessionIndices` 必须指向不同 `sessionId`。以下内容不提炼：单次任务的待办状态、`git log` 或代码搜索可直接得出的事实、临时报错日志、与现有条目语义重复的内容。

## 2. 提交格式（优先使用 `operations[]`）

`dream --propose` 提供两个**互斥**的文件编辑通道（`operations[]` 不可与 `files[]` / `newMemories[]` 同传），以及可组合或单独使用的 `reviewedSessionIndices`：

1. **首选：结构化动作列表 `operations[]`（最多 30 条，服务端自动拼装 `[source; added]` 并补齐活跃主题索引）**：
   - `append_entry`：必填 `path`、`fact`、`sessionIndices`，可选 `heading`、`detailLines`（2 空格缩进子行字符串数组，上限 20 行 / `2 KiB`）、`until`（`YYYY-MM-DD`，不早于引用会话日期）、`kind`（`state|event|procedural`）、`status`（`verified|hypothesis`）、`anchors`（工作区相对代码锚点数组 `[!]<relPath>[#<symbol>][@<commit>]`）、`indexSummary`（不含 `[` 的单行纯文本）。服务端将拼装好的条目追加到目标小节末尾（文件不存在时自动新建，父目录必须已存在），并在 `path != "MEMORY.md"`、非冷归档路径且根索引未链接该文件时，自动在 `MEMORY.md` 的 `## Index` 末尾幂等补齐 `- [[<target>]] — <indexSummary>`。
   - `replace_entry`：必填 `path`、`fact`，以及 `targetEntryId`、`targetEntryIds`（合并单文件或跨文件多个基线条目 ID 的数组，不可与 `targetEntryId` 或 `targetRawLine` 同传）或 `targetRawLine` 之一；可选 `sessionIndices`（省略时继承所命中基线条目的 `source` 并集与最新 `added` 日期）、`heading` 与 `indexSummary`（仅在 `targetEntryIds` 跨文件归并且 `path` 内无原目标条目、需追加至 `path` 时生效）、`detailLines`、`until`、`kind`、`status`、`anchors`、`verified`（设为 `true` 时保留基线 `added` 并写入 `verified: YYYY-MM-DD`）、`reclassifyEventReason`（单行非空说明，仅用于将历史误标为 `kind: event` 的非事件条目重分类为 `state` 或 `procedural`，提案将附带 `[EVENT_RECLASSIFY]` 警告供人工必审）、`userExplicitDirective`（布尔值，仅在用户下达明确规则时豁免 `hypothesis -> verified` 的多会话与多日期门控）。其中 `detailLines` 与 `anchors` 均为三态：**省略或 `null` 保留主目标原值，传空数组 `[]` 显式清空，传非空数组整体替换**；省略 `kind` 或 `status` 时沿用主目标原值。
   - `delete_entry`：必填 `path` 以及 `targetEntryId` 或 `targetRawLine` 之一（不支持 `targetEntryIds`），可选 `reason` 与 `sessionIndices`（提供 `sessionIndices` 时在 `apply` 后将对应会话标为已消费）。服务端连带 `DetailLines` 子块整块删除。
   - `archive_entries`：必填 `path`（必须为合法冷归档路径 `notes/archive-<slug>[-p<N>].md` 或 `notes/daily-work-log-YYYY-wNN.md`）与 `targetEntryIds`（基线条目 ID 非空数组，单次提案累计移动上限 `200` 条），可选 `heading`。服务端将命中的 `event`、`state` 或 `procedural` 条目连同 `DetailLines` 逐字节无损移入目标冷归档卷，自动跳过 `MEMORY.md` `## Index` 挂接，并在尚未链接该归档卷的活跃非 `MEMORY.md` 源文件顶部自动补齐 `历史归档：[[<target>]]`。
   - 每条 `fact` 必须为单行非空文本，不带前导 `- `，**不得**手写 `[source: ...]`、`[added: ...]`、到期占位符或未锚定相对时间词，也不得包含未脱敏凭据或可疑指令（命中时直接返回 `INVALID_ARGUMENT`，不会静默替调用方删改）。

   ```json
   {
     "bundleId": "pb-...",
     "baseHead": "...",
     "baseRevision": "sha256:...",
     "operations": [
       {
         "op": "append_entry",
         "path": "notes/topic.md",
         "heading": "## Decisions",
         "fact": "新提炼的跨会话事实：结论 + 验证依据 + 常见陷阱",
         "kind": "event",
         "status": "verified",
         "anchors": ["internal/dream/local.go#PrepareLocal"],
         "indexSummary": "主题简述",
         "sessionIndices": [0]
       },
       {
         "op": "replace_entry",
         "path": "notes/topic.md",
         "targetEntryId": "sha256:...",
         "fact": "对照会话轨迹与 toolOutcomes 验证确认后的准确事实",
         "status": "verified",
         "verified": true,
         "sessionIndices": [0]
       },
       {
         "op": "archive_entries",
         "path": "notes/archive-topic-p1.md",
         "heading": "## 历史里程碑",
         "targetEntryIds": ["sha256:old_event_1...", "sha256:old_event_2..."]
       }
     ],
     "reviewedSessionIndices": [1, 2]
   }
   ```

2. **会话审阅消费字段：`reviewedSessionIndices`**：
   - 混合批次中，可在提交 `operations[]`（或 `files[]` + `newMemories[]`）的同时通过 `reviewedSessionIndices` 列出同批已审阅但无新事实可提炼的其余会话下标，在一次 `apply` 中一并标为已消费，避免空会话占用后续 `prepare` 窗口；当整批会话经核验均无新事实且无需修改旧条目时，只传 `bundleId`、`baseHead`、`baseRevision` 与 `reviewedSessionIndices: [0, ...]`，生成无文件修改的纯审阅 `ready` 提案。
3. **备用：整文件 `files[]` + `newMemories[]`（仅用于全文件章节重排或 `MEMORY.md` 索引批量修复）**：
   - 单主题拆分冷归档优先使用 `operations[]` 的 `archive_entries`；仅当需要重排整份文件章节结构，或批量修复 `MEMORY.md` `## Index` 的 `COLD_ARCHIVE_HOT_LEAK` / `BARE_INDEX_LINK` / `[project: <repo>]` 标签时，先用 `--include-all-files` 获取完整内容再传 `files[]` 与 `newMemories[]`：必须在 `files[]` 的对应 `targetPath` 中**逐字写入 `memctl` 会拼出的条目行** `- <fact> [source: <sourceTag>; added: <date>]`（`sourceTag` 照抄 `prepare` 返回的 `sessions[].sourceTag`，`added` 取所引用会话中最新 `date`），并在新建活跃主题文件时同时更新 `MEMORY.md` 索引。

无论使用哪种通道，目标文件所在的父目录必须已经存在于基线中（缺失返回 `NOT_FOUND`）；提案增量守卫会直接拒绝新引入的 `COLD_ARCHIVE_HOT_LEAK` 与显式 `BARE_INDEX_LINK`；不得替换、删除或归档未满 30 天隐藏期的 `until` 到期条目（`DELETION_DEFERRED`）；不得删除或篡改 `kind: event` 历史事件条目（`EVENT_PROTECTED`，通过 `archive_entries` / `files[]` 跨文件原样迁移或填写 `reclassifyEventReason` 受控重分类误标项除外）；也不得触碰 `.git`、`.github` 等受保护路径。`MEMORY.md` 超过 100 行不会阻断提案生成，提案 `warnings` 会给出提示。

## 3. 准备包与隐私

`prepare` 返回的 `sessions[].turns`（含 `toolOutcomes`）是脱敏后的会话摘要；`redactionNotice` 提示正则脱敏仍可能漏掉敏感文本。这些内容会进入当前会话的模型上下文——这是本方案接受的传输边界，用户发起整理即视为接受。`remainingUnconsumed` 大于 0 表示还有下一批，本次提案应用后可以继续发起下一轮。

`prepare` 成功但没有任何未消费会话时，`sessions` 为空、`remainingUnconsumed` 为 0。此时如实告知用户本机没有可提炼的新会话，不得编造会话来源，也不得用手工写入伪装成整理结果。

## 4. 失败处置

| 错误码 | 处置 |
| --- | --- |
| `INVALID_ARGUMENT` | 按消息修正混用通道、越界下标、`fact` 格式、非法 `kind`/`status`、歧义 `targetRawLine`、`until` 或补齐 `files[]` 中缺失的条目行，重试一次 |
| `DELETION_DEFERRED` | 目标条目仍处到期后 30 天隐藏期内，撤回对该条目的 `replace_entry`/`delete_entry`/`archive_entries` 或恢复原行 |
| `EVENT_PROTECTED` | 目标条目带 `kind: event`：冷归档移卷改用 `archive_entries`，确属历史误标事件需重分类为 `state`/`procedural` 时在 `replace_entry` 填写 `reclassifyEventReason`，否则撤回删改或在 `files[]` 中恢复原事件条目 |
| `UNSUPPORTED` | 消息列出提案新增的断链或不可达文件，补齐 `MEMORY.md` 索引或修复链接后重试 |
| `NOT_FOUND` | 目标文件的父目录不在基线中，或 `targetEntryId`/`targetRawLine` 在基线文件中未找到，核对后重试 |
| `LIMIT_EXCEEDED` | 单次提案 `operations[]` 或 `newMemories[]` 超过 30 条（或 `archive_entries` 累计超过 200 条），拆批提交 |
| `REVISION_MISMATCH` | `--prepare` 之后主库 `HEAD` 或基线修订已变动，重新运行 `--prepare` 并基于新快照重新生成提案 |
| `PROPOSAL_STALE` | （仅用户执行 `--apply` 时出现）提案涉及的目标文件发生不可自动合并的变更（`targetDrifted: true`；仅其他无关文件提交或 `MEMORY.md` `## Index` 并发追加链接不会触发此错误），重新运行 `--prepare` 并重新生成提案 |
| `BUSY` | 等待数秒重试一次；仍忙则报告，不删除锁文件 |

提案应用后 `consumedBy` 才写回；提案被丢弃或变为 `stale` 时，这些会话仍会在下一轮 `prepare` 中出现。

## 5. 未消费语料缓存清理（`--prune`）

本地未消费会话积压过多（如大量已写过记忆、无项目归属或单回合低信号会话）时，可在终端运行确定性清理命令，不必逐批经模型消费：

```bash
# 先以 --dry-run 预览命中数量与摘要 ID（不删除文件）
memctl dream --prune --wrote-memory --low-signal --older-than 7d --dry-run --json

# 确认范围后执行实际清理（至少需指定一个筛选条件）
memctl dream --prune --wrote-memory --low-signal --older-than 7d
```

- 支持的筛选选项：`--older-than <dur>`（时间下限，与类别条件取交集）、`--wrote-memory`（会话内已写过记忆）、`--empty-project`（无项目归属）、`--low-signal`（单回合、无工具调用、无 `toolOutcomes` 且未写记忆）、`--all`（全部未消费摘要），以及 `--dry-run` 与 `--json`。
- 边界：`--prune` 仅作用于 `$STATE/repos/<repoId>/cache/corpus/` 中尚未消费的会话摘要，保留已消费审计记录，不修改主记忆仓库，且未提供任何筛选条件时拒绝执行。
