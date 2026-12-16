---
title: "跨会话记忆整理（Dreaming）"
linkTitle: "记忆整理 (Dreaming)"
weight: 40
description: "通过本地确定性会话蒸馏与 prepare / propose / apply 交互式提案工作流提炼长期记忆，并在人工确认后安全提交。"
icon: "fa-solid fa-wand-magic-sparkles"
search_keywords: ["dream", "prepare", "propose", "apply", "corpus", "蒸馏", "operations"]
---

随着使用时间增长，多个宿主会话中产生的决策、排障经验与重复事实需要定期沉淀、去重和整理。`memctl` 提供本地确定性蒸馏与受控提案整理工作流（支持交互式当前会话与本机无头异步调度），并遵循同一原则：**所有修改先成为带 Diff 的提案，未经人工显式确认绝不改写主记忆库**。

## 工作流概览

```mermaid
flowchart LR
    Hook["会话 sync / end"] -->|"确定性提取与脱敏"| Corpus["本地 SessionDigest 缓存"]
    Corpus -->|"dream --prepare"| Bundle["待整理 Bundle (≤12 会话 + 诊断 + 关联条目)"]
    Bundle -->|"当前 Agent 提炼"| Propose["dream --propose --stdin (operations[])"]
    Propose -->|"守卫校验通过"| Proposal["持久化提案 (status: ready, 含 patchHash)"]
    Proposal -->|"人工审阅 Diff 后执行 dream --apply 或 Web UI 确认"| Main["受管事务提交到主库并标记已消费"]
```

## 本地交互式与无头整理

本地整理不要求仓库配置远端 Git，也不依赖 GitHub Actions 或云端模型 Secrets。

### 1. 本地确定性会话蒸馏（`internal/corpus`）

当插件或 Hook 在每轮结束（以及支持的宿主的 `PreCompact` / `memctl sync --corpus-only` 钩子）调用 `memctl` 时，`memctl` 会在 `200 ms` 预算内以纯规则方式提取当前会话的用户输入、助手最终回复、工具调用签名与验证命令摘要（`toolOutcomes`），丢弃冗长输出与思考过程，正则脱敏常见凭据与 API Key 后写入本地状态目录 `$STATE/repos/<repoId>/cache/corpus/`。

- **已核对 9 类宿主格式**：`claude-code`、`codex`、`pi`、`omp`、`dsh`（纯 Go 解码 zstd 压缩日志）、`antigravity`、`codebuddy`、`workbuddy`、`delta`（通过 `delta thread watch` 采集当前线程）。`opencode` 仅接受显式 `--transcript`；`commandcode` 与 `grok` 因格式未核对保持静默跳过。
- **存量补扫**：执行 `dream --prepare` 时会先刷新当前会话，再按当前项目（或 `--project` 指定项目）经 `ResolveProjectRoot` 归一化子目录与 linked worktree 后，按修改时间倒序增量补扫存量日志（单轮最多 `50` 个文件、单文件解码上限 `8 MiB`、墙钟预算 `5 s`），并保留已有 `ConsumedBy`/`ConsumedTurns` 游标。
- **关闭开关**：设置环境变量 `AGENT_MEMORY_CORPUS=0` 可彻底禁用本地日志采集与补扫。

### 2. 准备整理数据包（`dream --prepare`）

在 CLI 或通过 MCP 工具 `memory_dream_prepare` 运行：

```bash
memctl dream --prepare --json
# 指定项目范围、展开全库全文或调整最大累计字节预算
memctl dream --prepare --project memctl --include-all-files --max-bytes 98304 --json
```

该步骤锁定当前仓库基线并输出 `DreamPrepareBundle`，包含：

- 静态诊断问题（含 `UNCONFIRMED_HYPOTHESIS`、`STALE_HYPOTHESIS`、`STALE_CODE_ANCHOR`、`TOPIC_BLOAT`、`NEAR_DUPLICATE` 与 `CONTRADICTION_CANDIDATE`）。
- 最多 `12` 个未消费的 `SessionDigest`（默认累计上限 `96 KiB`），附带 `toolOutcomes`。
- 默认仅全文装载 `MEMORY.md` 与当前项目关联主题文件（其余文件输出目录摘要，传入 `--include-all-files` 可展开全库）。
- 最多 `20` 条关联已有条目 `relatedExistingEntries`（未到期假设与锚点失效条目优先置顶）。
- 将本次会话列表快照保存至 `cache/dream/prepare-<bundleId>.json`，用于后续校验来源下标。

### 3. 提交结构化提案（`dream --propose`）

当前会话或无头脚本 `scripts/dream-headless.sh` 分析未消费摘要与已有条目后，通过 `memctl dream --propose --stdin`（或 MCP `memory_dream_propose`）提交提案。

推荐使用结构化操作 `operations[]`（与整文件 `files[]` 通道互斥），并可附带 `reviewedSessionIndices` 标记已审阅但无产出的普通会话（支持仅含 `reviewedSessionIndices` 的零文件改动审阅提案，避免 12 会话窗口饥饿）：

- **`append_entry`**：向目标文件指定小节追加条目（支持可选 `kind` / `status` / `anchors` / `detailLines`），由服务端根据 `sessionIndices` 绑定真实会话 `source`、校验相对时间词守卫、无损写入并在同一提案内自动补齐 `MEMORY.md` 索引。
- **`replace_entry`**：按 `targetEntryId` / `targetRawLine` 原位替换已有条目，或传入多目标 `targetEntryIds`（支持空 `sessionIndices` 继承基线 `source` 并集与最新 `added` 日期）执行跨条/跨文件静态整合；支持 `verified: true` 刷新 `verified` 核验日期而不篡改原 `added` 日期，以及可选 `detailLines` 与 `anchors`。
- **`delete_entry`**：按 `targetEntryId` / `targetRawLine` 连带 `DetailLines` 整块删除条目。

服务端在持久化提案前会强制执行多项安全守卫：缺失父目录返回 `NOT_FOUND`、未满 30 天到期条目返回 `DELETION_DEFERRED`、删改 `kind: event` 返回 `EVENT_PROTECTED`、未锚定相对时间词返回 `INVALID_ARGUMENT`、新出现断链或不可达文件返回 `UNSUPPORTED`。

### 4. 审阅并应用提案（`dream --show` / `dream --apply`）

提案生成后状态为 `ready`，此时主记忆库尚未发生任何变化。审阅者可在 Web UI「整理」视图查看逐文件着色 Diff，或使用 CLI：

```bash
memctl dream --list                                         # 按创建时间倒序列出已保存提案
memctl dream --show <proposalId>                            # 查看提案详情与 patchHash
memctl dream --apply <proposalId> --patch-hash <patchHash>  # 校验基线与哈希后提交主库
```

`dream --apply` 不再调用任何模型。若主库在生成提案后被修改导致基线过期，提案状态变为 `stale` 并拒绝应用。应用成功后，本次引用的 `SessionDigest` 与 `reviewedSessionIndices` 会按摘要哈希幂等标记为已消费，不会在下次 `--prepare` 中重复出现。

### 5. 本机无头异步调度（`scripts/dream-headless.sh`）

可通过 `launchd`、`systemd --user` 等外部调度器定期运行 `scripts/dream-headless.sh --project <name> --agent-cmd "<cmd>"`。脚本以单项目互斥锁与 `AGENT_MEMORY_CORPUS=0` 启动无头 Agent，仅在满足 `>= 5` 个未消费会话且距上次应用 `>= 24` 小时（或检测到 `STALE_CODE_ANCHOR`）时生成本地 `ready` 提案，绝不自动执行 `--apply`。
