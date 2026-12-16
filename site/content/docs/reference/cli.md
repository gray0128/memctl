---
title: "CLI 命令与环境变量参考"
linkTitle: "CLI 与环境变量"
weight: 10
description: "memctl 24 个子命令分组速查、中英/JSON 自描述帮助系统、环境变量优先级与退出码规范。"
icon: "fa-solid fa-terminal"
search_keywords: ["CLI", "子命令", "环境变量", "help", "退出码", "AGENT_MEMORY_DIR"]
---

所有命令的全局入口格式为 `memctl <subcommand> [flags] [-- command...]`。除 `wrap` 透传 `--` 后的参数外，未知命令或参数统一返回用法错误（退出码 `2`）。

## 子命令一览

### 仓库初始化与受管读写

| 命令 | 关键参数 | 说明 |
| --- | --- | --- |
| `init [remote-url]` | `--confirm-private` | 初始化本地记忆仓库；提供远端 URL 时必须显式确认私有性与所有权 |
| `read <path>` | `--json` | 读取受管文件内容（须带扩展名）；`--json` 返回 `fileRevision`、到期隐藏数与 `relatedFiles` |
| `add <path>` | `--fact`, `--heading`, `--kind`, `--status`, `--until`, `--anchors`, `--index-summary`, `--json` | 锁内向小节末尾追加条目，拦截未锚定相对时间词、自动拼装元数据并幂等更新 `MEMORY.md` 索引 |
| `write <path>` | `--base REV`, `--stdin`, `--force-delete-event` | 校验修订基线并整文件原子写入与提交；默认保护 `kind: event` 与 30 天内到期条目 |

### 检索与会话上下文

| 命令 | 关键参数 | 说明 |
| --- | --- | --- |
| `entries` | `--q`, `--file`, `--project`, `--include-transcripts`, `--agent`, `--device`, `--from`, `--to`, `--limit`, `--offset`, `--json` | 只读检索已解析条目；`--q` 非空时启用中英文混合分词 BM25 排序 |
| `start` | `--agent`, `--sid`, `--stdin`, `--json`, `--agy` | 会话启动同步探测，注入精简指引、`MEMORY.md` 与当前项目预加载仪表盘 |
| `context` | 同 `start`，另支持 `--once` | 按会话去重的上下文注入；`--once` 控制同会话正文重复输出 |
| `pull` | `--agent`, `--sid`, `--stdin`, `--once` | 与 `start` 共用同步流程（可补推本地提交），保持 stdout 为空 |
| `tag` | `--agent`, `--sid` | 输出 `agent://<device>/<agent>/<sid>`；缺少稳定 SID 时失败退出 |
| `wrap` | `--agent`, `-- <cmd...>` | 运行前同步、注入会话环境变量、结束后尽力同步并透传被包装命令退出码与信号 |

### 同步、恢复与诊断

| 命令 | 关键参数 | 说明 |
| --- | --- | --- |
| `sync` / `end` | `--agent`, `--sid`, `--stdin`, `--transcript`, `--agy`, `--wait`, `--capture`, `--corpus-only` | Hook 路径触发后台同步并蒸馏当前会话日志；`--wait` 前台等待；`--capture` 接收人工直接编辑；`--corpus-only` 仅采集语料不写 Git（供 `PreCompact` 使用） |
| `resolve` | `--json`, `--apply FILE --conflict ID`, `--abort --conflict ID` | 查看多阶段变基冲突快照、应用解决文件或中止解决过程 |
| `recover` | `--status`, `--rollback` | 查看或回滚未完成的受管写入 WAL 事务 |
| `doctor` | `--json`, `--fix`, `--workspace DIR`, `--telemetry`, `--days N` | 检查断链、孤立文件、入口/主题膨胀、近似重复、假设过期（`STALE_HYPOTHESIS`）、冲突候选、代码锚点漂移（`STALE_CODE_ANCHOR`）与本地检索遥测；`--fix` 仅执行确定性修复 |

