---
id: memctl-acceptance
type: architecture-design
title: 验收与交付
status: active
parent: memctl-goal
references: [memctl-contracts, memctl-workflows, memctl-cli-ui]
---

# 05. 验收与交付

本文件把设计约束转为可执行验收，并定义发布门槛；具体执行结果记录在 [开发状态](./STATUS.md) 与 `docs/validation/` 归档。测试使用临时 HOME、临时记忆仓库、受控 Git remote 和模拟 runner，不读写真实用户记忆、Agent 配置或远端。

## 1. 交付顺序

| 阶段 | 能力 | 开放条件 |
| --- | --- | --- |
| A：核心 CLI | init、read/write、Hook 编解码、串行 capture、同步、CLI 冲突解决和恢复、只读 doctor | 格式、事务、Git 状态、身份与 CLI 分发检查通过；具体范围见下表 |
| B：本地 UI | 内嵌资源、只读图谱、条目检索、审计、SSE | API 鉴权、路径、路由及状态通知测试通过 |
| C：受管管理 | UI 写入、移动改链、冲突解决、revert、配置安装 | 多文件中断恢复、冲突多阶段、配置基线与幂等测试通过 |
| D：Dreaming | 隔离生成、持久化预览、显式应用 | 提案基线、范围检查、过期提案和幂等应用测试通过；本地 runner 在阶段 G 迁移为 GitHub Actions 远端执行 |
| E：DSH 专用插件 | `memctl-dsh` Host 插件、内嵌 tarball/目录、原生与旧插件探测、发布产物 | 插件单元测试、包清单、隔离 profile 安装与适配状态测试通过；真实会话注入未验证时如实记录 |
| F：pi 专用插件 | `memctl-pi` 扩展、本地包目录、原生与旧路径探测、npm/本地分发 | 插件单元测试、包清单、隔离 pi 安装与适配状态矩阵通过；真实会话注入未验证时如实记录 |
| G：GitHub Actions Dreaming（已按 Wave 1 退役） | 远端分支触发、多步结构化整理 worker、4 家内置模型提供商、`--init-workflow` | 已由 Wave 1 整体退役；远端分支协议、工作流模板与内置提供商客户端已移除，保留 `.github` 写入禁区；历史验收归档见 `docs/validation/stage-g.md` |
| H：跨会话新记忆提炼 | 本地会话确定性蒸馏与脱敏缓存、本地当前 Agent 交互式整理（`dream --prepare`/`--propose` 与 MCP 工具）、来源绑定守卫 | 正则脱敏与可疑指令过滤、`sessionIndices` 来源绑定校验、30 天删除闸门、本地提案生成与消费流程验收通过 |
| I：记忆架构止血与读侧/原语演进 | P0 读写生命周期与蒸馏守卫止血、P1 最小安全写原语与无锁快照读及预算化项目注入、P2 分词 BM25 检索与单轨本地 Dreaming 纠错、P3 块级条目模型与膨胀诊断 | P0–P3 各步单元与集成回归测试、跨包宿主注册表一致性检查与 `gofmt` 闸门全部通过；具体步骤见阶段 I 实施顺序 |
| Wave 1–4：Dreaming 去远端化、防腐与检索评测 | Wave 1 退役远端轨道并补齐静态基线归并原语；Wave 2 修复 `corpus`/`dream`/`session` 7 项缺陷；Wave 3 落地写时相对时间守卫、代码锚点 `anchors`、假设老化与 `PreCompact` 抢救；Wave 4 落地检索评测基准、`doctor --telemetry` 与 `scripts/dream-headless.sh` 无头异步调度 | 已落地于 `v0.19.0`，详列于 [20. Dreaming 去远端化、记忆防腐与检索评测演进方案](./20-dream-v2-antirot-and-eval-plan.md) |
| Plan 21（`T150`）：条目级写原语、一等冷归档与检索分层（Wave 1a–3） | Wave 1a 落地 `add --detail`、`600 B`/`1,200 B` 行长守卫、写时冲突反馈、`automerge` 块级重放、CLI `replace`/`rm` 与 MCP `memory_replace`/`memory_delete`；Wave 1b 落地一等冷归档 `vault/tier.go`、一跳入链项目归属继承、BM25 四档乘数 `gamma(e)` 与 `--scope`、单通道无损 `archive_entries`；Wave 2 落地 `SessionStart` 净化、文件级基线 `ApplyDream` 与 `MEMORY.md` `## Index` 合并、`projects.json` 跨项目工作区回查、冲突对置顶与 `reclassifyEventReason`；Wave 3 落地 `COLD_ARCHIVE_HOT_LEAK` / `BARE_INDEX_LINK` / `ENTRY_LINE_BLOAT`、跨文件 `CONTRADICTION_CANDIDATE`、`!anchor` 条件锚点、假设转正多会话门控与遥测冷热密度摘要 | 已实现并完成 Layer A/B 验收（待复审与提交），详列于 [21. 条目级写原语、一等冷归档与检索分层演进方案](./21-curation-primitives-and-archive-tier-plan.md) |

这些阶段是实现与开放顺序，不删除原定功能。每个平台、宿主及插件版本独立记录验证结果；某一组合失败不以关闭保护机制换取「支持」。以下小节定义全项目的完整实施顺序、前置依赖、交付边界与验收映射；实际执行进度、任务拆分与验证证据统一在 [STATUS.md](./STATUS.md) 维护。`A-1` 等是阶段步骤，`F01` 等是验收场景，两者不混用。

### 阶段 A 的实施顺序

先形成无远端的本地闭环，再接入网络同步和宿主 Hook。

| 步骤 | 前置依赖 | 本轮交付边界 | 对应验收 |
| --- | --- | --- | --- |
| A-1：工程与入口 | 确定受支持的 Go 工具链版本 | 最小 Go 工程、`version/help`、实际构建与测试入口；README 提供已验证命令 | R03 |
| A-2：本地仓库与读取 | A-1 | 无远端 `init`、格式与链接解析、`read --json`、文件修订与安全路径访问；不执行网络请求 | G01、G05 的初始化场景，F01、F02、F04，P01、P02 的读取场景，P03 |
| A-3：受管写入与恢复 | A-2 | `write`、锁内版本校验、仅本地的 `sync --capture`、事务记录与 `recover`；多文件事务由集成测试调用应用服务验证 | W01、W03–W07，G05–G07 的本地保护场景，P01–P03，L01 的本地写入场景 |
| A-4：前台远端同步 | A-3；T002 凭据契约完成 | 已有远端与空远端接入、`sync --wait`、错误分类、CLI 多阶段 `resolve`；不依赖后台派生 | G02–G08、C01–C04，L01 的前台 Git 子进程场景 |
| A-5：Hook 与后台 | A-4；目标宿主协议明确 | `start/context/pull/sync/end/tag/wrap`、会话身份、去重、非交互后台同步及平台生命周期；安装器留在 C 阶段 | H01–H06、G08、L01、L02；按第 3 节记录宿主与性能实测 |
| A-6：诊断与 CLI 交付 | A-1 至 A-5 的适用检查完成 | 只读 `doctor`、内嵌默认指引、CLI 候选包和隔离环境回归；列明未验证的平台与宿主 | F03、R04；R01 的默认指引及 R02 的 Git/凭据场景；复跑前序相关用例 |

### 阶段 B 的实施顺序

在阶段 A 的本地仓库、图谱解析与诊断能力基础上，先建立安全的本地 HTTP 只读服务与 SSE 状态流，再接入内嵌前端只读视图。

| 步骤 | 前置依赖 | 本轮交付边界 | 对应验收 |
| --- | --- | --- | --- |
| B-1：HTTP 安全框架与只读 API | A-6 | `internal/server` 路由注册、仅绑定 `127.0.0.1`、32 字节 Session Token 鉴权、`Host`/`Origin` 校验、安全响应头与 CSP、`--readonly` 写操作拦截；实现 `snapshot`、`files`（GET）、`entries`（GET）、`audit`（GET）、`doctor`（GET）、`conflict`（GET）只读接口及分页与请求限额 | A01、A02，A03 的只读拦截场景，P01–P03 的 HTTP 读取与限额场景 |
| B-2：文件监听与 SSE 状态流 | B-1 | `internal/watcher` 递归目录监听与防抖、写事务完成后主动失效通知、`GET /api/v1/events` 有界队列与心跳、`resync.required` 溢出降级，以及客户端 fetch 流跨块拆分、多行 `data` 与断线重连全量校正 | A05，A02 的 SSE 鉴权场景 |
| B-3：内嵌前端工程与只读视图交付 | B-1、B-2；确定 Node.js/npm 构建工具链版本 | `web/` 前端工程（Preact、Vite、Tailwind CSS、Cytoscape.js、Diff2Html）、`web/embed.go`、`Makefile` 的 `ui` 构建链路、`memctl ui` 命令（`--port`、`--no-open`、`--readonly`）；完成顶栏状态、只读知识图谱、条目检索浏览、审计 Diff 预览与诊断展示，确认静态资源无外部 CDN 依赖 | R01 的内嵌 UI 资产场景，A02、A03、A05 端到端联调；回归阶段 A 用例 |

### 阶段 C 的实施顺序

将 UI/HTTP 写操作接入与 CLI 相同的受管事务、锁和版本基线，补齐多文件移动改链、冲突解决、提交回滚及 Agent 配置幂等安装。

