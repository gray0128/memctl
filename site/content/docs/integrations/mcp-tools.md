---
title: "MCP 记忆工具（沙箱穿透写入）"
linkTitle: "MCP 记忆工具"
weight: 20
description: "通过 memctl mcp 标准输入输出服务，让受工作区沙箱约束的 Agent 安全读写 ~/memory。"
icon: "fa-solid fa-wrench"
search_keywords: ["mcp", "memory_read", "memory_entries", "memory_append", "memory_write", "readOnlyHint", "workspace-write"]
---

当 AI 宿主在 `workspace-write` 等工作区沙箱中运行 Agent 时，Agent 的 bash 工具只能修改当前工程目录与临时目录，直接执行 `memctl write` 打开 `~/memory/.git/memctl.lock` 会触发 `IO_FAILED` 权限拒绝。

`memctl mcp` 作为标准输入输出（stdio）JSON-RPC 服务由**宿主进程直接派生**，通常拥有与宿主同等的本地文件权限，从而在不放宽工作区 bash 沙箱的前提下，向 Agent 提供受管记忆通道。

## 工具契约与只读注解

`memctl mcp` 当前暴露 **6 个工具**。其中只有纯只读工具声明了 `readOnlyHint: true` 与 `destructiveHint: false`，其余写入与快照修改工具不声明该注解，使支持注解的宿主继续按默认安全策略提示确认或审批。

| 工具名 | 映射能力 | 核心参数 | 注解（`annotations`） |
| --- | --- | --- | --- |
| `memory_read` | 读取文件内容、修订号、隐藏过期计数与一跳图谱邻居（锁忙时回退快照） | `path?`（默认 `MEMORY.md`） | `readOnlyHint: true`、`destructiveHint: false` |
| `memory_entries` | 多字段分词 BM25 检索条目、图谱邻居与最近 14 天会话轨迹（锁忙时回退快照） | `q?`, `file?`, `project?`, `includeTranscripts?`, `agent?`, `device?`, `from?`, `to?`, `limit?`, `offset?` | `readOnlyHint: true`、`destructiveHint: false` |
| `memory_append` | 在锁内向指定小节追加单条记忆，拼装元数据并幂等更新 `MEMORY.md` 索引 | `path`, `fact`, `heading?`, `until?`, `kind?`, `status?`, `indexSummary?`, `sid?` | 不声明 |
| `memory_write` | 携带 `base` 修订号整文件受管覆盖或新建（校验 `EVENT_PROTECTED` 与 `DELETION_DEFERRED`） | `path`, `base`, `content`, `sid?` | 不声明 |
| `memory_dream_prepare` | 刷新当前会话、补扫存量日志并锁定基线，返回待整理会话摘要与诊断 | `project?`, `maxBytes?`, `sid?` | 不声明（写 `cache/dream/` 快照） |
| `memory_dream_propose` | 校验 `operations[]` 或 `files[]` 并持久化带 `patchHash` 的本地提案（不改主库） | `bundleId?`, `baseHead`, `baseRevision`, `operations?`, `newMemories?`, `files?` | 不声明 |

> [!NOTE] 为什么不提供 `memory_dream_apply`？
> `memctl` 遵循「整理提案必须经过人类显式确认」的原则，因此故意不向 MCP 暴露 `apply` 工具。生成提案后需由开发者通过 CLI `memctl dream --apply` 或 Web UI 确认生效。

## 各宿主注册命令

执行 `memctl install --status` 可直接打印本机二进制路径对应的注册命令；下面列出各宿主的标准配置方式（将 `<memctl>` 替换为实际路径，默认 `~/.agent-memory/bin/memctl`）：

```bash {tab="Claude Code / Codex / OpenCode" group="mcp-hosts" value="cli-1"}
# Claude Code（用户级作用域）
claude mcp add memctl --scope user -- <memctl> mcp --agent claude-code

# Codex
codex mcp add memctl -- <memctl> mcp --agent codex

# OpenCode（全局）
opencode mcp add --global memctl -- <memctl> mcp --agent opencode
```

```bash {tab="pi / Command Code / Grok / Antigravity" value="cli-2"}
# pi（必须加 --exposure direct，否则默认 codemode 模型看不到工具）
pi mcp add memctl --exposure direct -- <memctl> mcp --agent pi

# Command Code
commandcode mcp add --scope user memctl <memctl> mcp --agent commandcode

# Grok
grok mcp add --scope user memctl -- <memctl> mcp --agent grok

# Antigravity
agy mcp add --type stdio memctl <memctl> mcp --agent antigravity
```

```yaml {tab="DSH (cordis.patch.yml)" value="dsh"}
# 必须在 profile 的 cordis.patch.yml 中使用 insert: 追加，不要写顶层 - id:
- insert:
    - id: mcp-memctl
      name: "@deepseek-ai/dsh-mcp-client"
      config:
        serverName: memctl
        transport: stdio
        command: /Users/<user>/.agent-memory/bin/memctl
        args: ["mcp", "--agent", "dsh"]
```

```json {tab="OMP / WorkBuddy (手工 JSON)" value="json-manual"}
// OMP: ~/.omp/agent/mcp.json（或 .omp/mcp.json）
// WorkBuddy: ~/.workbuddy/mcp.json（注意不是 .mcp.json）
{
  "mcpServers": {
    "memctl": {
      "command": "/Users/<user>/.agent-memory/bin/memctl",
      "args": ["mcp", "--agent", "omp"]
    }
  }
}
```

## 宿主侧关键前置条件

> [!WARNING] 缺少以下前置条件会导致「工具已注册但调用失败或模型看不见」
> 1. **Codex**：在 `approval_policy = "never"` 下必须配置 `default_tools_approval_mode = "approve"`，否则工具调用会被宿主拒绝并返回 `MCP tool call requires approval, but approval policy is never`。
> 1. **pi**：注册时严禁省略 `--exposure direct`；默认的 `codemode` 模式不会向模型直接声明这些工具。
> 1. **Grok**：`workspace` profile 会对子进程施加同样写限制，必须在配置中显式把记忆仓库目录加入 `read_write`（注意该授权同时放开 shell 对该目录的写权限）。
> 1. **Antigravity**：启用 `--sandbox` 且记忆仓库位于当前工作区外时，需在 `mcp_config.json` 的 `env` 中显式设置 `AGENT_MEMORY_DIR`（如需自定义状态目录还需设 `AGENT_MEMORY_STATE`）。
> 1. **WorkBuddy**：用户级 MCP 配置文件名是 `~/.workbuddy/mcp.json`；带点的 `.mcp.json` 仅用于插件与专家包。修改后需重启应用或在自定义连接器界面点击「信任」。
> 1. **Delta**：Delta 仅支持远端 HTTPS MCP，不支持本地 stdio server；由于 Delta 不施加文件沙箱，直接通过 CLI 操作即可。
