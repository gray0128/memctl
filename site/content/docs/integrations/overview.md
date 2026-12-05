---
title: "宿主接入总览与实测边界"
linkTitle: "接入总览"
weight: 10
description: "使用 memctl install 探测并配置 12 个 AI 编程宿主，了解生命周期 Hook、MCP 通道与 Skill 的互补分工。"
icon: "fa-solid fa-network-wired"
search_keywords: ["install", "status", "dry-run", "12 个宿主", "实测边界", "skills"]
---

`memctl` 的接入方式由三层互补能力构成，没有任何一个单一通道能独立覆盖全部场景：

| 通道 | 负责什么 | 能否替代其他层 |
| --- | --- | --- |
| 生命周期 Hook / 原生插件 | 会话启动自动注入 `MEMORY.md` 与当前项目记忆；每轮/结束自动触发同步与会话日志蒸馏 | **否**：不提供模型可主动调用的写入工具 |
| `memctl mcp`（stdio MCP 服务） | 为处于工作区沙箱中的 Agent 提供绕过 bash 写限制的读取、检索、追加、覆盖与整理工具 | **否**：MCP 是被动工具通道，无法在会话启动自动注入或每轮结束自动同步 |
| 配套 Skill（`skills/memctl`） | 告诉 Agent 何时读、优先调用 `add`/`memory_append`、`kind: event` 与基线冲突处理规范 | **否**：需要与受管写入入口配合 |

## 探测与安装宿主配置

运行 `memctl install --status` 可以只读探测当前机器上已安装的宿主版本、配置状态以及 `memctl mcp` 注册命令（不写任何文件）：

```bash
memctl install --status                # 探测所有支持宿主与 MCP 通道状态
memctl install --all --dry-run         # 预览将要写入的宿主配置计划，不落盘
memctl install claude-code codex       # 为指定宿主应用配置合并（自动备份原配置）
memctl install --all                   # 为所有已探测到的宿主应用受管配置
```

- **安全边界**：`install` 不访问记忆仓库，不自动安装第三方 npm 插件，也不修改全局 Git 配置；更新配置时按目标文件加锁，保留 JSON/JSONC/YAML/TOML 已有内容并支持中断恢复。
- **注意**：`install` 探测到宿主版本或写入配置后，不代表宿主已实际加载或批准运行该 Hook，实际生效以对应宿主实测为准。

## 12 个宿主的实测边界矩阵

以下状态严格对应 `v0.18.0` 在本机 `darwin/arm64` 的实际验证记录：

| 宿主 | 自动注入 / 同步方式 | MCP 沙箱写入状态 | 已知条件与未验证项 |
| --- | --- | --- | --- |
| **Claude Code** | `install claude-code` 配置 Hook | 注册命令已验证被接受 | 写入路径与实时 `transcript_path` 传入未实测；`corpus` 格式已核对 |
| **Codex** | `install codex` 配置 Hook | `workspace-write` 下实测成功 | 须设 `default_tools_approval_mode = "approve"`（否则被拒）；`SessionEnd` 未实测 |
| **pi** | `memctl-pi@0.6.0` 插件 | 实测成功（无文件沙箱） | 注册 MCP 须带 `--exposure direct`；前台 in-process 子代理不注入记忆 |
| **OMP** | 复用 `memctl-pi@0.6.0` | 实测可用 6 个 MCP 工具 | `18.17.0` 无 `sections`，走整段 `systemPrompt` 回退；交互式 `/quit` 与 npm 安装未实测 |
| **DSH** | `memctl-dsh@0.5.3` 插件 | `workspace-write` 下实测成功 | 需在 `cordis.patch.yml` 用 `insert:` 添加；`agent/disposed` 与 `0.5.3` 桌面端复验未完成 |
| **Antigravity** | `install antigravity` 配置 Hook | `--sandbox` 下实测成功 | 记忆库在工作区外时需设 `AGENT_MEMORY_DIR`；`Stop` 语义与无 `cwd` 补扫受限 |
| **OpenCode** | `install opencode` 配置插件 | `bash = "deny"` 下实测成功 | `session.deleted` 事件与 `opencode.db` SQLite 自动补扫未支持 |
| **Command Code** | `install commandcode` 配置 Hook | `-p` 拒 shell 模式下实测成功 | 存量日志 `corpus` 格式未核对，静默跳过自动补扫 |
| **Grok** | `install grok` 配置 Hook | 需配置 `read_write` 放行 | `workspace` 沙箱会一并阻断 MCP 子进程；放开 `read_write` 后可写（同时放开 shell） |
| **CodeBuddy** | `install codebuddy` 配置 Hook | 未单独跑真实模型写入 | 已验 hooks 与蒸馏；交互式 `SessionEnd` 未实测 |
| **WorkBuddy** | `install workbuddy` 按目录探测 | 管道握手已验，桌面未实测 | 用户级文件为 `mcp.json`（不是 `.mcp.json`）；交互式 `SessionEnd` 与桌面 GUI 未实测 |
| **Delta** | 无 Hook（人工 / Skill 驱动 CLI） | 不适用（仅支持远端 HTTPS MCP） | 无文件沙箱，直接执行 CLI，用 `DELTA_CURRENT_THREAD_ID` 追踪线程 |

## 安装配套 Agent Skill

推荐同步安装 `skills/memctl` 到全局目录，使不同宿主都能遵循统一的记忆读写规范：

```bash
npx skills add gray0128/memctl -g -s memctl -a codex pi opencode claude-code -y
```

Delta 宿主读取 `~/.agents/skills`，在 `skills` CLI 中需将其名称写为 `zed`；DSH 同样直接扫描 `~/.agents/skills`，省略即可。