| 步骤 | 前置依赖 | 本轮交付边界 | 对应验收 |
| --- | --- | --- | --- |
| C-1：UI/API 受管写入、移动改链与确定性修复 | B-3、A-3 | 实现 `PUT /api/v1/files/{path...}`、`POST /api/v1/files:move`（含已解析链接定点更新与大小写重命名中间路径）、`POST/PATCH/DELETE /api/v1/entries`（含跨文件移动与图谱拆分新文件）、`POST /api/v1/doctor:fix` 与 CLI `doctor --fix`、`POST /api/v1/sync`，并接入对应 UI 编辑与拆分交互 | A04、W01–W07（含 W02 CLI/UI 并发与 W04 多文件移动中断恢复），P01–P03 的 HTTP 写入与移动场景 |
| C-2：UI/API 冲突解决与审计回滚 | C-1、A-4 | 实现 `POST /api/v1/conflict:resolve`、`POST /api/v1/conflict:abort`（与 CLI `resolve` 共用多阶段状态机）、`app.Revert` 与 `POST /api/v1/audit/{hash}/revert`（单父提交校验、拒绝根提交与 merge commit、revert 冲突自动采集中止与恢复），接入 UI「冲突解决」与「审计回滚」视图 | C01–C05，A03 的管理写接口只读拦截，A04 |
| C-3：Agent 配置探测、模板内嵌与幂等安装 | A-5、B-3 | `internal/assets` 内嵌全部支持的 adapter 模板；`internal/adapters` 实现宿主与插件版本探测、独立配置锁、配置基线校验、JSON/JSONC/YAML/TOML 保留语义与注释更新、同目录原子替换及中断恢复；实现 CLI `install`（`--all`、`--dry-run`、`--status`）与 `GET /api/v1/adapters`、`POST /api/v1/adapters/{agent}/install` 及 UI 接入面板 | I01、I02，R01 的内嵌 adapter 模板场景，A03 的安装接口只读拦截 |

### 阶段 D 的实施顺序

在受管事务与宿主适配完成后，落地隔离的 Dreaming 整理提案生成、持久化审阅、显式应用及全平台发布候选验收。

| 步骤 | 前置依赖 | 本轮交付边界 | 对应验收 |
| --- | --- | --- | --- |
| D-1：Dreaming 远端生成与持久化提案预览（阶段 G 交付） | C-1、G-2 | `internal/dream` 锁内校验干净基线与远端前置条件、推送 `dream/req` 请求分支、轮询并校验 `dream/res` 结果树、固定基线 Diff 与范围校验、`$STATE/repos/<repoId>/proposals/` 持久化与 `dream.updated` 事件；实现 CLI `dream --runner`、`dream --show` 与 `POST /api/v1/dream:preview`、`GET /api/v1/dream/{proposalId}` | D01、D02（脏库拒绝生成部分）、D03，R02 的远端未确认与缺少工作流降级场景 |
| D-2：Dreaming 显式应用、UI 整理视图与全量发布交付 | D-1、C-2、C-3 | 实现 `app.ApplyDream`、CLI `dream --apply <ID> --patch-hash <HASH>` 与 `POST /api/v1/dream:apply`（校验原始基线、过期拒绝、受管事务提交、中断恢复与重复 apply 幂等返回），接入 UI「整理接入」提案预览与确认操作；按第 3、4 节完成跨平台发布候选包（`make release`）、校验和与许可证清单、降级与恢复演练及阶段 A–D 全量回归 | D02（旧基线提案拒绝应用部分）、D04，A03 的 Dreaming 接口只读拦截，R01–R04 全量回归及第 4 节发布前检查 |

### 阶段 E 的实施顺序

阶段 E 由 [dsh 专用插件设计](./07-dsh-plugin.md) 定义。`E-1` 至 `E-4` 由 `T048` 交付实现与可复核验收，`E-5` 由 `T052` 跟踪；真实 DSH 会话证据不可得时保留未验证状态，不用单元测试替代。

| 步骤 | 前置依赖 | 本轮交付边界 | 对应验收 |
| --- | --- | --- | --- |
| E-1：插件包骨架 | C-3、D-2 | `plugins/dsh/` 的 `package.json`、`cordis.patch.yml`、`index.js`、locale、icon 与 Node 单元测试；无依赖与安装脚本 | I03、I04 的包清单场景 |
| E-2：生命周期与上下文 | E-1；DSH 事件契约明确 | `agent/created` 读取并注册 `systemPrompt.context`、`turn/end` 触发有界后台同步、`agent/disposed` 尽力收尾；子代理跳过；错误不阻塞会话 | H07–H10 |
| E-3：适配器探测与安装提示 | E-1、C-3 | 原生 `memctl-dsh` 与旧 `dsh-hooks-plugin` 分别探测；原生存在时不写 `hooks.json`；两者共存、缺失与版本过低给出可诊断状态和界面安装提示 | I03、I05 的适配状态场景 |
| E-4：发布产物与隔离安装 | E-1 至 E-3 | `memctl dsh plugin-path`/`plugin-dir` 从 `go:embed` 生成绝对路径；Release 附带 `memctl-dsh-<version>.tgz` 与校验和；隔离 profile 安装与 `--dump-config` 验证 | I04、I06 |
| E-5：真实宿主验证 | E-4；可用的 DSH 会话与隔离环境 | 在真实 DSH 会话验证注入快照、每轮提交、收尾、恢复、子代理与失败降级；不可执行时记录未验证项；由 `T052` 跟踪 | H07–H10 的真实会话部分 |

### 阶段 F 的实施顺序

阶段 F 由 [pi 专用插件设计](./08-pi-plugin.md) 定义。真实 pi 会话证据不可得时保留未验证状态，不用单元测试替代。

| 步骤 | 前置依赖 | 本轮交付边界 | 对应验收 |
| --- | --- | --- | --- |
| F-1：契约与骨架 | E-4 | `plugins/pi/` 的 `package.json`、`index.js`、`README.md`、`embed.go` 与 Node 单元测试骨架；无依赖与安装脚本；`npm pack` 文件清单正确 | I09 的包清单场景 |
| F-2：生命周期与注入 | F-1；pi 扩展事件契约明确 | `session_start` 后台 `start`、`before_agent_start` 有界等待并写 `sections["memctl"]`、`agent_settled` 有界同步、`agent_end` 兼容去重、`session_shutdown` 收尾且 `reload` 不收尾；错误不阻塞会话 | H12–H15 |
| F-3：适配器探测与状态 | F-1 | 原生 `memctl-pi` 的 npm、状态目录与 settings 本地路径探测；旧 `agent-memory-*` 条目内容探测；pi 宿主与插件版本门槛；`needs_attention` 与安装提示 | I07、I08、I10 |
| F-4：分发与发布产物 | F-1 至 F-3 | `memctl pi plugin-dir` 从 `go:embed` 生成稳定目录；`make pi-plugin-test`、`make pi-plugin-pack`；Release 附带 npm 审计 tarball；隔离 `PI_CODING_AGENT_DIR` 安装与卸载 | I09 |
| F-5：真实宿主验证 | F-4；可用 pi 会话与真实或可复现模型端点 | 在真实 pi 会话验证注入、同步、收尾、恢复、分叉与失败降级；不可执行时记录未验证项 | H12–H15 的真实会话部分 |

### 阶段 G 的实施顺序

阶段 G 由 [基于 GitHub Actions 的 Dreaming 远端整理方案](./11-github-actions-dreaming.md) 定义，用远端 GitHub Actions 结构化调用替换阶段 D 的本地 CLI runner 与平台沙箱。

| 步骤 | 前置依赖 | 本轮交付边界 | 对应验收 |
| --- | --- | --- | --- |
| G-1：方案与契约修订 | F-5 | 新增 `docs/11` 方案文档，修订 `docs/01`–`05`、`docs/README.md` 与 `docs/validation/dreaming-handoff.md`，确立 Git 分支协议、三阶段结构化调用与 4 家内置提供商契约；由 `T082` 完成 | 文档链接、锚点与契约一致性检查 |
| G-2：`.github` 边界、Worker 与远端分支编排 | G-1 | `internal/vault` 与 `internal/dream` 保护 `.github`；实现 4 个提供商适配器、三阶段结构化整理 worker（`dream --worker`）、`dream/req` 与 `dream/res` 分支编排；删除 Seatbelt 沙箱与本地 CLI runner 代码 | D01–D05、P01 的 `.github` 边界场景 |
| G-3：CLI `--init-workflow`、帮助与 Web UI 适配 | G-2 | 实现 `memctl dream --init-workflow` 与内嵌工作流模板，更新 CLI 帮助（中英与 JSON）、`server` 就绪探针与 `DreamPanel.jsx` 提供商选择器 | D04、R06、UI 构建与 HTTP 联调 |
| G-4：真实 GitHub Actions 端到端验证 | G-3；配置好 Secret 的私有 GitHub 记忆仓库 | 在真实私有 GitHub 记忆仓库触发 Actions 运行，完成生成、拉取、Diff 审阅与 `apply` 全链路验证并归档证据 | D01–D05 真实远端与模型端点验收 |

### 阶段 H 的实施顺序

阶段 H 由 [12. 跨会话新记忆提炼](./12-session-corpus-dreaming.md) 定义，在不改动既有 GitHub Actions Dreaming 的前提下，采用「本地确定性蒸馏 + 本地当前 Agent 交互式整理」补齐上游 Dreaming「跨原始会话日志自动提炼未记录新记忆」的能力。

