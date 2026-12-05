---
title: "上下文注入与检索"
linkTitle: "注入与检索"
weight: 30
description: "了解会话启动上下文注入预算、项目记忆自动预加载、无锁快照回退以及中英文混合分词 BM25 检索。"
icon: "fa-solid fa-magnifying-glass"
search_keywords: ["start", "context", "entries", "BM25", "relatedFiles", "include-transcripts", "项目预加载"]
---

`memctl` 分别通过**会话启动自动注入**与**按需检索**两种方式把持久化记忆送回 Agent 上下文，兼顾首轮 token 预算与按需深度召回。

## 会话启动注入（`start` / `context`）

当生命周期 Hook 或插件在会话开始时调用 `memctl start`（或每轮调用 `memctl context`）时，输出包含四部分：

1. **精简内嵌操作指引**：长度严格控制在 `<= 30` 行且 `<= 1,500 B`，告知 Agent 读写原语、`--kind event` / `--status hypothesis` 规则及整理入口。
1. **受控预算的 `MEMORY.md`**：入口文件内容受 **`200` 行 / `25 KiB`** 预算限制；当 `## Index` 超过 `20` 条时，会对与当前项目无关的索引做折叠处理，防止无关主题挤占上下文。
1. **当前项目记忆预加载（`CURRENT PROJECT MEMORY (<cwdBase>)`）**：根据 Hook 传入的 `cwd` 归一化得到当前项目名 `cwdBase`，自动匹配并预加载 `notes/<cwdBase>.md` 与 `notes/<cwdBase>-*.md`（以及索引中标记 `[project: <cwdBase>]` 的条目）作为项目仪表盘。
1. **仓库与同步状态行**：包含记忆仓库路径、同步结果与来源标签模板。
{.steps}

> [!NOTE] 锁忙时的无锁快照回退
> 当后台同步或其他进程正持有 `.git/memctl.lock`，且仓库没有未决冲突或未完成事务时，只读路径（`start`、`context`、`read`、`entries`、`memory_read`、`memory_entries`）不会阻塞失败，而是自动回退读取 `refs/heads/<branch>` 的最新提交树快照，并执行完全一致的到期隐藏投影与图谱邻居计算。

## 条目与会话轨迹检索（`entries`）

`memctl entries`（以及 MCP 工具 `memory_entries` 和 HTTP `GET /api/v1/entries` 共用同一引擎）支持多维过滤与混合排序：

```bash
# 关键词检索（中英文混合分词 + 多字段权重 BM25）
memctl entries --q "锁 文件描述符" --json

# 按项目过滤（匹配 notes/<name>.md、notes/<name>-*.md 或 [project: <name>]）
memctl entries --project memctl --json

# 同时检索本地最近 14 天内的脱敏会话摘要片段
memctl entries --q "rebase 冲突" --include-transcripts --json
```

### 排序与权重模型

当 `--q` 非空时，`memctl` 使用纯 Go 中英文混合内存分词器（无需外部词典或向量库），按以下权重计算 BM25 并结合短语匹配与 `addedDate` 新鲜度排序：

| 检索字段 | 权重 | 说明 |
| --- | --- | --- |
| `FilePath` | `2.0` | 命中专题文件名或路径时权重最高 |
| `Heading` | `1.8` | 命中小节标题 |
| `FactText` | `1.5` | 命中顶层记忆条目正文 |
| `DetailLines` | `1.0` | 命中条目下方的 2 空格缩进详情子块 |

- **匹配策略**：优先返回包含全部查询词项（AND）的条目；结果不足时补充覆盖率 `>= 50%` 的 OR 命中条目。
- **一跳关联邻居 `relatedFiles`**：返回命中文件的一跳 Wiki-Link 关联文档列表，Agent 可据此继续调用 `read` / `memory_read` 深入读取上下文。
- **会话轨迹回溯 `--include-transcripts`**：在 `--q` 非空时，同步扫描本地 `cache/corpus/` 最近 14 天内的 `SessionDigest`，返回最多 `10` 条脱敏后的历史会话摘要片段（纯文本输出中标记为 `transcript:<agent>/<sessionId>#<turnIndex>`）。
- **无关键词列表**：`--q` 为空时按文件路径与行号顺序返回（Web UI 支持通过 `sort=added_desc` 按添加日期倒序排列）。

### 常用过滤参数

| 参数 | 类型 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `--q` | string | 否 | 空 | 检索关键词（触发分词 BM25 排序） |
| `--file` | string | 否 | 空 | 限定在指定仓库相对路径内检索 |
| `--project` | string | 否 | 空 | 按项目名过滤（`notes/<name>.md`、`notes/<name>-*.md` 或 `[project: <name>]`） |
| `--include-transcripts` | bool | 否 | `false` | `--q` 非空时附加最近 14 天脱敏会话轨迹命中 |
| `--agent` | string | 否 | 空 | 按来源 Agent 名称过滤（如 `codex`、`pi`） |
| `--device` | string | 否 | 空 | 按来源设备主机名过滤 |
| `--from` / `--to` | string | 否 | 空 | 按 `added` 日期区间过滤（`YYYY-MM-DD`） |
| `--limit` / `--offset` | int | 否 | `50` / `0` | 分页控制，单页上限 `200` |
{.fields meta="type required default"}
