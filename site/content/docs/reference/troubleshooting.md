---
title: "常见问题排查"
linkTitle: "故障排查"
weight: 20
description: "解决沙箱权限拒绝、NOT_FOUND 路径错误、REVISION_MISMATCH、MCP 审批拦截以及二进制升级异常。"
icon: "fa-solid fa-stethoscope"
search_keywords: ["排查", "报错", "IO_FAILED", "NOT_FOUND", "REVISION_MISMATCH", "SIGKILL", "Codex", "pi"]
---

本页汇总开源用户在接入与日常使用中最常遇到的问题及对应解决步骤。

## 读写与仓库错误

### 在 Agent 会话的 bash 中执行 `memctl read/write` 报 `IO_FAILED: cannot open repository lock`

- **原因**：记忆仓库默认位于 `~/memory`，在工作区之外。宿主（如 Codex 或 DSH）处于 `workspace-write` 沙箱时，bash 子进程无权访问工作区外的锁文件。
- **解决**：不要降级整个工作区沙箱，改用由宿主派生的 [MCP 记忆工具](/docs/integrations/mcp-tools/)（`memory_read`、`memory_entries`、`memory_append`、`memory_write`）。若使用 Grok `workspace` profile，需将记忆仓库绝对路径加入 `read_write`。

### `memctl read notes/topic` 报 `NOT_FOUND`

- **原因**：`read` / `write` 接收的是**带扩展名的仓库根相对路径**；`[[notes/topic]]` 是文档内的 Wiki-Link 省略写法，不能直接当作文件路径参数。另外，`write` 与 `memory_write` **不会自动创建缺失的父目录**。
- **解决**：传入完整扩展名（`memctl read notes/topic.md`）；若子目录尚不存在，先确保父目录已在仓库中创建。

### 写入时遇到 `REVISION_MISMATCH` 或 `EXTERNAL_CHANGES`

- **`REVISION_MISMATCH`**：说明从你 `read` 到 `write` 之间文件已被其他会话或 UI 更新。重新执行 `read --json` 合并最新内容并传入新 `fileRevision` 即可；若只需新增一条独立事实，改用 `memctl add` / `memory_append` 可在锁内直接合并，不会产生基线冲突。
- **`EXTERNAL_CHANGES`**：说明有人用编辑器或原生 `git` 命令修改了工作树且尚未提交。暂停其他写入后运行 `git status` 检查改动，确认无误后执行 `memctl sync --capture --wait` 接收这些改动。

### 整文件写入或整理报 `EVENT_PROTECTED` 或 `DELETION_DEFERRED`

- **`EVENT_PROTECTED`**：说明提交内容删除或改写了带 `kind: event` 的历史事件条目。请保持该历史条目原文不变（跨文件原样迁移允许）；如确需人工清理，仅允许使用 `memctl write --force-delete-event` 或在 UI 确认删除。
- **`DELETION_DEFERRED`**：说明目标条目带 `until` 且尚未满 30 天隐藏宽限期。读取路径已自动将其隐藏，错误消息中会注明允许物理删除的具体日期。

## 宿主 MCP 与插件问题

### Codex 提示 `MCP tool call requires approval, but approval policy is never`

- **原因**：Codex 在 `approval_policy = "never"` 且未设置 `default_tools_approval_mode` 时会直接拒绝外部 MCP 调用。
- **解决**：在 Codex 配置 `~/.codex/config.toml` 中设置 `default_tools_approval_mode = "approve"`（该项不影响工作区 bash 沙箱）。

### pi 已注册 `memctl`，但模型看不到任何记忆工具

- **原因**：`pi mcp add` 默认采用 `codemode` 暴露方式，工具不会直接向模型声明。
- **解决**：重新注册时必须加上 `--exposure direct`：`pi mcp add memctl --exposure direct -- ~/.agent-memory/bin/memctl mcp --agent pi`。

### WorkBuddy 修改 `.mcp.json` 后不生效

- **原因**：WorkBuddy 用户级 MCP 配置文件是 `~/.workbuddy/mcp.json`（不带前导点），`.mcp.json` 仅用于插件与专家包。
- **解决**：将配置写入 `~/.workbuddy/mcp.json`，并在自定义连接器入口点击「信任」或重启应用。

## 升级与维护问题

### macOS 手工覆盖 `~/.agent-memory/bin/memctl` 后进程立即被 `SIGKILL` 终止

- **原因**：当 `memctl ui` 等长运行进程仍持有原二进制文件的 inode 时，使用 `cp` 原地覆盖可执行文件会触发 macOS 内核签名/页映射校验失败并发送 `SIGKILL`。
- **解决**：始终使用 `memctl update` 自动原子替换，或先写入同目录临时文件再用 `mv` 覆盖。

### Windows 运行 `memctl update` 报 `UNSUPPORTED`

- **原因**：Windows 操作系统不允许替换正在运行中的可执行文件自身。
- **解决**：使用 `memctl update --check` 核对版本号后，从 GitHub Releases 下载新版 `.exe` 手工替换。