| 步骤 | 前置依赖 | 本轮交付边界 | 对应验收 |
| --- | --- | --- | --- |
| H-1：方案与契约修订 | G-4 | 新增 `docs/12-session-corpus-dreaming.md`，修订 `docs/01`–`05`、`docs/09`、`docs/README.md` 与 `docs/STATUS.md`，确立本地确定性蒸馏、当前 Agent 交互式 `prepare`/`propose` 协议、MCP 工具与来源绑定守卫契约；由 `T098` 完成 | 文档链接、锚点与契约一致性检查 |
| H-2a：本地会话蒸馏器（已核对宿主；`T100`，已完成） | H-1 | 引入 `github.com/klauspost/compress/zstd` 并在 `go.mod` 固定版本；实现 `internal/corpus` 框架与四个已核对格式（`claude-code`、`codex`、`pi`、`dsh` 含 zstd 解码与解压产出上限），回合裁剪、正则脱敏、可疑指令过滤、14 天 TTL 缓存与已消费摘要保留规则；扩展 `hookio.ReadInput` 解析 `transcript_path` 与 `last_assistant_message`；`sync`/`end` 支持 `--transcript` 与 `AGENT_MEMORY_CORPUS`；`memctl-pi` 与 `memctl-dsh` 传递会话文件路径 | D06 中四个已核对宿主的单元测试与 CLI 集成测试 |
| H-2b：存量多会话补扫与其余宿主探测（`T101`，已完成） | H-2a | 实现按项目预过滤的补扫（`MaxBackfillFilesPerRun`、`MaxBackfillFileBytes`、`BackfillBudget`）；接入 `antigravity`；`commandcode`、`grok`、`opencode` 只做「探测失败静默跳过」，并在方案文档记录格式核对状态 | D06 的超限日志与项目优先场景 |
| H-2c：CodeBuddy 与 WorkBuddy 会话格式接入（`T115`，已完成） | H-2b | 按共用的 CodeBuddy 会话格式实现 `codebuddy`、`workbuddy` 的实时采集、按 `sid` 定位与存量补扫（`$HOME/.codebuddy/projects`、`$HOME/.workbuddy/projects`）；补目录转义、宿主回显过滤与工具签名脱敏 | D06 中两个宿主的解析、补扫、定位与脱敏单元测试 |
| H-3：本地交互式 `prepare`/`propose`、项目筛选与 MCP 工具（`T102`，已完成） | H-2a、H-2b | `internal/dream` 实现本地基线固定路径（不依赖远端就绪检查）、`PrepareLocal`（补扫触发、`cwdKey` 优先排序、`--project` 过滤与 `remainingUnconsumed` 计数）、`ProposeLocal`（Provenance Guard、`files[]` 逐字比对、30 天删除闸门与链接校验）、`ApplyDream` 的幂等消费写回与 `Store.List`；CLI 新增 `dream --prepare`、`dream --propose --stdin`、`dream --list`；`internal/mcp` 新增 `memory_dream_prepare`、`memory_dream_propose`；`internal/server` 新增 `GET /api/v1/dream` | D07、D08 单元测试、MCP 协议测试与 CLI 集成测试 |
| H-4：配套 Skill、CLI 帮助、UI 展示与端到端验收（`T103`，已完成） | H-3（已完成） | 更新 `skills/memctl/SKILL.md` 纳入本地交互式 Dreaming 指引；更新中英与 JSON 帮助；UI「整理」视图通过 `GET /api/v1/dream` 列出提案并展示 `local-agent` 的 `sessionsScanned`/`newMemoriesExtracted`；完成宿主会话内端到端验收 | D06、D07、D08、R06、前端单测与真实宿主会话回归 |

### 阶段 I 的实施顺序

阶段 I 由 [18. 实现审查与记忆架构优化方案](./18-agent-memory-review-and-optimization.md) 定义，在保持「Markdown + Git 为唯一事实来源、纯 Go 单文件二进制、零外部数据库与常驻进程」的前提下，按 P0–P3 顺序拆分为 7 个可单轮独立验收的步骤。

| 步骤 | 前置依赖 | 本轮交付边界 | 对应验收 |
| --- | --- | --- | --- |
| I-1a：P0 读写生命周期止血、宿主一致性与工程闸门（`T138`，已完成） | H-4、`T137` | `App.Apply` 新增 `reconcileExpiredWrites` 拦截或自动还原到期占位符并统一执行 30 天隐藏期删除闸门（`DELETION_DEFERRED`）；锁忙（`BUSY`）时会话注入回退路径补齐 `projectRead` 到期隐藏投影；`LocateSession` 与中文帮助补齐 `omp`、会话环境变量说明补齐 `PI_SESSION_ID` 与 `DELTA_CURRENT_THREAD_ID`；MCP `memory_dream_prepare` 补齐可选 `sid` 参数；新增 `corpus` 包内 `parsers`、`LocateSession` 与 `Backfill` 宿主覆盖一致性测试（`TestEveryParsedHostIsLocatedAndSwept`）；`init` 默认创建空 `notes/` 目录（不建 `.gitkeep`）并修正 `RequireParentDir` 报错文案为 `parent directory "<dir>" does not exist`；修复 `internal/corpus/corpus.go` 的 `gofmt` 漂移并加入 `gofmt_test.go` 闸门 | F04、W01、G01、H06、M02、M14、D07、R06、V-OMP-04 及新增回归测试 |
| I-1b：P0 会话蒸馏、来源差集守卫与项目根归一化（`T139`，已完成） | I-1a | `ResolveProjectRoot` 通用 Git 顶层目录、`git worktree` 与软链接归一化（`evalSymlinksSafe`、`IsHostConfigDir`），Hook 回退与 payload `cwd` 归一化；补齐 `~/.gemini/antigravity-cli/brain` 会话扫描与定位及 `<user_information>` 工作目录提取；新增跨包 `adapters.Registry()`、`corpus.Supports()`/`LocateSession()` 与 `mcp.Registrations()` 宿主注册表一致性测试（`hosts_consistency_test.go`）；移除包级 `suspiciousMatcher` 改为显式配置字段注入，覆盖 `prepare`、`Backfill`、`CollectDelta` 与 MCP 路径并扩展至工具签名（含零宽字符剥离、全角 ASCII 与空白折叠）；`corpus.RealTime` 与 `CollectDelta` 保留已消费状态与增量回合水位 `ConsumedTurns`，`consumableDigests` 改用 `prepare` 快照哈希；`propose` 对 `files[]` 新增业务记忆行做来源差集守卫、未脱敏凭据与可疑指令检查；生成 `bundleId` 写入 `prepare-<bundleId>.json` 快照隔离；扩展 `redact.go` 正则覆盖 9 类绕过形态 | D06、D07、D08、X10–X12 及脱敏与差集回归测试 |
| I-2a：P1 面向 Agent 的最小安全写原语与同事务索引维护（`T140`，已完成） | I-1b | 新增 CLI `memctl add` 与 MCP `memory_append`：持仓库排他锁读取当前磁盘基线，由服务端拼装 `[source; added]`（含可选 `; until`）、提交说明记录 `Session-Origin: host-flag\|env\|model` trailer、当目标非 `MEMORY.md` 时同事务幂等维护 `MEMORY.md` 的 `## Index` 索引（`indexUpdated`），并修复 `vault.ParsedFile.WithAppendedLineInSection` 在已存在文件中按 `heading` 小节末尾插入（或新建小节）的语义；同步中英与 JSON 帮助、`M15` 工具注解契约（6 个工具中仅 `memory_read` 与 `memory_entries` 声明 `annotations`）及配套 Skill | W01、W02、M02、M05、M14、M15、R06 及多会话并发追加索引测试 |
| I-2b：P1 分支引用提交树无锁快照读与预算化项目仪表盘注入（`T141`，已完成） | I-1b、I-2a | 锁忙（`BUSY`，含 `git rebase` 分离 `HEAD`，优先读取 `.git/rebase-merge/head-name` 与 `.git/rebase-apply/head-name`）时只读面（`ReadFile`、`ListEntries`、`buildSessionBody`）在确认无未决冲突或未完成事务后，无锁回退读取当前分支引用 `refs/heads/<branch>` 的 Git 提交树快照（`internal/git/snapshot.go`、`vault.FileReadFromBlob`）并执行到期隐藏投影，写操作仍返回 `BUSY`；引入 `MaxInjectedLines = 200`、`MaxInjectedBytes = 25 KiB`、`MaxUnrelatedIndexLines = 20` 与 `MemoryTruncatedNotice` 顶层注入预算，裁剪内嵌 `INSTRUCTIONS.md` 至 22 行 / `1,447 B`（`≤ 30` 行且 `≤ 1,500 B`），基于 `corpus.ResolveProjectRoot` 归一化项目根 `cwdBase` 自动预加载 `----- CURRENT PROJECT MEMORY (<cwdBase>) -----` 仪表盘并在注入视图折叠无关项目索引 | F04、H03、H06、M03、M07、R01 及锁忙并发只读与项目仪表盘测试 |
| I-3a：P2 纯 Go 内存分词 BM25 与一跳图谱关联检索（`T142`，已完成） | I-2b | 新增 `internal/vault/search.go`（纯 Go 中英文混合分词器 `Tokenize`、词频与词集提取 `TokenFreqs`/`TokenSet`/`UniqueTokens`、Jaccard 相似度 `JaccardSimilarity`/`TextJaccardSimilarity`，及四字段权重 `FilePath = 2.0`、`Heading = 1.8`、`FactText = 1.5`、`DetailLines = 1.0` 的 `RankEntries` / `ScoreMultiFieldDocs` 多字段 BM25 加短语与 `RecencyBoost` 排序，优先 `100%` AND 全词项命中，不足补充 `>= 50%` OR 覆盖，`q == ""` 保持默认排序）；`EntryPage` 与 `FileRead` 新增 `relatedFiles`（`{path, relation: "outgoing"\|"backlink"\|"both", summary?}`，从 `MEMORY.md` `## Index` 提取简述并排除自环与 `MEMORY.md` 冗余邻居，覆盖持锁与锁忙提交树快照读取）；CLI `entries`、HTTP `GET /api/v1/entries` 与 MCP `memory_entries` 新增 `--project`（`project`）过滤与 `--include-transcripts`（`includeTranscripts`）最近 14 天 `SessionDigest` 会话轨迹检索（`transcriptHits`，最多 10 条，`snippet <= 240 B` 且经 `corpus.Redact` 脱敏），同步更新中英与 JSON 帮助及配套 Skill | F02、F04、M03、M13、M15、R06、A01 及多词乱序、中文分词、图谱一跳导航与会话轨迹检索测试 |
| I-3b：P2 冻结远端轨道与单轨本地 Dreaming 纠错及结构化组装（`T143`，已完成） | I-1b、I-3a | 将远端 GitHub Actions Dreaming 在帮助与文档中标记为维护冻结（保留 `D01`–`D05` 兼容）；`SessionDigest` 的 `truncateTurnText` 改为头尾保留截断（前 `384 B` + `" ... [truncated] ... "` `21 B` + 后 `619 B`，总长 `<= 1,024 B`）、`Turn` 新增有界失败/验证输出摘要 `ToolOutcomes`（每回合最多 `4` 条，单条上限 `256 B`，经 `Clean` + `Redact` 脱敏与可疑指令过滤，纳入 `16 KiB` 裁剪预算）、`openSessionStream` 通过 `readFirstLine`（`MaxFirstLineBytes = 64 KiB`）预先保留超 `8 MiB` 明文日志首行以修复 Codex 大会话 `session_meta` 解析；`prepare` 新增 `relatedExistingEntries`（复用分词 BM25 召回最多 `20` 条关联未过期条目）与 `rules.tasks` 支撑对照会话轨迹证伪纠错；`propose` 与 MCP `memory_dream_propose` 新增结构化 `operations[]`（`append_entry`、`replace_entry`、`delete_entry`，上限 `30` 条，与 `files[]`/`newMemories[]` 互斥），由服务端拼装权威 `source`、无损组装目标文件、同事务幂等补齐 `MEMORY.md` 的 `## Index` 链接并执行全部守卫 | D01–D08、M02、R06、A01 及对照轨迹纠错与结构化操作组装测试 |
| I-4：P3 块级条目模型、稳定 `EntryID`、可选元数据守卫与膨胀诊断（`T144`，已完成） | I-3a、I-3b | `vault` 解析器将顶层 `- ` 条目后紧随的连续缩进子列表与代码围栏（`>= 2` 空格或 `1` Tab，上限 `MaxDetailLines = 20`、`MaxDetailBytes = 2 KiB`，未闭合或超限围栏整段回退为普通行）归属为 `MemoryEntry.DetailLines`，支持整块删除/跨文件移动与到期隐藏及占位符原样还原，并纳入 `entries --q` 的 `WeightDetailLines = 1.0` BM25 检索；行尾元数据支持 `\;` 与双引号包裹分号转义（`Value` 还原反转义值、`Raw` 保留原始片段）；`EntryID(relPath, factText, addedDate, occurrence)` 改为基于 `FilePath + NormalizeFactText(factText) + AddedDate`（同文件同日同文从第 2 条起混入 `occurrence`）的稳定内容哈希；识别可选 `kind: state\|event\|procedural` 与 `status: verified\|hypothesis`，在 `add`、MCP `memory_append` 与 `dream --propose` `operations[]` 支持写入校验，在 `Apply`、`DeleteEntry`、`PatchEntry`、`ProposeLocal` 与 `ApplyDream` 执行 `kind: event` 代码级防删改守卫（`EVENT_PROTECTED`，放行跨文件原样迁移，仅 CLI `write --force-delete-event` 与 `DeleteEntry` `forceDeleteEvent=true` 允许显式强制删除），在 `doctor` 与 `dream --prepare` 对未到期 `status: hypothesis` 生成 `UNCONFIRMED_HYPOTHESIS` 提醒并置顶召回至 `relatedExistingEntries`；`doctor` 与 `dream` 新增非阻塞 `warning` 诊断 `TOPIC_BLOAT`（非 `MEMORY.md` 超过 `150` 行或 `16 KiB`）与 `NEAR_DUPLICATE`（有效分词 `>= 5`、排除 `MEMORY.md` `## Index` 与过期条目及双 `event` 对、词集 Jaccard `>= 0.75`，最多 `50` 对）；内嵌 `INSTRUCTIONS.md` 更新三要素写法与 `--status hypothesis` / `--kind event` 指引（`24` 行 / `1,496 B`） | F01、W01、D07、M15、R01、R04 及块级条目检索与事件防篡改测试 |

