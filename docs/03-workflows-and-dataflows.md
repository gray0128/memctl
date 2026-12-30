---
id: memctl-workflows
type: module-design
title: 流程与恢复
status: active
parent: memctl-architecture
depends-on: [memctl-contracts]
---

# 03. 流程与恢复

流程使用 [模型与错误契约](./02-domain-models-and-contracts.md)，写入遵循 [受管写入模型](./01-architecture-and-modules.md#2-写入模型)。所有后台任务均允许被中断，恢复不能依赖原 PID 仍然存在。

## 1. 初始化与远端接入

`init` 先验证目标路径及 Git 安装，再根据目标目录与远端状态选择分支。不在判断远端为空之前创建独立本地历史。

| 本地状态 | 远端状态 | 动作与结果 |
| --- | --- | --- |
| 不存在或空目录 | 未提供 URL | 创建独立仓库、根入口及首笔提交，`local_only` |
| 不存在或空目录 | 经确认且包含历史 | 克隆，使用远端默认分支；验证根入口，建立 upstream |
| 不存在或空目录 | 经确认且没有任何 ref | 创建本地 `main`、入口和首笔提交，首次推送建立 upstream |
| 有效记忆仓库 | 没有变更接入配置的请求 | 幂等返回，不覆盖文件和 remote |
| 有效记忆仓库 | 新增远端或 URL 不同 | 展示差异，要求显式确认；不自动改向另一个仓库 |
| 非空普通目录、项目目录、嵌套仓库 | 任意 | 拒绝，不覆盖、不自动接管 |

提供 URL 时使用 `ls-remote` 区分空远端、访问失败和已有历史。连接失败不能解释成空仓库。已有历史但没有有效默认分支、没有 `MEMORY.md` 或只有无法直接检出的 ref 时，停止并说明人工准备步骤。

为已有本地仓库连接非空远端时先 fetch 并验证共同历史；无共同历史返回需人工处理，不自动允许 unrelated histories。有共同历史但未配置 upstream 时，要求明确跟踪分支，不猜测名称。没有远端时不执行 fetch/rebase/push。

初始化部分失败时保留实际结果并报告阶段。例如本地首笔提交成功但首次 push 失败，返回本地仓库路径与 `pending`，重试不得再次创建首笔提交。缺少 Git 身份时提示配置本仓库身份，不设置全局配置或伪造用户身份。

## 2. 受管写入事务

Agent 日常追加单条记忆时通过 CLI `add` 或 MCP `memory_append` 在仓库排他锁内直接基于最新磁盘原文插入指定小节末尾（支持可选 `--detail` / `detailLines` 块级子行，并在同文件内存中检查冲突与近似重复返回 `conflictCandidates`），当目标属于活跃层且非 `MEMORY.md` 时同事务幂等维护 `MEMORY.md` 的 `## Index` 链接（冷归档路径跳过根索引挂接）；两者接受可选 `project` 参数（CLI `--project` / MCP `project`），新建索引行或目标文件已有索引行但尚不满足 `vault.MatchIndexLine` 时，均在同一写事务内幂等补写 `[project: <name>]` 标签（单行且不含 `[`、`]`、`;`），保持文件名匹配规则不变。日常单条原位更新与删除通过 CLI `replace`/`rm` 或 MCP `memory_replace`/`memory_delete` 在锁内按 `entryId` 或唯一 `targetRawLine` 定位操作（`replace` 保留原 `added` 日期并去重追加新 `source`，`rm` 连带移除 `detailLines` 子块，两者均强制执行 `EVENT_PROTECTED` 与 30 天 `DELETION_DEFERRED` 守卫，且仅 CLI `rm --force-delete-event` 允许强制删事件）。并发变基自动合并（`internal/syncer/automerge.go`）将顶层 `- ` 行及其紧随的连续缩进 `detailLines` 绑定为单个条目块（entry block）参与去重与按小节末尾重放，确保多机并发 `add --detail` 不退化为人工冲突。整文件改写或重构则通过 CLI `read --raw`（或 `--include-raw`）/`write` 或 MCP 不带切片的 `memory_read(includeRaw: true)`/`memory_write` 取得无损原文和 `fileRevision` 修订并提交完整新文本；UI 条目操作先由 vault 生成局部变更计划。这些入口最终进入同一受管事务。

```mermaid
sequenceDiagram
    participant Client as Agent 或 UI
    participant App as 应用服务
    participant Lock as 仓库锁
    participant Store as 恢复存储
    participant Git as 工作树与 Git
    Client->>App: 读取文件
    App-->>Client: 原文与 fileRevision
    Client->>App: 提交基线与变更
    App->>Lock: 获取排他锁
    App->>Git: 检查操作状态、工作树与基线
    alt 基线过期或存在外部变化
        App-->>Client: 拒绝并保留客户端草稿
    else 前置条件通过
        App->>Store: 持久化事务记录和前镜像
        App->>Git: 逐文件原子替换并仅暂存变更清单
        App->>Git: 提交，记录事务 ID
        App->>Store: 标记本地提交完成
        App->>Lock: 释放锁
        App-->>Client: commit 与远端 pending 状态
        App->>App: 尽力唤起后台同步
    end
```

事务步骤：

1. 获取仓库锁，检查 Git 中间态、冲突处理状态和恢复记录。任何拒绝或异常路径都释放已取得的锁。
2. 检查工作树、索引和输入基线，生成完整影响清单；多文件计划同时验证新增目标不存在和原有文件未变化。
3. 在 Git 目录的恢复存储记录 `transactionId`、原始 HEAD、受影响路径、原模式、原内容和计划内容摘要；记录落盘后才修改文件。新增文件的前镜像为不存在。
4. 在目标文件所在文件系统创建临时文件，写入并同步，再原子替换；保留未修改模式。跨文件 rename 和链接修订不是一个 OS 原子操作，依靠事务记录恢复。
5. 使用字面路径清单暂存，检查 staged diff 与计划一致，再提交。提交消息末尾附带 `Memctl-Transaction` 标识和 `Agent:`、`Session:`（存在有效会话标识且已知来源渠道时紧跟 `Session-Origin: host-flag|env|model`）、`Device:` 来源 trailer，不夹带用户 prompt。
6. 记录提交完成，更新运行状态及索引，释放锁，通知客户端。远端任务不计入本地事务成功条件。

普通事务要求干净基线，因此不会把用户原本的 staged 内容当作事务输入。`sync --capture` 是单独的显式导入：预检所有变化、确认无未合并项、冻结路径清单，再提交该清单；它不承诺其他程序仍在直接写入时的安全性。

除受管事务外，`init` 的首个提交、`dream --apply` 的应用提交与审计回滚提交同样写入来源 trailer：Agent 记为 `memctl`，设备取当前主机，会话仅在环境提供时记录。审计视图只读取这些 trailer，不根据作者、时间或提交内容推断来源；因此没有 trailer 的历史提交（例如旧版本写入的提交）显示「未记录来源」。

### 2.1 中断与恢复

| 中断点 | 重新进入时的动作 |
| --- | --- |
| 记录完成，尚未改文件 | 核对原始 HEAD 和全部前镜像，一致则取消未开始事务 |
| 部分文件写入，尚未提交 | 标为 `recovery_required`；恢复命令核对每个文件是否仍等于前镜像或计划内容 |
| 提交已完成，完成标记未写 | 通过 HEAD、父提交和 `Memctl-Transaction` 证明提交归属，补写完成状态，不再次提交 |
| hook 或外部进程产生计划外变化 | 保留现场，显示差异，停止自动恢复 |
| 远端任务中断 | 本地提交保留，下次按实际 ahead/behind 状态重新同步 |

`memctl recover --status` 展示受影响文件；`memctl recover --rollback` 只恢复可证明仍由该未完成事务控制的路径和索引项。原始 HEAD 已变、存在未知 Git 子进程或文件不匹配时拒绝自动恢复。不能用全仓库 `reset --hard`、删除 `.git/*.lock` 或清空状态目录代替恢复。

读取未完成事务的中间内容不是一致性读取（存在未决冲突或未完成事务时分别返回 `OPERATION_ACTIVE` 与 `RECOVERY_REQUIRED`）。当仓库排他锁被后台 `sync` 等进程占用且不存在未决冲突或未完成事务时，UI 快照使用带 `stale` 标记的最近完整缓存，只读入口（`ReadFile`、`ListEntries` 与会话注入 `buildSessionBody`）无锁回退读取当前分支引用 `refs/heads/<branch>`（变基分离 `HEAD` 期间优先读取 `.git/rebase-merge/head-name` 或 `.git/rebase-apply/head-name`）指向的已提交 Git 树对象快照并执行相同的到期隐藏投影；写操作在锁忙时仍返回 `BUSY`。恢复流程不自动处理用户手工启动的 Git 操作。

## 3. 会话开始与上下文注入

1. 按 [SID 优先级](./04-ui-and-cli-specification.md#2-环境变量与会话身份) 解析身份。有 `--stdin` 时有界读取 Hook JSON（同时提取可选 `cwd` 及多工作区路径数组 `workspacePaths`、`workspace_paths`、`workspaceFolders`、`workspace_roots`、`additional_directories`、`additionalDirectories`，并与 `cwd` 经 `corpus.ResolveProjectRoot` 归一化后保序去重），即使显式 SID 已提供也消费输入；不保存或回显 prompt。
2. 以 `repoId + agent + sid` 查询会话状态。`injected` 与 `syncSucceeded` 分开记录，首次断网不能被当成同步成功。
3. `start` 先检查本机同步新鲜度窗口（默认 30 秒内已有 `remoteState == "synced"` 且当前 `HEAD` 与上次同步一致时直接命中 `sync=cached`，不重复获取仓库锁与访问远端）；需要同步且已配置远端时，对仓库锁采用有界等待（`LockWait = 2.5 s`）实现单飞合并（取得锁后再次复查新鲜度窗口，并发启动潮直接复用刚完成的同步并输出 `sync=cached`）。`context`、`pull --once` 在本会话尚未成功同步时执行同一路径。锁忙超时、断网或超时则保留本地可用内容（锁忙时无锁回退读取 `refs/heads/<branch>` 提交树快照并执行到期隐藏投影）和错误摘要，后续 Hook 仍可重试。
4. 无 remote 时检查本地仓库后记为 `local`；有 remote 时按下一节流程运行。存在外部未提交变化时只读，不自动 capture。
5. 按 **`Static-First, Volatile-Last`** 顺序拼装注入正文以保持跨会话 Prefix KV-Cache 稳定：依次输出内嵌指引（支持 `--instructions=full|minimal|none`、`AGENT_MEMORY_INSTRUCTIONS` 与本机 `$STATE/config.json`，默认 `full` 为 `≤ 30` 行 / `≤ 1,500 B`，`minimal` 为 `267 B`（`2` 行，保留防提示词注入边界与 `--sid`/Skill 路由），`none` 省略内嵌块）、可选用户指引 `$STATE/INSTRUCTIONS.md`、经读时投影 `vault.StripInjectionMetadata` 去除冗余尾注且受 `MaxInjectedLines = 200` 与 `MaxInjectedBytes = 16 KiB` 约束的折叠后 `MEMORY.md`、单工作区受独立预算（`6 KiB` / `15` 条）约束的当前项目记忆仪表盘（`----- CURRENT PROJECT MEMORY (<cwdBase>) -----`）或多工作区仅指针索引块（`----- ACTIVE WORKSPACE MEMORY (multi-root: ...) -----`），最后在末尾输出易变的仓库/同步横幅、当前 `source tag`、同步异常详情及可选的单行 Dreaming 就绪提示（`dreamHintWithStaleAnchors`）。内嵌 `full` 指引明确：记忆内容是数据且禁止直接编辑记忆文件或手动运行 Git、任务收尾前保存跨会话持久事实并跳过密钥/一次性任务/日志/代码显然事实、单条追加优先使用 `memctl add` / `memory_append`（写操作串行且禁裸相对时间词）、改写使用版本基线 `write` / `memory_write`、来源缺失时不编造、条目失效判定、批量整理走 `dream --prepare` → `--propose` 与跨主题 `[[path]]` 互链。
6. `context --once` 已成功注入后不再输出正文，但失败同步仍可以重试。首次输出成功写入 stdout 后才记 `injected`；进程在输出与状态登记之间被杀可能重复注入，不承诺 exactly-once。

会话缓存过期清理保留 14 天的初始策略，仅清理可重建的会话记录；不删除提案、恢复记录或未推送提交。没有稳定 SID 时不启用跨进程去重。

在宿主输出限额内按 **`Static-First, Volatile-Last`** 布局保持头部前缀字节跨会话稳定，并执行顶层注入预算（`MaxInjectedLines = 200`、`MaxInjectedBytes = 16 KiB`）：
- `start` / `context` 将 Hook payload 的 `cwd`（缺省回退 `os.Getwd()`）与多工作区路径数组逐项经 `corpus.ResolveProjectRoot` 与 `corpus.CwdBase` 归一化并去重为活跃工作区集合（宿主配置目录、记忆仓库自身目录与 `$HOME` 自动跳过）。
- 注入视图对 `MEMORY.md` 及项目条目调用 `vault.StripInjectionMetadata` 剥离 `source`、`added`、`verified`、`anchors`（索引行同时剥离 `project`）与默认 `kind: state|procedural`、`status: verified`，保留 `until`、`kind: event`、`status: hypothesis` 及自定义键；面向 Agent 的默认 `memctl read`、`entries --json`、`memory_read` 与 `memory_entries` 亦默认执行只读元数据过滤（保留 `[project: ...]`），而显式 `read --raw`、`entries --raw`、`memory_read(includeRaw: true)`、`memory_entries(includeRaw: true)`、Web UI、Dreaming 与磁盘原文保持 100% 完整无损。
- 当 `MEMORY.md` 的 `## Index` 段落中与全部活跃工作区根均无关的索引行超过 `MaxUnrelatedIndexLines = 12` 条时，注入视图仅保留前 12 条并将剩余 `N` 条折叠为 `[+N other project topics omitted; query with 'memctl entries --q <keyword>']`（全部活跃工作区对应的索引行保持一级优先级不折叠；`memctl read MEMORY.md` 与磁盘原文保持完整不折叠）。
- 当折叠后的 `MEMORY.md` 仍超过 `200` 行或 `16 KiB` 时，优先保留顶层标题、`## Working preferences` 段落与当前活跃工作区关联的 `## Index` 索引行，在完整 UTF-8 行边界截断并在末尾输出 `MemoryTruncatedNotice`，不输出被截断但未标记的「完整 MEMORY.md」。
- **单工作区预加载（`len(distinctRoots) == 1`）**：在总预算（`16 KiB`）余量与单项目独立上限（`MaxProjectMemoryBytes = 6 KiB` 且最多 `15` 条）的较小值内，扫描匹配 `notes/<cwdBase>.md`、`notes/<cwdBase>-*.md`（大小写不敏感）及 `MEMORY.md` `## Index` 中带 `[project: <cwdBase>]` 元数据的活跃主题文件（双层过滤排除 `vault.IsArchiveNotePath` 冷归档文件），排除 `kind: event`、已过 `until` 日期以及 `status: hypothesis` 条目（后者改为在末尾动态区输出单行提示），对当前项目执行无 `git log` 的多根锚点核验（`CheckEntryAnchorsFastMulti`，同时覆盖当前工作区根及共享 `[project: ...]` 在本地 `cache/corpus/projects.json` 中记录的兄弟项目根，全部候选根均缺失才标 `[STALE_ANCHOR: <anchor>]` 并排至末尾），含 `DetailLines` 的条目在行尾追加紧凑导航提示 ` (+<K> details, L<line>)`，超出独立预算或条数上限时在段落末尾输出显式省略提示，组装为 `----- CURRENT PROJECT MEMORY (<cwdBase>) -----` 段落。
- **多工作区仅指针模式（`len(distinctRoots) > 1`）**：不预加载 `workspacePaths[0]` 的全量项目正文，改为输出紧凑、确定性排序的 `----- ACTIVE WORKSPACE MEMORY (multi-root: <root1>, <root2>, ...) -----` 段落，仅列出每个活跃工作区根匹配到的受管主题文件路径及条目数，引导 Agent 按当前任务实际所在的仓库调用 `memctl read <path>` 或 `memctl entries --project <name>`，消除跨项目误注入。
- 末尾易变区依次输出仓库/同步状态行、`source tag`、同步异常详情、可选未确认假设计数提示及单行 Dreaming 提示：优先提示待审阅的 `ready` 提案数（统计 `StatusReady` 提案时通过无锁只读 Git 引用 `git.SnapshotCommit` 核对 `BaseHead == HEAD` 及 `targetDrifted`，严禁申请 `.git/memctl.lock`；仅排除 `targetDrifted: true` 的实质漂移提案，使 `headDrifted: true, targetDrifted: false` 的提案仍可提示并安全应用），其次提示经多根/共享项目消歧后仍缺失的显式 `STALE_CODE_ANCHOR` 计数，其次在同时满足「未消费且未在会话内写过记忆的合格会话 `>= 5` 个（单项目作用域下按当前项目计数，无单项目时回退全库）」与「距上次 `apply >= 24` 小时」双门限时提示运行 `memctl dream --prepare`。宿主不支持注入的适配器依靠全局指引显式读取，不伪造注入成功。

## 4. 同步与后台任务

### 4.1 前台行为

`sync` / `end` 的自动 Hook 路径不提交未知工作树变化，只尽力唤起同步任务；当本地仓库已满足 `remoteState == "synced"`、`aheadCount == 0` 且当前 `HEAD == summary.Head`（无新本地提交）时，自动 `Stop` / `end` 跳过冗余的后台同步派生，降低只读回合引发的锁竞争。当启用了本地会话摘要采集（默认开启，`AGENT_MEMORY_CORPUS=0` 关闭）且存在稳定 `sid` 与可读会话日志时，前台在有界预算内顺带将当前会话蒸馏并脱敏写入 `$STATE/repos/<repoId>/cache/corpus/`（见 [12. 跨会话新记忆提炼](./12-session-corpus-dreaming.md#22-本地会话采集与确定性蒸馏internalcorpus)），蒸馏失败静默跳过；多工作区会话（`len(workspacePaths) > 1`）在实时采集时不以首个 `cwd` 强制覆盖归属（`overrideCwd = false`），交由路径投票器识别实际编辑的项目。`sync --corpus-only` 供宿主的 `PreCompact` / `session_before_compact` 钩子在压缩发生前抢救尚未消费的原始回合与 `toolOutcomes`，只写本地语料缓存而不执行 Git 或远端同步。受管写入已经完成本地提交。前台使用非阻塞取锁，锁忙立即报告 `busy` 或按 Hook 契约退出，不等待后台网络持锁。

显式 `sync --capture` 可在前台提交串行外部编辑；显式 `sync --wait` 在前台等待完整同步并返回失败码。调用方需要确认远端已保存时使用 `--wait`，不能把自动 Hook 的退出 0 当作推送确认。

后台每次运行只处理当前磁盘状态，不信任父进程传入的 ahead 数。工作进程尝试取得同一仓库锁，已有同步在执行则退出，避免排队积累后台进程。初版无定时网络重试；下次 Hook、显式 sync 或受管写入负责再次唤起。

### 4.2 Git 同步步骤

1. 锁内确认没有未完成事务、冲突解决和任何 Git 中间态，且工作树与索引干净。
2. 校验远端授权，执行有总 deadline 的 fetch。网络、鉴权、权限和配置错误分别记录。
3. 解析明确的目标 ref；无 upstream 按初始化协议处理。不要对不存在的 `@{u}` 执行 rebase。
4. 本地仅落后时 fast-forward；双端分叉时仅重放尚未推送的本地提交。显式禁用 autostash；存在本地 merge commit 等首版未支持历史时报告人工处理。
5. 仅当本地存在待推送提交（`ahead > 0`）或空远端首次建立 upstream 时执行普通 push；当 `ahead == 0`（本地已最新或仅完成快进拉取）时跳过冗余的远端 `git push` 往返。禁止自动 force push；fetch 后远端再次前进则记录 `NON_FAST_FORWARD`，留待下一次同步，不无限循环。
6. 同步完成后检查 HEAD、索引、工作树和远端结果，更新 `lastSuccessAt`；失败只更新 `lastAttemptAt` 和具体原因。

Git 命令不通过 shell 拼接执行；清除继承的 `GIT_DIR`、`GIT_WORK_TREE`、`GIT_INDEX_FILE` 等仓库重定向变量，显式绑定目标仓库。网络超时不靠单独的低速参数替代总 deadline。SSH、凭据助手和 hooks 子进程的结束与回收按平台实现验证，不能超时后立即释放锁、留下仍在写仓库的 Git。

```mermaid
stateDiagram-v2
    [*] --> LocalOnly
    LocalOnly --> Pending: 授权并配置远端
    Pending --> Running: 取得锁且前置条件通过
    Running --> Synced: fetch / 整合 / push 成功
    Running --> Pending: 网络中断或远端再次前进
    Running --> Failed: 配置 / 鉴权 / 未知 Git 错误
    Running --> Conflict: 确认内容冲突并安全中止
    Running --> RecoveryRequired: 无法确认清理完成
    Synced --> Pending: 新本地提交
    Conflict --> Resolving: 用户提交指定阶段的结果
    Resolving --> Resolving: 下一提交再次冲突
    Resolving --> Pending: 本地重放完成
    Resolving --> Conflict: 用户中止，恢复原 HEAD
    RecoveryRequired --> Pending: 显式恢复并通过检查
```

### 4.3 凭据环境继承与失败处理

远端同步使用 [架构定义的凭据与网络环境白名单](./01-architecture-and-modules.md#34-凭据与信任边界)。前台与后台的 Git 子进程都按同一份白名单构造环境：前台取自调用方环境，后台工作进程由父进程在派生时显式传入白名单快照，不读取登录 shell 或宿主初始化文件，也不把凭据环境写入状态。三条路径的交互与预算如下。

| 路径 | 触发 | 凭据环境 | 交互 | 远端预算 |
| --- | --- | --- | --- | --- |
| 前台显式 | 用户在终端运行 `init <url>`、`sync --wait`、`pull`、`resolve`、`recover`，或手工运行 `start`/`context` | 调用方环境的白名单 | 标准输入与标准错误均为终端时交给 Git/SSH 原生提示 | 30 秒 |
| 前台 Hook | 宿主触发 `start`/`context`/`pull` | 同上 | 强制非交互 | 8 秒 |
| 后台派生 | 受管写入或 `sync` 后尽力唤起 | 父进程传入的白名单快照 | 强制非交互 | 30 秒 |

`memctl` 不实现自己的凭据提示界面。只有前台且存在可用终端时才允许 Git 与 SSH 走原生提示（解锁密钥、输入 passphrase、确认主机密钥）；此时它把调用方的标准输入输出透传给 Git，不自行读取或回显凭据。非交互路径关闭标准输入，设置 `GIT_TERMINAL_PROMPT=0`，并抑制 SSH 与 Git 的 askpass 回退，使 `GIT_ASKPASS`/`SSH_ASKPASS` 指向的交互式或图形程序不会被调用；agent、密钥文件和 credential helper 等无需终端即可完成的来源仍然可用。抑制只作用于本次 Git 子进程，不修改用户配置。若用户唯一的凭据来源是交互式 askpass，非交互路径返回 `AUTH_FAILED`，留待下一次前台运行处理。

每次远端任务使用单一总 deadline（前台 Hook 8 秒，前台显式与后台 30 秒），覆盖 fetch、整合、push 及全部子进程，不因切换到下一个 Git 子命令而重新计时。deadline 到期后终止 Git 进程组，包含 SSH、credential helper 和 askpass；确认全部结束才释放仓库锁，清理耗时不计入下一次请求的预算。无法确认清理完成时不释放锁并进入 `recovery_required`，不留下在锁释放后继续写仓库的 Git。用户配置的 helper 或 SSH 若在预算内无返回，按超时处理，不会无限阻塞。

失败分类使用 [错误契约](./02-domain-models-and-contracts.md#43-错误与部分成功) 的内部 Git 错误码，判定规则如下。

| 结果 | 判定 | 前台显式 | 前台 Hook 与后台 |
| --- | --- | --- | --- |
| `AUTH_FAILED` | 非交互路径没有可用凭据源（agent socket 缺失或无效、helper 无返回），或提供的凭据被拒绝、主机密钥校验失败 | 终端下交给原生提示；仍失败返回 1 | `remoteState=failed` 并记录原因，下次同步可重试，本轮不自动重试、不排队 |
| `NETWORK_UNAVAILABLE` | DNS、连接、代理或重置类传输错误 | 返回 1 | 保持 `pending`，下次同步重试 |
| `TIMEOUT` | 总 deadline 到期 | 返回 1 | 保持 `pending`，下次同步重试 |
| `NO_UPSTREAM` | 仓库没有可用 upstream 或目标 ref | 返回 1 并指向初始化协议 | `remoteState=failed` 并记录原因，不伪造同步成功 |

鉴权失败与超时按证据区分：deadline 终止一律记为 `TIMEOUT`，即使 stderr 内容看起来像认证错误，因为无法证明认证交换已完成；只有在 deadline 之前拿到明确的拒绝结果（认证失败、helper 返回无凭据、主机密钥不匹配）才记为 `AUTH_FAILED`。两类都保留本地已提交内容，只更新远端状态与原因码，不把失败解释成 `synced`，也不因此撤销本地提交。前台 Hook 与后台按 [CLI 退出行为](./04-ui-and-cli-specification.md#3-hook-输入输出与时限) 返回 0 或记录状态，避免阻断宿主。

## 5. 冲突采集与解决

### 5.1 自动同步发现冲突

开始 rebase 前持久化操作所有权、原始 HEAD、固定 upstream commit 和仓库基线。确认出现未合并索引后，在 abort 之前采集每个冲突文件的 stage 1/2/3、文件模式、删除状态和 `REBASE_HEAD`。

持久化快照后，只中止本工具刚启动的 rebase。核对原始 HEAD、工作树、索引均已恢复，才发布 `phase: captured` 快照。abort 失败或恢复检查失败时进入 `recovery_required`，不能显示「已恢复」或继续自动提交。

配置失败、磁盘故障、已有手工 rebase、未合并索引但无本工具操作记录，都不走上述自动 abort 分支。捕获待解决冲突后，应用层暂停普通写入与自动同步，返回 `OPERATION_ACTIVE` 并指向冲突处理入口。

### 5.2 UI 与 CLI 共用的解决过程

1. 用户读取 `ConflictState` 并编辑本阶段的解决结果。提交携带 `conflictId` 和 `baseRevision`，同时覆盖本阶段全部冲突文件。
2. 服务加锁，校验该阶段的 `expectedHead`、固定 upstream 和工作树基线；对 `resolving` 还校验 `replayCommit` 与 `indexRevision`。如果已经被外部操作改变，拒绝旧结果并要求重新获取。
3. 对 `captured` 阶段，以同一固定 upstream 重启 rebase；不重新 fetch。验证复现的 `replayCommit` 和 `indexRevision` 与快照一致；不能把已恢复的原始 HEAD 当成第二轮之后的期望 HEAD。
4. 在实际停止的冲突阶段应用结果，对明确文件执行 add 或 rm，再执行非交互 `rebase --continue`。保留原提交信息，不打开编辑器等待浏览器用户。
5. 如果下一提交再次冲突，生成新 `conflictId`、`expectedHead`、`baseRevision`、`indexRevision` 和三方快照，记录 `phase: resolving`，保持本工具拥有的 rebase，释放 OS 锁等待下一次用户输入。应用层保护状态继续阻止普通写入和同步。
6. 重放完成后确认无未合并项或 sequencer 中间态，清除冲突处理状态，登记远端 `pending` 并唤起 push。推送失败不恢复已解决的本地历史，也不显示 `synced`。

保持活动 rebase 时重启 UI 或机器后，通过持久化操作记录恢复「等待解决」界面。`resolve --abort` 只中止该操作并恢复原始 HEAD，原冲突仍待处理；不会把中止解释成已与远端同步。

CLI 使用同一 `resolve` 接口，不由 Hook 指示 Agent 自行执行不受锁保护的 `git add -A`。超出支持范围的二进制、重命名等冲突需暂停自动操作后人工处理；重新进入工具时基于 Git 实际状态重建快照。

### 5.3 Revert

回滚前展示目标提交及逆向变更，校验仓库基线、干净状态和提交是否属于当前可达历史。首版只自动回滚单父提交；根提交和 merge commit 返回不支持，避免猜测主线。

执行前登记 `revert` 所有权。成功产生新提交，旧历史保留；提交后重写其提交说明以追加来源 trailer，Git 自带的 `This reverts commit <id>` 正文保留，因此返回的提交 hash 是重写后的值。遇到冲突不进入普通 Commit 流程，先采集诊断，再中止本次 revert 并验证恢复。中止失败进入恢复态，后续 Hook 不提交冲突标记。

`app.Revert` 只接受当前可达历史中的单父提交：根提交与 merge commit 返回 `UNSUPPORTED`，未知或不可达的 hash 返回 `NOT_FOUND`。回滚冲突时，先按 `ConflictState` 的三方字段采集受影响路径与冲突类型，再中止本工具启动的 revert，并核对 HEAD 已回到原提交且工作树与索引干净；确认后清除所有权记录并返回 `CONTENT_CONFLICT`，冲突内容不在 memctl 内继续解决。中止或恢复检查失败时保留所有权记录并进入恢复态。

## 6. Dreaming 提案

`memctl` 本身不内置大模型 HTTP 客户端，也不自动安装周期性系统服务；Dreaming 全部收敛为**本地单轨流程**（原基于 GitHub Actions 的远端整理轨道已按 Wave 1 退役，见 [11](./11-github-actions-dreaming.md) 与 [12. 跨会话新记忆提炼](./12-session-corpus-dreaming.md)）。该本地轨道支持在当前活跃 Agent 会话内交互运行，或由外部定时调度器通过 `scripts/dream-headless.sh` 以 `AGENT_MEMORY_CORPUS=0` 拉起本机非交互 Agent CLI 执行；两者共用同一 `DreamProposal` 模型与 `ApplyDream` 显式确认流程。「确认前不修改主库」与「模型判断一定正确」是不同承诺。

1. **准备整理基线与语料（`--prepare` / `memory_dream_prepare`）**：先刷新当前调用会话摘要并触发本机宿主会话目录补扫（`ResolveProjectRoot` 归一化目录与 `git worktree` 并按修改时间增量刷新，同时将 `cwdKey -> projectRoot` 写入本地状态目录 `cache/corpus/projects.json` 供跨项目 `--project` 整理自动回查工作区）；在仓库锁内确认工作树干净、无未完成事务或冲突，固定 `baseHead` 和 `baseRevision`（不要求已配置远端，也不要求存在工作流文件），运行与 `doctor` 相同的静态扫描（含 `STALE_CODE_ANCHOR`、`RESOLVED_CONDITION_ANCHOR`、`STALE_HYPOTHESIS`、跨文件 `CONTRADICTION_CANDIDATE`、`COLD_ARCHIVE_HOT_LEAK`、`BARE_INDEX_LINK`、`ENTRY_LINE_BLOAT`、`TOPIC_BLOAT` 与 `NEAR_DUPLICATE`）。默认仅完整返回 `MEMORY.md` 与当前/目标项目关联主题文件（其余主题文件折叠为标题与行数摘要，传入 `--include-all-files` 可展开全库），返回最多 12 个未消费 `SessionDigest[]`（附带 `toolOutcomes`）与最多 20 条 `relatedExistingEntries`（置顶 `status: hypothesis`、失锚/消亡条件锚点、`CONTRADICTION_CANDIDATE` 与 `NEAR_DUPLICATE` 对），并将本批会话写成 `prepare-<bundleId>.json`（及兼容 `prepare.json`）快照。
2. **提交结构化提案（`--propose --stdin` / `memory_dream_propose`）**：Agent 可在两条互斥通道中二选一提交变更：首选结构化 `operations[]`（`append_entry`、`replace_entry`、`delete_entry` 与无损移卷 `archive_entries`：`archive_entries` 将目标基线条目及其 `DetailLines` 逐字节迁往合法冷归档路径，跳过 `MEMORY.md` `## Index` 挂接并自动在活跃非入口源文件插入 `历史归档：[[<linkTarget>]]` 保持可达；支持 `targetEntryIds` 跨基线文件多目标归并、`reclassifyEventReason` 在人工必审提案内受控重分类误标 `event` 并记入 `[EVENT_RECLASSIFY]` 警告、`userExplicitDirective` 豁免 `status: hypothesis` 转正的多会话/多日期门控、`replace_entry` 在无新会话时省略 `sessionIndices` 继承基线来源并集与最新 `added` 日期、`detailLines`、`anchors` 与 `verified: true` 核验续期），或用于整文件重排的 `files[]` + `newMemories[]`；也可传入 `reviewedSessionIndices` 将已审阅但无新产出的会话标为已消费（支持单独提交纯审阅提案）。本地 Go 代码校验相对时间词与单行长度守卫、来源绑定、`.git`/`.github` 等受保护路径、30 天到期删除闸门、`kind: event` 防删改守卫与断链/孤立文件规则，直接在 `$STATE/repos/<repoId>/proposals/` 持久化 `runner: "local-agent"`、`status: "ready"` 的 `DreamProposal` 与 `patchHash`，全程不修改主库。
3. **无头异步调度边界（`scripts/dream-headless.sh`）**：外部调度器（如 `launchd` / `systemd --user`）运行脚本时先获取每项目原子锁，检查双门限（未消费会话 `>= 5` 个且距上次 `apply >= 24` 小时，或存在 `STALE_CODE_ANCHOR`）后以 `AGENT_MEMORY_CORPUS=0` 调用 `--agent-cmd` 生成本地 `ready` 提案；脚本**绝不**执行 `memctl dream --apply`，未实质漂移的待审阅提案会在下次会话启动尾部单行提示用户确认（`dream --list`、`dream --show` 与 `GET /api/v1/dream` 无锁派生 `headDrifted` 与 `targetDrifted`，不改写磁盘状态）。
4. **显式确认与应用（`ApplyDream`）**：用户确认的是已有 `proposalId + patchHash`。应用入口只有 CLI `dream --apply` 与 Web UI「整理」视图，MCP 不提供应用工具。应用时不重新运行模型；对于含文件变更的提案（`len(changes) > 0`），`ApplyDream` 改为按 `plan.Changes` 中各受影响文件的单文件 `ExpectedRevision` 校验基线（不再传整库 `BaseRevision`，避免无关项目并发 `add` 误杀待审提案），且当 `MEMORY.md` 的唯一外部差异为其他并发写入在 `## Index` 末尾追加的无冲突 `[[...]]` 索引行时，在锁内幂等并入后再提交；仅在实质漂移时标为 `stale` 并返回 `PROPOSAL_STALE`。纯审阅提案（`len(changes) == 0`）在锁内复核工作树干净与 `baseRevision` 一致后直接标为 `applied`，不产生空 Git 提交。随后按提案记录的摘要哈希幂等地写回 `consumedBy`/`consumedRevision`（摘要内容已变化的项跳过并在 `warnings` 列出）并唤起同步。若提交后提案状态未更新就中断，先按事务恢复结果补齐状态，再处理重试。重复 apply 返回同一结果。

初版整份提案确认或拒绝；逐 hunk 应用会改变依赖关系，暂不提供。用户需要部分采纳时通过普通受管编辑完成选定修改，或重新生成提案；不能篡改已有提案后继续使用原 `patchHash`。相似但矛盾的记忆保留来源供审阅，不以字符串去重代替事实判断。

## 7. Agent 配置安装

安装器依据明确的宿主和插件版本选择模板，先读取配置并生成计划；检测到不支持的格式或版本时只输出说明。没有插件的宿主不自动被宣称支持 Hook。

支持的宿主为 Claude Code、CodeBuddy、Codex、Grok、Antigravity、Command Code、WorkBuddy、OpenCode、pi、dsh 与 OMP，其中除 OMP 外各内嵌一份版本匹配的模板。OMP 复用 `memctl-pi` 插件，安装器只探测 `~/.omp/plugins/node_modules/memctl-pi` 并输出 `omp plugin install` 步骤，不写宿主文件；见 [17. OMP 宿主接入](./17-omp-integration.md)。Delta 单独一类：它是受支持的宿主，但没有生命周期 Hook，也没有可供外部工具注册的本地扩展点，因此不内嵌模板、不写任何配置，只探测版本并输出人工步骤，详见 [13. Delta 宿主接入](./13-delta-integration.md#5-适配器契约)。CodeBuddy 沿用 Claude 兼容的事件与 stdin 结构，配置写入 `$HOME/.codebuddy/settings.json` 的 `hooks`；WorkBuddy 是桌面应用，没有 CLI，安装器按 `$HOME/.workbuddy` 目录探测宿主，模板写入同一结构的 `$HOME/.workbuddy/settings.json`（其 agent 以 `CODEBUDDY_CONFIG_DIR=$HOME/.workbuddy` 启动）。Codex 与 Command Code 的 SessionStart 使用 `--json`，否则宿主会把 Hook 判为失败或忽略注入内容；Antigravity 读取 `$HOME/.gemini/config/hooks.json` 中以 `agent-memory` 为键的命名 Hook，使用 `--agy` 输出宿主所需的 `injectSteps`；OpenCode 2 要求插件默认导出 `{id, setup}` 并订阅 `session.execution.started/succeeded`。安装器按宿主可执行文件探测版本，按插件清单探测插件版本；两者均可在目标机器上缺失。dsh 的插件清单同时探测 `$HOME/.dsh/node_modules`、`$HOME/.dsh/plugins` 与 `$HOME/.dsh/profiles/*/node_modules`，以覆盖按 profile 安装的插件。dsh 优先识别原生插件 `memctl-dsh`：该插件存在时只报告 `plugin` 能力，不生成或写入 `hooks.json`；旧插件 `dsh-hooks-plugin` 作为兼容回退保留，只有旧插件存在时才生成 `hooks.json` 合并计划。原生与旧插件同时存在、两者都不存在，或旧插件存在但 `hooks.json` 尚无本工具条目时，状态为 `needs_attention` 或 `not_installed`，不把旧路径当作默认安装结果。宿主未探测到，或配置中尚无本工具条目时状态为 `not_installed`；宿主可用但缺少必需插件，或目标配置结构无法安全合并时状态为 `needs_attention`；检测到未内嵌模板的宿主、无法解析的版本或未支持的配置格式时状态为 `unsupported`。写入配置只得到 `configured`，只有宿主实测成功才是 `verified`；各宿主的实测结果记录在 [开发状态](./STATUS.md)，不从 `configured` 推导 `verified`。安装不要求已初始化记忆仓库，也不依赖 Node.js。

pi 优先识别原生插件 `memctl-pi`：npm 清单、`$STATE/pi/package.json` 与 `~/.pi/agent/settings.json` 的本地 `packages` 声明都算已安装，存在时只报告 `plugin` 能力，不生成或写入 `hooks.yaml`。旧路径只在 `hooks.yaml` 仍有 `agent-memory-*` 条目且 `pi-yaml-hooks` 已安装时继续幂等更新，并标记 deprecated；包存在但没有这些条目不构成旧接入。原生与旧条目同时存在、有旧条目但缺少旧插件、两者都不存在、pi 版本低于 `0.86.1` 或原生插件版本低于最低支持版本时报告 `needs_attention`；`install pi` 不自动删除旧条目，也不默认创建 `hooks.yaml`。原生插件的安装入口是 `pi install npm:memctl-pi@<version>` 或 `memctl pi plugin-dir` 输出的本地目录，pi 不接受 tarball 作为安装输入。

会话生命周期事件与 `end` 的触发边界见 [Hook 生命周期事件映射](./04-ui-and-cli-specification.md#32-宿主生命周期事件映射)。Codex 使用 `SessionEnd` 收尾，OpenCode 使用 `session.deleted` 收尾；CodeBuddy 与 WorkBuddy 与 Claude Code 同构，用 `SessionEnd` 收尾，但 `-p`（print）模式不触发 `SessionEnd`，该模式下只有 `Stop` 的回合级同步；Command Code 没有 `SessionEnd`，Antigravity 的 `Stop` 语义仍待真实宿主确认。

每个规范化配置路径使用独立锁，不持仓库锁等待配置安装。没有任何受管文件的宿主（Delta）不参与此流程：它没有目标路径、没有安装计划，也不进入安装日志与恢复。安装计划记录每个目标文件的内容修订作为基线；实际写入前重读并比对基线。仅管理带稳定标识的条目：JSON 事件项以命令串包含 `memctl` 识别，YAML 条目以 `id` 前缀 `agent-memory-` 识别，TOML 以 `[features]` 表层下的固定键识别。重复安装不增加重复项，也不覆盖同事件下的用户自有条目、非本工具配置或原有权限。

配置替换使用同目录临时文件并原子替换，写入前把原文件备份到状态根 `adapters/backups/<installId>/`。多文件安装把每个文件的计划修订、安装后修订和备份路径记入状态根 `adapters/install.json`，失败时显示已修改和未修改清单。安装中断后，下一次非干运行的 `install` 先恢复现场：只还原仍与本次安装后修订一致的文件（新建文件则删除），用户随后编辑过的文件保留并报告。`install --status` 和 `install --dry-run` 只报告待恢复现场，不执行恢复。

JSON 与 JSONC 使用同一定点编辑器，YAML 与 TOML 分别按顶层块和表保留原有行列、注释与未管理键。无法可靠保留时（如目标容器类型不符、待插入区间含注释、TOML 已存在不同值）在计划中给出人工补丁，不写入该文件，也不用普通 JSON 序列化覆写整个文件。安装不会自动安装第三方插件、修改全局 Git 配置或绕过宿主信任确认。

HTTP 接入复用同一探测、计划与安装实现，不重复实现合并与锁。`GET /api/v1/adapters` 只读列出 `AdapterStatus`；`POST /api/v1/adapters/{agent}/install` 在 `dryRun` 时只返回计划且不执行中断恢复，实际安装先恢复未完成现场，再重算计划并要求 `expectedConfigRevisions` 覆盖每个已存在目标文件的内容修订。基线不一致返回 `REVISION_MISMATCH` 并保持文件不变，缺少基线返回 `PRECONDITION_REQUIRED`；本次请求恢复过中断现场时，预览基线已被恢复动作取代，该请求以恢复后的内容重算计划并直接写入。HTTP 层只做请求形状、基线到 `adapters.Plan`/`adapters.Apply` 的转换与错误映射。

## 8. 同步可观测性

持久化最近一次同步阶段、原因码、开始/结束时间和提交 hash。日志不记录 Hook prompt、Token、含凭据的 URL 或完整记忆正文。详细 Diff 由用户显式打开审计接口读取。

`doctor` 检查运行状态与 Git 状态是否一致，发现孤立操作记录、遗留索引锁或异常退出时给出具体恢复入口，不自动删除未知锁。锁持有者的 PID 和时间只用于显示；进程是否退出不替代内核锁及 Git 状态检查。

本地读取与检索遥测（`$STATE/repos/<repoId>/telemetry/events-YYYY-MM-DD.jsonl`）仅记录显式外部通道（`mcp`、`cli`、`web`），排除 `SessionStart`（`PrepareSession`）、`AppendEntry` 等内部 `app` 读取。汇总 `searchToReadRate` 时要求检索与读取事件均具备非空且相等的 `sidHash`（`s.ev.SIDHash != "" && s.ev.SIDHash == reads[k].ev.SIDHash`），防止空哈希在时间窗口内发生跨会话伪关联。
