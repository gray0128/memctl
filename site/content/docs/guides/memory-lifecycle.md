---
title: "记忆生命周期与保护守卫"
linkTitle: "记忆生命周期"
weight: 20
description: "基于内容分类（state / event / procedural）、时效隐藏与 30 天删除闸门、历史事件防篡改守卫和待复核假设机制管理长期记忆。"
icon: "fa-solid fa-hourglass-half"
search_keywords: ["lifecycle", "state", "event", "procedural", "until", "EVENT_PROTECTED", "DELETION_DEFERRED", "hypothesis"]
---

`memctl` 不把时间线变更日志直接写进每轮加载的正文，而是将历史演进交给 Git 提交记录，并在正文只保留「当前仍然成立的事实」与受保护的历史事件。

## 三类记忆与可信度标记

| 分类 / 属性 | 典型内容 | 写入与更新方式 | 保护与清理机制 |
| --- | --- | --- | --- |
| `kind: state`（默认） | 用户偏好、环境配置、项目现状、当前架构约定 | 就地改写同一条目，不保留「以前是……现在是……」对照 | 可正常修改、移动或删除 |
| `kind: procedural` | 多步排障配方、构建验证命令、带 `DetailLines` 的操作指引 | 随流程演进就地改写或追加 2 空格缩进子块 | 与普通条目一致，修改时保留或按块替换子块 |
| `kind: event` | 重大架构决策、发布节点、故障根因、迁移记录 | 追加带日期的条目，只增不改 | 受 **`EVENT_PROTECTED`** 代码级守卫保护，禁止静默删改 |
| `until: YYYY-MM-DD` | 临时约束、试用期配置、阶段性截止规则 | 写入时附带 `until` 元数据 | 到期后读取层隐藏；30 天内受 **`DELETION_DEFERRED`** 保护 |
| `status: hypothesis` | 首次观察到但尚未跨会话复现的规律或推测 | 写入时可选标为 `hypothesis`（默认 `verified`） | `doctor` 给出 `UNCONFIRMED_HYPOTHESIS` 告警，`dream --prepare` 置顶复核 |

> [!TIP] 分类判断准则
> 当一条事实未来失效后，你是否仍需要知道它曾经存在？需要则显式标记 `--kind event`；不需要则保持默认的 `state`。

## `kind: event` 防篡改守卫（`EVENT_PROTECTED`）

历史决策与事件条目在整文件重写或自动整理时最容易被误删或改写。`memctl` 在以下所有写入入口统一拦截对 `kind: event` 条目的删除、改写归一化事实正文、修改 `added` 日期或移除 `kind: event` 标记的操作，并返回 `EVENT_PROTECTED`（HTTP `409`）：

- CLI `memctl write` 与 MCP `memory_write`
- Web UI 条目编辑（`PATCH` / `DELETE /api/v1/entries/{id}`）与文件保存
- Dreaming 本地提案生成（`dream --propose`）与应用（`dream --apply`）

**例外与显式覆盖**：

- **跨文件原样迁移**：在同一事务或提案内把 `kind: event` 条目（事实正文、`added` 与 `kind: event` 均不变）从一个文件完整移动到另一个文件，系统予以放行。
- **人工强制删除**：确实需要清理误记的历史事件时，仅允许在 CLI 传入 `memctl write --force-delete-event`，或在 UI/API 显式确认后调用 `DELETE /api/v1/entries/{id}?forceDeleteEvent=true`。

## 时效性条目：到期隐藏与 30 天删除闸门

带有 `until: YYYY-MM-DD` 的条目按本地日期判定：

1. **到期前与当天**：在 `YYYY-MM-DD` 整天内，该条目及其 `DetailLines` 正常参与注入、读取和检索。
1. **次日零点起（读取层隐藏）**：
   - `start` / `context` 上下文注入、`entries` 检索、`GET /api/v1/entries` 与 Web UI 条目浏览自动隐藏已到期条目与关联的 `DetailLines`。
   - `read` / `memory_read` 保留顶层位置与原元数据，把顶层正文替换为固定占位符 `[已过期：…]` 并返回 `hiddenExpired` 计数；当你基于该投影整文件写回时，服务端会按磁盘顺序自动把占位符还原为原始文本与 `DetailLines`（若伪造或篡改占位符则返回 `INVALID_ARGUMENT`）。
   - **磁盘文件与 Git 历史均保持不变**。
1. **30 天隐藏宽限期（`DELETION_DEFERRED`）**：
   - 从 `until` 次日起算 30 天内，任何写入、单条删除或 Dreaming 提案尝试删除或改写该到期条目，均会被 `DELETION_DEFERRED`（HTTP `409`）拦截，错误消息会写明允许物理删除的日期。
   - 满 30 天后，方可通过 UI 单条删除、受管写入或 Dreaming 提案（在固定 Diff 中人工确认）物理移除。
{.steps}

## `status: hypothesis` 待复核假设

对尚未充分证实的观察，可使用 `--status hypothesis` 暂存，避免未经验证的推断直接固化为长期定论：

```bash
memctl add notes/debug.md \
  --fact "某代理节点长连接在空闲 300s 后会被对端主动断开" \
  --status hypothesis \
  --until 2026-12-31
```

- 执行 `memctl doctor` 时，未到期的 `hypothesis` 条目会产生非阻塞告警 `UNCONFIRMED_HYPOTHESIS`（退出码仍为 `0`）。
- 执行 `memctl dream --prepare` 时，系统优先将未到期的 `hypothesis` 条目置顶召回至 `relatedExistingEntries`，提醒 Agent 结合新会话证据将其升级为 `status: verified` 或证伪删除。
