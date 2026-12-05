---
title: "记忆格式与规范"
linkTitle: "记忆格式"
weight: 30
description: "记忆仓库目录布局、MEMORY.md 索引约定、Wiki-Link 图谱链接、行尾开放元数据与 DetailLines 块格式。"
icon: "fa-solid fa-file-lines"
search_keywords: ["MEMORY.md", "notes", "Wiki-Link", "DetailLines", "EntryID", "source", "added"]
---

`memctl` 将记忆以纯文本 Markdown 保存在独立工作树中，遵循 [AgentMemoryRepo](https://github.com/AgentMemoryRepo/agentmemoryrepo) 的基础格式约定。所有衍生索引与缓存均可重建，Markdown 文件与 Git 提交历史是唯一事实来源。

## 仓库目录结构

```filetree {title="默认记忆仓库 ~/memory"}
- .git/                  # 标准 Git 目录与 memctl 内部事务状态（.git/memctl/）
- MEMORY.md              # 根入口：仅保留跨项目通用偏好与 ## Index 索引
- notes/                 # 专题与项目记忆目录
  - project-a.md         # 项目级记忆文件（按 cwdBase 自动关联预加载）
  - topic-b.md           # 跨项目主题笔记
```

- **根入口控制**：`MEMORY.md` 会在每次会话启动时注入上下文。`doctor` 会在 `MEMORY.md` 超过 `100` 行时输出提示告警，避免入口文件随单项目内容膨胀。
- **主题与项目拆分**：具体项目或专题的长期事实一律放入 `notes/<topic>.md`，在 `MEMORY.md` 的 `## Index` 中保留一行 `[[notes/topic]]` 链接指向它。

## 条目格式与行尾元数据

单条记忆采用无序列表 `- ` 开头，行尾可附带方括号包裹的分号分隔元数据。当一条记忆需要补充多行步骤或命令片段时，可在紧随其后的行使用 **2 空格缩进** 编写 `DetailLines` 子块：

```markdown
- 仓库互斥锁固定位于 .git/memctl.lock，不受 AGENT_MEMORY_STATE 覆盖影响 [source: agent://MacMini.local/codex/abc123; added: 2026-11-11; kind: state; status: verified]
  2 空格缩进子块会随顶层条目一起被检索、移动、隐藏或整块删除。
  可包含命令示例或补充边界说明。
```

### 支持的行尾元数据字段

所有行尾元数据均是**可选扩展**，缺失时按默认值解析，不强制改写上游或手工编写的现有笔记。

| 字段 | 类型 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `source` | string | 否 | 无 | 来源 URI，如 `agent://<device>/<agent>/<sid>`；由受管写入自动写入或保留 |
| `added` | string | 否 | 无 | 条目添加日期（`YYYY-MM-DD`），用于新鲜度排序与 `entryId` 计算 |
| `until` | string | 否 | 永不过期 | 过期日期（`YYYY-MM-DD`）；该日整天仍可见，次日零点起从读取结果中隐藏 |
| `kind` | enum | 否 | `state` | 条目分类：`state`（状态型）、`event`（历史事件，受只增不改守卫保护）、`procedural`（操作流程） |
| `status` | enum | 否 | `verified` | 可信状态：`verified`（已核实）或 `hypothesis`（待复核假设，会触发 `doctor` 提醒） |
| `project` | string | 否 | 无 | 显式项目归属标识，用于 `entries --project` 与图谱关联过滤 |
{.fields meta="type required default"}

### 转义与稳定 `EntryID`

- **分号转义**：条目元数据值若包含 `;`，解析与写入层按 `\;` 转义处理，避免破坏元数据键值对切分。
- **稳定条目标识 `entryId`**：基于文件相对路径、归一化 `factText`（去首尾空白、折叠连续空白）与 `added` 日期（以及同文件同日相同事实的第 2 条起的 0 基序号）计算完整 SHA-256。在同一文件内增删其他条目不会改变该条目的 `entryId`。

## 图谱链接与可达性

- **根相对 Wiki-Link**：使用 `[[notes/topic]]`（或省略 `.md` 的相对路径）连接文档。`memctl doctor` 会检查断链以及从 `MEMORY.md` 出发不可达的孤立文件。
- **一跳关联邻居 `relatedFiles`**：执行 `memctl read <path> --json` 或 `memctl entries` 检索时，服务端会计算受管 Markdown 文件的一跳关联邻居并返回 `relatedFiles`，方便 Agent 顺藤摸瓜导航相关专题。
- **单一定义原则**：同一事实只在一个文件内定义，其余文件或 `MEMORY.md` 通过 `[[path]]` 链接引用，不跨文件复制正文。
