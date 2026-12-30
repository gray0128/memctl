# 开发状态

本文件是开发任务状态、当前事实与近期事项的热台账，按归一化换行后的总长度受 **`12,000` UTF-8 字符**硬上限约束（由 `internal/app/status_budget_test.go` 与 `scripts/next-round.sh` 强制校验）。状态含义与归档规则见 [开发循环规范](./06-development-loop.md#1-最小记录结构)，阶段计划见 [验收与交付](./05-validation-and-delivery.md#1-交付顺序)，历史归档与审查报告见 [历史阶段归档索引](#历史阶段归档索引t001t148)。

## 当前事实

- **版本与发布**：当前发布版本 `v0.21.1`（2026-12-25 发布，落地 `T151` `doctor` 冷归档 `ENTRY_LINE_BLOAT` 豁免与 `CONTRADICTION_CANDIDATE` 降噪；`v0.21.0` 落地 `T150` 条目级写原语、一等冷归档与检索分层演进 Wave 1a–3；`v0.20.0` 落地 `T149` Antigravity 运行治理 Wave 1–3 与审查加固）。插件 `memctl-pi@0.7.0`、`memctl-dsh@0.5.3`。发布物含四平台二进制、双插件 tarball、`SHA256SUMS`、`THIRD_PARTY_LICENSES.txt` 与 `RELEASE-INFO.txt`；唯一发布入口为推送 `v*` 标签，见 [04 §6](./04-ui-and-cli-specification.md#6-单文件打包)、[§6.1](./04-ui-and-cli-specification.md#61-发布入口) 与 [05 §4](./05-validation-and-delivery.md#4-发布前检查)。
- **已交付能力**：阶段 A–I、Dream 2.0 Wave 1–4、`T149`、`T150`（Wave 1a–3）与 `T153`（已合入 `main`）已交付，权威契约见 [方案索引](./README.md)（`11` 号已退役）。核心能力涵盖 26 个 CLI 子命令（含 `replace`、`rm`）与中英/JSON 帮助（[04](./04-ui-and-cli-specification.md#1-cli-命令)）；8 个 MCP 工具（`memory_read`、`memory_entries` 标 `readOnlyHint: true`，`memory_replace`、`memory_delete` 无 `readOnlyHint` 且无 `forceDeleteEvent`，见 [09](./09-mcp-memory-tools.md)、[16](./16-mcp-tool-annotations.md)）；Web UI 8 视图（图谱 `archive` 节点类与 `DreamPanel` 按 `targetDrifted` 门控）；锁内块级追加（`add --detail` / `detailLines`、`600 B`/`1,200 B` 长度守卫与写时同文件冲突提示）、并发 `automerge` 块级重放、稳定 `EntryID`、30 天 `DELETION_DEFERRED`、`EVENT_PROTECTED`；一等冷归档层（`vault/tier.go`、`--scope`、`archive-<project>` / 一跳入链项目归属继承、`48 KiB` 归档膨胀阈值）与 BM25 四档乘数 `gamma(e)`（`1.00`/`0.85`/`0.75`/`0.45`）；无锁快照读回退、读时注入元数据剥离（`vault.StripInjectionMetadata`）、`--instructions=full|minimal|none`（`INSTRUCTIONS_MINIMAL.md` `267 B`）与 `$STATE/config.json`、`200` 行 / `16 KiB` 总预算与单项目 `6 KiB` / `15` 条上限（无关索引 `> 12` 条折叠、多工作区仅指针模式、排除 `hypothesis`、多根失锚 `[STALE_ANCHOR]` 降级与 `(+K details, L<line>)` 导航）；30 秒同步新鲜度与 2.5 秒单飞锁合并、零变更 `Stop` 跳过后台派生与 `ahead == 0` 跳过 `git push`；`corpus` 八宿主蒸馏/补扫、多根路径投票与 `projects.json` 跨仓回查；本地 `dream --prepare`/`--propose`/`--apply`/`--prune`（`archive_entries` 无损移卷、文件级基线 `ApplyDream`、`headDrifted`/`targetDrifted`、`reclassifyEventReason`、`userExplicitDirective`）；原生 `doctor`（`COLD_ARCHIVE_HOT_LEAK`、`BARE_INDEX_LINK`、活跃层 `ENTRY_LINE_BLOAT`、高 IDF `CONTRADICTION_CANDIDATE`、多根 `STALE_CODE_ANCHOR` 消歧与 `!anchor` `RESOLVED_CONDITION_ANCHOR`）、`doctor --telemetry` 与 `skills/*/SKILL.md` `<= 20,000 B` 门禁。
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
| T149（`v0.20.0`） | 已完成 | Antigravity 运行治理 Wave 1–3 与审查加固并发布 `v0.20.0`；[归档](./validation/stage-i.md#t149antigravity-运行治理-wave-13审查修复与-v0200-发布) |
| T150（`v0.21.0`） | 已完成 | 落地 [Plan 21](./21-curation-primitives-and-archive-tier-plan.md) Wave 1a–3 代码、契约同步与 Layer A/B 验收，并发布 `v0.21.0`；[归档](./validation/stage-i.md#t150plan-21-wave-1a3-实现验收与-v0210-发布) |
| T151（`v0.21.1`） | 已完成 | 修复 `doctor` 冷归档 `ENTRY_LINE_BLOAT` 误报与 `CONTRADICTION_CANDIDATE` 假阳性并发布 `v0.21.1`；[归档](./validation/stage-i.md#t151doctor-冷归档-entry_line_bloat-豁免contradiction_candidate-降噪与-v0211-发布) |
| T152 | 已完成 | GitHub Actions 运行与质量专项优化（`preflight` 路径分流、单 `macos-latest` Runner、去重、`go vet` + `-race`、分片清单门禁、`internal/app` 并行化、幂等发布与 `pages.yml` 升级），`2dedb84` 已合入 `origin/main`；[归档](./validation/stage-i.md#t152github-actions-运行与质量专项优化) |
| T153 | 已完成 | 注入体量与噪声治理（读时剥离 UUID/尾注、`--instructions` 档位、`16 KiB` / 单项目 `6 KiB` / `15` 条上限）、多工作区指针模式、30 秒缓存与 2.5 秒单飞锁合并、`ahead == 0` 跳过 `push`、跨仓锚点消歧、`dream --prune` 与 `SKILL.md` 拆至 `<= 20,000 B` 门禁（已合入 `main`，`v0.22.0` 发布待冻结期确认）；[本轮记录](#最近一轮完成记录t153-注入体量与噪声治理多工作区指针模式并发锁去抖与-skillmd-拆分) |

## 最近一轮完成记录（T153 注入体量与噪声治理、多工作区指针模式、并发锁去抖与 SKILL.md 拆分）

- 状态：已完成（代码、契约文档、独立验收与全量测试通过，已合入 `origin/main`；`v0.22.0` 标签与 GitHub Release 待 2026-12-28–2027-01-10 发布冻结期获用户确认后执行）。
- 目标与范围：落地读时投影 `vault.StripInjectionMetadata`（剥离注入视图中的 `source`/UUID/`added`/`verified`/`anchors`/索引 `project` 及默认 `kind`/`status`，磁盘与 `read`/`entries`/MCP 无损）、内嵌精简指引 `INSTRUCTIONS_MINIMAL.md`（`2` 行 / `267 B`）与 `--instructions=full|minimal|none` / `AGENT_MEMORY_INSTRUCTIONS` / `$STATE/config.json`、总注入预算收紧至 `200` 行 / `16 KiB`（无关索引 `> 12` 条折叠）与单项目 `6 KiB` / `15` 条上限（紧凑 `(+K details, L<line>)`）、多工作区仅指针模式 `ACTIVE WORKSPACE MEMORY (multi-root: ...)` 及多根实时采集禁用首 `cwd` 覆盖；同步层 30 秒无锁新鲜度快路径、2.5 秒有界 `LockWait` 单飞合并、零变更自动 `Stop` 跳过后台派生与 `ahead == 0` 跳过 `git push`；`doctor`/`dream` 经 `projects.json` 多根 `CheckEntryAnchorsFastMulti` 消歧与隐式反引号 `7–40` hex 防 `@v2`/`@scope/pkg` 误报；新增 `dream --prune` 确定性语料清理；将 `skills/memctl/SKILL.md` 拆出 `skills/memctl/references/dreaming.md`（`14,632 B` / `13,089 B`）并在 `internal/app/skill_budget_test.go` 与 `build.yml` `preflight` 建立 `<= 20,000 B` 硬门禁；同步 `docs/02`–`05`/`12`/`18`/`21`、`help_data.go` 与 `scripts/test-shards.txt`（`165` 用例）。
- 对应契约：[02](./02-domain-models-and-contracts.md)、[03 §3–4](./03-workflows-and-dataflows.md#3-会话开始与上下文注入)、[04 §1](./04-ui-and-cli-specification.md#1-cli-命令)、[05 §2](./05-validation-and-delivery.md#2-核心测试矩阵)、[12](./12-session-corpus-dreaming.md)。
- 验证日期与环境：2026-12-30，`darwin/arm64`，Go `1.27.5`，Node `v26.15.1`；独立验收由子智能体 `verifier` 执行（对照基线 `v0.21.1` 与 `./bin/memctl`）。
- 已通过的验收项：`go vet ./...`、`go test -race -count=1 ./cmd/... ./internal/... ./plugins/...`（`18/18` 包，`41s`）、CI `preflight` 正则门禁与 `ast.parse`（`0.512s`，`memctl/SKILL.md` `14,632/20,000 B`、`memctl-curation/SKILL.md` `17,101/20,000 B`）、`scripts/test-shard.sh --check-manifest`（`165` 测试 / `4` 分片）、`PATH="/opt/homebrew/bin:$PATH" GIT_CONFIG_GLOBAL=/dev/null make test`（`2m27s`：`web` `18` 文件 / `105` 用例、`plugins/dsh` `18/18`、`plugins/pi` `22/22`、`tests/integration` `165` 用例 `139.776s`）、`CGO_ENABLED=0 make build`（`11 MB`，`otool -L` 零 CGO/SQLite 依赖）与 `git diff --check`（`0` 问题）。实源二进制对比（`v0.21.1` vs `./bin/memctl`）：Layer B 只读克隆 `~/memory`（`HEAD=15418dd60c31a8cb2c657ca675f9a008ec5991e4` 前后不变）7 场景 `start --agent antigravity --stdin`，6 个单项目 `full` 字符降 `-44.6%` 至 `-53.3%`、`minimal` 降 `-51.7%` 至 `-59.0%`（`dds` `21,129->9,875/8,670`、`memctl` `20,193->10,156/8,951`），UUID 与 `[source:` 均清零且磁盘与 `read --json` 逐字节无损；多工作区 `task-box + 17-登录页优化` 由 `18,126` 降至 `6,501`（`-64.1%`）/ `5,296`（`-70.8%`），`task-box` 误注入 `26 -> 0`。16 路并发 `start`（`180 ms` SSH 桩）`sync=busy` 由 `15/16 (93.8%)` 降至 `0/16`（`sync=cached` `15/16`，SSH 调用 `4 -> 2`）。真实 `~/memory` 跨仓 `doctor --workspace` `STALE_CODE_ANCHOR` 误报 `agent-hub` `4 -> 0`、`ahub-assistant` `1 -> 0`、`my-note` `28 -> 27`（消除 `Swatinem/rust-cache@v2`）。Layer A 隔离全链路（含 `dream --prune --dry-run` 与 `mcp` 8 工具）及必败边界单测全部通过。
- 未通过与未验证项：无失败测试；新提交待推送后观察 GitHub Actions `main` CI，且 `v0.22.0` 标签发布暂缓待 2026-12-28–2027-01-10 发布冻结期用户确认；`docs/19-reference-collection-feasibility.md` 保持未追踪状态。

## 近期待办与下一步

- **T153 线上 CI 复验与 `v0.22.0` 发布确认**：核对 `origin/main` 推送触发的 GitHub Actions `build.yml` 结果；待 2026-12-28–2027-01-10 发布冻结期获用户确认后再决定是否打 `v0.22.0` 标签、发布 Release 及同步远程主机。
- **Wave 1–4 真实宿主复验**：在真实宿主会话复验 `PreCompact` 钩子、发布二进制重打包产物冒烟，以及 `scripts/dream-headless.sh` 定时调度。
- **npm OIDC 复验**（[04 §6.1](./04-ui-and-cli-specification.md#61-发布入口)）：`memctl-pi` 已在 `v0.19.0` 验通 OIDC 自动发布与 provenance；待 `memctl-dsh` 下次升版推送 `v*` 标签时复验其 Trusted Publisher 配置。
- **宿主交互式与 MCP 审批补验及集成测试并行化**（[16](./16-mcp-tool-annotations.md)、[17](./17-omp-integration.md)）：推进 [当前事实](#当前事实) 未验证项（OMP 交互式、ThinkRail 与多宿主 `readOnlyHint` 审批、Delta 多类线程采集、CodeBuddy/WorkBuddy 交互式退出与 GUI、DSH `0.5.3` 桌面复验）；`internal/app` 已完成并行化，`tests/integration` 并行化待后续解耦 `a4_credentials_test.go` 等进程级环境变量依赖。
