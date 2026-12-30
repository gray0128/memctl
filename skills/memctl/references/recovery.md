# 错误与恢复

## 退出码

| 退出码 | 含义 | 动作 |
| --- | --- | --- |
| `0` | 成功；Hook 模式下失败只写 stderr | 读取输出确认结果 |
| `1` | 稳定错误，stderr 含 `CODE: message` | 按错误码处置 |
| `2` | 用法错误 | 修正命令，不重试 |

带 `--stdin` 的 Hook 命令为避免阻塞宿主，失败也返回 `0`；以 stderr 和缓存状态判断结果。

## 错误码

| 错误码 | 含义 | 处置 |
| --- | --- | --- |
| `NO_REPO` | 仓库不存在或未初始化 | 请用户运行 `memctl init`，不自行创建仓库 |
| `NOT_FOUND` | 目标文件或路径不存在 | 确认仓库相对路径；新建文件要求父目录已存在 |
| `INVALID_PATH` | 绝对路径、越界路径或 Git 内部路径 | 改为仓库相对路径，不重试 |
| `LIMIT_EXCEEDED` | 超过单文件 2 MiB 或其他请求限额 | 拆分文件或缩短内容 |
| `REVISION_MISMATCH` | 写入基线已过期 | 重新读取、合并最新内容，重试一次 |
| `BUSY` | 仓库锁被占用 | 等待数秒重试一次；仍忙则报告，不删除锁 |
| `EXTERNAL_CHANGES` | 工作树存在未受管的改动 | 停止写入；请用户确认串行维护后用 `sync --capture`，或自行处理 |
| `OPERATION_ACTIVE` | 已有冲突或恢复操作在进行 | 先执行 `resolve --json` 或 `recover --status` |
| `CONFLICT_STALE` | 冲突快照已过期 | 重新执行 `resolve --json`，使用新的 `conflictId` |
| `RECOVERY_REQUIRED` | 存在未完成事务 | 执行 `recover --status`，必要时 `--rollback` |
| `GIT_FAILED` | Git 命令失败 | 报告原始原因，不盲目重试 |
| `IO_FAILED` | 文件或锁访问失败 | 检查权限与沙箱；沙箱内改用 MCP 通道 |
| `NETWORK_UNAVAILABLE` | 远端不可达 | 本地提交保留，稍后重试 |
| `AUTH_FAILED` | 凭据或认证失败 | 请用户修复凭据，不重试 |
| `NO_UPSTREAM` | 未配置上游 | 请用户配置远端与上游 |
| `NON_FAST_FORWARD` | 远端存在新提交 | 先执行 `sync --wait`；出现冲突则进入解决流程 |
| `TIMEOUT` | 操作超时 | 报告并确认没有遗留进程后再试 |
| `INVALID_ARGUMENT` | 参数格式非法、混用互斥通道，或 `fact` 含换行、手写 `[source:]`、未锚定相对时间词、可疑指令或未脱敏凭据 | 按错误提示修正参数，或将相对时间改写为明确日期 `YYYY-MM-DD`、具体版本号（如 `v1.2`）或传入 `--until` 后重试 |
| `DELETION_DEFERRED` | 试图替换或删除未满 30 天隐藏期的 `until` 到期条目 | 恢复该到期条目原行，等待隐藏期满后再清理 |
| `EVENT_PROTECTED` | 试图删除或篡改 `kind: event` 历史事件条目（跨文件原样迁移除外） | 恢复原事件条目并改为追加新条目；仅在用户明确要求强制删除时在终端加 `--force-delete-event` |
| `PROPOSAL_STALE` | 应用整理提案时目标文件基线发生冲突漂移（`targetDrifted: true`；仅其他文件变动或 `MEMORY.md` `## Index` 并发追加新链接不会使提案失效） | 重新执行 `dream --prepare` 与 `dream --propose` 生成新提案 |
| `UNSUPPORTED` | 当前平台或模式不支持 | 报告限制，不绕过保护 |

## 冲突解决

`memctl resolve --json` 返回当前阶段的 `conflictId`、`baseRevision`、`phase`，以及 `files` 中每个冲突文件的 `base`、`onto`、`replayed` 内容。

准备解决 JSON：

```json
{
  "baseRevision": "<resolve --json 返回的 baseRevision>",
  "resolvedFiles": [
    { "path": "MEMORY.md", "action": "put", "rawContent": "<完整新文本>" },
    { "path": "notes/old.md", "action": "delete" }
  ]
}
```

规则：

- `baseRevision` 必须非空，并取自当前阶段的 `resolve --json`；旧阶段的值不能复用。
- `resolvedFiles` 覆盖当前阶段全部冲突路径，不包含阶段外路径，每个路径只出现一次。
- `action` 为 `put` 或 `delete`；`put` 必须带完整 `rawContent`。
- apply 可能进入下一冲突阶段。重新查看、重新生成 JSON，并使用新的 `conflictId`。
- `--abort` 恢复原始 HEAD。不支持的冲突类型按输出提示交人工处理。

## 同步状态

