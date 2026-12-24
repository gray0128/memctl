# `memctl v0.20.0` 三通道整理协议、冷归档契约与门禁台账格式

本文档给出 `Mode A`（`operations[]`）、`Mode B`（`files[]`）与 `Mode C`（四层沙箱门禁 + 串行 `memctl write`）的精确输入结构与内核守卫边界。

---

## 1. 为什么必须区分 Mode A 与 Mode B（源码级机制）

`memctl v0.20.0` 的 `dream --propose` 提供两个互斥通道（不可在同一提案中同时传 `operations[]` 与 `files[]`）：

1. **`operations[]` 通道（Mode A）**：
   - **优势**：支持 `replace_entry` 在**无 `sessionIndices`** 时对单条（`targetEntryId`）或多条跨文件基线条目（`targetEntryIds`）执行静态浓缩改写，服务端自动合并被归并条目的 `source` 并集与最新 `added` 日期，自动拼装 `verified: YYYY-MM-DD`、`anchors` 与 2 空格缩进 `detailLines`。
   - **两条内核硬约束**：
     - 对任何带 `kind: event` 的基线条目调用 `replace_entry` 或 `delete_entry` 直接返回 `EVENT_PROTECTED`；
     - `linkAppendedFiles` 会将任何新追加且未出现在 `MEMORY.md` 中的文件路径自动追加进 `MEMORY.md` `## Index`——若用它创建 `notes/archive-*`，会直接导致冷归档暴露在根索引热区（`COLD_ARCHIVE_HOT_LEAK`）。
2. **`files[]` 通道（Mode B，配合 `dream --prepare --include-all-files`）**：
   - **优势**：`verifyEventsKept` 跨提案内的**全部文件**对比 `EventRemovals(before, after)`——把历史 `kind: event` 从 `notes/<repo>.md` 原样剪切到新建的 `notes/archive-<repo>-p1.md`（保持归一化 `factText`、`added` 与 `kind: event` 不变）在同提案内一减一增，净丢失为 `0`，**无需 `--force-delete-event` 即可安全生成待审冷归档提案**；同时允许自由编辑 `MEMORY.md` `## Index` 的 `[[...]]` 导航行（补摘要、补 `[project: <repo>]`、删掉误挂的 `[[notes/archive-...]]` 裸链接），只需在主热文件保留 `历史归档：[[notes/archive-<repo>-p1]]` 即可满足传递可达性（零 `ORPHAN_FILE`）。
   - **一条内核硬约束**：`isBaselineDeduplicatedEntry` 要求 `files[]` 中所有未在 `newMemories[]` 申报（即无新会话 `sessionIndices` 支撑）的业务条目，其归一化 `factText` 必须已存在于整理前基线中。因此 `files[]` 不能在无新会话时改写存量条目的文字措辞。

**双波次黄金组合**：当某个臃肿项目同时需要「浓缩合并现行 `state`/`procedural` 文字」和「将大批历史 `kind: event` 拆入冷归档」时：
- **第一波（Mode A）**：用 `operations[]` 完成所有 `state`/`procedural` 的浓缩改写、矛盾消解、锚点刷新与废弃项清理，交用户 `--apply`；
- **第二波（Mode B）**：在新基线上运行 `dream --prepare --include-all-files`，用 `files[]` 原样搬移历史 `kind: event` 到 `notes/archive-<slug>-p1.md` 并修正 `MEMORY.md` `## Index` 导航行，交用户 `--apply`。全程零直写主库、零强制破守卫。

---

## 2. Mode A（`operations[]`）标准提案模板

涵盖：① 从新会话提炼新知（`append_entry`）；② 无新会话跨多条旧状态静态浓缩 + 附带 `detailLines` 与 `anchors`（`replace_entry` + `targetEntryIds`）；③ 间隔核验续期（`verified: true`）；④ 清理已被代码测试接管的旧规（`delete_entry`）；⑤ 标记无产出会话已审阅（`reviewedSessionIndices`）。

```json
{
  "bundleId": "pb-0123456789abcdef",
  "baseHead": "<prepare 返回的 baseHead>",
  "baseRevision": "<prepare 返回的 baseRevision>",
  "operations": [
    {
      "op": "append_entry",
      "path": "notes/my-service.md",
      "heading": "## Decisions",
      "fact": "新提炼的高价值跨会话约束：明确规则 + 实测依据（命令/输出/代码位置）+ 常见陷阱",
      "kind": "state",
      "status": "verified",
      "anchors": ["internal/server/auth.go#VerifyToken"],
      "indexSummary": "my-service 鉴权契约与运行边界",
      "sessionIndices": [0]
    },
    {
      "op": "replace_entry",
      "path": "notes/my-service.md",
      "targetEntryIds": ["sha256:old_entry_1...", "sha256:old_entry_2..."],
      "fact": "合并浓缩后的唯一现行状态或排障结论（保留全部有效机器字面量与否定极性，<= 450 B）",
      "detailLines": [
        "1. `my-service check --strict` 验证配置完整性",
        "2. 确认退出码为 `0` 后再重启 worker"
      ],
      "kind": "procedural",
      "status": "verified",
      "anchors": ["cmd/my-service/main.go"]
    },
    {
      "op": "replace_entry",
      "path": "notes/infra-gateway.md",
      "targetEntryId": "sha256:long_lived_entry...",
      "fact": "<保持原有效事实正文或同步微调锚点>",
      "verified": true
    },
    {
      "op": "delete_entry",
      "path": "notes/my-service.md",
      "targetEntryId": "sha256:obsolete_rule...",
      "reason": "Rule encoded into internal/server/auth_lint_test.go in v1.4.0"
    }
  ],
  "reviewedSessionIndices": [1, 2, 3]
}
```

