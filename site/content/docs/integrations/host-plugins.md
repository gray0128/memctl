---
title: "专用插件与特殊宿主接入"
linkTitle: "专用插件与特殊宿主"
weight: 30
description: "安装与管理 DSH (memctl-dsh)、pi / OMP (memctl-pi) 原生插件，以及无 Hook 宿主 Delta 的终端接入方案。"
icon: "fa-solid fa-puzzle-piece"
search_keywords: ["memctl-dsh", "memctl-pi", "omp", "delta", "plugin-path", "plugin-dir"]
---

除通过配置文件注册 Hook 外，DSH、pi 与 OMP 使用原生宿主插件完成上下文注入与回合同步；而 Delta 没有生命周期 Hook，采用基于环境变量的终端 CLI 方案。

## DSH 专用插件（`memctl-dsh@0.5.3`）

`memctl-dsh` 随 `memctl` 二进制内嵌，也可直接通过 npm 安装。`memctl install --status` 会自动探测 DSH profile 状态，但不会擅自修改 `hooks.json` 或 profile 配置。

```bash {tab="在线 npm 安装（推荐）" group="dsh-install" value="npm"}
dsh plugin --profile <profile> add memctl-dsh@0.5.3
```

```bash {tab="离线内嵌 tarball" value="offline"}
memctl dsh plugin-path   # 输出绝对 .tgz 路径到状态目录
# 在 DSH 客户端界面：插件 → 添加插件 → 粘贴上面输出的绝对路径
```

- **权限提示**：在 DSH `workspace-write` 模式下，生命周期插件运行在宿主进程内可自动完成注入与同步，但 Agent 主动写入仍需配合 [MCP 记忆工具](/docs/integrations/mcp-tools/)。
- **已知边界**：`0.5.3` 修复了非零退出 `start` 丢弃上下文的问题；绝对目录界面安装与 `agent/disposed` 真实路径及 `0.5.3` 桌面端复验尚未完整覆盖。

## pi 专用插件（`memctl-pi@0.6.0`）

pi 的原生扩展包 `memctl-pi@0.6.0` 通过 npm 分发，同时也支持从二进制解压的本地稳定目录加载：

```bash {tab="在线 npm 安装（推荐）" group="pi-install" value="npm"}
pi install npm:memctl-pi@0.6.0
pi list
```

```bash {tab="离线本地目录" value="offline"}
memctl pi plugin-dir
pi install /absolute/path/printed/by/memctl
pi list
```

> [!IMPORTANT] pi 不接受 `.tgz` 文件作为安装输入
> `memctl pi plugin-dir` 导出的是展开后的包目录而不是压缩包。请直接传入该目录路径。

- **已验证能力**：pi `1.3.0` / `1.4.0`（`darwin/arm64`）已完成启动注入、每轮同步、收尾、恢复、分叉、后台子代理与失败降级验证；前台 in-process 子代理不会触发会话级记忆注入。

## OMP（Oh My Pi）接入

OMP 兼容 pi 扩展接口，直接复用同一份 `memctl-pi@0.6.0` 包，并在加载时自动识别 OMP 宿主身份以 `--agent omp` 调用 CLI：

```bash
memctl pi plugin-dir
omp plugin install /absolute/path/printed/by/memctl
omp plugin list
```

- **机制差异**：OMP `18.17.0` 不支持 `systemPromptOptions.sections`，插件自动走替换整段 `systemPrompt` 的回退路径。
- **会话身份与规则**：OMP 会在 bash 子进程中注入 `PI_SESSION_ID`，终端内手敲 `memctl` 可自动关联会话；OMP 还会自动扫描 `~/.agents/skills/` 与 `~/.agents/AGENTS.md`。
- **MCP 通道**：OMP 没有 `mcp add` CLI 子命令，需手动在 `~/.omp/agent/mcp.json` 中配置 stdio 条目（OMP 也会兼容加载 Claude Code、Gemini、Cursor 与 Codex 的 MCP 配置）。

## Delta 宿主接入（无 Hook 方案）

Delta（实测版本 `0.23.0`）具备以下三个与常见宿主不同的特征：

1. **没有生命周期 Hook**：不支持在会话开始自动注入 `MEMORY.md`，也不在每轮结束自动运行 `sync`。
1. **不支持本地 stdio MCP**：仅接受远端 HTTPS MCP server，无法注册 `memctl mcp`。
1. **不对 Agent 施加文件沙箱**：Agent 在终端里执行 `memctl read` / `add` / `write` 可直接操作 `~/memory`，因此不需要 MCP 通道绕过沙箱。

基于以上事实，Delta 采用「Skill + CLI + 线程环境变量」接入：

1. 安装配套 Skill（注意在 `skills` CLI 中宿主名必须写 `zed`，而非 `delta`）：
   ```bash
   npx skills add gray0128/memctl -g -s memctl -a zed -y
   ```
1. 在 Delta 会话中，`memctl` 自动读取 Delta 注入的环境变量 `DELTA_CURRENT_THREAD_ID` 作为会话标识写入 `source` 与提交 `Session:` trailer。
1. 执行 `memctl dream --prepare` 时，通过 `delta thread watch <id> --json` 采集当前线程结构化记录（由当前 cwd 归一化到项目根归属）。

> [!WARNING] 切勿将 `~/memory` 放入 Delta 工作区
> Delta 会将附加工作区内容上传至云端，把独立私有记忆仓库放进工作区会导致私有记忆随线程离开本机。