- `remoteState`：`local_only`、`pending`、`running`、`synced`、`conflict`、`failed`。
- `localState`：`clean`、`external_changes`、`operation_active`、`recovery_required`。
- `pending` 或 `failed` 表示本地提交仍在，稍后重试即可；`conflict` 先解决再写入。
- `aheadCount`、`behindCount` 为 `null` 表示无上游或未知，不按 `0` 处理。

## 中断恢复

- 崩溃或强杀后先执行 `memctl recover --status`，不要直接写入或再次同步。
- `--rollback` 只回滚本工具记录的事务；文件在中断后被修改时拒绝覆盖并给出路径，交用户处理。
- 不手工删除 `memctl.lock`，不执行 `git reset --hard`。

## MCP 通道

- `memory_entries`（只读，标 `readOnlyHint: true`）：支持 `q`（跨文件路径、小节标题、条目正文与 `DetailLines` 的多字段分词 BM25、新鲜度与四档层级强度乘数 `gamma(e)` 排序）、`file`、`project`、`scope`（`all|active|archive`，默认 `all`）、`includeTranscripts`（同步检索最近 14 天本地会话摘要，返回 `transcriptHits`）、`includeRaw`、`agent`、`device`、`from`、`to`、`limit`、`offset`、`sid`。默认（`includeRaw: false`）返回紧凑投影 `CompactEntryPage`（`metadataFiltered: true`，含 `revision`、`items`、`total`、一跳关联邻居 `relatedFiles` 与可选 `transcriptHits`，省略 `rawLine`、`metadata`、`sources`、`addedDate`、`verifiedDate`、`anchors` 及默认 `kind`/`status`，保留 `factText`、`detailLines`、`until`、`kind: event` 与 `status: hypothesis`）；传 `includeRaw: true` 返回完整无损 `EntryPage`。它只做只读检索，不写仓库。
- `memory_read`（只读，标 `readOnlyHint: true`）：读取单个受管文件（缺省 `MEMORY.md`），支持可选 `heading` 或 `startLine`/`endLine` 切片读取、`includeRaw` 与 `sid` 遥测归因。默认（`includeRaw: false`）对 Markdown 文件过滤非围栏行的冗余溯源与默认枚举元数据（保留 `until`、`kind: event`、`status: hypothesis`、`[project: ...]`、自定义键与代码围栏），返回 `filePath`、`content`、`metadataFiltered`、可选 `hiddenExpired` 与一跳关联邻居 `relatedFiles`（非 Markdown 文件保持原文且 `metadataFiltered: false`），并刻意省略 `fileRevision` 防止过滤正文写回覆盖磁盘元数据；传 `includeRaw: true` 返回无损 `filePath`、`fileRevision`、`rawContent`、`hiddenExpired` 与 `relatedFiles`。整文件 `memory_write` 前须先执行不带切片参数的 `memory_read(includeRaw: true)`。
- `memory_append`（日常单条新增首选）：参数为必填 `path`、`fact` 及可选 `detailLines`、`heading`、`until`、`kind`、`status`、`anchors`、`project`、`indexSummary`、`sid`；无需预读 `fileRevision` 基线，服务端在排他锁内追加条目，活跃非 `MEMORY.md` 文件同事务幂等维护 `MEMORY.md` 的 `## Index`（冷归档跳过根索引挂接），并返回 `warnings` 与同文件 `conflictCandidates`。
- `memory_replace`（日常单条原位改写首选）：必填 `path`、`fact` 及 `entryId` 或 `targetRawLine` 之一，可选 `detailLines`（省略保留、`[]` 清空）、`until`（省略保留、`""` 清空）、`kind`、`status`、`anchors`（省略保留、`[]` 清空）、`verified`、`base`、`sid`；保留原 `added` 日期并去重追加新 `source`，拒绝基线 `kind: event`（`EVENT_PROTECTED`）与未满 30 天隐藏期的到期条目（`DELETION_DEFERRED`）。
- `memory_delete`（日常单条整块删除首选）：必填 `path` 及 `entryId` 或 `targetRawLine` 之一，可选 `reason`、`base`、`sid`；连带移除 `detailLines`，强制执行 `DELETION_DEFERRED` 与 `EVENT_PROTECTED`，不开放 `forceDeleteEvent`。
- `memory_write`（仅用于整文件多段重构或重排）：参数为 `path`、`base`（取自不带切片参数的 `memory_read(includeRaw: true)` 返回的 `fileRevision`，新建文件传 `absent`）、`content` 与可选 `sid`；不自动创建缺失父目录。
- `memory_dream_prepare` / `memory_dream_propose`：对应本地两阶段整理（`prepare` 支持 `project`、`maxBytes`、`includeAllFiles`、`sid`；`propose` 支持 `operations[]`（含 `archive_entries`、`reclassifyEventReason`、`userExplicitDirective`）、`reviewedSessionIndices` 或 `files[]` + `newMemories[]`）。MCP 不提供 `apply` 工具，提案由人工确认应用。
- 所有工具契约错误均通过 `isError: true` 与 `CODE: message` 返回，处置规则与 CLI 相同；通道是否可用及各宿主注册命令见 `memctl install --status` 末尾的 `mcp:` 块，或本机 Web UI「客户端接入」视图。
