---
title: "五分钟快速开始"
linkTitle: "快速开始"
weight: 20
description: "完成本地记忆仓库初始化、受管写入、Web 控制台启动、私有远端绑定与配套 Skill 安装。"
icon: "fa-solid fa-play"
search_keywords: ["init", "add", "read", "write", "ui", "skills"]
---

本指南带你走完 `memctl` 的最小可用闭环：建立独立仓库、写入第一条长期记忆、理解基线并发校验、打开本地控制台，并为 Agent 安装配套使用指南（Skill）。

## 初始化与基础操作

1. **初始化本地记忆仓库**

   默认记忆仓库位于 `~/memory`（可通过 `AGENT_MEMORY_DIR` 覆盖）。不传远端 URL 时只创建本地 Git 仓库、空 `notes/` 目录、入口文件 `MEMORY.md` 与首笔提交：

   ```bash
   memctl init
   ```

1. **追加一条结构化记忆**

   日常新增一条长期事实时，优先使用 `memctl add`。它在仓库排他锁内把条目追加到目标小节末尾，由服务端自动拼装 `[source: ...; added: YYYY-MM-DD]`，并在同一事务内幂等补齐 `MEMORY.md` 的 `## Index` 索引：

   ```bash
   memctl add notes/project.md \
     --fact "项目采用独立 Git 仓库保存长期记忆" \
     --heading "## Decisions" \
     --kind event \
     --index-summary "项目架构与长期决策"
   ```

1. **读取文件修订并执行整文件受管写入**

   当需要批量改写或整理单个文件时，先通过 `read --json` 获取当前内容与 `fileRevision`，再通过 `write --base <rev> --stdin` 提交。若期间已有其他进程写入同一文件，旧基线会被锁内拦截并返回 `REVISION_MISMATCH`：

   ```bash
   memctl read MEMORY.md --json
   printf '# Memory\n\n## Index\n\n- [[notes/project]] — 项目架构与长期决策\n' \
     | memctl write MEMORY.md --base <fileRevision> --stdin
   ```

1. **启动本地 Web 控制台**

   内嵌控制台仅监听 `127.0.0.1`（默认端口 `18420`），提供知识图谱、条目检索、冲突解决、审计回滚、诊断、整理提案与客户端接入八个视图：

   ```bash
   memctl ui --no-open
   ```

1. **按需绑定私有 Git 远端**

   默认不配置远端。需要跨设备同步时，先在 GitHub 等托管平台创建一个**私有仓库**，再显式确认私有性与所有权：

   ```bash
   memctl init git@github.com:<user>/agent-memory.git --confirm-private
   memctl sync --wait
   ```
{.steps}

> [!IMPORTANT] 远端私有性确认边界
> `memctl` 会将宿主会话决策、项目背景与环境偏好写入记忆仓库。为避免误推到公开仓库，`init <url>` 强制要求传入 `--confirm-private`，且该确认与实际生效的 fetch/push 目标 URL 绑定。

## 安装配套 Agent Skill

[`skills/memctl/`](https://github.com/gray0128/memctl/tree/main/skills/memctl) 为 AI Agent 提供规范化的记忆读写、基线冲突恢复与沙箱 MCP 通道操作指南。使用 `skills` CLI 可一键安装到各宿主的全局 skills 目录：

```bash
npx skills add gray0128/memctl -g -s memctl -a codex pi opencode claude-code -y
```

- 按需替换 `-a` 后的宿主列表。
- 读取 `~/.agents/skills` 的宿主（例如 Delta）无需单独指定目录；使用 `skills` CLI 时，Delta 对应的宿主参数名应写为 `zed`（传入 `delta` 会被工具拒绝）。
- 也可手动将仓库中的 `skills/memctl` 目录软链接或复制到宿主扫描的 skills 路径（例如 `~/.agents/skills/memctl`）。

## 下一步

- 深入了解记忆文件结构与元数据语法：[记忆格式与规范](/docs/getting-started/memory-format/)
- 接入 Claude Code、Codex、Antigravity、pi、OMP 或 DSH：[宿主接入总览](/docs/integrations/overview/)
