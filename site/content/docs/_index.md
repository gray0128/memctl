---
type: docs
title: "memctl 文档"
linkTitle: "文档总览"
description: "基于独立 Git 仓库与 Markdown 的跨宿主 Agent 长期记忆中枢，涵盖安装上手、记忆格式、受管写入、宿主接入、本地控制台与参考手册。"
icon: "fa-solid fa-book-open"
search_keywords: ["memctl", "文档", "总览", "v0.18.0"]
outputs: [HTML, markdown, print, LLMSFULL]
cascade:
  type: docs
---

`memctl` 是管理 Agent 记忆仓库的单文件 Go 二进制（当前版本 `v0.18.0`）。它将长期记忆保存在独立的 Git 仓库（默认位于 `~/memory`），通过 CLI、生命周期 Hook、标准 MCP 工具与内嵌 Web UI，为多个 AI 编程宿主提供统一、可审计、可回滚的记忆读写与整理能力。

> [!NOTE] 运行依赖与定位边界
> `memctl` 运行时仅依赖系统 Git；本地不内置模型、不读取模型 API Key，也不启动常驻后台守护进程。`version`、`help`、`install`、`dsh`、`pi`、`tag` 与 `update` 不访问记忆仓库。

## 适合谁阅读

- **AI 编程工具开发者**：希望在 Claude Code、Codex、Antigravity、OpenCode、pi、OMP、DSH、Delta 等多宿主间共享长期事实，避免记忆随会话或工作区重置丢失。
- **团队与工具链集成者**：需要为受沙箱约束的 Agent 提供不受工作区写限制的 MCP 记忆通道，并保留可回滚的 Git 提交历史。
- **开源贡献者**：了解分层架构、内核文件锁、路径信任边界与本地构建验证入口。

## 阅读路径

- [快速开始](/docs/getting-started/) — 下载四平台二进制、初始化 `~/memory`、完成首条记忆写入并安装配套 Skill
- [核心指南](/docs/guides/) — 掌握 `add` 与 `write` 并发模型、记忆生命周期、BM25 检索、跨会话整理与本地 Web UI
- [宿主接入](/docs/integrations/) — 接入 12 个 AI 宿主、配置 `memctl mcp` 绕过沙箱以及安装 `memctl-dsh` 与 `memctl-pi` 插件
- [架构与安全](/docs/architecture/) — 查看分层架构、内核 OFD 排他锁、`os.Root` 路径边界、错误码与贡献指南
- [参考手册](/docs/reference/) — 查阅 24 个 CLI 子命令、环境变量、常见问题排查与平台实测边界
{.cards}

## 当前版本与实测说明

- **当前发布版本**：`v0.18.0`（配套插件 `memctl-pi@0.6.0`、`memctl-dsh@0.5.3`）。
- **已验证平台**：`darwin/arm64` 已完成全量测试、发布二进制冒烟与浏览器验证；`darwin/amd64`、`linux/amd64` 与 `windows/amd64` 仅通过交叉编译，运行时与生命周期行为尚未在对应平台实测，详见 [平台与发布矩阵](/docs/reference/platform-and-release/)。