校验要点：
- `fact` 单行非空，**禁止**手写前导 `- `、尾部 `[source: ...]` / `[added: ...]` 或未锚定相对时间词（如「昨天」「近期」「上周」）。
- `detailLines` 中无需手写前导空格（服务端自动规范化为 2 空格缩进），上限 `20` 行 / `2 KiB`；传 `[]` 显式清空原条目子行，省略或 `null` 保留原条目子行。

---

## 3. Mode B（`files[]`）冷归档分卷与根索引修复模板

先执行 `memctl dream --prepare --include-all-files --json` 获取涉及文件的完整 `content` 原文，再仅在 `files[]` 中提交发生变更或新建的文件（未列出的文件自动继承基线）：

```json
{
  "bundleId": "pb-fedcba9876543210",
  "baseHead": "<prepare 返回的 baseHead>",
  "baseRevision": "<prepare 返回的 baseRevision>",
  "files": [
    {
      "path": "MEMORY.md",
      "action": "update",
      "content": "# Memory\n\n## Index\n\n- [[notes/my-service]] — my-service 现行架构、鉴权契约与排障边界 [project: my-service]\n\n## Working preferences\n..."
    },
    {
      "path": "notes/my-service.md",
      "action": "update",
      "content": "# my-service\n\n历史归档：[[notes/archive-my-service-p1]]\n\n## Current contracts\n\n- <原封保留主热文件中的现行 kind: state 与 kind: procedural 原文行>\n"
    },
    {
      "path": "notes/archive-my-service-p1.md",
      "action": "create",
      "content": "# my-service 历史里程碑归档（p1）\n\n- <从 notes/my-service.md 原封不动剪切过来的 kind: event 原文行，含原始 [source: ...; added: ...; kind: event]>\n"
    }
  ],
  "newMemories": []
}
```

校验要点：
- `notes/archive-my-service-p1.md` 父目录 `notes/` 必须已存在于基线中，单文件总大小 `<= 14.2 KiB`。
- `MEMORY.md` 的 `## Index` 中**不得**出现 `[[notes/archive-...]]` 或 `[[notes/daily-work-log-YYYY-w...]]`；所有主项目索引行均须包含 `— <简述>`，且当笔记文件名词干与代码仓库目录名不一致时必须显式带 `[project: <repo-dir-name>]`。

---

## 4. Mode C（四层沙箱门禁）草案包与台账 Schema

当用户显式授权批量 `memctl write` 大修时，`scripts/audit_curation_gates.py` 要求两份 JSON 文件（存放于 `/tmp/memctl-curation/`，不污染代码或记忆工作树）：

### 4.1 `curation_map.json`（100% 基线条目去向台账）

`touched_files` 内的每一条非索引基线条目（按 `before_entries.json` 中的 `id` 索引）必须登记 `kept`、`archived`、`condensed` 或 `purged` 四种动作之一，漏记任一条立即触发 `UNACCOUNTED_BASELINE_ENTRY` 阻断：

```json
{
  "touched_files": ["MEMORY.md", "notes/my-service.md"],
  "created_archives": ["notes/archive-my-service-p1.md"],
  "allow_untouched_bloat": true,
  "allow_untouched_warnings": true,
  "approved_event_purge_ids": [],
  "allowed_session_sources": [],
  "entries": {
    "sha256:entry_kept_1": {
      "action": "kept"
    },
    "sha256:entry_event_1": {
      "action": "archived",
      "target_file": "notes/archive-my-service-p1.md"
    },
    "sha256:entry_state_old_1": {
      "action": "condensed",
      "target_file": "notes/my-service.md",
      "target_fact_prefix": "合并浓缩后的新条目开头前 12~25 个字符",
      "retired_literals": {
        "--legacy-runner": "Removed in Wave 1 commit e67e14b (verified absent via rg)"
      }
    },
    "sha256:entry_state_old_2": {
      "action": "condensed",
      "target_file": "notes/my-service.md",
      "target_fact_prefix": "合并浓缩后的新条目开头前 12~25 个字符"
    },
    "sha256:entry_obsolete_1": {
      "action": "purged",
      "reason": "Enforced by internal/app/gofmt_test.go; verified passing in make test"
    }
  }
}
```

### 4.2 `draft_bundle.json`（供 `verify-draft` 在 `/tmp` 沙箱预演）

```json
{
  "curation_map_path": "/tmp/memctl-curation/curation_map.json",
  "files": {
    "MEMORY.md": "<更新后的 MEMORY.md 完整文本>",
    "notes/my-service.md": "<更新后的主热文件完整文本>",
    "notes/archive-my-service-p1.md": "<新建冷归档分卷完整文本>"
  }
}
```