### 阶段步骤的子任务切分

`STATUS.md` 按阶段顺序滚动登记近期实施任务，不在热台账中一次性预拆全部远期任务。单一子系统且单轮可独立完成验证的步骤（`A-1`、`A-3`、`A-4`、`A-6`、`B-1`、`B-2`、`D-1`）按 1 个任务登记；同时跨越「核心实现与宿主/性能实测」「后端领域/API 与前端视图」或「功能实现与发布工程」的步骤（`A-2`、`A-5`、`B-3`、`C-1`、`C-2`、`C-3`、`D-2`），在进入该步骤时按下表拆分为 2 个边界不重叠的子任务依次推进。

| 步骤 | 子任务切分（滚动登记至 `STATUS.md`） | 子任务交付边界 | 对应验收 |
| --- | --- | --- | --- |
| `A-2` | 子任务 1（`T006`，已完成）：本地初始化与安全读取 | 无远端 `init`、`read` / `read --json`、文件修订与根内安全路径访问；不执行网络请求 | `G01`、`G05` 的初始化场景，`F04`，`P01`、`P02` 的读取场景，`P03` 读取限额 |
| `A-2` | 子任务 2（`T008`，已完成）：记忆格式与链接解析 | 行级无损解析、行尾保序元数据、`entryId`、根相对 `[[path]]` 解析与同名歧义/死链诊断 | `F01`、`F02` 的解析场景 |
| `A-5` | 子任务 1（`T018`）：后台同步派生与进程生命周期 | `sync` / `end` 与受管写入后的非交互后台同步派生、父进程凭据白名单快照传递、锁忙立即退出的防风暴机制、父进程/宿主/Git 子进程强杀清理与锁释放 | `G08.2`，`L01` 的后台与强杀场景，`L02` |
| `A-5` | 子任务 2（`T019`）：Hook 协议、会话身份与宿主性能实测 | `start`/`context`/`pull`/`tag`/`wrap`、SID 优先级解析、`--once` 同步与注入分离去重、信号与退出码透传，以及按第 3 节记录本地性能基线与可用宿主实测 | `H01`–`H06`；按第 3 节记录宿主与性能实测 |
| `B-3` | 子任务 1：前端工程脚手架、内嵌构建与连接框架 | `web/` 前端工程初始化、`web/embed.go`、`Makefile` 的 `ui` 构建链路、`memctl ui` 命令（`--port`、`--no-open`、`--readonly`）、Session Token 注入、SSE 客户端流解析与断线重连校正及顶栏状态 | `R01` 的内嵌 UI 资产场景，`A02`、`A03`、`A05` 端到端联调 |
| `B-3` | 子任务 2：只读业务视图交付 | 只读知识图谱（Cytoscape.js）、条目检索与过滤浏览、审计 Diff 预览（Diff2Html）与诊断结果展示，确认静态资源无外部 CDN 依赖 | `B-3` 全部只读视图联调；回归阶段 A 用例 |
| `C-1` | 子任务 1：受管写入、移动改链与确定性修复后端及 API | 实现 `PUT /api/v1/files/{path...}`、`POST /api/v1/files:move`（含已解析链接定点更新与大小写重命名中间路径）、`POST/PATCH/DELETE /api/v1/entries`（含跨文件移动与图谱拆分新文件）、CLI `doctor --fix` 与 `POST /api/v1/doctor:fix`、`POST /api/v1/sync` | `A04`、`W01`–`W07`（含 `W02` CLI/UI 并发与 `W04` 多文件移动中断恢复），`P01`–`P03` 的 HTTP 写入与移动场景 |
| `C-1` | 子任务 2：UI 编辑、移动改链与图谱拆分交互 | 接入文件/条目原文编辑、移动改链、图谱节点拆分新文件、手动同步与确定性修复的前端交互及版本冲突草稿保留 | `C-1` 前后端联调与 `W02`、`A04` 回归 |
| `C-2` | 子任务 1：冲突解决与审计回滚后端及 API | 实现 `POST /api/v1/conflict:resolve`、`POST /api/v1/conflict:abort`（与 CLI `resolve` 共用多阶段状态机）、`app.Revert` 与 `POST /api/v1/audit/{hash}/revert`（单父提交校验、拒绝根提交与 merge commit、revert 冲突自动采集中止与恢复） | `C01`–`C05`，`A03` 的管理写接口只读拦截，`A04` |
| `C-2` | 子任务 2：UI 冲突解决与审计回滚视图 | 接入 UI「冲突解决」（三方上下文、删除选择、阶段进度与中止）与「审计回滚」（历史 Diff、来源展示、可疑内容提示与确认回滚）视图 | `C-2` 前后端联调与 `C01`–`C05` 回归 |
| `C-3` | 子任务 1：配置模板内嵌、保留语义更新与 CLI 安装 | `internal/assets` 内嵌全部支持的 adapter 模板；`internal/adapters` 实现宿主与插件版本探测、独立配置锁、配置基线校验、JSON/JSONC/YAML/TOML 保留语义与注释更新、同目录原子替换及中断恢复；实现 CLI `install`（`--all`、`--dry-run`、`--status`） | `I01`、`I02`，`R01` 的内嵌 adapter 模板场景 |
| `C-3` | 子任务 2：HTTP 安装接口与 UI 接入面板 | 实现 `GET /api/v1/adapters`、`POST /api/v1/adapters/{agent}/install` 与 `--readonly` 拦截，接入 UI「整理接入」中的 adapter 探测、预览与安装面板 | `A03` 的安装接口只读拦截，`I01`、`I02` 端到端联调 |
| `D-2` | 子任务 1：Dreaming 显式应用与 UI 整理视图 | 实现 `app.ApplyDream`、CLI `dream --apply <ID> --patch-hash <HASH>` 与 `POST /api/v1/dream:apply`（校验原始基线、过期拒绝、受管事务提交、中断恢复与重复 apply 幂等返回），接入 UI「整理接入」提案预览与确认操作 | `D02`（旧基线提案拒绝应用部分）、`D04`，`A03` 的 Dreaming 接口只读拦截 |
| `D-2` | 子任务 2：跨平台发布工程与全量交付验收 | 按第 3、4 节完成跨平台发布候选包（`make release`）、SHA-256 校验和与第三方许可证清单、降级与恢复演练及阶段 A–D 全量回归 | `R01`–`R04` 全量回归及第 4 节发布前检查 |