### 整理（Dreaming）、界面与宿主接入

| 命令 | 关键参数 | 说明 |
| --- | --- | --- |
| `dream` | `--prepare`, `--propose --stdin`, `--list`, `--show`, `--apply`, `--include-all-files`, `--project` | 本地跨会话提炼、静态基线归并与提案生成（5 种模式互斥）；`--apply` 确认提交 |
| `ui` | `--port`, `--no-open`, `--readonly` | 启动本地 Web 控制台（默认 `127.0.0.1:18420`） |
| `install` | `[agent...]`, `--all`, `--dry-run`, `--status` | 探测 12 个宿主状态与 MCP 注册命令，或预览/应用版本匹配的接入配置 |
| `mcp` | `--agent`, `--sid` | 启动 stdio JSON-RPC MCP 服务（暴露 6 个记忆与整理工具） |
| `dsh` | `plugin-path` / `plugin-dir` | 将内嵌 `memctl-dsh` 写到状态目录并输出绝对路径 |
| `pi` | `plugin-dir` | 将内嵌 `memctl-pi` 展开到状态目录并输出稳定绝对目录 |

### 工具与帮助

| 命令 | 关键参数 | 说明 |
| --- | --- | --- |
| `update` | `--check` | 检查或从 GitHub Releases 下载并原子替换当前二进制 |
| `help` | `[command]`, `--lang en\|zh`, `--json` | 输出概览、单命令页或 `schemaVersion: 1` 的 JSON 目录（不访问仓库/网络） |
| `version` | 无 | 输出版本与构建信息 |

## 面向 Agent 的自描述帮助

`memctl help` 专为无仓库、无 Git、无网络的干净环境设计：

```bash
memctl help                   # 输出概览、规则、命令分组、环境变量与退出码
memctl help write             # 单命令完整契约（等价于 memctl write --help）
memctl help --json            # schemaVersion 1 机器可读命令目录
memctl help --lang zh         # 强制中文帮助文本（也可用 MEMCTL_LANG=zh）
```

帮助语言按 `--lang` → `MEMCTL_LANG` → `LC_ALL`/`LC_MESSAGES`/`LANG` → 英文选择；仅本地化说明文本，JSON 键名、错误码与退出码保持英文。

## 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `AGENT_MEMORY_DIR` | `~/memory` | 记忆仓库目录（规范化为绝对路径） |
| `AGENT_MEMORY_STATE` | `~/.agent-memory` | 本机运行状态、缓存与提案目录（不改变仓库互斥锁位置） |
| `AGENT_MEMORY_BACKGROUND` | 开启 | 设为 `0`/`false`/`off`/`no` 时禁用写入或 Hook 后的后台同步派生 |
| `AGENT_MEMORY_CORPUS` | 开启 | 设为 `0`/`false`/`off`/`no` 时禁用会话日志蒸馏与补扫 |
| `AGENT_MEMORY_AGENT` | `unknown` | 默认 Agent 名称（`--agent` 参数优先） |
| `AGENT_MEMORY_DEVICE` | 系统主机名 | 覆盖设备标识 |
| `AGENT_MEMORY_SID` | 无 | 显式传入会话 ID |
| `MEMCTL_LANG` | 无 | 帮助文本语言（`en` 或 `zh`） |

此外，CLI 的 SID 回退链按顺序读取 `DSH_HOOK_SESSION_ID` → `DSH_SESSION_ID` → `PI_SESSION_ID` → `DELTA_CURRENT_THREAD_ID`，最后在指定 `--stdin` 时读取 Hook JSON 中的会话字段。

## 退出码

- `0`：成功（`doctor` 仅存在 `warning`/`info` 级别诊断时同样返回 `0`）。
- `1`：运行时、仓库、基线、权限、网络或恢复失败（`--stdin` Hook 路径为避免阻断宿主会保持以 `0` 退出）。
- `2`：未知子命令、未知选项、缺少必填参数或无效的 `--lang` / 帮助主题。
