---
title: "系统架构与工作原理"
linkTitle: "系统原理"
weight: 10
description: "了解 memctl 的分层架构、启动注入与受管写入时序、内核 OFD 排他锁描述符继承以及有意非目标。"
icon: "fa-solid fa-diagram-project"
search_keywords: ["架构", "OFD", "flock", "WAL", "ExtraFiles", "时序图", "非目标"]
---

`memctl` 的设计目标是用确定性的操作系统原语（安全目录句柄、内核文件锁、原子落盘与 Git 提交）约束多 AI 宿主并发读写记忆时的不确定性，而不引入常驻后台守护进程或重型数据库。

## 分层架构

CLI、生命周期 Hook、MCP 服务与内嵌 Web UI 全部汇聚至单一的应用服务层（`internal/app`），确保所有通道执行一致的加锁、校验、解析与 Git 提交规则。

```mermaid
flowchart TB
    CLI["CLI 与 Hook 编解码 (cli / hookio)"] --> App["应用服务层 (internal/app：事务、同步、冲突、整理)"]
    MCP["MCP Stdio JSON-RPC (internal/mcp)"] --> App
    HTTP["内嵌 Web UI 与 HTTP/SSE (internal/server)"] --> App
    App --> Vault["Vault (os.Root 沙箱、行级 Markdown、投影)"]
    App --> Lock["Lock (.git/memctl.lock 内核排他锁)"]
    App --> State["State (WAL 事务日志、冲突快照、提案)"]
    App --> Git["Git 调度器 (受限环境 + ExtraFiles)"]
    App --> Corpus["Corpus (9 类宿主日志蒸馏与脱敏)"]
    Vault --> Repo["独立记忆工作树 (~/memory)"]
    Git --> Repo
    Git --> Remote["经确认的私有远端"]
```

- **单一加锁职责**：只有应用服务层负责申请仓库排他锁；Markdown 解析器、Git 引擎与文件写入器均不自行递归加锁。
- **不绑定项目工作区**：通过检查 `git rev-parse --show-toplevel` 与根 `MEMORY.md` 验证仓库身份，拒绝把业务工程工作区误初始化为记忆仓库。

## 会话启动注入时序

`memctl start` 在宿主严格超时预算内完成快速同步探测与上下文组装；遇锁忙或断网时自动降级，绝不阻塞 Agent 启动。

```mermaid
sequenceDiagram
    autonumber
    participant Host as AI 宿主
    participant CLI as memctl start
    participant App as App 应用层
    participant Syncer as 同步探测
    participant Vault as Vault / Git 快照

    Host->>CLI: SessionStart (Hook JSON / 环境变量，限额 1 MiB)
    CLI->>App: 解析会话身份、cwd 与设备标签
    App->>Syncer: 快速同步探测（锁忙或断网时跳过，不阻塞）
    App->>Vault: 读取 MEMORY.md（受 200 行 / 25 KiB 与索引折叠约束）
    App->>Vault: 预加载匹配当前项目 cwdBase 的 notes/ 笔记
    App-->>CLI: 组装上下文与来源标签模板
    CLI-->>Host: 输出宿主格式上下文（如 hookSpecificOutput / injectSteps）
```

## 内核排他锁与描述符继承

仓库互斥锁固定位于实际 Git 目录下的 `memctl.lock`（不受 `AGENT_MEMORY_STATE` 覆盖影响）：

- **绑定打开文件描述（OFD）**：在 Unix 使用 `flock`，在 Windows 使用 `LockFileEx`，避免进程级记录锁在同进程关闭任意副本描述符时意外解锁。
- **描述符继承（`ExtraFiles`）**：调用 `git` 子进程时把锁文件描述符透传给子进程，防止父进程在子进程尚未退出时提前释放锁造成索引损坏。
- **PID 仅作诊断**：系统不依赖状态文件中的 PID 判定锁是否有效，彻底避免进程崩溃或 PID 复用引起的误判。

## 受管写入事务与后台派生

1. **受管写入（`add` / `write`）**：获取仓库锁 → 校验工作树干净（存在未登记变动时返回 `EXTERNAL_CHANGES`）→ 基线比对与守卫校验（`REVISION_MISMATCH` / `EVENT_PROTECTED` / `DELETION_DEFERRED`）→ 写入 WAL（`.git/memctl/transactions/<tx-id>.json`）→ 临时文件写入、`fsync`、原子 `rename` → Git 精确暂存并提交（附带 `Agent:`、`Session:`、`Session-Origin:`、`Device:` trailers）。
1. **独立后台同步**：本地提交成功后，在 Unix/Windows 平台派生脱离开终端的非交互后台进程执行 `fetch` / `rebase` / `push`（可通过 `AGENT_MEMORY_BACKGROUND=0` 关闭）。后台同步失败不回滚已提交的本地记录。
{.steps}

## 明确的非目标

为保持工具边界清晰与安全可验证，以下能力按设计排除：

- **多仓库聚合**：每次命令只绑定一个记忆仓库，不自动合并多个所有者的记忆。
- **凭据管理**：不存储、不生成、不复制 Git/SSH 或模型 API 凭据；不安装自己的凭据提示界面。
- **多用户与公网服务**：Web UI 仅绑定 `127.0.0.1`，不提供账号体系、角色隔离或公网鉴权。
- **内置模型或系统守护进程**：不内置 LLM 调用，不安装 `launchd`、`systemd` 或 Windows 服务。
- **逐 hunk 应用提案**：Dreaming 提案按整份 Diff 审阅确认；部分采纳需通过普通受管编辑或重新生成提案完成。
- **对外部绕过写入的互斥**：文件锁只协调走 `memctl` 受管入口的进程，不拦截手动编辑器或原生 `git` 命令。
