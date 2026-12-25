# 开发状态

本文件是开发任务状态、当前事实与近期事项的热台账，按归一化换行后的总长度受 **`12,000` UTF-8 字符**硬上限约束（由 `internal/app/status_budget_test.go` 与 `scripts/next-round.sh` 强制校验）。状态含义与归档规则见 [开发循环规范](./06-development-loop.md#1-最小记录结构)，阶段计划见 [验收与交付](./05-validation-and-delivery.md#1-交付顺序)，历史归档与审查报告见 [历史阶段归档索引](#历史阶段归档索引t001t148)。

## 当前事实

- **版本与发布**：当前发布版本 `v0.21.0`（2026-12-25 发布，落地 `T150` 条目级写原语、一等冷归档与检索分层演进 Wave 1a–3；`v0.20.0` 落地 `T149` Antigravity 运行治理 Wave 1–3 与审查加固）。插件 `memctl-pi@0.7.0`、`memctl-dsh@0.5.3`。发布物含四平台二进制、双插件 tarball、`SHA256SUMS`、`THIRD_PARTY_LICENSES.txt` 与 `RELEASE-INFO.txt`；唯一发布入口为推送 `v*` 标签，见 [04 §6](./04-ui-and-cli-specification.md#6-单文件打包)、[§6.1](./04-ui-and-cli-specification.md#61-发布入口) 与 [05 §4](./05-validation-and-delivery.md#4-发布前检查)。
- **已交付能力**：阶段 A–I、Dream 2.0 Wave 1–4、`T149` 与 `T150`（Wave 1a–3）已交付，权威契约见 [方案索引](./README.md)（`11` 号已退役）。核心能力涵盖 26 个 CLI 子命令（含新增 `replace`、`rm`）与中英/JSON 帮助（[04](./04-ui-and-cli-specification.md#1-cli-命令)）；8 个 MCP 工具（`memory_read`、`memory_entries` 标 `readOnlyHint: true`，新增 `memory_replace`、`memory_delete` 无 `readOnlyHint` 且无 `forceDeleteEvent`，见 [09](./09-mcp-memory-tools.md)、[16](./16-mcp-tool-annotations.md)）；Web UI 8 视图（图谱 `archive` 节点类与 `DreamPanel` 按 `targetDrifted` 门控）；锁内块级追加（`add --detail` / `detailLines`、`600 B`/`1,200 B` 长度守卫与写时同文件冲突提示）、并发 `automerge` 块级重放、稳定 `EntryID`、30 天 `DELETION_DEFERRED`、`EVENT_PROTECTED`；一等冷归档层（`vault/tier.go`、`--scope`、`archive-<project>` / 一跳入链项目归属继承、`48 KiB` 归档膨胀阈值）与 BM25 四档乘数 `gamma(e)`（`1.00`/`0.85`/`0.75`/`0.45`）；无锁快照读回退、`200` 行 / `25 KiB` 注入预算（排除 `hypothesis`、失锚 `[STALE_ANCHOR]` 降级、`DetailLines` 行数导航）；`corpus` 八宿主蒸馏/补扫与 `projects.json` 跨项目工作区回查；本地 `dream --prepare`/`--propose`/`--apply`（`archive_entries` 无损移卷、文件级基线 `ApplyDream` 与 `MEMORY.md` `## Index` 幂等合并、`headDrifted`/`targetDrifted`、`reclassifyEventReason`、`userExplicitDirective` 晋升门控）；原生 `doctor`（`COLD_ARCHIVE_HOT_LEAK`、`BARE_INDEX_LINK`、`ENTRY_LINE_BLOAT`、跨文件 `CONTRADICTION_CANDIDATE`、`!anchor` `RESOLVED_CONDITION_ANCHOR`）与 `doctor --telemetry` 冷热驻留摘要。
- **平台与宿主验证状态**：`darwin/arm64` 完成发布版运行时全量验证，其余三平台仅交叉编译通过。宿主侧（对应已发布基线）：DSH `0.2.1-rc.2`–`rc.5` 与本机 `0.5.3`（[07](./07-dsh-plugin.md#13-实现状态)）；pi `1.3.0`/`1.4.0`（[08](./08-pi-plugin.md#11-实现状态)）；OMP `18.17.0`–`18.18.8`（[17](./17-omp-integration.md#6-实现状态与验证记录t134)）；CodeBuddy `2.164.0` 与 WorkBuddy `5.8.3`；Delta `0.23.0`（[13](./13-delta-integration.md)）；Antigravity `SessionStart` 与 `brain` 补扫；MCP 受限写入覆盖 DSH、Codex、pi、OMP、OpenCode、Command Code 与 Antigravity（[09 §6.2](./09-mcp-memory-tools.md#62-真实验证边界)）。
- **未验证项**：非 `darwin/arm64` 运行、生命周期、进程清理与 `update`；DSH `agent/disposed` 真实路径、绝对目录安装及 `0.5.3` 桌面复验；OMP 交互式 `agent_settled`/`/quit`/`V-OMP-02`/`V-OMP-05`/npm 安装；Codex `SessionEnd`、OpenCode `session.deleted`、CodeBuddy/WorkBuddy 交互式 `SessionEnd` 与 WorkBuddy 桌面 GUI；Antigravity `Stop` 语义及 `claude-code` Hook `transcript_path` 实时传入；Delta 共享/子智能体/归档/Cloud Runner 线程与未登录态采集；ThinkRail 与多宿主 `readOnlyHint` 审批消费行为；Wave 1–4 在真实宿主 `PreCompact`、真实工作区 `launchd`/`systemd --user` 定时调用 `scripts/dream-headless.sh` 及重新打包发布产物上的冒烟验证。
- **已知结构性限制**：MCP 传入 `sid` 标为 `Session-Origin: model`，服务端无法跨进程证明会话归属；同文件两条字节相同到期行只删一条时集合比对不拦截；OMP 无 `sections` 只能替换整段 `systemPrompt`，`omp -p --no-session` 无转录；pi 前台 in-process 子代理不触发会话事件；`commandcode`/`grok`/`opencode` 不进自动补扫，`antigravity` 缺工作目录时跳过归属；沙箱 `workspace-write` 须经 MCP 读写 `~/memory`（Grok 需 `read_write`）；阶段 C/D 的 P3 遗留与组件级 DOM 测试缺失见审查报告。
- **构建与升级基线**：Go `1.27+`、Node `v26.10.0+` / npm `11.19.1+`（默认 `node` 为 v22 时需将 Node 26 置于 `PATH` 最前）。`web/dist`、`bin/`、`dist/` 不入库，Go 构建测试前先执行 `make ui`。替换运行中的 `~/.agent-memory/bin/memctl` 必须用 `memctl update` 或同目录临时文件 `mv` 原子替换，禁止直接 `cp` 覆盖。

## 任务

### 历史阶段归档索引（`T001`–`T148`）

阶段顺序与验收映射见 [交付顺序](./05-validation-and-delivery.md#1-交付顺序)。更早任务（`T001`–`T148`）均按阶段归档于 `docs/validation/`：

| 阶段 | 任务范围 | 核心里程碑 | 归档与审查 |
| --- | --- | --- | --- |
| 阶段 A：核心 CLI | `A-1`–`A-6`（`T001`–`T022`） | 初始化与读取、受管写入与恢复、远端同步、Hook 与后台同步、`doctor` | [阶段 A](./validation/stage-a.md)、[审查](./validation/stage-a-review.md) |
| 阶段 B：只读 UI | `B-1`–`B-3`（`T023`–`T027`） | HTTP Token 鉴权、文件监听与 SSE、Preact 内嵌与四视图 | [阶段 B](./validation/stage-b.md)、[审查](./validation/stage-b-review.md) |
| 阶段 C：受管管理 | `C-1`–`C-3`（`T028`–`T034`） | UI/API 写入与改链、`doctor --fix`、冲突解决与 `revert`、adapter 安装 | [阶段 C](./validation/stage-c.md)、[审查](./validation/stage-c-review.md) |
| 阶段 D：Dreaming 与首发 | `D-1`–`D-2`（`T035`–`T047`、`T049`–`T051`） | Dreaming 预览与 `apply`、四平台发布、UI 重设计、`v0.1.0`–`v0.1.2` | [阶段 D](./validation/stage-d.md)、[审查](./validation/stage-d-review.md)、[UI 验证](./validation/ui-ux-verification.md) |
| 阶段 E：DSH 插件与 CLI | `E-1`–`E-5`（`T048`、`T052`–`T059`） | `memctl-dsh`、结束事件、`update`、中英/JSON 帮助、`v0.2.0`–`v0.4.0` | [阶段 E](./validation/stage-e.md)、[T052](./validation/t052-dsh-real-session.md) |
| 阶段 F：pi、MCP 与 Skill | `F-1`–`F-5`（`T060`–`T082`） | `memctl-pi`、`memctl mcp` 与沙箱实测、CI 四分片、Skill、`v0.5.0`–`v0.6.0` | [阶段 F](./validation/stage-f.md)、[T060](./validation/t060-pi-plugin.md)、[T062](./validation/t062-pi-real-session.md) |
| 阶段 G：远端整理与过期（远端已退役） | `G-1`–`G-4`（`T083`–`T097`、`T105`–`T114`、`T116`、`T118`、`T119`、`T121`） | Actions Dreaming（已于 Wave 1 退役）、`entries` 检索、到期隐藏与 30 天闸门、CodeBuddy/WorkBuddy、MCP 溯源、`v0.7.0`–`v0.13.1` | [阶段 G](./validation/stage-g.md)、[T096](./validation/t096-dsh-plugin-0-5-2-verification.md)、[交接](./validation/dreaming-handoff.md) |
| 阶段 H：跨会话提炼与多宿主 | `H-1`–`H-4`（`T098`–`T104`、`T115`、`T117`、`T120`、`T122`–`T137`） | `corpus` 蒸馏、本地 `prepare`/`propose`、Delta/OMP 接入、规范图、只读注解、OIDC、`v0.14.0`–`v0.16.0` | [阶段 H](./validation/stage-h.md) |
| 阶段 I：架构止血与热台账门禁 | `I-1a`–`I-4`（`T138`–`T148`） | P0 差集守卫、P1 `add`/快照读、P2 分词 BM25 与 `operations[]`、P3 `DetailLines`/`EntryID`、`STATUS` 12k 字符门禁、`v0.17.0`–`v0.19.1` | [阶段 I](./validation/stage-i.md) |

### 近期与当前任务表

| ID | 状态 | 目标与依赖 |
| --- | --- | --- |
| T146 | 已完成 | `v0.17.0` 阶段 I 隔离与真实宿主复验，并将阶段 I 规范受管写入 `~/memory` 且远端同步；[归档](./validation/stage-i.md#t146v0170-阶段-i-端到端实测本机真实宿主复验与真实记忆仓库受管写入同步) |
| T147 | 已完成 | 精简 `docs/STATUS.md` 热台账并建立 `12,000` 字符三层门禁，`待办.md` 改名为 `TODO.md`；[归档](./validation/stage-i.md#t147精简-docsstatusmd-热台账并建立最大字符数门禁) |
| Wave 1–4 + 文档同步 | 已完成 | 完成 [20. Dreaming v2 计划](./20-dream-v2-antirot-and-eval-plan.md) Wave 1–4 实现并同步全量设计文档、`SKILL.md`、`README.md`、`TODO.md` 与 `STATUS.md`；[归档](./validation/stage-i.md#wave-14-与文档同步dream-20-去远端化防腐守卫与检索评测) |
| T148（`v0.19.1`） | 已完成 | 优化内嵌 `INSTRUCTIONS.md`（`25` 行 / `1,459 B`）补齐受管禁改红线、收尾写入正负向边界与相对时间词提示，修正 MCP `memory_read` 基线描述并发布 `v0.19.1`；[归档](./validation/stage-i.md#t148内嵌指引优化与-v0191-发布) |
| T149（`v0.20.0`） | 已完成 | Antigravity 运行治理 Wave 1–3 与审查加固并发布 `v0.20.0`；[归档](./validation/stage-i.md#t149antigravity-运行治理-wave-13审查修复与-v0200-发布) |
| T150（`v0.21.0`） | 已完成 | 落地 [21. 条目级写原语、一等冷归档与检索分层演进方案](./21-curation-primitives-and-archive-tier-plan.md) Wave 1a–3 全部代码、契约同步与 Layer A/B 验收（`docs/01`–`05`/`09`/`10`/`12`、双 Skill、`research/` 归档与 `README.md`），并发布 `v0.21.0`；[本轮记录](#最近一轮完成记录t150-plan-21-wave-1a3-实现验收与-v0210-发布) |

## 最近一轮完成记录（T150 Plan 21 Wave 1a–3 实现、验收与 `v0.21.0` 发布）

- 状态：已完成（代码、契约文档、审查阻断项修复、全量 `make test` 与 Layer A/B 端到端实测全部通过，发布 `v0.21.0`；`docs/19-reference-collection-feasibility.md` 保持未追踪状态）。
- 目标与范围：按已锁定的 [21. 条目级写原语、一等冷归档与检索分层演进方案](./21-curation-primitives-and-archive-tier-plan.md) 完成 Wave 1a–3（`W08`、`W09`、`F05`、`D09`、`M16`、`H16`、`D10`、`R07`）全部 Go/Web 实现及契约文档同步；本轮完成 `bin/memctl` 构建、静态检查、单元与插件测试、Layer A 隔离端到端与 Layer B `~/memory` 只读差分验收。
- 对应契约：[01](./01-architecture-and-modules.md)、[02](./02-domain-models-and-contracts.md)、[03](./03-workflows-and-dataflows.md)、[04](./04-ui-and-cli-specification.md)、[05](./05-validation-and-delivery.md)、[09](./09-mcp-memory-tools.md)、[10](./10-memory-lifecycle.md)、[12](./12-session-corpus-dreaming.md)。
- 验证日期与环境：2026-12-25，`darwin/arm64`，Node `v26.15.1`，`./bin/memctl`（`memctl v0.20.0-2-g30bc54f-dirty`）。
- 已通过的验收项：`make test && make build`（`CGO_ENABLED=0`，`v0.20.0-2-g30bc54f-dirty`）、`go vet ./...`（0 问题）、`gofmt -l cmd internal tests`（0 输出）、`otool -L bin/memctl`（仅系统 `libSystem.B`/`libresolv.9`/`CoreFoundation`/`Security`，无 SQLite dylib）；`web` `18` 文件 / `105` 用例、`plugins/dsh` `18/18`、`plugins/pi` `22/22`、`go test ./...` 全量通过（含 `internal/app` `67.614s`、`internal/dream` `14.848s`、`tests/integration` `123.013s`）。Layer A 隔离端到端 `8/8` 复验通过（`W08` 双克隆并发 `add --detail` 变基自动合并、长度守卫与 `port divergence`/`polarity opposition` 冲突候选；`W09` CLI/MCP `replace`/`rm` 保留 `addedDate`、去重追加 `source`、盖章 `verifiedDate`、`NOT_FOUND`/`EVENT_PROTECTED`/`DELETION_DEFERRED` 与 `--force-delete-event`；`F05` `start` 零归档泄漏、`add` 免挂根索引、`30,878 B` 无膨胀 / `50,678 B` 触发 `TOPIC_BLOAT`、活跃优先排序、`--scope` 与一跳 `--project` 召回 `92` 条；`D09` 含 20 条 `event` 的 4 类混合单提案 `archive_entries` 自动插单向链且 `doctor` 0 错误 0 警告；`M16` 8 工具、`2` 项 `readOnlyHint`、`forceDeleteEvent` 拒绝与端到端调用；`H16` 排除 `hypothesis` 并输出尾注、失锚降级、`+3 detail lines` 提示、静态前缀 `2,210 B` 字节稳定；`D10` `headDrifted: true`、`targetDrifted` 省略为 `false`、跨项目合并成功且保留 `proj-b` 索引；`R07` 检出全部 5 类诊断且排除冷归档）。Layer B 只读 `~/memory`（`HEAD=b9f51088d8b7746a3562e2355929aa6dc532fb8e` 前后未变，`git status` 洁净）：`entries --q memctl --scope active` `32` 条（Top-1 `notes/memctl.md`），`--scope archive` `27` 条（Top-1 `notes/archive-memctl-history-p1.md`），`--project memctl --scope all` `24` 条（活跃 `20` / 归档 `4`），`doctor --workspace` `0` 错误 / `354` 警告（`COLD_ARCHIVE_HOT_LEAK: 1`、`CONTRADICTION_CANDIDATE: 51`、`ENTRY_LINE_BLOAT: 291`、`STALE_CODE_ANCHOR: 6`、`TOPIC_BLOAT: 5`），`start` `21,950 B`（`0` 归档文件泄漏、`0` `[STALE_ANCHOR:]`、`0` `hypothesis` 提示、`12` 处 `detail lines` 提示）。
- 未通过与未验证项：无失败测试；审查修复项（跨文件 `replace_entry` 保留主目标 `detailLines`、`AppendEntry` 补齐 `indexSummary` 方括号/凭据/注入校验、4 项集成基线断言同步、`help mcp`/`add`/`dream --propose`、`README.md`、`docs/09`/`10` 与 `research/converted/` 状态头）已修复并复验通过。`docs/19-reference-collection-feasibility.md` 保持未追踪状态；其余既有平台与宿主交互边界见 [当前事实](#当前事实)。

## 近期待办与下一步

- **Wave 1–4 真实宿主复验**：在真实宿主会话复验 `PreCompact` 钩子、发布二进制重打包产物冒烟，以及 `scripts/dream-headless.sh` 定时调度。
- **npm OIDC 配置**（[04 §6.1](./04-ui-and-cli-specification.md#61-发布入口)）：在 npmjs.com 为 `memctl-pi` 与 `memctl-dsh` 配置 Trusted Publisher（`gray0128/memctl`、`build.yml`），下次插件升版推送 `v*` 标签时验证 OIDC 自动发布与 provenance。
- **宿主交互式与 MCP 审批补验及测试并行化**（[16](./16-mcp-tool-annotations.md)、[17](./17-omp-integration.md)）：推进 [当前事实](#当前事实) 未验证项（OMP 交互式、ThinkRail 与多宿主 `readOnlyHint` 审批、Delta 多类线程采集、CodeBuddy/WorkBuddy 交互式退出与 GUI、DSH `0.5.3` 桌面复验）；消除 `a4_credentials_test.go` 等测试的进程级环境变量依赖以启用 `t.Parallel()`。
