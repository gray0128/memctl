---
title: "安全边界、错误码与契约"
linkTitle: "安全与错误码"
weight: 20
description: "了解 os.Root 路径信任边界、Git 环境变量白名单、稳定错误码语义以及核心 REST / SSE 契约。"
icon: "fa-solid fa-lock"
search_keywords: ["os.Root", "INVALID_PATH", "REVISION_MISMATCH", "EVENT_PROTECTED", "REST", "SSE", "凭据"]
---

`memctl` 假设记忆正文、Diff、远端返回与宿主会话内容均为**不可信数据**，并通过操作系统边界原语与结构化错误码隔离异常输入。

## 路径与文件信任边界

所有读写、移动、冲突解决与提案应用统一经由 `internal/vault` 的 `os.Root` 根句柄相对访问器执行，防止路径穿越与符号链接竞态替换：

- **强制根相对路径**：接收使用 `/` 分隔的根相对路径（且读取具体文件时必须带 `.md` 等真实扩展名）；拒绝空路径、绝对路径、`.` 或 `..` 段、NUL 字节、反斜杠、Windows 盘符、UNC 与设备名路径。
- **拒绝路径逃逸与别名写入**：不沿符号链接或 Windows reparse point 读取、遍历或写入；拒绝写入多硬链接文件；不自动创建缺失的父目录（目标父目录不存在时返回 `NOT_FOUND`）。
- **内部目录隔离**：`.git`、`.github`、嵌套仓库与 submodule 不属于可编辑记忆；仅 `memctl dream --init-workflow` 允许在仓库锁内创建或更新 `.github/workflows/memctl-dream.yml`。
- **内容限额**：默认限制 Hook stdin `1 MiB`、单文件文本 `2 MiB`、单次 JSON 请求 `8 MiB`、单次变更最多 `100` 个文件（总文本上限 `8 MiB`）。超限明确拒绝，不静默截断保存。

## 凭据与 Git 子进程隔离

`memctl` 复用宿主环境已有的 Git/SSH 认证机制（如 `SSH_AUTH_SOCK`、`~/.ssh/known_hosts`、系统钥匙串与 `GIT_ASKPASS`），不在仓库、日志、状态目录或提案中落盘任何密钥。

每次执行 Git 子进程时：

- **剔除仓库重定向变量**：剥离 `GIT_DIR`、`GIT_WORK_TREE`、`GIT_INDEX_FILE`、`GIT_OBJECT_DIRECTORY` 等环境变量，显式绑定当前记忆仓库。
- **白名单传递运行与身份环境**：只保留必要的代理、SSH/Askpass 凭据通道、用户 Git 配置通道与提交作者身份变量（`GIT_AUTHOR_*` / `GIT_COMMITTER_*`），防止后台同步派生丢失用户配置或改变提交身份。
- **非交互超时保护**：自动路径下的 Git 命令使用非交互模式与总截止时间，不自动接受未知 SSH 主机密钥。

## 稳定错误码参考

CLI `--json`、MCP `isError` 载荷与 Web UI HTTP API 共用同一套机器可读错误码：

| 错误码 | HTTP 状态 | 含义与常见触发原因 | 建议处理方式 |
| --- | --- | --- | --- |
| `INVALID_ARGUMENT` | `400` | 非法命令参数、枚举值（`kind`/`status`/`sort`）或无法匹配的过期占位符 | 按提示修正调用参数，不要原样重试 |
| `INVALID_PATH` | `400` | 绝对路径、含 `.` / `..`、目录路径、`.git` 内部路径或符号链接逃逸 | 改为带扩展名的根相对路径（如 `notes/topic.md`） |
| `AUTH_REQUIRED` | `401` | 请求缺少或携带了无效的 `X-Memctl-Token` | 重新打开或刷新当前 `memctl ui` 页面 |
| `ORIGIN_DENIED` / `READ_ONLY` | `403` | 浏览器来源不匹配，或服务运行于 `--readonly` 模式 | 确认同源访问，或关闭只读参数后重启 UI |
| `REMOTE_NOT_APPROVED` | `403` | 当前远端 URL 尚未经过 `--confirm-private` 确认 | 运行 `memctl init <url> --confirm-private` |
| `NOT_FOUND` / `NO_REPO` | `404` | 目标文件或父目录不存在，或记忆仓库尚未初始化 | 先确认父目录存在或执行 `memctl init` |
| `EXTERNAL_CHANGES` | `409` | 工作树存在未登记的本地修改或未跟踪文件 | 检查 `git status`，按需运行 `memctl sync --capture` |
| `OPERATION_ACTIVE` | `409` | 仓库存在未完成的 Git rebase/merge 等中间状态 | 先处理完 Git 状态或使用 `resolve` 解决冲突 |
| `RECOVERY_REQUIRED` | `409` | 存在上次异常中断遗留的 WAL 事务 | 执行 `memctl recover --status` 或 `--rollback` |
| `DELETION_DEFERRED` | `409` | 尝试删改仍处于 30 天隐藏宽限期内的已过期条目 | 等待提示日期到期后再执行清理 |
| `EVENT_PROTECTED` | `409` | 尝试静默删除或篡改 `kind: event` 历史事件条目 | 保留原历史事件，或显式使用 `--force-delete-event` |
| `PROPOSAL_STALE` / `CONFLICT_STALE` | `409` | 提案或冲突快照关联的仓库基线已过期 | 重新执行 `dream --prepare` 或获取最新冲突快照 |
| `REVISION_MISMATCH` | `412` | `write` / `PUT` / `PATCH` 携带的 `fileRevision` 已过期 | 重新调用 `read` 合并最新内容后再提交 |
| `LIMIT_EXCEEDED` | `413` | 输入正文或文件数超过契约限额 | 拆分文件或缩小变更体积 |
| `BUSY` | `503` | 仓库排他锁被其他写入方占用且重试超时 | 稍后重试；只读接口在无冲突时会自动回退读取快照 |
| `NETWORK_UNAVAILABLE` | `503` | 网络不可达或远端同步超时 | 离线不影响本地提交，恢复网络后执行 `memctl sync --wait` |

## REST API 与 SSE 失效模型

内嵌控制台通过 `/api/v1/*` 通信（全路径要求 `X-Memctl-Token` 头，未知 JSON 字段严格报错）：

- 写入并发控制使用 `If-Match: "<fileRevision>"`（新建文件用 `If-None-Match: *`）。
- 审计接口 `GET /api/v1/audit` 采用游标分页（默认 50 条、上限 200 条），`GET /api/v1/audit/{hash}/diff` 按需拉取单次提交文本差异。
- SSE 通道 `GET /api/v1/events` 由前端使用 `fetch` 流携带 Token 读取，仅发送 `vault.updated`、`sync.status`、`sync.conflict`、`dream.updated` 与 `resync.required` 等失效信号，不作为事实数据源。