### 执行与完成边界

- 阶段 A–B 未接入前端前不初始化 `web/`，不用空 `web/dist` 满足 embed；04 中包含前端的 `Makefile` 在 `B-3` 落地时接入。
- `T002`（凭据契约与 `G08` 子场景定义）可在 `A-1` 至 `A-3` 期间独立完成，仅作为 `A-4`、`A-5` 的前置依赖；局部外部依赖或待确认决策受阻时，按 [开发循环规范](./06-development-loop.md#3-状态与推进) 标记阻塞并优先推进其他前置条件已满足的独立任务。
- 阶段步骤按上表粒度在 `STATUS.md` 滚动登记并按轮次推进；同一阶段内每个会话完成一轮后自动接续下一轮，每个阶段（阶段 A、B、C、D）完成时按 [开发循环停止条件](./06-development-loop.md#3-状态与推进) 暂停自动接续并通知用户。
- 未实现的命令或接口只按已落地范围提供能力并显式返回未实现或不支持错误，不让占位实现返回成功，不把跳过远端视为推送成功；能力变化时同步更新根 `README.md`。
- 复合验收项按子场景记录结果：`W02` 的 CLI/UI 并发在 `C-1` 完成；`R01` 的默认指引在 `A-6`、UI 资产在 `B-3`、adapter 模板在 `C-3` 完成；`R02` 的 Git/凭据场景在 `A-6`、Dreaming 前置条件降级场景在 `D-1`/`G-2` 完成。子场景通过不把整项提前标为全部通过。
- 单一阶段或单平台通过不代表全项目交付就绪；阶段 A–D 的功能验收、平台生命周期验证与第 4 节发布前检查分别判定。

## 2. 核心测试矩阵

| ID | 输入或故障场景 | 可验证结果 |
| --- | --- | --- |
| F01 | 上游规范样例、无元数据条目、重复 source、未知键、代码围栏、紧跟顶层条目的缩进子块 `DetailLines`（含缩进围栏与超限/未闭合围栏回退）、元数据分号转义（`\;` 与双引号包裹）及同文件增删行前后的 `EntryID` | 正确解析；`DetailLines` 在 `<= 20` 行且 `<= 2 KiB` 内归属到顶层条目（超限或未闭合围栏回退为普通行），未编辑内容逐字节保留；`MetadataField.Value` 还原反转义值且 `Raw` 保留原始片段；未改动条目的 `EntryID` 在同文件其他行增删后保持稳定 |
| F02 | Markdown、SQL、脚本、二进制资产、同名链接歧义，以及从受管文件计算一跳出入链 `relatedFiles` | 根相对链接符合规范；二进制不进入文本编辑器；歧义不猜测；`relatedFiles` 仅包含已解析存在的非自环与非 `MEMORY.md` 邻居，并提取 `MEMORY.md` `## Index` 简述 |
| F03 | 与入口断开的文件环、仅间接引用文件 | 环内文件标为孤立；可达文件不误报 |
| F04 | `read` / `read --json`（默认过滤与显式 `--raw` / `--include-raw`）读取存在、不存在、非文本、超限、Markdown 与非 Markdown 文件，或仓库排他锁被后台同步占用（含 `rebase` 分离 `HEAD`）时 | 默认 `read` / `read --json` 对 Markdown 文件过滤非围栏行的冗余溯源与默认枚举元数据（保留 `until`、`kind: event`、`status: hypothesis`、`[project: ...]`、自定义键与代码围栏），JSON 输出 `{filePath, content, metadataFiltered, hiddenExpired?, relatedFiles?}` 并省略 `fileRevision`（非 Markdown 文件保持原文且 `metadataFiltered: false`）；显式 `--raw` / `--include-raw` 输出磁盘原文与无损 `{filePath, fileRevision, rawContent, hiddenExpired?, relatedFiles?}`；锁忙且无未决冲突或未完成事务时无锁读取 `refs/heads/<branch>` 提交树快照并执行到期隐藏投影（含隐藏到期条目的 `DetailLines`）；不支持输入明确失败，无网络访问 |
| W01 | 两个客户端读同一基线，分别提交不同文本；或读取含到期隐藏条目（含 `DetailLines`）的文件后通过整文件写回；或尝试删改 `kind: event` 条目 | 第一个成功，第二个得到版本冲突，第一个内容不丢失；未改动的到期占位符自动还原顶层行与 `DetailLines` 磁盘原文，伪造占位符返回 `INVALID_ARGUMENT`，整文件写删除未满 30 天隐藏期的到期条目返回 `DELETION_DEFERRED`；删改 `kind: event` 条目的归一化事实或 `added` 日期默认返回 `EVENT_PROTECTED`（同事务跨文件原样迁移放行，CLI `write --force-delete-event` 或 `DELETE /api/v1/entries/{id}?forceDeleteEvent=true` 允许显式强制删除） |
| W02 | Agent CLI 与 UI 同时改同一文件 | 使用相同锁与版本协议；不发生无提示覆盖 |
| W03 | 外部 staged/unstaged/untracked 内容存在时触发 Hook、UI 写入 | 自动路径不提交；显式串行 capture 才接收差异 |
| W04 | 文件移动、引用更新到第 N 个文件时强杀 | 识别未完成事务；恢复后全部前镜像一致，或明确停在可诊断恢复态 |
| W05 | 提交成功后、完成标记写入前强杀 | 通过事务 ID 识别已有提交，不重复应用 |
| W06 | 恢复前用户另改一个受影响文件 | 拒绝覆盖新内容，显示需人工处理的路径 |
| W07 | Git hook 改动计划外文件或提交失败 | 不夹带未知变化；记录真实副作用，不能返回无变化假象 |
| W08 | `add --detail` 创建多行步骤条目，多机并发 `add --detail` 触发 `rebase` 自动合并；写入 `> 600 B`、`> 1,200 B` 及 `kind: event > 600 B` 条目；追加与同文件既有条目冲突的新条目 | 子块按 2 空格缩进写入且 `automerge` 无冲突合并两个条目块；`601–1,200 B` 常规条目成功并返回 `warnings`，超硬限返回 `LIMIT_EXCEEDED`；同文件冲突在 `conflictCandidates` 返回旧条目 `entryId` 与原因 |
| W09 | CLI `replace`/`rm` 与 MCP `memory_replace`/`memory_delete` 按 `entryId` 或 `targetRawLine` 原位更新状态、增删 `detailLines`、盖章 `verified`、删除待办；并发改同文件不同条目与同一条目；触碰 `kind: event` 或未满 30 天隐藏期的到期条目 | 原位更新保留原 `added` 并去重追加新 `source`；不同条目锁内串行均成功，同一条目二次修改返回 `NOT_FOUND` 不误覆写；`event` 与隐藏期内条目分别返回 `EVENT_PROTECTED`（仅 CLI `rm --force-delete-event` 可强制移除）与 `DELETION_DEFERRED` |
| F05 | 含活跃主题 `notes/svc.md`（根索引标 `[project: my-svc]` 并单向链接 `[[notes/archive-svc-p1]]`）与冷归档 `notes/archive-svc-p1.md`（`30 KiB` 历史 `event`）的仓库，执行 `start`、`add notes/archive-svc-p1.md`、`doctor`、`entries --q`（`scope=all\|active\|archive`）与 `entries --project my-svc --q` | `start` 热面板 `0` 条归档泄漏；`add` 归档不改写 `MEMORY.md` `## Index`；`30 KiB` 归档不报 `TOPIC_BLOAT`（超 `48 KiB` 才报）；同词命中时活跃 `state` 评分高于归档 `event`；`--project my-svc` 经一跳入链检索到 `notes/archive-svc-p1.md` |
| G01 | 空目录无远端初始化、重复初始化 | 一次首笔提交，重复执行不改变已有文件和配置 |
| G02 | 第二设备接入含历史的私有远端 | 克隆相同历史，建立正确 upstream，不产生独立根提交 |
| G03 | 空远端、无 upstream、错误 URL、无默认分支、鉴权失败 | 分别进入正确分支；访问失败不当作空远端或内容冲突 |
| G04 | fetch 超时、push 断网、远端在 fetch 后再次前进 | 本地提交保留；区分网络与 non-fast-forward；无 force push |
| G05 | 缺少身份、签名失败、hooks 拒绝 | 明确失败，不改全局配置，不自动关闭签名或 hooks |
| G06 | 手工 merge/rebase/revert/cherry-pick、sequencer、未合并索引 | 普通写入和自动同步暂停；不替用户 abort 或提交冲突标记 |
| G07 | 外部 autostash 恢复后留下冲突但没有 rebase 目录 | 通过索引检测拦截，不只检查目录 |
| G08 | 终端与后台的凭据环境不同、SSH agent 不可用、HTTPS helper 需要交互或阻塞 | 按 [凭据契约](./03-workflows-and-dataflows.md#43-凭据环境继承与失败处理) 继承环境；可用凭据非交互认证成功，不可用时明确失败，阻塞按预算终止；不泄露凭据，不遗留无锁 Git 进程；子场景见 2.1 |
| C01 | 两个连续本地提交分别冲突 | 每阶段获得正确 stage 1/2/3；一次确认不假设全部完成 |
| C02 | rebase abort 后用旧 UI 提交解决结果，期间 HEAD 已变 | 返回 `CONFLICT_STALE`，不覆盖新历史 |
| C03 | 删除/修改、空文件、二进制、重命名冲突 | 删除与空文件区分；不支持类型明确拒绝 |
| C04 | 解决中关闭 UI 或重启进程、之后 continue/abort | 操作所有权及阶段可恢复；中止恢复原始 HEAD |
| C05 | 普通提交 revert 冲突、根提交、merge commit | 不支持对象被拒绝；本工具 revert 可中止；后续 Hook 不接管残留 |
| P01 | Unix/Windows 路径逃逸、编码分隔符、盘符、UNC、`.git` 与 `.github` 别名 | 读写移动均被统一路径边界拒绝；`ListManaged` 忽略 `.git` 与 `.github` |
| P02 | 符号链接、reparse point、硬链接、检查与打开之间替换目录 | 不读取或修改库外目标，不修改 Git 内部文件 |
| P03 | 超大 stdin、文件、请求体、超多变更文件 | 有界失败，无截断后保存或无界内存增长 |
| H01 | stdin 各 SID 拼写、显式 SID、环境 SID（含 `ANTIGRAVITY_CONVERSATION_ID`）、完整 `agent://<device>/<agent>/<sid>` URI 传入 `--sid`/`sid`、空值、非字符串 | 优先级一致（环境变量回退记录 `Session-Origin: env`）；URI `<agent>` 与当前调用方一致时自动剥离前缀并 URL 解码末段 `<sid>`，避免双重转义；无稳定 SID 不跨会话去重 |
| H02 | 同一 Agent 并行 A/B 会话，交替 tag/write | 来源不串会话，不使用共享 last-sid 推断 |
| H03 | 首轮锁忙或断网、下一轮 `context --once`，以及多会话并发触发 `start`（含 30 秒同步新鲜度窗口、`2.5 s` 有界单飞等待、`ahead == 0` 跳过 `git push` 与无新提交 `Stop`/`end` 跳过冗余后台同步） | 失败同步可重试且已成功注入正文不重复输出；30 秒内新鲜且 `HEAD` 未变时直接命中 `sync=cached`；并发 `start` 经单飞等待合并大幅降低 `sync=busy`；`ahead == 0` 不触发多余远端 `git push`，已同步无新提交的 `Stop`/`end` 不派生多余后台进程 |
| H04 | start/context JSON 与纯文本、pull/sync 空输出、`start --agy` 与 `sync --agy` 的严格 `protojson` 输出 | 字段、事件名和 stdout 符合契约，无 Git 输出混入 JSON；`start --agy` 跳过输出 `{"injectSteps":[]}`，`sync --agy` 无论正常同步还是跳过均输出 `{"decision":""}` |
| H05 | wrap 子程序失败、被信号中断、同步也失败 | 透传子程序状态，同步结果不掩盖原结果 |
| H06 | 无 remote、缺少稳定 SID、入口超长、显式 `project` 标签绑定、存在当前项目关联记忆、多工作区 `workspacePaths`/`additional_directories`、切换 `--instructions=full\|minimal\|none` / `AGENT_MEMORY_INSTRUCTIONS` / `$STATE/config.json`、共享 `[project: ...]` 兄弟仓代码锚点、存在已漂移 `ready` 提案或锁忙回退时执行 `start`/`context` | 上下文按 **`Static-First, Volatile-Last`** 顺序组装；锁忙无锁读取 `refs/heads/<branch>` 快照并隐藏到期条目；注入视图经 `vault.StripInjectionMetadata` 剥离 `source`/`added`/`verified`/`anchors`/`project` 与默认 `kind`/`status`，保留 `until`/`hypothesis`/`event`/自定义键（磁盘、Web UI 与显式 `--raw` / `includeRaw: true` 100% 无损）；无关索引超 `12` 条折叠（全部活跃工作区索引不折叠）；总预算 `200` 行 / `16 KiB`，单项目预加载受独立 `6 KiB` / `15` 条上限约束并在截断时输出省略提示；多工作区切换为仅指针 `ACTIVE WORKSPACE MEMORY (multi-root: ...)` 杜绝跨项目误注入；指令档位按 flag > env > `$STATE/config.json` > `full` 解析（配置文件损坏回退 `full` 并警告）；多根及共享项目兄弟根全缺失才报 `STALE_CODE_ANCHOR`；未消费会话提示排除 `wroteMemoryInSession` 并按当前单项目计数 |
| H07 | 原生 dsh 插件事件映射 | `agent/created` 注入、`turn/end` 同步、`agent/disposed` 收尾各一次 |
| H08 | 上下文注入 | 首个请求前存在 `[agent-memory]` 快照，不伪造 inbox 用户消息 |
| H09 | 并发与失败 | 多轮快速结束只保留一个有界同步；断网/锁忙不阻塞会话 |
| H10 | 子代理与非主会话生命周期（含 Antigravity `HookArgsCommon`） | 子代理不重复注入/同步；Antigravity 默认按 `parentConversationId`、`rootConversationId`、`agentName`、`trajectorySource` 跳过子智能体与 `run_workflow` `self` 会话的注入及 `cache/corpus` 入池，设置 `AGENT_MEMORY_INCLUDE_SUBAGENTS=1` 时显式开启；插件卸载清理子进程 |
| H12 | pi 原生插件生命周期 | `session_start` 注入、`agent_settled` 同步、`session_shutdown` 收尾各一次；`reload` 不执行 `end` |
| H13 | pi 上下文注入与缓存稳定 | 首个请求存在 `memctl` section；正文不变不产生新 delta；不伪造 user message；`forceSystemPrompt` 时有回退 |
| H14 | pi 并发与失败 | 多轮快速结束只保留一个有界同步；二进制缺失、超时、非法 JSON、锁忙、断网不阻塞会话 |
| H15 | pi 会话边界与子代理 | `new/resume/fork` 使用正确 SID；后台子代理获得独立 SID 与生命周期；前台 in-process 子代理不触发会话事件，不按 `parentSession` 误跳过；显式开关行为可验证 |
| H11 | 宿主会话结束映射 | `SessionEnd`、`session.deleted`、`agent/disposed` 与插件卸载兜底各触发一次 `end`；回合结束、空闲与压缩只触发 `sync`，不触发 `end` |
| A01 | 注册全部 REST 路由 | Go ServeMux 不 panic，参数可取出，方法匹配正确 |
| A02 | 缺失 Token、跨源 Origin、伪造 Host、PATCH 绕过 | 所有 API 包括读取和 SSE 都按规则拒绝 |
| A03 | 只读 UI 下直接构造 POST/PUT/PATCH/DELETE | 服务端拒绝，包括安装、同步和 Dreaming 启动 |
| A04 | 文件 If-Match 过期、跨文件基线过期、缺少前置条件 | 分别返回 412 或 428，未改变任何目标 |
| A05 | SSE 数据跨块拆分、连接中断、队列溢出、目录重命名 | 正确解析；重连全量校正；不依赖事件恰好一次送达 |
| D01–D05 | （已按 Wave 1 退役）原 GitHub Actions 远端 Dreaming 场景（`.github` 边界、基线、结果校验、幂等 apply、`--worker`） | 远端轨道已退役并移除；`.github` 写入边界保留于 `scope_test.go` / `path_test.go`，`ApplyDream` 回归已迁入本地提案夹具 |
| D06 | Hook stdin 含 `transcript_path` / `last_assistant_message`、传入 `--transcript`、`PreCompact` 触发 `sync --corpus-only`，或 `dream --prepare` 扫描存量宿主历史目录（含无 `Cwd` 或多工作区 `workspacePaths` 的 Antigravity 转录、`codebuddy`、`workbuddy`、子目录与 `git worktree`、`--project` 跨项目补扫及日志 `mtime` 增量增长）；日志含 1 回合零信号短寒暄、超长回合文本、失败或验证工具调用输出、各类 API Key/Token/密码、`<system-reminder>`、可疑提示词注入回合，或设置了 `AGENT_MEMORY_CORPUS=0`；补扫目录中混入超过 `8 MiB` 的明文日志（含首行带 `session_meta` 的 Codex 大会话）、超过 `8 MiB` 解码产出的 `dsh` zstd 会话与最近的无关项目会话 | 实时采集与存量补扫生成的每个 `SessionDigest` 大小均 $\le 16\text{ KiB}$，1 回合无工具调用、无纠正信号的短寒暄会话在入池前丢弃；多工作区 Antigravity 会话不以 `workspacePaths[0]` 强制覆盖归属（`overrideCwd=false`），由路径投票准确归属实际编辑项目；超 `1,024 B` 的对话文本按前 `384 B` + `" ... [truncated] ... "` + 后 `619 B` 头尾保留截断；含 `antigravity`/`codebuddy`/`workbuddy` 在内的宿主解析器提取最多 `4` 条 `<= 256 B` 的 `toolOutcomes` 摘要；无 `Cwd` 的 Antigravity 转录从工具调用绝对路径投票推导工作目录，先剔除宿主配置目录、记忆仓库自身目录、`~/.agents/`、`/tmp/` 与系统临时目录后再经 `ResolveProjectRoot` 归一化；`PreCompact` 仅写入本地缓存且保留尚未消费的压缩前 `turns`/`toolOutcomes`；`Backfill` 通过 `ResolveProjectRoot` 归一化子目录/`worktree` 并在文件增长时增量刷新；所有凭据模式被替换为 `[REDACTED]`，系统块与可疑回合/工具摘要被剔除；超 `8 MiB` 明文日志预先保留首行（`<= 64 KiB`）拼接到尾部流前并标记 `truncated: true`（Codex 正常解析 `cwd`），zstd 顺序解码至上限，解码失败时静默跳过；当前项目的会话优先进入候选，无关项目不挤占配额；`AGENT_MEMORY_CORPUS=0` 或日志文件缺失时不写缓存且命令退出码为 `0` |
| D07 | 存在或不存在未消费 `SessionDigest` 时，通过 CLI（`dream --prepare [--project KEY] [--include-all-files]` → `dream --propose --stdin` → `dream --apply`、`dream --prune`）、MCP（`memory_dream_prepare` → `memory_dream_propose`）或无头调度脚本 `scripts/dream-headless.sh` 执行本地整理与语料维护；涵盖 `selectSessions` 对 `wroteMemoryInSession == false` 的优先排序、`operations[]`（`append_entry`、`replace_entry`、`delete_entry`、`archive_entries`）、整文件 `files[]` + `newMemories[]`、以及 `reviewedSessionIndices`（含纯审阅提案）；涵盖未锚定相对时间词拦截、`STALE_CODE_ANCHOR` / `STALE_HYPOTHESIS` / `CONTRADICTION_CANDIDATE` 静态诊断与空会话假设/锚点召回、非当前项目主题文件默认摘要折叠、越界 `sessionIndices`、混用通道、伪造 `[source:]`、目标父目录不存在、删除或替换未满 30 天的过期条目、删除或替换 `kind: event` 条目、`MEMORY.md` 超过 `EntryBloatLines`、无远端仓库 | 仓库无远端时 `--prepare` 仍成功，默认折叠非当前项目主题文件（`omitted: true`、`--include-all-files` 展开全库），同项目桶内优先选取 `wroteMemoryInSession == false` 的未消费会话，并在空会话时仍置顶召回 `status: hypothesis` 与 `STALE_CODE_ANCHOR` 条目至 `relatedExistingEntries`；`--propose` 正常路径生成 `runner: "local-agent"`、`status: "ready"` 的 `DreamProposal`（`verified: true` 保留原 `added` 并写入 `verified: YYYY-MM-DD`），无新会话多目标归并自动继承基线 `Sources` 并集与最新 `added`；`reviewedSessionIndices` 可在纯审阅提案中标为已消费且 `apply` 不产生空 Git 提交；`dream --prune` 无筛选条件时返回错误拒绝，带筛选条件时仅清理匹配的未消费摘要并保留已消费记录（`--dry-run` 不删文件且不改主库）；未锚定相对时间词、混用通道、越界下标、伪造 `source`、非法 `kind`/`status`、未脱敏凭据或 `files[]` 缺少拼装行返回 `INVALID_ARGUMENT`；父目录不存在返回 `NOT_FOUND`；未补索引的新文件返回 `UNSUPPORTED`（`ORPHAN_FILE <path>`）；删改未满 30 天隐藏期到期条目返回 `DELETION_DEFERRED`；删改 `kind: event` 条目返回 `EVENT_PROTECTED`（跨文件原样迁移放行）；`scripts/dream-headless.sh` 持每项目锁校验门限后以 `AGENT_MEMORY_CORPUS=0` 生成 `ready` 提案且永不调用 `--apply` |
| D08 | 提案生成后、apply 前对参与整理的会话摘要重新蒸馏（`updatedAt` 与 `turns` 变化），以及 apply 提交成功后写回 `consumedBy` 前中断进程 | 摘要变化时 apply 仍可完成提交，但对应项不被标记消费并在结果与 `warnings` 中列出；写回中断后重新 apply 命中幂等路径并完成写回，已消费项保持不变；任何情况下都不以新摘要内容覆盖已记录的 `consumedRevision` |
| I01 | 支持版本安装两次、用户已有同类 Hook | 无重复项，不覆盖非本工具配置 |
| I02 | 配置预览后用户修改、安装中断、格式不支持 | 基线冲突或保留可恢复现场；不全文件强制重序列化 |
| I03 | dsh 插件安装/升级/卸载；原生与旧插件共存 | 原生存在时不写 `hooks.json`；共存时 `needs_attention`；隔离 profile 安装幂等；无安装脚本 |
| I04 | 内嵌 tarball 离线安装 | `memctl dsh plugin-path` 输出存在的绝对 `.tgz`；无 npm 网络也能在隔离 profile 安装；文件清单和版本正确 |
| I05 | DSH 兼容拒绝 | `engines.dsh` 范围外版本被拒绝，不出现半安装或静默失效 |
| I06 | 添加插件界面输入 | npm 包名、绝对 tarball、绝对目录均可解析并安装；`~`、相对路径、带子目录的 GitHub URL 被拒绝 |
| I07 | pi 原生插件探测 | 原生存在时 `configured` 且无 `hooks.yaml` 计划；原生与旧条目共存时 `needs_attention` |
| I08 | pi 安装计划与提示 | 原生缺失且无旧条目时不写 `hooks.yaml`，输出 npm 与本地目录提示；旧条目保留并标记 legacy；旧条目存在但插件缺失时 `needs_attention` |
| I09 | pi 包安装 | `npm pack` 文件清单正确；隔离 `PI_CODING_AGENT_DIR` 下本地目录安装、`pi list`、卸载可用；无依赖和安装脚本 |
| I10 | pi 版本与降级 | 低于下界或无法解析的 pi 版本不被报告为 `configured`；`sections` 缺失时回退，不静默失效 |
| H16 | 项目含未到期 `status: hypothesis`、函数符号已删除的 `anchors: pkg/a.go#RemovedFn` 条目、跨兄弟仓共享 `[project: ...]` 有效锚点及带 `3` 行 `DetailLines` 的 `procedural` 条目时运行 `memctl start` | `hypothesis` 不出现在项目面板正文而在尾部输出单行计数；兄弟仓存在的锚点不误报失锚，全部候选根均缺失的失锚条目排至面板尾部并带 `[STALE_ANCHOR: pkg/a.go#RemovedFn]` 前缀；`procedural` 行尾带紧凑 `(+3 details, L<line>)` 提示；跨会话静态前缀字节保持稳定 |
| D09 | 单次 `dream --propose` 的 `operations[]` 混合提交 `append_entry`、`replace_entry`、`delete_entry` 与 `archive_entries`（迁入新建 `notes/archive-app-p1.md` 的 `kind: event`）并执行 `--apply` | 单提案生成 `status: "ready"`：源热文件自动补齐 `历史归档：[[notes/archive-app-p1]]`，`MEMORY.md` `## Index` 不含归档链接，`EventRemovals` 守恒校验通过，一次 `--apply` 原子完成浓缩与分卷 |
| D10 | 生成针对 `notes/proj-a.md` 的待审提案后，另一会话执行 `memctl add notes/proj-b.md --project proj-b`（更新 `MEMORY.md` `## Index`），再对 `proj-a` 提案执行 `dream --apply` | `dream --list` 显示 `headDrifted: true`、`targetDrifted: false`；`dream --apply` 成功合入 `notes/proj-a.md` 并无损保留 `MEMORY.md` 新增的 `proj-b` 索引行，不报 `PROPOSAL_STALE` |
| `M01–M16` | MCP 记忆工具：协议、8 工具与注解、沙箱独立性、探测 | 逐项定义见 [MCP 记忆工具的验收矩阵](./09-mcp-memory-tools.md#61-矩阵) |
| `X01–X03` | Delta 宿主：无 Hook 时的会话身份与适配器输出 | 逐项定义见 [Delta 宿主接入的验收](./13-delta-integration.md#6-验收) |
| `V-OMP-01–V-OMP-06` | OMP 宿主：插件链接、`--agent omp` 生命周期、会话蒸馏、SID 回退与适配器状态 | 逐项定义见 [OMP 宿主接入的验收](./17-omp-integration.md#5-验证矩阵与完成条件)；`T134` 已通过 `V-OMP-04` 与蒸馏、SID、适配器项，其余见该文 §6 |
| `X10–X14` | Delta 会话蒸馏：项目根归一化、当前线程采集与失败降级 | 逐项定义见 [Delta 会话蒸馏适配的验收](./15-delta-corpus-adaptation.md#8-验收)；`T127` 已全部通过 |
| R01 | 仅复制二进制到空 HOME，保留系统 Git，并检验仓内 `skills/*/SKILL.md` 字节预算门禁 | 完整默认指引（`INSTRUCTIONS.md`，`≤ 30` 行 / `≤ 1,500 B`，当前 `24` 行 / `1,472 B`）、精简内嵌指引（`INSTRUCTIONS_MINIMAL.md`，`2` 行 / `267 B`，支持 `--instructions=minimal\|none`）、UI 与模板均可用，不依赖独立 `INSTRUCTIONS.md`；完整指引含受管禁改红线、收尾前写入正负向边界、`memctl add --detail` / `replace` / `rm` 与对应 MCP 工具规则、三要素写法、`--status hypothesis` 与 `--kind event` 用法、条目失效判定、批量整理 Dreaming 流程与跨主题互链规则；`TestSkillMarkdownByteBudget` 与 `TestCheckSkillByteBudgetBoundary` 保证所有 `skills/*/SKILL.md` 原始 UTF-8 字节数 `<= 20,000 B` 且 `references/*.md` 相对链接全部存在非空 |
| R07 | 仓库含根索引指向 `notes/archive-*`、无摘要裸索引链接、`750 B` 超长单行、`MEMORY.md` 与 `notes/app.md` 端口冲突、以及工作区已删除 `!internal/old.go` 的条件锚点时运行 `doctor --workspace` | 准确输出 `COLD_ARCHIVE_HOT_LEAK`、`BARE_INDEX_LINK`、`ENTRY_LINE_BLOAT`、跨文件 `CONTRADICTION_CANDIDATE` 与 `RESOLVED_CONDITION_ANCHOR`（冷归档超长历史行与历史差异不误报 `ENTRY_LINE_BLOAT` 或跨文件冲突） |
| R02 | 无 Git、前置条件缺失、凭据环境缺失 | 分别给出针对性错误；不影响无关功能 |
| R03 | 干净检出后使用已记录工具链构建，执行 `version/help` 与未知命令 | 实际构建与测试入口可用；version/help 不访问仓库、不要求 Git 或 Node.js；未知命令返回用法错误，无占位成功结果 |
| R04 | 在合成诊断仓库运行 `doctor [--workspace DIR]` / `doctor --telemetry`（含多工作区/共享 `[project: ...]` 兄弟根锚点与反引号 `Swatinem/rust-cache@v2` / `@scope/pkg` 回归样本），对比执行前后文件与 Git 状态 | 诊断级别、路径和计数符合契约（含 `UNCONFIRMED_HYPOTHESIS`、`STALE_HYPOTHESIS`、`STALE_CODE_ANCHOR`、`CONTRADICTION_CANDIDATE`、`TOPIC_BLOAT` 与 `NEAR_DUPLICATE` 非阻塞 `warning`）；跨多根或共享项目兄弟根存在的锚点及反引号 `@v2`/`@scope/pkg` 不误报 `STALE_CODE_ANCHOR`；error 返回 1，仅 warning/info 返回 0；只读检查不改变记忆内容、Git 索引或 HEAD；`doctor --telemetry` 只读汇总 `$STATE/repos/<repoId>/telemetry/` 脱敏指标 |
| R05 | `update` 在已最新、有新版本、`SHA256SUMS` 不匹配、资产缺失与不支持平台 | 已最新只查询不写文件；新版本校验通过后原子替换并保留可执行权限；校验失败、资产缺失或平台不支持时原二进制不变；`--check` 不写文件 |
| R06 | 无仓库环境执行 `help`、`help <command>`、`<command> --help`、`help --json`，以及 `--lang`、`MEMCTL_LANG` 与 `LC_ALL`/`LC_MESSAGES`/`LANG` 组合 | 每个命令页含用法、参数、输入输出、退出码和示例；中英文可切换；JSON 为 `schemaVersion` 1 且覆盖全部命令；帮助不访问仓库、Git、Node.js 或网络；未知主题或非法语言返回 `2`，已知命令页返回 `0` |
| L01 | 同步时强杀父进程、宿主、Git 子进程 | 没有遗留 Git 在锁释放后继续写；否则该组合不开放后台写入 |
| L02 | 连续触发大量 Stop/end，网络持续不可用 | 无后台进程队列无限增长；本地已提交内容完整 |

### 2.1 `G08` 凭据子场景

子场景只定义可复现构造与预期行为，不表示已经验证。执行时使用临时 HOME、临时记忆仓库和本机受控传输桩，不连接真实远端、不使用真实凭据。

| 子场景 | 可复现构造 | 预期结果 |
| --- | --- | --- |
| `G08.1` SSH agent 可用（前台显式） | 临时仓库配置受控远端，`GIT_SSH_COMMAND` 指向测试桩，桩记录 `SSH_AUTH_SOCK` 并以成功退出 | `sync --wait` 返回成功，远端收到预期提交，`remoteState=synced`，工作树干净 |
| `G08.2` 终端成功但后台凭据环境不同 | 前台显式同步在带 `SSH_AUTH_SOCK` 的环境中成功；后台派生进程的凭据环境移除或改写该变量，桩拒绝无 agent 的认证 | 后台同步以 `AUTH_FAILED` 结束，本地提交保留，`remoteState=failed`，无遗留 Git 子进程，仓库锁可再次获取；下一次前台同步成功补推 |
| `G08.3` HTTPS credential helper 非交互成功 | 配置返回固定凭据的桩 `credential.helper`，无 TTY | 认证成功，凭据不出现在 stdout、stderr、日志或状态文件 |
| `G08.4` 交互式 helper 被抑制 | 配置需要终端输入或会阻塞的 `credential.helper` 或 `GIT_ASKPASS` 桩，无 TTY | 非交互路径不调用 askpass、不弹出提示，按 `AUTH_FAILED` 在预算内失败 |
| `G08.5` 凭据阻塞与总超时 | 桩 helper 或 SSH 挂起超过总 deadline | 返回 `TIMEOUT`，Git、SSH 与 helper 进程组被终止并确认清理，锁可再次获取，无无锁写仓库的残留进程 |
| `G08.6` 未知主机密钥 | `known_hosts` 缺失或与桩主机密钥不匹配，且无 TTY | 不自动接受主机密钥，返回 `AUTH_FAILED`，不写入 `known_hosts` |
| `G08.7` 凭据泄露检查 | 在失败、超时与成功路径检查进程输出、日志和状态文件 | 不出现凭据、含凭据的 URL 或 Hook payload；含 `user:pass@` 的 URL 在诊断文本中被脱敏为 `://***@` |

## 3. 性能与适配记录

记录硬件、OS、Git/Go 版本、仓库文件数和大小、历史提交数、签名及 hooks 状态。分别测量冷进程启动、无变化 Hook、受管写入、外部 capture、锁竞争和网络故障，不用一个「冷启动」数值代表全部路径。

报告 p50、p95、最大值及清理时间。`version/help < 5ms`、无竞争派生路径 `< 50ms` 是待测优化目标；达不到时如实记录并调整目标，不省略一致性检查。完整同步遵循业务预算，网络和故障清理不纳入毫秒级宣传。

每个 adapter 记录：宿主版本、插件版本、配置格式、事件映射、SID 来源、输入字段、输出 envelope、上下文是否确实注入、stdout 上限、timeout、进程清理方式、实测命令与结果。候选列表为 Claude Code、CodeBuddy、Codex、Grok、Antigravity、Command Code、WorkBuddy、OpenCode、pi、dsh 与 Delta；当前方案不将其统一标为已支持，CodeBuddy 与 WorkBuddy 的 hooks 写入已实测触发，桌面应用内的 `SessionEnd` 与 MCP 配置仍待验证。Delta 没有 Hook、事件映射与 envelope，只记录版本探测、`DELTA_CURRENT_THREAD_ID` 来源与不写文件的结论，见 [13. Delta 宿主接入](./13-delta-integration.md#3-选定方案)。

平台矩阵至少覆盖目标 macOS arm64/amd64、Linux amd64、Windows amd64。编译、文件锁、路径语义与 Git 生命周期分项记录；没有测试结果的项保持未验证。

## 4. 发布前检查

- 文档中的命令、参数、状态字段和 REST 路由与实现一致；契约测试覆盖全部路由和错误类别。
- 帮助目录覆盖全部命令；`R06` 在无仓库、空 `PATH` 的隔离环境通过，中英文与 JSON 输出和 [CLI 契约](./04-ui-and-cli-specification.md#13-面向-agent-的帮助与中英-i18n) 一致。
- 同步与写入测试不接触真实用户配置或公网远端；真实宿主验证使用明确隔离的测试账户或目录。
- 单文件包包含默认指引、adapter 模板、`memctl-dsh` 与 `memctl-pi` 源文件，静态资源没有外部 CDN 依赖；发布附 SHA-256 校验和、第三方许可证、`memctl-dsh-<version>.tgz` 与 `memctl-pi-<version>.tgz`（tarball 用于审计，不作为 pi 安装输入；npm 发布由 `npm-publish` 作业按 `package.json` 版本自动完成，已上架版本跳过）。
- `--readonly`、无 remote、无 GUI 浏览器等降级路径都有明确结果。
- 事务与配置安装恢复演练通过；不以手工删除锁或强制重置仓库作为测试通过条件。
- 视觉 UI/UX 验证仅在明确安排时开展，不用本方案的静态检查代替浏览器实际效果验证。
- 发布唯一入口是推送 `v*` 标签，Release 附件只由流水线产生，不从本地 `dist/` 上传；本地 `make release` 只用于验证构建链路，不构成发布步骤，也不作为发布产物证据。判断依据见 [发布入口](./04-ui-and-cli-specification.md#61-发布入口)。
- GitHub 构建流水线（`.github/workflows/build.yml`）的 `preflight`、`web`、`verify-unit`、`verify-integration`、`verify-macos`、`build`、`publish` 与 `npm-publish` 作业复用本地同一套入口（`make ui`、`scripts/test-shard.sh`、`scripts/release.sh` 与 `scripts/publish-npm.sh`），同时补齐 `go vet ./...`、`go test -race`（Linux 单元包）与 Linux/macOS 双平台集成测试；`publish` 与 `npm-publish` 均依赖全部验证作业与 `build`，任一失败时既不产出 Release，也不发布 npm。`publish` 支持 Release 已存在时 `--clobber` 幂等重传；`npm-publish` 使用 npm trusted publishing（OIDC），仓库不保存 npm token，两个包需在 npmjs.com 配置 Trusted Publisher（用户 `gray0128`、仓库 `memctl`、workflow `build.yml`）。分片清单 `scripts/test-shards.txt` 由 `TestIntegrationShardManifestMatchesTests` 强制校验与 `tests/integration` 1:1 一致，新增、重命名或删除测试时须重新运行 `scripts/balance-test-shards.sh`。`v*` 标签发布附带四个候选二进制、`memctl-dsh-<version>.tgz`、`memctl-pi-<version>.tgz` 与三个元数据文件（插件 tarball 的 `<version>` 取插件包自身版本，可能落后于二进制版本）。流水线通过属于发布候选包门槛，不替代 `windows/amd64` 或 `darwin/amd64` 目标平台的运行时、生命周期与隔离验证。

## 5. 上轮审查问题追踪

| 问题 | 本次设计修订 | 验收 |
| --- | --- | --- |
| P1-1：直接写入不受锁保护 | 受管版本事务，外部编辑仅串行 capture | W01–W03 |
| P1-2：abort 后不能靠预写内容解决 rebase | 固定目标重建冲突，按阶段 continue | C01–C04 |
| P1-3：错误分类与中间态不完整 | Git 实态检查、所有权、失败恢复 | G03–G07、C05 |
| P1-4：Dreaming 克隆不等于隔离 | 固定导出、runner 隔离门槛、提案基线 | D01–D04 |
| P1-5：路径边界缺失 | 统一根内访问、拒绝链接和 Git 内部路径 | P01–P03 |
| P1-6：已有远端接入缺失 | 按空/非空远端分支初始化 | G01–G03 |
| P2-7：50ms 与 5 秒等待矛盾 | Hook 非阻塞取锁，分项测量 | L02、性能记录 |
| P2-8：Setsid 与跨平台承诺不符 | 分平台实现和进程生命周期门槛 | L01、平台记录 |
| P2-9：last-sid 串会话 | 显式身份传递，不做全局兜底 | H01–H02 |
| P2-10：SSE 无法携带鉴权头 | fetch 流、所有 API 统一鉴权 | A02–A03、A05 |
| P2-11：ServeMux 路由语法无效 | 动态段与动作段分离 | A01 |
| P2-12：默认指引未内嵌 | 指引和 adapter 模板随二进制打包 | R01–R02 |

「设计修订」只表示文档给出处理办法；对应测试通过后才表示实现问题关闭。
