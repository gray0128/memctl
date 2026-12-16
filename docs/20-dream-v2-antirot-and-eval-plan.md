# 20. Dreaming 去远端化、记忆防腐与检索评测演进方案

> 图位置：本文是针对 `memctl` `v0.18.1`（`HEAD` `0454c4b`）的深度架构审查与四波次演进方案，按 [方案索引](./README.md) 的规范图规则，未实施的演进方案不进入 spec 图（不添加 frontmatter）；当前生效契约仍以 [方案索引](./README.md) 下的 `00` 至 `17` 号文档为准。待各波次实施并验收后，将契约变更并入 [01. 架构与模块](./01-architecture-and-modules.md)、[02. 模型与契约](./02-domain-models-and-contracts.md)、[03. 流程与恢复](./03-workflows-and-dataflows.md)、[04. CLI、UI 与分发](./04-ui-and-cli-specification.md)、[05. 验收与交付](./05-validation-and-delivery.md)、[10. 记忆更新与过期](./10-memory-lifecycle.md) 与 [12. 跨会话新记忆提炼](./12-session-corpus-dreaming.md)，并退役 [11. GitHub Actions Dreaming](./11-github-actions-dreaming.md)。
>
> 证据等级标记：`【已证实】` 表示已核对确切源码路径或公开一手文献；`【工程推演】` 表示基于源码与外部实证的架构设计；`【待确认】` 表示正式启动编码前待维护者拍板的设计取舍。

## 1. 核心判断与外部一手证据基线

**核心结论**：`memctl` 应当彻底移除 [GitHub Actions 远端 Dreaming 轨道](./11-github-actions-dreaming.md)，把全部整理能力收敛到「本地原始会话证据 + 代码真源锚点 + 结构化受控提案 + 人工确认 `apply`」一条轨道上；同时围绕**检索质量评测**、**纵深记忆防腐**与**本地无头异步整理**补齐四波次改造。

### 1.1 外部一手研究与工程实践基线 `【已证实】`

