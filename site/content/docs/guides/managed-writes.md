---
title: "受管写入、同步与冲突恢复"
linkTitle: "受管写入与同步"
weight: 10
description: "理解 memctl add 与 write 的并发模型、WAL 预写日志、本地与远端同步解耦，以及冲突解决与事务恢复。"
icon: "fa-solid fa-code-commit"
search_keywords: ["add", "write", "sync", "resolve", "recover", "REVISION_MISMATCH", "EXTERNAL_CHANGES"]
---

当多个 AI 宿主或人类开发者共用同一记忆仓库时，直接覆盖文件会导致已保存的更新静默丢失。`memctl` 的所有修改（CLI、MCP、Web UI 与 Dreaming 应用）共用同一套仓库排他锁与受管事务，避免并发写入互相踩踏。

## 日常追加 vs 整文件受管写入

| 维度 | `memctl add` / `memory_append` | `memctl write` / `memory_write` |
| --- | --- | --- |
| 适用场景 | 新增单条记忆到指定文件与小节 | 改写现有条目、整理结构或重排多个小节 |
| 基线要求 | **无需预先读取 `fileRevision`**，在排他锁内直接合并追加 | **必须携带读取时返回的 `--base <fileRevision>`**（新建文件传 `absent`） |
| 并发行为 | 锁内串行排队追加，无基线假冲突 | 锁内重验基线，文件已被他人改动时返回 `REVISION_MISMATCH` |
| 索引联动 | 若目标非 `MEMORY.md` 且索引缺少指向它的 `[[...]]` 链接，同事务幂等追加到 `MEMORY.md` `## Index` | 按传入原文写入，不自动改写其他文件 |
| 元数据拼装 | 服务端自动拼装 `[source: ...; added: YYYY-MM-DD]` 及可选 `until`/`kind`/`status` | 保留写入原文中的元数据，同时强制检查守卫规则 |

> [!TIP] 默认优先使用 `add` / `memory_append`
> 仅新增一条事实或决策时，始终优先使用 `memctl add` 或 MCP `memory_append`。它省去预读往返，能彻底避免多 Agent 同时写不同新条目时的 `REVISION_MISMATCH`。

## 遭遇 `REVISION_MISMATCH` 时如何恢复

1. 重新调用 `memctl read <path> --json`（或 MCP `memory_read`）取得最新的 `rawContent` 与 `fileRevision`。
1. 将你的待写入改动合并进最新 `rawContent`。
1. 携带新的 `fileRevision` 重新调用 `memctl write <path> --base <fileRevision> --stdin`。
{.steps}

## WAL 事务与本地提交

每次受管写入在修改目标文件之前，会在 `.git/memctl/transactions/<tx-id>.json` 记录受影响文件的前置镜像（Write-Ahead Log），再依次执行临时文件写入、`fsync`、原子 `rename` 与 Git 精确暂存提交（只暂存自身变更列表，绝不夹带无关文件）。

如果写入在落盘或提交中途因断电或进程被杀而中断，下次写操作会检测到未完成事务并返回 `RECOVERY_REQUIRED`。此时可执行恢复命令查看或回滚未完成事务：

```bash
memctl recover --status     # 查看挂起的事务状态
memctl recover --rollback   # 回滚未完成的受管写入事务
```

## 远端同步与串行外部编辑

### 本地提交与远端同步分离

- **断网不撤销本地提交**：受管写入与本地 Git 提交完成后即报告成功；随后尽力触发非交互后台同步（设置 `AGENT_MEMORY_BACKGROUND=0` 可关闭）。若此时离线或远端不可达，本地提交仍完好保留，远端状态标记为 `pending` 或具体原因。
- **前台显式同步**：需要等待推送完成时运行 `memctl sync --wait`。同步流程采用干净工作树上的 `fetch`、`rebase` 与 `push`，不使用 `force push`，也不使用 `autostash` 隐藏未提交改动。

### 接收人工直接编辑（`sync --capture`）

如果你习惯用文本编辑器直接修改 `~/memory` 中的文件，在发现未登记的改动（`staged`、`unstaged` 或 `untracked`）时，普通受管写入会返回 `EXTERNAL_CHANGES` 拒绝执行，以免误提交无关变更。

在暂停其他写入进程并确认工作树 `git diff` 无误后，执行显式捕获提交：

```bash
memctl sync --capture --wait
```

> [!WARNING] 不拦截外部绕过写入
> 内核排他锁只协调走 `memctl` 受管入口（CLI、MCP、UI）的进程，无法拦截编辑器或手动 `git` 命令。在编辑文件或人工维护 Git 历史期间，请先暂停自动同步。

## 多阶段冲突解决（`resolve`）

当 `sync` 遇到变基冲突时，`memctl` 暂停自动写入并生成不可复用的 `conflictId` 与三方冲突快照。你可以通过 Web UI 的「冲突解决」视图可视化合并，或通过 CLI 分阶段推进：

```bash
memctl resolve --json                                      # 查看当前冲突快照与 conflictId
memctl resolve --apply resolved.json --conflict <id>       # 提交当前阶段全部冲突文件的解决结果
memctl resolve --abort --conflict <id>                     # 中止冲突解决并恢复原状态
```

对于单个提交的审计回退，`memctl` 仅支持回滚当前可达历史中的单父提交；根提交与 merge commit 不支持自动回滚。