1. **写时有损压缩陷阱与分层派生视图**：Arjun Kumar / Hatchery 在《The Bitter Lesson for Agent Memory》（2026-12，[X 原帖](https://x.com/arjunkmrm/status/2128150195246661867)）与 [arXiv:2610.30755](https://arxiv.org/pdf/2610.30755) 中实证，朴素原文历史检索加重排在 4 个长期对话基准的 7 项设定中获 6 项第一，而叠加写时抽取的「原子事实」反而使分数下降 `-19.62` 分；伴随模型能力提升，纯靠离线总结对话对原始日志不产生显著增益，记忆层应当定位为**不可变事件日志之上的高杠杆派生视图**（用于路由加速、跨会话硬规则与错误证伪，而非替代原始日志做剧情摘要）。Letta 在 LoCoMo 上的基线评测也验证了朴素文件系统加 `grep` 可达 `74.0%`，并引入基于 Git 的 `MemFS` 防止离线整理出错无法回滚（[arXiv:2504.13171](https://arxiv.org/abs/2504.13171)）。
2. **编译式知识库与离线纠错减法**：Andrej Karpathy 在《LLM Knowledge Bases / LLM Wiki》（2026-04，[X 原帖](https://x.com/karpathy/status/2040470801506541998)、[llm-wiki.md](https://gist.github.com/karpathy/442a6bf555914893e9891c11519de94f)）提出只读原始素材层与可变编译层的硬隔离，以及 `Ingest`（发现冲突时显式标记而非静默追加）、`Query`、`Lint` 三原语。Anthropic《The components of agent memory》（[官方研究](https://www.anthropic.com/research/components-of-agent-memory)）、[Managed Agents Dreams](https://platform.claude.com/docs/en/managed-agents/dreams) 与 [Claude Code Memory](https://code.claude.com/docs/en/memory) 进一步给出生产经验：`MEMORY.md` 严控在 `200` 行或 `25 KiB` 纯目录上限内、按 `>= 24` 小时且 `>= 5` 个新会话双门限触发后台整理、将相对时间改写为绝对日期、采用单页面单写者归属避免并发覆写（多写者共享页事实保留率从 `72%` 跌损恢复至单写者 `100%`），并用 Copy-on-Write 新存储隔离写入避免直接污染当前记忆。
3. **前缀缓存保护与代码耦合边界**：Manus《Context Engineering for AI Agents》（[官方博客](https://manus.im/blog/Context-Engineering-for-AI-Agents-Lessons-from-Building-Manus)）指出 Agent 循环输入输出 Token 比高达 `100:1`，任何头部动态内容都会从第 `0` 字节击穿 Prefix KV-Cache，必须坚持静态前缀前置与错误轨迹保留。ETH Zurich《Evaluating AGENTS.md》（[arXiv:2602.11988](https://arxiv.org/abs/2602.11988)）在 SWE-bench Lite 与 CTXbench（138 例）上实测，LLM 自动生成的仓库级上下文文件对成功率无显著增益（`-0.5%` / `-2%`），反而使推理成本上升 `+20%` 至 `+23%`。GitHub Copilot Agentic Memory（[GitHub Blog](https://blog.github.com/ai-and-ml/github-copilot/building-an-agentic-memory-system-for-github-copilot/)）在生产 A/B 中采用「写时强制附代码引用 + 读时即时核验（JIT Verification）+ 28 天未强化自动过期」，使 PR 合并率提升 `+7%`（`90%` 对 `83%`）。
4. **检索评测与记忆防腐基准**：LongMemEval（[arXiv:2410.10813](https://arxiv.org/abs/2410.10813)）确立了「检索-阅读解耦」与「拒答（Abstention）」维度；MemoryAgentBench（[arXiv:2507.05257](https://arxiv.org/abs/2507.05257)）与 MemBench（[arXiv:2506.21605](https://arxiv.org/abs/2506.21605)）补充了选择性遗忘、时延与 Token 税指标；HaluMem（[arXiv:2511.03506](https://arxiv.org/abs/2511.03506)）与 AMA-Bench（[arXiv:2602.22769](https://arxiv.org/abs/2602.22769)）证明上游提取与更新幻觉会在下游问答阶段级联放大。防腐方面，Zep/Graphiti 双时态模型（[arXiv:2501.13956](https://arxiv.org/abs/2501.13956)）以状态失活替代物理硬删；FadeMem（[arXiv:2601.18642](https://arxiv.org/abs/2601.18642)）验证访问效用调制衰减优于单纯时间 TTL；STALE（[arXiv:2605.06527](https://arxiv.org/abs/2605.06527)）与过期指令研究（[arXiv:2611.09802](https://arxiv.org/abs/2611.09802)）表明大模型极难自发识别局部重构造成的隐式语义失效；Chroma Context Rot（[研究报告](https://research.trychroma.com/context-rot)）证实长输入下推理精度呈连续滑坡；AgentPoison（[arXiv:2407.12784](https://arxiv.org/abs/2407.12784)）、MINJA（[arXiv:2503.03704](https://arxiv.org/abs/2503.03704)）与 MemoryGraft（[arXiv:2512.16962](https://arxiv.org/abs/2512.16962)）揭示了未经来源隔离的记忆投毒风险。

### 1.2 演进边界（采纳项与明确拒绝项） `【工程推演】`

| 维度 | 本方案采纳项 | 明确拒绝项 |
| --- | --- | --- |
| 存储与索引 | Markdown + Git 为唯一事实来源，延续纯 Go 内存分词 BM25 与一跳 `relatedFiles` 图谱 | 不引入向量数据库、SQLite 向量边车或后台常驻守护进程 |
| 写入与整理 | 平时按需写入 + 局部 `operations[]`；后台生成 Copy-on-Write 提案，经 `memctl ui` / `--apply` 人工确认提交 | 不在多机 Git 拓扑下由后台 LLM 无人值守直写主库；不把 `dream` 做成对话剧情摘要器 |
| 项目内容边界 | 异步仅做「锚点漂移反查」与「决策理由、不变量、事故根因提炼」 | 严禁把代码目录树、符号表、依赖图或逐次提交代码流水账写入散文记忆；严禁引入类似 `activeContext.md`/`progress.md` 的单任务进度文件 |

---

## 2. 移除 GitHub Actions 远端 Dreaming 的依据、爆炸半径与替代设计

### 2.1 结构性缺陷与退役依据 `【已证实】`

1. **脱离事实基线（Ground Truth Blindness）**：GitHub Actions 运行在云端临时容器，无法访问本机 `~/.agent-memory/repos/<repoId>/cache/corpus/` 中的 `SessionDigest` 与 `toolOutcomes`，只能对着静态 Markdown 做无凭据改写，既无法对照工具报错证伪旧记忆，也违背本地有损压缩防护原则。
2. **工作流模板版本自锁死（Pin Drift）**：[`workflowVersionStatus`](../internal/dream/service.go#L366-L385) 强校验仓库内工作流模板的固定版本必须与本地二进制版本完全一致，每次常规升级都会使已有仓库工作流跌入 `WORKFLOW_STALE` 停摆状态。
3. **安全面与操作成本过高**：远端轨道要求在私有 Git 仓库托管第三方 LLM API Key Secrets、将全量明文记忆上传至云端执行器、反复创建与删除 `dream/req/**` 与 `dream/res/**` 分支并轮询 `git ls-remote`。
4. **代码与维护包袱失衡**：单二进制内部额外承担 4 家大模型提供商 HTTP 客户端与两套提示词及校验逻辑，移除远端轨道预计可净删约 `2,300` 行非测试 Go 代码。

### 2.2 源码级爆炸半径与拆解守卫 `【已证实】`

| 层次 | 涉及源码与文档路径 | 处理动作与安全守卫 |
| --- | --- | --- |
| CLI 与帮助 | [`internal/cli/dream.go`](../internal/cli/dream.go)、[`internal/cli/help_data.go`](../internal/cli/help_data.go)、[`internal/cli/ui.go`](../internal/cli/ui.go) | 移除 `--runner`、`--init-workflow`、`--worker`、`--ref`、`--base-head` 与 `SetVersion` 注入；收敛为 `--prepare`、`--propose`、`--list`、`--show`、`--apply` 五种本地互斥模式。 |
| 内嵌模板 | [`internal/assets/dream/memctl-dream.yml`](../internal/assets/dream/memctl-dream.yml)、[`internal/assets/embed.go`](../internal/assets/embed.go) | 删除内嵌工作流 YAML 模板与 `DreamWorkflow` 嵌入变量。 |
| `internal/dream` 包拆分 | [`worker.go`](../internal/dream/worker.go)、[`remote.go`](../internal/dream/remote.go)、[`workflow.go`](../internal/dream/workflow.go)、[`provider.go`](../internal/dream/provider.go)、[`service.go`](../internal/dream/service.go)、[`dream.go`](../internal/dream/dream.go) | **先拆后删**：`worker.go`（891 行）中约 `220` 行静态图谱与诊断辅助函数（`fileSet`、`problemSet`、`linkProblemKey`、`staticFinding`、`staticFindings`、`EntryBloatLines`、`reviewFindings`、`reachablePaths`、`hasMetadata`、`metadataValue`、`normalizeFact`、`uniqueStrings`）被 `local.go`、`propose.go` 与 `operations.go` 直接调用，必须先抽离至新文件 `internal/dream/static.go`，再整文件删除 `remote.go`、`workflow.go`、`provider.go` 与 `worker.go` 剩余代码，并精简 `service.go` 与 `dream.go`。**必须保留** [`scope.go`](../internal/dream/scope.go#L32)、[`internal/vault/path.go`](../internal/vault/path.go#L70) 与 [`internal/vault/write.go`](../internal/vault/write.go#L112) 对 `.github` 目录的读写拒绝边界。 |
| 应用与 MCP | [`internal/app/dream.go`](../internal/app/dream.go)、[`internal/app/app.go`](../internal/app/app.go)、[`internal/mcp/tools.go`](../internal/mcp/tools.go) | 清理 `DreamPreview`、`DreamBegin`、`DreamRun`、`DreamBackendStatus`、`DreamBackendReady`、`InitDreamWorkflow`、`DreamWorker` 与 `SetVersion`；`internal/mcp/tools.go` 原本仅暴露 `memory_dream_prepare` 与 `memory_dream_propose`，无需改动。 |
| HTTP 与 Web UI | [`internal/server/server.go`](../internal/server/server.go)、[`internal/server/dream.go`](../internal/server/dream.go)、[`internal/server/ui.go`](../internal/server/ui.go)、[`web/index.html`](../web/index.html)、[`web/src/api.js`](../web/src/api.js)、[`web/src/dreams.js`](../web/src/dreams.js)、[`web/src/components/DreamPanel.jsx`](../web/src/components/DreamPanel.jsx) | 移除 `POST /api/v1/dream:preview` 路由、并发槽位与 `index.html` 远端状态占位符；前端移除提供商下拉框与发起按钮，仅保留 `RUNNER_LABELS` 历史只读兼容展示，将「整理」视图收敛为本地提案队列、逐文件 Diff 审阅与人工确认 Apply 工作台（改后运行 `make ui`）。 |
| 测试与分片 | `internal/assets/assets_test.go`、`internal/cli/dream_worker_test.go`、`internal/dream/{worker,transport,dream}_test.go`、`tests/integration/d1_dream_test.go`；`internal/app/{dreamapply,lifecycle,readsvc}_test.go`；`tests/integration/{d2_dream_apply,b1_server,t037_release}_test.go`；[`scripts/test-shards.txt`](../scripts/test-shards.txt) | 纯远端/工作流测试直接删除（先将 `dream_test.go` 的 `protectedPath` 用例迁出至 `scope_test.go`）；共用 `ApplyDream` 与服务端安全边界测试改为通过 `DreamPrepareLocal` + `DreamProposeLocal` 构造提案或改探 `/api/v1/dream:apply`，严禁整文件删除；同步更新分片清单。 |
| 契约文档与仓库 | [`docs/11-github-actions-dreaming.md`](./11-github-actions-dreaming.md)、[`skills/memctl/SKILL.md`](../skills/memctl/SKILL.md)、[`docs/STATUS.md`](./STATUS.md) 及 `01`/`02`/`03`/`04`/`05`/`10`/`12`/`README`/`how-it-works` | 退役 `11` 号文档并移除其规范图节点，同步精简 `docs/STATUS.md` 以满足 `12,000` UTF-8 字符硬门禁。历史用户仓库中残留的 `.github/workflows/memctl-dream.yml` 须在确认后经一次性清理提交移除。 |

### 2.3 移除 Actions 后必须补齐的两项本地能力 `【工程推演】`

1. **无未消费会话时的存量静态归并原语（Static Consolidation）**：当前 [`operations.go`](../internal/dream/operations.go#L94-L99) 与 [`propose.go`](../internal/dream/propose.go#L659-L705) 强制要求 `append_entry`/`replace_entry` 及非逐字一致的整理必须引用非空 `sessionIndices`。当 `len(sessions) == 0` 时，本地轨道无法通过结构化操作合并 `NEAR_DUPLICATE` 或折叠 `TOPIC_BLOAT`。改造后需允许在无新会话时执行**多目标基线归并**：目标条目的 `Sources` 自动取被归并基线条目的来源并集（`added` 取其中最新日期），由服务端校验禁止凭空引入外部 `source`，同时为 `append_entry` 与 `replace_entry` 增加可选 `detailLines []string` 字段，替代高出错率的整文件 `files[]` 重写路径。
2. **零内置密钥的本地无头异步整理模式（Async Local Headless）**：不在 `memctl` 二进制中重新塞入大模型 HTTP 客户端，而是由外部定时或闲时调度器（如 `launchd`、`systemd --user` 或任务编排器）在满足触发门限时，以 `AGENT_MEMORY_CORPUS=0`（防止异步整理自身会话重新写回语料池）拉起本机已认证的非交互 Agent CLI（只读代码工作区），按单项目依次运行 `memctl dream --prepare --project <name>` 与 `memctl dream --propose`；提案保存在本地提案队列后，于下一次会话启动尾部输出单行提醒，由人工在 Web UI 或终端确认 `--apply`。

---

## 3. 本地 `corpus`、`dream` 与 `session` 现存代码缺陷清单 `【已证实】`

逐文件审查后定位到 7 处直接影响召回、窗口吞吐与缓存效率的代码级缺陷，纳入 Wave 2 一并根治：

1. **Antigravity 与 CodeBuddy 会话 `toolOutcomes` 恒为空**：[`internal/corpus/antigravity.go`](../internal/corpus/antigravity.go#L48-L80) 与 `codebuddy.go` 未调用 [`recordOutcome`](../internal/corpus/outcome.go#L50)，导致重度使用的会话缺少失败命令与工具结果摘要，削弱了 `dream --prepare` 对照执行证据证伪旧记忆的能力。
2. **子目录与 Git Worktree 会话在补扫时被误丢弃**：`PrepareLocal` 对请求目录调用了 `ResolveProjectRoot`，但 [`backfill.go`](../internal/corpus/backfill.go#L136)（含第 `348`、`385` 行嗅探逻辑）与 [`collect.go`](../internal/corpus/collect.go#L113-L131) 对日志提取出的 `parsed.cwd` 仅调用 `evalSymlinksSafe`，未归一化至 Git 根目录，导致在子包目录或 `git worktree` 中启动的会话被误判为 `SkippedProject` 丢弃。
3. **长会话增量回合丢失与 `--project` 补扫错位**：[`backfill.go`](../internal/corpus/backfill.go#L122-L124) 只要 `cached` 为真即直接跳过，不检查 `candidate.mtime > existing.UpdatedAt`，导致无实时 Stop Hook 宿主的长会话后续新增回合在 `14` 天窗口内永久漏采；同时 [`local.go`](../internal/dream/local.go#L227-L233) 调用 `corpus.Backfill` 时固定传入当前进程工作目录，在指定 `--project <other>` 或常驻 MCP 进程中无法补扫目标项目会话。
4. **无产出普通会话饥饿阻塞 `12` 会话窗口**：[`propose.go`](../internal/dream/propose.go#L732-L760) 的 `consumableDigests` 仅把被 `operations[].sessionIndices` 实际引用的会话标记为 `consumedBy`。一批 `12` 个会话中若有 `10` 个普通问答无需提取新记忆，这些会话在 `14` 天 TTL 内会反复占据下次 `prepare` 的前 `10` 个席位，使更早的高价值会话长期饥饿。需在 `DreamProposeInput` 增加可选 `reviewedSessionIndices []int`，将经显式审阅确认无产出的会话一并标为已消费。
5. **`prepare` 全库全文无差别装载膨胀上下文**：[`local.go`](../internal/dream/local.go#L599-L615) 每次都会把全库所有受管 Markdown 原文塞入 `bundle.Files`。当库容超过百 KB 时大量无关项目正文挤占上下文。主路径下应默认仅返回 `MEMORY.md`、当前项目相关主题全文以及其余主题文件的 `{path, revision, title, headings, lineCount}` 目录摘要，并保留 `--include-all-files` 供跨文件重构时按需展开。
6. **`relatedExistingEntries` 漏读根索引项目映射与空会话断路**：[`related.go`](../internal/dream/related.go#L226-L243) 的 `entryInProject` 仅按文件名前缀与条目元数据匹配，未复用 `session.go` / `readsvc.go` 中解析 `MEMORY.md` `## Index` 行 `[project: <name>]` 的逻辑，导致目录名与专题文件名不一致的项目全部丢失 `+2.0` 项目加权；同时第 `70` 行在 `len(sessions) == 0` 时直接返回 `nil`，与「无新会话时仍复核未验证 `hypothesis`」的契约冲突；且跨 `12` 会话词频池化淹没短纠正会话并漏掉 `turn.Tools` 参数词，结构体亦缺少 `Kind`、`Status` 与 `DetailLines`。
7. **`SessionStart` 注入布局击穿跨会话 Prefix KV-Cache**：[`internal/app/session.go`](../internal/app/session.go#L233) 在头部先输出每次变化的会话 UUID `source tag` 与 `sync` 状态，然后才拼接静态 `INSTRUCTIONS` 与 `MEMORY.md`。应重排为 `Static-First, Volatile-Last`（固定操作手册 -> 稳定排序 `MEMORY.md` -> 当前项目精简热记忆 -> 末尾动态会话身份、同步状态与待审/双门限单行提示），同时将历史 `kind: event` 条目移出默认启动预加载，减少无关上下文噪声。

---

## 4. 纵深记忆防腐机制与异步项目变更整理设计 `【工程推演】`

### 4.1 写时防线与压缩前证据抢救

1. **相对时间词写时拦截**：在 `memctl add`、`memory_append` 与 `dream --propose` 边界校验中，复用现有元数据规则检测未锚定绝对日期或版本号的相对时间表达（如 `昨天`、`今天`、`近期`、`上周`、`yesterday`、`last week`、`recently`），命中时返回 `INVALID_ARGUMENT` 提示改写为 `YYYY-MM-DD`、具体版本号或显式 `--until`。
2. **宿主 `PreCompact` 证据快照**：在支持压缩前钩子的宿主插件中注册轻量钩子，在上下文被有损摘要前将未消费的原始 `turns/toolOutcomes` 增量写入本地 `~/.agent-memory` 语料缓存（绝不向 Git 记忆库自动灌水），保证长会话的早期报错轨迹不因中途压缩而丢失。

### 4.2 代码/环境真源锚定与老化续期机制

单纯依赖固定天数 TTL 无法区分「低频但常青的系统红线」与「重构当天即失效的实现细节」，防腐体系改为按生命周期分治：

1. **可选可验证锚点元数据 `anchors`**：利用 [`internal/vault/parse.go`](../internal/vault/parse.go) 的开放元数据模型，支持可选 `anchors` 键（例如 `anchors: internal/dream/worker.go#reviewFindings` 或多个逗号分隔路径），并支持从 `factText` / `DetailLines` 反引号中自动提取仓内相对文件路径。在 `doctor` 传入工作区根路径或 `PrepareLocal`（已持有 `req.Cwd` 项目根）执行时，使用只读 `os.Stat`、轻量正则符号检查或基于上次锚定 `commit` 至 `HEAD` 的 `git diff` 零模型成本检出路径消失或发生关键变更的条目，发出 `STALE_CODE_ANCHOR` 警告并置顶送入 `relatedExistingEntries`。
2. **假设老化与状态核验续期戳 `verified`**：对 `status: hypothesis` 超过 `14` 至 `30` 天未获复现验证的条目在 `doctor` 中升级输出 `STALE_HYPOTHESIS`；新增可选 `verified: YYYY-MM-DD` 元数据，当 `replace_entry` 核验某条长期状态依然成立时仅刷新 `verified` 而不篡改原始 `added` 日期，同时使 [`RecencyBoost`](../internal/vault/search.go#L431) 取 `max(added, verified)`。
3. **高 IDF 专有词矛盾聚类**：在 [`NearDuplicates`](../internal/doctor/doctor.go#L501) 的 `Jaccard >= 0.75` 检测之外，新增面向同主题内共享高 IDF 技术标识符（如端口、CLI flag、错误码、配置路径）但数值或否定极性不同的矛盾候选分组，辅助整理阶段识别显式与隐式状态冲突。

### 4.3 异步项目内容与变更整理规范

1. **严格的内容分层**：源码目录、符号定义、调用链与依赖关系交给代码索引工具；逐提交实现细节留在 `git log`；异步整理管线仅消费高信噪比变更源（已合并 PR 的评审纠偏、架构契约文件变更、发布记录与命中已有记忆 `anchors` 的 `git diff`），先跑只读漂移反查，再按需提炼不可从静态代码推导的约束与排障结论。
2. **双门限探针与防抖分区执行**：在 `SessionStart` 尾部（Volatile 区）嵌入轻探针，仅当满足 `距上次 apply >= 24 小时` 且 `未消费会话 >= 5 个`（或检测到 `STALE_CODE_ANCHOR`）时提示整理就绪。外部无头异步作业对变更事件做 `30`–`60` 分钟防抖与游标水位线过滤，按「单项目/单主题文件」分区串行生成 Copy-on-Write 提案，绝不并发写入同一汇总文件。

---

## 5. 检索命中质量四层评价体系 `【工程推演】`

借助 [`internal/vault/search.go`](../internal/vault/search.go#L511) 纯内存确定性排序函数与可注入时钟，将检索评价从「关键词自回归」升级为四层量化验证：

1. **L1 离线确定性检索基准（`search_eval_test.go` / 只读评测入口）**：计算条目级 `MRR@5`、`Recall@5`、`nDCG@10`、一跳 `relatedFiles` 命中增益与 `related.go` 的 `ContradictionRecall@20`。评测集必须包含四类题型并经过无记忆盲测过滤与时间切片快照隔离：
   - **症状与意图改写题（`>= 40%`）**：禁止出现目标条目中的稀有代码标识符、端口号或错误码，真实检验中英跨语言与同义词差距；
   - **跨文件一跳题（`>= 20%`）**：检验经 `MEMORY.md` 与 `[[wikilink]]` 跳转汇总完整上下文的能力；
   - **不可答拒答负例（`>= 20%`）**：领域相近但记忆库明确缺失的查询，检验误命中控制与诚实拒答；
   - **新旧冲突硬负例（`>= 20%`）**：同项目不同版本的干扰条目，检验热条目与已验证状态对过时记录的排序压制。
2. **L2 上下文组装指标**：统计 `Context Precision`、启动注入总字节、被截断行数与冷归档隔离率（`0` 泄漏）。
3. **L3 反事实消融抽测（高频项目定期执行）**：对比 `No-Memory`、`Retrieved-Memory`、`Oracle-Memory` 与 `Stale/Distractor` 四组任务表现，分别定位记忆净增益（防止负迁移）、检索差距与阅读遵循差距。
4. **L4 本地隐式遥测（不进 Git）**：仅在 `~/.agent-memory/` 运行态日志中记录脱敏查询指标，按周汇总 `Zero-Hit Rate`（零命中高频词）、`Query Reformulation Rate`（同会话 `60` 秒内换词重试）、`Search-to-Read` 检后点击率、启动注入引用率及检后工具失败率，直接发现长期无用的常驻条目与词汇盲区。

---

## 6. 分波次实施路线、验收标准与待确认事项

### 6.1 四波次实施路线 `【工程推演】`

| 波次 | 范围与涉及模块 | 核心交付内容 | 验收标准 |
| --- | --- | --- | --- |
| **Wave 1：去 GitHub Actions 化与补基线归并原语** | `internal/dream`、`internal/assets`、`internal/cli`、`internal/app`、`internal/server`、`web/`、`docs/`、`tests/` | 抽离 `static.go` 后删除远端/工作流/提供商代码与 `--runner` 等 5 个远端 flag；移除 `dream:preview` 与 UI 发起控件；`operations[]` 补齐无会话基线归并能力与 `detailLines []string`；迁移共有测试夹具并退役 `docs/11`。 | `make ui`、全量 Go 单测与集成四分片全部通过；`go vet` 与帮助契约测试通过；保留 `.github` 写入禁区；二进制体积与代码行数净减。 |
| **Wave 2：修复本地 `corpus` / `dream` / `session` 7 处缺陷** | `internal/corpus`、`internal/dream`、`internal/app/session.go` | 补齐 Antigravity/CodeBuddy `recordOutcome`、日志 `cwd` `ResolveProjectRoot`、`Backfill` 增量刷新与 `--project` 传递；新增 `reviewedSessionIndices`；`prepare` 默认按项目精简装载；修复 `related.go` 根索引项目映射与空会话假设召回；重排 `SessionStart` 为 `Static-First, Volatile-Last` 并输出双门限/待审单行提示。 | 子目录、Worktree 与长会话增量回放单测通过；12 会话窗口无饥饿验证通过；`prepare` 负载显著下降且 `SessionStart` 前缀跨会话字节完全稳定。 |
| **Wave 3：原生防腐锚点、`PreCompact` 与相对时间守卫** | `internal/vault`、`internal/doctor`、`internal/dream`、宿主插件 | `add`/`propose` 拦截未锚定相对时间词；支持 `anchors` 与 `verified` 元数据及 `git diff` 只读漂移告警 `STALE_CODE_ANCHOR`、`STALE_HYPOTHESIS`；新增高 IDF 冲突聚类；宿主接入 `PreCompact` 本地原始证据抢救。 | 植错测试确认未锚定相对时间词被稳定拒绝；构造源码删改后 `doctor` 与 `prepare` 零模型成本检出 `STALE_CODE_ANCHOR`；`PreCompact` 不写主库且完整保留 `toolOutcomes`。 |
| **Wave 4：检索量化评测底座与无头异步调度** | `internal/vault/search_eval_test.go`、CLI 遥测与外部调度脚本 | 落地四类题型条目级 `MRR@5`/`Recall@5`/`ContradictionRecall@20` 基准集；保存脱敏本地检索遥测统计；封装 `AGENT_MEMORY_CORPUS=0` 单项目无头异步调度样例并接入文档规范。 | 评测基准可重复运行并暴露真实改写盲区；无头异步调度只生成本地 `ready` 提案不直改主库且无并发覆盖。 |

### 6.2 正式编码前待确认事项 `【待确认】`

1. **无会话基线归并的操作形式**：在 Wave 1 补齐跨旧条目合并与存量状态折叠时，倾向于在 `operations[]` 新增显式 `"op": "merge_entries"`（传入 `targetEntryIds: [...]`），还是直接扩展现有 `"op": "replace_entry"` 支持多目标 `targetEntryIds` 与空 `sessionIndices`？（建议至少兼容 `replace_entry` 多目标形式，减少交互操作复杂度。）
2. **存量个人记忆仓库旧工作流清理**：Wave 1 合并后，是否同时在个人记忆仓库中经一次性授权清理提交移除已停摆的 `.github/workflows/memctl-dream.yml` 及远端仓库中的模型 API Key Secrets？
