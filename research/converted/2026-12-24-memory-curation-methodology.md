# 从第一性原理到工程闭环：AI Agent 分场景记忆整理方法论与 `memctl` 治理体系

> 报告编号：`RES-20261224-MEMORY-CURATION`（`v1.0`）
> 状态：`Converted`（配套整理技能 [`skills/memctl-curation/`](../../skills/memctl-curation/SKILL.md) 已落盘，衍生的 [21. 条目级写原语、一等冷归档与检索分层演进方案](../../docs/21-curation-primitives-and-archive-tier-plan.md) Wave 1a–3 已完成内核实现并同步 `docs/01/02/03/04/05/09/10/12`、`SKILL.md` 与 `README.md`；以源码与 `docs/` 为准）
> 调研日期：`2026-12-24`
> 运行基线：`memctl v0.20.0`、`darwin/arm64`
> 证据分级：`【一手实证】` 表示已核对公开论文、官方工程博客或技术报告的具体实验指标；`【源码/实测证实】` 表示已直接验证本仓 `memctl v0.20.0` Go 源码或真实生产记忆库只读统计数据；`【工程推演】` 表示基于上述事实导出的形式化准则与参数阈值。

## 核心结论

LLM Agent 长期记忆的退化不是磁盘或上下文容量耗尽，而是由**注意力配分稀释（Context Rot）**、**同实体旧值前摄干扰（Proactive Interference）**、**系统前缀抖动击穿 Prefix KV-Cache（10 倍推理成本惩罚）**以及**无查询先验的写时有损压缩（级联幻觉）**四股物理机制共同驱动。高可靠记忆整理不能套用统一的过期时间或摘要提示词，必须建立「不可变原始证据层 $\mathcal{L}_{\text{raw}}$ $\to$ 按需检索冷索引层 $I_{\text{cold}}$ $\to$ 会话冻结热注入层 $B_{\text{hot}}$」三级存储拓扑，并按**「外部真源耦合度（五大领域） $\times$ 认知生命周期原语（五种表征）」**二轴正交矩阵分治：软件工程项目以**代码锚点与结构下沉**驱动硬淘汰与反向收割；个人生活习惯以**多观测频次门控（$N \ge 3$）与情境条件分裂**驱动渐进演化；基础设施运维以**低频高危零短 TTL + 间隔探针续期**维持常青。

---

## 1. 第一性原理：为什么记忆不整理必然退化，瞎整理退化更快

### 1.1 四大退化物理定律

1. **注意力配分稀释与语义干扰（Context Rot）`【一手实证】`**
   Chroma Research 在 [Context Rot: How Increasing Input Tokens Impacts LLM Performance](https://research.trychroma.com/context-rot)（2025-07，横跨 18 个闭源与开源前沿模型）中证明，在远未达到标称上下文上限前，模型推理准确率已随输入长度非线性下滑；当上下文中混入与目标问题高语义重叠但结论过时的**语义干扰物（Semantic Distractors）**时，仅 1 条干扰项即可引发显著掉分。设单头注意力对当前有效事实 $t^*$ 的权重为：

   $$\alpha_{t^*} = \frac{\exp(q^\top k_{t^*} / \sqrt{d})}{\exp(q^\top k_{t^*} / \sqrt{d}) + \sum_{j \in \mathcal{D}_{\text{sem}}} \exp(q^\top k_j / \sqrt{d}) + \sum_{m \in \mathcal{D}_{\text{irr}}} \exp(q^\top k_m / \sqrt{d})}$$

   同一实体的历史旧状态与近似重复条目恰好落入高内积干扰集 $\mathcal{D}_{\text{sem}}$（$q^\top k_j \approx q^\top k_{t^*}$），从分母直接稀释有效事实的注意力质量。

2. **前摄干扰的对数线性崩溃（Proactive Interference）`【一手实证】`**
   PI-LLM 研究（[arXiv:2506.08184](https://arxiv.org/abs/2506.08184)，2025-06）证实，当同一键在上下文中经历多次顺序状态更新（$k \leftarrow v_1, v_2, \dots, v_n$），即便最新值 $v_n$ 紧贴查询提示词正前方，模型提取 $v_n$ 的准确率仍随旧值数量呈**对数线性跌向 0**，且显式提示词（「忽略旧值」）与思维链（CoT）均无法消除该干扰。LongMemEval（[arXiv:2410.10813](https://arxiv.org/abs/2410.10813)，ICLR 2025）与 MemoryAgentBench（[arXiv:2507.05257](https://arxiv.org/abs/2507.05257)，2025-07）进一步证明，在跨会话「知识更新（Knowledge Update）」与「冲突消解」任务中，只要被证伪的旧状态仍残留在活跃检索层，模型就会高频输出过期结论。
   - **第一推论（单值无矛盾不变量）**：在活跃记忆正文中写「以前是 X，现在改为 Y」或同时保留新旧两条状态，等于主动注入最强前摄干扰源。可变状态必须**原地覆写或物理移出活跃层**，历史变更轨迹只留给 Git 提交树。

3. **Prefix KV-Cache 经济学与会话冻结铁律 `【一手实证】`**
   Manus AI 在 [Context Engineering for AI Agents](https://manus.im/blog/Context-Engineering-for-AI-Agents-Lessons-from-Building-Manus)（2025-07）中披露，自主 Agent 工具循环的输入与输出 Token 比例高达 `100:1`；主流模型命中前缀缓存的输入成本约为 `0.30 USD / MTok`，未命中重算预填充约为 `3.00 USD / MTok`，相差 **10 倍**并直接决定首字延迟（TTFT）。
   - **第二推论（会话内只读冻结 + 静态前置）**：热注入区必须在会话启动时快照冻结（`Static-First, Volatile-Last`），严禁在单次会话回合之间动态重组系统前缀；记忆整理只能作为**会话间（Sleep-time / Inter-session）批处理事务**运行。

4. **写时有损压缩陷阱与级联幻觉 `【一手实证】`**
   《The Bitter Lesson for Agent Memory》（[arXiv:2610.30755](https://arxiv.org/pdf/2610.30755)）在 4 个长对话基准的 7 项设定中证实，保留原文检索加重排获得 6 项第一，而叠加写时抽取的去语境「原子事实」反而使指标暴跌 `-19.62` 分。HaluMem（[arXiv:2511.03506](https://arxiv.org/abs/2511.03506)，2025-11）将评测拆解为提取、更新、问答三阶段后证实，脱离原始执行轨迹的无凭据合并会在更新阶段大量制造条件遗漏与冲突捏造，并在下游不可逆放大。
   - **第三推论（编译视图定位）**：受管 Markdown 记忆库绝不是对话剧情摘要器，而是建立在不可变原始证据（本地脱敏会话轨迹 `SessionDigest` + `toolOutcomes` + 代码仓库 Git 真源）之上的**高杠杆路由与约束编译层**。

### 1.2 形式化优化目标与热驻留边际净密度判据 `【工程推演】`

将记忆系统建模为三级结构 $\mathcal{M} = (M_{\text{hot}}, I_{\text{cold}}, \mathcal{L}_{\text{raw}})$：
- $M_{\text{hot}}$：每轮无条件进入系统前缀的热工作集（`MEMORY.md` + 当前项目非事件热预载），受硬上限 $|M_{\text{hot}}| \le B_{\text{hot}}$（`200` 行 / `25 KiB`）约束；
- $I_{\text{cold}}$：按需经分词 BM25 与一跳 `[[wikilink]]` 图谱召回的冷知识库（`notes/<topic>.md` 与冷归档 `notes/archive-*.md`）；
- $\mathcal{L}_{\text{raw}}$：不进入推理上下文的持久溯源底座（记忆仓 Git 历史 + 本地 14 天 `SessionDigest` 语料缓存）。

对任意记忆条目 $m$（字节长度 $\ell(m)$，跨任务触发先验概率 $p_{\text{hit}}(m)$，漏检业务代价 $V(m)$，按需检索召回率 $r_{\text{cold}}(m) \in [0,1]$，无关回合引发的注意力干扰税 $\delta_{\text{rot}}(m)$），其驻留 $M_{\text{hot}}$ 的充要条件是**热驻留边际净密度**超过热预算影子价格 $\mu_{\text{hot}}$：

$$\rho_{\text{hot}}(m) = \frac{p_{\text{hit}}(m) \cdot \big[(1 - r_{\text{cold}}(m)) V(m) + \lambda_{\text{lat}} c_{\text{tool}}\big] - (1 - p_{\text{hit}}(m)) \cdot \lambda_{\text{rot}} \delta_{\text{rot}}(m)}{\ell(m)} > \mu_{\text{hot}}$$

由该式直接导出三条硬工程边界：
1. **什么必须驻留 $M_{\text{hot}}$**：跨项目高频协作偏好、以及**被动触发的安全禁令**（Agent 在犯错前不知道自己要犯错，不会主动发检索查询，即 $r_{\text{cold}}(m) \approx 0$ 且 $V(m)$ 极高），且必须压缩单行长度 $\ell(m)$ 以抬高密度。
2. **什么必须下沉 $I_{\text{cold}}$**：有明确报错码、命令名或子模块特征的排障配方与专题细节（遇症状时 BM25 召回率 $r_{\text{cold}}(m) \to 1$，而平时 $p_{\text{hit}}(m)$ 极低，常驻只会持续征收 $(1-p_{\text{hit}})\delta_{\text{rot}}$ 干扰税）。
3. **什么必须剥离至 $\mathcal{L}_{\text{raw}}$**：已被证伪状态、已完成待办、已被代码/Linter 接管的旧规（$V(m) \le 0$ 且 $\delta_{\text{rot}}(m) \gg 0$）。

---

## 2. 认知科学理论与 2024–2026 前沿系统横向对标

### 2.1 三大认知神经机制与 `memctl` 原语的同构映射

| 认知理论与奠基文献 | 核心生物计算机制 | 对应 `memctl` 架构与整理规则 |
| --- | --- | --- |
| **扩展记忆分类学**<br>Tulving (1972, 1985); Cohen & Squire (1980); Einstein & McDaniel (1990); Wood & Neal (2007) | 大脑物理分离五类记忆：**情景记忆**（锚定时空的事件，不可篡改过去）、**语义记忆**（去语境当前真值，随图式同化改写）、**程序性记忆**（触发条件 $\to$ 动作块，整块编译迁移）、**前瞻记忆**（待办意图，完成后触发**主动抑制 Post-completion Inhibition** 防重复执行）、**自传习惯记忆**（跨期重复强化才固化） | 分别精确对应 `kind: event`（`EVENT_PROTECTED` 只增不改）、`kind: state`（原位覆写）、`kind: procedural`（连带 2 空格缩进 `DetailLines` 整块维护）、`until: YYYY-MM-DD` / `todo`（到期自动隐藏 $R_i=0$，完结即删）、`MEMORY.md` `## Working preferences` |
| **互补学习系统（CLS）**<br>McClelland et al. (1995); Kumaran, Hassabis & McClelland (*TiCS* 2016) | 直接往慢速新皮层高学习率写入单次异常体验会导致**灾难性干扰**；海马体先以模式分离原样暂存单次情节，睡眠期经交错重放（Interleaved Replay）提取跨期统计不变量写入新皮层；仅高度契合既有图式的显式事实走快通道 | 单次会话的隐式倾向或孤证排障先以 `status: hypothesis` 模式分离隔离（21 天未复现升 `STALE_HYPOTHESIS` 淘汰）；跨 $\ge 2\text{–}3$ 个独立会话复现或用户显式命令才晋升 `status: verified` |
| **预测误差门控再巩固**<br>Nader et al. (*Nature* 2000); Sevenster et al. (*Science* 2013) | 单纯读取不会使长期记忆去稳定化；只有出现**预测误差 $\text{PE} = |\text{记忆预期} - \text{环境真实反馈}| > 0$** 时才开启再巩固重写窗口；$\text{PE} = 0$ 时仅强化提取通路 | $\text{PE} > 0$（命中 `STALE_CODE_ANCHOR`、`CONTRADICTION_CANDIDATE` 或 `toolOutcomes` 报错/用户纠偏）强制触发 `replace_entry`/`delete_entry`；$\text{PE} = 0$ 且跨间隔期（$\ge 14$ 天）复核成立仅盖章 `verified: YYYY-MM-DD`，保留原始 `added` |
| **失用新理论（$S_i$ vs $R_i$）**<br>Bjork & Bjork (1992) | 每条记忆解耦为单调不减的**存储强度 $S_i$** 与随语境竞争动态升降的**检索强度 $R_i$**；遗忘的功能不是擦除 $S_i$，而是压低过时项的 $R_i$ 以解除对当前状态的干扰 | `memctl` 四级 $R_i$ 梯度：① 热注入 $R_i = 1.0$ $\to$ ② 活跃主题文件 $R_i \in (0.3, 0.9)$ $\to$ ③ 冷归档 `notes/archive-*`（移出根索引与项目热前缀，$R_i \in (0.05, 0.3)$，仅深搜/一跳可达）及 30 天到期隐藏态（$R_i = 0$） $\to$ ④ Git 历史（活跃层 $R_i \equiv 0$，`git log -S` 中 $S_i$ 永久无损） |

### 2.2 前沿研究框架与成熟生产系统横向对比 `【一手实证】`

| 系统 / 研究 | 关键记忆分层与锚定机制 | 巩固、防腐化与淘汰机制 | 核心实证指标与工程教训 |
| --- | --- | --- | --- |
| **GitHub Copilot Agentic Memory**<br>([GitHub Blog, 2026-01](https://github.blog/ai-and-ml/github-copilot/building-an-agentic-memory-system-for-github-copilot/)) | 跨 Coding / CLI / Review 共享离散事实；**写时强制绑定代码文件与行号引用（Citations）** | **读时即时核验（JIT Verification）**比对当前分支实时源码，矛盾即当场自愈丢弃；默认 **28 天未核验自动过期** | 生产 A/B 测试中 Coding Agent **PR 合并率 `+7%`（`83% -> 90%`）**，Review 好评率 `+2%`（$p < 0.00001$） |
| **Anthropic Claude Code & Dreams**<br>([Components of Agent Memory, 2026-11](https://www.anthropic.com/research/components-of-agent-memory); [Claude Docs](https://code.claude.com/docs/en/memory)) | `CLAUDE.md`（团队硬契约）+ `MEMORY.md`（`<= 200` 行 / `25 KiB` 纯目录）+ 主题分页；三要素写法（规则 + 实测依据 + 陷阱） | `>= 24h` 且 `>= 5` 新会话异步触发 Dreaming，对照原始 Transcript 证伪旧笔记；**Copy-on-Write 提案隔离 + 单页单写者归属** | CL-Bench 区分 `checked/unconfirmed` 使 Sonnet 4.6 从 `0.364` 跃升至 `0.700`；多写者并发改同一汇总页事实保留率跌至 `72%`（单写者 `100%`）；死板「只记失败」教条使 Opus 5 暴跌 `-0.234` |
| **ETH Zurich `AGENTS.md` 评测**<br>([arXiv:2602.11988](https://arxiv.org/abs/2602.11988), 2026-02) | 评测自动生成与人工编写的仓库级上下文文件（SWE-bench & CTXbench） | 揭示「过度规格化（Over-Specification）」负迁移机制 | 把代码目录树与常规结构塞入记忆对解决率无增益（`-0.5% ~ -2%`），反而诱导过度探索使**推理成本上升 `+20%~+23%`** |
| **Zep / Graphiti**<br>([arXiv:2501.13956](https://arxiv.org/abs/2501.13956), 2025-01) | Episode 原文子图 $\to$ Semantic 实体边 $\to$ Community 聚类子图 | **双时态边模型**（`t_valid`/`t_invalid` + `t_created`/`t_expired`），矛盾新事实使旧边失活而非硬删 | LongMemEval 准确率最高提升 **`+18.5%`**，响应延迟降低 `90%` |
| **Letta (MemGPT) MemFS**<br>([arXiv:2504.13171](https://arxiv.org/abs/2504.13171); [MemFS Docs](https://docs.letta.com/concepts/memfs)) | Git 托管 Markdown 树：根文件热注入，子目录渐进披露 | **Sleep-time Compute** 空闲期离线重组目录与记忆块；Last-write-wins 覆盖 + Git 提交兜底回滚 | LoCoMo 上朴素文件系统 + `grep` 达 `74.0%`，Git 版本控制彻底解决离线误整理不可逆问题 |
| **FadeMem & MemoryBank**<br>([arXiv:2601.18642](https://arxiv.org/abs/2601.18642), 2026-01; [arXiv:2305.10250](https://arxiv.org/abs/2305.10250)) | 短期记忆层（SML 快衰减）+ 长期记忆层（LML 慢衰减核心约束） | 从单纯艾宾浩斯时间衰减升级为**任务相关性 + 访问频次 + 重要度联合调制的自适应遗忘**与碎片融合 | 在 LoCoMo 与 Multi-Session Chat 上**削减 `45%` 存储体积**，同时多跳推理精度反超全保留基线 |
| **LangMem & CoALA**<br>([LangMem Guide](https://langchain-ai.github.io/langmem/concepts/conceptual_guide/); [arXiv:2309.02427](https://arxiv.org/abs/2309.02427)) | 区分 Semantic **Profile**（单值严格 Schema）与 **Collection**（开放经验集），隔离 Procedural | 热路径工具直写 + 后台 `MemoryStoreManager` 异步归并 | 阐明单态属性必须走 Profile 原位 Patch，绝不能按 Collection 无限追加 |
| **Karpathy `LLM Wiki` & PARA**<br>([llm-wiki.md, 2026-04](https://gist.github.com/karpathy/442a6bf555914893e9891c11519de94f); [PARA](https://fortelabs.com/blog/para/); [Evergreen Notes](https://notes.andymatuschak.org/Evergreen_notes)) | 只读 `raw/` 素材层 + 编译态 `index.md` 与面向概念的常青页；Projects / Areas / Resources / Archives | **`Ingest`（冲突显式暴露）+ `Query` + `Lint`（查矛盾/孤儿/陈旧/断链）**；完结 Project 整包归入 Archives | 杜绝按日期记流水账（Episodic Dump），围绕稳定概念节点做原位复利重写 |
| **OpenAI ChatGPT Memory 实践教训**<br>([OpenAI Memory](https://openai.com/index/memory-and-new-controls-for-chatgpt/) 及行为隐私审计) | 显式 `Saved Memories` 列表 + 隐式 `Reference Chat History` 画像 | 约 `96%` 条目来自后台隐式提取，缺乏情境作用域标签与多观测门槛 | 暴露个人记忆四大顽疾：**单次偶发过度泛化、跨场景语境坍塌、多轮转述失真、瞬态医疗/情绪越界固化** |

---

## 3. 二轴正交记忆分类法：按内容类型覆盖不同场景

单一维度的 `state / event / procedural` 只能描述「怎么写」，无法回答「拿什么证伪、何时清理、冲突时覆盖还是拆分」。记忆整理必须同时锚定**领域真源轴（D1–D5）**与**认知表征轴（R1–R5）**。

```mermaid
flowchart TD
    Entry["待整理记忆条目 / 新会话候选信号"] --> DCheck{"第一轴：外部真源耦合域?"}

    DCheck -->|"有 Git 代码仓 / 编译器 / 测试真源"| D1["D1. 软件工程项目域\n代码即法律 · 锚点与结构驱动淘汰"]
    DCheck -->|"有真实主机 / 网络拓扑 / CLI 可探测"| D2["D2. 基础设施与工具运维域\n低频高危零短 TTL · 探针间隔续期"]
    DCheck -->|"无外部真源 · 人类潜状态稀疏观测"| D3["D3. 个人生活习惯与协作偏好域\nN>=3 频次门控 · 优先情境条件分裂"]
    DCheck -->|"上游业务规范 / 专有术语体系"| D4["D4. 领域知识与外部词典域\n单点权威定义 · 双链引用防复制"]
    DCheck -->|"绑定日历窗口或单次完结事件"| D5["D5. 滚动日志与前瞻待办域\n完结主动抑制 · 周期封卷冷归档"]

    D1 --> RMap["第二轴：认知生命周期原语\nstate | procedural | event | hypothesis | until"]
    D2 --> RMap
    D3 --> RMap
    D4 --> RMap
    D5 --> RMap
```

### 3.1 「软件工程项目记忆（D1）」与「个人生活习惯/偏好记忆（D3）」的七维本质差异

| 对比维度 | D1. 软件工程项目记忆 | D3. 个人生活习惯与日常偏好记忆 | D2. 基础设施与多机运维记忆（混合中间态） |
| --- | --- | --- | --- |
| **1. 外部真源（Ground Truth）** | **强确定性真源**：源码树、AST 符号、Git 提交、类型检查与测试套件随时可做零歧义证伪；记忆与代码冲突时**代码即唯一真值** | **零外部编译器**：人类生活没有 Git 仓库；对话只是人类内部偏好潜变量的**稀疏、带噪、情境依赖观测** | **半外部可探测真源**：主机配置与服务状态可实时探测，但需防范观测节点自身代理/Fake-IP 失真 |
| **2. 状态演化动力学** | **离散阶跃突变（Step-Function）**：PR 合并或版本发布瞬间，旧签名/旧开关 100% 作废 | **渐进漂移与周期往复（Gradual & Cyclical）**：作息、饮食、运动、阅读口味按月缓慢迁移，且随忙闲季往复 | **长平台期 + 离散拓扑切换**：内网路由/网关配好后半年不动，切换时旧 IP/端口立即作废 |
| **3. 置信度晋升门槛** | **单次实证即转正（$N=1$）**：跑通真实命令（`toolOutcomes`）或核对源码行号即可标 `status: verified` | **多观测频次门控（$N \ge 3$）**：除非用户下达显式规则（「记住我一律…」），单次隐式行为必须先落 `status: hypothesis`，跨 $\ge 3$ 个不同日期复现才可归纳为习惯 | 机器探测事实单次 `verified`（$N=1$）；高危操作风险偏好需用户显式确认 |
| **4. 冲突消解策略** | **硬覆盖 / 物理清除（Destructive Replace）**：同一模块现行契约严禁新旧并存，直接 `replace_entry` 或 `delete_entry` | **软消解三级阶梯**：① 首选**情境条件分裂**（工作日 vs 周末、工程文档 vs 个人叙事）；② 次选同情境连续反例下的近度演化；③ 仅显式否定（「我戒咖啡了」）才硬覆盖 | 节点地址/参数变更走硬覆盖；多机差异走主机标签分裂（如 `Mac` vs `Linux`） |
| **5. 衰减与淘汰驱动力** | **锚点与结构编码驱动 > 时间驱动**：三年未改的并发锁红线依然有效；两小时前写的规则一旦被写进 Linter 即刻该删 | **强时间/效用衰减**：短期计划（备考、旅行、阶段性饮食调整）强制绑 `until`；无复现 `hypothesis` 满 21 天淘汰 | **低频高危不按时间衰减**：灾备恢复与发版证书一年用一次也严禁按 28 天自动删，靠定期巡检刷 `verified` 续期 |
| **6. 压缩保真红线** | **机器字面量与否定极性锁**：反引号路径、`--flag`、端口号、错误码与「严禁/不得」在浓缩时丢失 1 个字符即成致命误导 | **条件限定词与原话语气锁**：必须保留 `When / Where / Exception` 触发前置条件，禁止多轮自由转述把「周五不加班偶饮低度白葡萄酒」浓缩成「用户嗜酒」 | **命令参数、主机别名与先后顺序锁**：多步运维 SOP 必须放入缩进 `DetailLines` 整块维护 |
| **7. 安全与隐私禁区** | 严禁 API Key / Token / 私钥入库；防范网页/第三方日志中的 Prompt Injection 投毒 | **防人格侧写越界**：急性病痛（某晚胃痛喝粥）、短期情绪低谷、亲密关系摩擦、财务数字默认**禁止提取为长期语义画像** | 严禁明文口令、内网暴露凭据入库；敏感路由仅存受控私有记忆仓 |

### 3.2 五大领域完整整理规则速查表

| 领域代号与典型文件 | 准入红线（什么绝不入库） | 推荐表征与元数据 | 整理合并与清理动作 |
| --- | --- | --- | --- |
| **D1. 软件工程项目**<br>`notes/<repo>.md`<br>`MEMORY.md` 索引必带 `[project: <repo>]` | 代码目录树、函数签名清单、`codegraph`/`zg`/`rg` 1 秒可查事实、普通 CRUD 提交记录、单次语法报错 | 现行约束用 `kind: state` + `anchors: <path[#Symbol]>`；多步构建/排障用 `kind: procedural` + `DetailLines`；封板发布/重大架构转向用 `kind: event`（`<= 600 B`） | 见第 4 节「软件项目开发迭代四象限治理」；单热文件严控 `< 12 KiB / 120 行`，历史 `event` 满 `8` 条或超预算即拆入 `notes/archive-<slug>-p<N>.md` |
| **D2. 基础设施与工具运维**<br>`notes/<host-or-net>.md`<br>`notes/<cli-ops>.md` | 临时调试容器 ID、一次性 `curl` 输出日志、已下线实验节点、任何明文密钥 | 拓扑现态用 `kind: state`；排障与恢复规程用 `kind: procedural` + `DetailLines`；重大故障复盘用 `kind: event` | 同主机/同链路散落条目按「拓扑权威表 + 操作红线 + 排障配方」三节折叠；跨 `>= 14` 天实机探测未变时刷 `verified: YYYY-MM-DD`；保留全部机器字面量 |
| **D3. 个人生活习惯与全局偏好**<br>`MEMORY.md`（跨场景）<br>`notes/personal-*.md`（生活专题） | 单次餐食/购物/出行琐事、急性身体不适、短期情绪波动、未经脱敏的个人隐私 | 显式全局规则入 `MEMORY.md`（`kind: state`）；首次隐式生活习惯入 `notes/personal-*.md`（`status: hypothesis`）；阶段性安排必加 `until: YYYY-MM-DD` | 严格执行 `$N \ge 3$` 跨日期复现晋升；遇反例先检查「工作日/周末、公司/个人、季节」正交情境并原地拆分为条件规则，不盲目硬覆盖；满 21 天未复现假设直接清理 |
| **D4. 领域知识与业务词典**<br>`notes/<domain>-glossary.md` | 通用公开百科常识、外部官方文档全文照抄 | `kind: state`，按核心概念分小节 | **单点定义铁律（DRY via Wikilinks）**：专有业务术语只在词典页定义一次，各关联业务项目主题页仅写 `[[notes/<domain>-glossary]]`，清理跨项目重复粘贴段落 |
| **D5. 滚动日志与前瞻待办**<br>`notes/todo.md`<br>`notes/daily-work-log.md` | 已完结任务留在 `todo.md`；在每日日志里堆砌函数名、参数细节与流水过程 | `todo.md` 用 `kind: state`（带可选 `until`）；`daily-work-log` 用 `kind: event`（每项目 1–2 句核心产出与收尾版本） | `todo.md` 已完成事项**立即 `delete_entry`**（前瞻记忆完成后主动抑制）；`daily-work-log.md` 按周/双周封卷迁入 `notes/daily-work-log-YYYY-wNN.md`（单卷 `<= 14.2 KiB`，不挂根 `## Index`） |

---

## 4. 深度专题：软件工程项目如何适应持续开发迭代

### 4.1 迭代四象限法则：清理（Purge）、保留（Retain）、归档（Archive）、抓取（Harvest）

```mermaid
flowchart LR
    subgraph RepoDelta["软件项目迭代变更源"]
        G1["锚点文件 git diff\n(路径/符号删改)"]
        G2["PR Review 打回纠偏\n与会话用户否定"]
        G3["ADR / docs 契约演进\n& Breaking 配置变更"]
        G4["新增 Linter / 类型锁\n/ 回归单测门禁"]
        G5["会话连续报错后跑通\n(toolOutcomes 轨迹)"]
    end

    RepoDelta --> Gate{"反复制三问门禁\n1. codegraph/rg 1秒可查?\n2. 近5条 git log 自明?\n3. 编译器/Linter 已精确报错?"}

    Gate -->|"任一为「是」"| Purge["1. 彻底清理 PURGE\n删除对应旧记忆 (delete_entry)\n让代码结构接管约束"]
    Gate -->|"全部为「否」"| Action{"属于现行约束还是历史因果?"}

    Action -->|"每次触碰仍会踩坑"| Retain["2. 热态保留与浓缩 RETAIN\n原位更新 state / procedural\n绑定新 anchors + 刷 verified"]
    Action -->|"已封板里程碑 / 退役旧架构"| Archive["3. 热转冷归档 ARCHIVE\n原样迁入 notes/archive-slug-pN.md\n移出启动热注入与根索引"]
```

1. **必须彻底清理的内容（PURGE — 从活跃层物理删除，仅留记忆仓 Git 历史）**：
   - **已被结构化防线接管的规则**：一旦某条规范已落地为单元测试（如 `gofmt_test.go`、`status_budget_test.go`）、Linter 规则、类型约束或 CI 守卫，且报错自明修法，对应的文本记忆必须立即删除。
   - **锚点消亡且无继任概念的局部细节**：已移除的 Feature Flag、废弃 CLI 参数、过渡期兼容垫片、已删除文件的内部实现约定。
   - **根因已彻底修复的单次 Bug 症状与证伪假设**：排障中途记录的 `status: hypothesis` 在根因修复合入且无周期复发陷阱后立即清理。
   - **过程态任务进度与演进中草案**：某轮迭代做到哪一步、待合并分支状态、已被定稿取代的早期方案草稿。

2. **必须热态保留并浓缩的内容（RETAIN & CONDENSE — 驻留活跃 `notes/<repo>.md`）**：
   - **负向知识（Negative Knowledge / `Why NOT X`）**：软件项目记忆中不可替代性最高的资产——代码只展示「写成了 A」，不会告诉后来的 Agent「为什么看似更简洁的方案 B 会导致跨会话死锁、击穿 KV-Cache 或在生产 Runner 上被 `SIGKILL`」。
   - **未编码的跨模块 / 跨进程不变量**：锁获取顺序、幂等重放前提、共享 DTO 不可变边界、前缀静态字节顺序。
   - **跨仓库 / 跨宿主 / 第三方黑盒怪癖**：宿主沙箱隐藏限制、CI Runner 并发配额上限、包管理器注册表鉴权陷阱、外部网关协议非标行为。
   - **经实测跑通的非直观构建与排障配方（`kind: procedural`）**：浓缩为「单行三要素结论（`<= 450 B`）+ 2 空格缩进 `DetailLines` 步骤块」，绑定 `--anchors <relPath[#Symbol]>`。

3. **必须热转冷归档的内容（ARCHIVE: Hot $\to$ Cold）**：
   - **已封板版本发布里程碑（`kind: event`，单条 `<= 600 B`）**、**已退役架构时代的决策脉络**与**已根治的重大故障复盘**：移入 `notes/archive-<repo>-p<N>.md`，切断 `SessionStart` 默认热注入，仅在主文件顶部留一行单向引用 `历史归档：[[notes/archive-<repo>-p1]]` 供一跳图谱与 BM25 深搜按需召回。

4. **应从项目变更中抓取更新的内容（HARVEST — 五大高信噪比通道）**：
   严禁对代码仓 `git log` 做无差别摘要灌水，只从以下 5 个变更面定向抓取：
   - **存量记忆锚点反向触发的 `git diff`（最高优先级）**：提取项目记忆中的所有 `anchors` 与仓内文件路径，仅核查 `git log --since=<last_verified> -- <anchored_paths>` 发生删改的提交。
   - **PR Review 人类打回意见与会话内用户显式纠正**。
   - **权威架构契约与规范图变更（`AGENTS.md`、`CLAUDE.md`、`docs/*.md`、`ADR`）**。
   - **破坏性边界变更（`go.mod`/`package.json` 主版本、CLI Flag、环境变量、Schema 迁移）**。
   - **会话轨迹中「连续报错后跑通」的转折点（`toolOutcomes` `failed -> ok`）**。

### 4.2 软件项目全生命周期四阶段整理节奏

| 项目阶段 | 记忆库主要矛盾 | 核心整理动作 |
| --- | --- | --- |
| **阶段 1：探索与原型期（Bootstrap / Spike）** | 假设多、推翻快，极易把临时 PoC 路径固化成死规矩 | 新规律默认标 `status: hypothesis`；临时绕行强制设短期 `until`；架构推翻时整批删除被放弃方向的草案 |
| **阶段 2：高速迭代期（Active Feature / Refactor）** | 代码锚点高频漂移，单主题文件随每次发版迅速膨胀 | 每积累 `>= 5` 个会话或大重构合并后跑锚点漂移反查（`doctor --workspace`）；`state` 原地合并改写；规则下沉进单测/Linter 后反向删记忆 |
| **阶段 3：发版封板与排障期（Release / Incident）** | 发布流水与排障过程细节过多，单行 bullet 动辄超 `1,500 B` | 一轮发版的多条零散提交浓缩为 1 条 `<= 600 B` 封板 `kind: event`；排障步骤拆入 `procedural` 的 `DetailLines`；主文件超 `12 KiB` 时将早期 `event` 拆入 `notes/archive-<repo>-p<N>.md` |
| **阶段 4：维护或归档退役期（Maintenance / Sunset）** | 低频访问项目长期霸占 `MEMORY.md` 根索引前 20 席位 | 主文件浓缩至 `< 5` 条核心运行/恢复契约；彻底退役项目迁入冷归档并从 `MEMORY.md` `## Index` 移除 |

---

## 5. `memctl v0.20.0` 内核契约与真实生产记忆库实证审计

### 5.1 生产记忆库实证体检基线 `【源码/实测证实】`

对多项目真实生产记忆库（只读调用 `memctl doctor --json` 与分页 `memctl entries --json`）执行全量扫描后，共检出 **`64` 个可达 Markdown 文件、总计 `588,864 B`（`575.1 KiB`）、`745` 条条目（非索引业务条目 `707` 条）**，暴露出五类典型生产腐化病理：

| 腐化病理类别 | 生产库实测数据 | 底层成因与源码机制定位 |
| --- | --- | --- |
| **1. `kind: event` 泛滥导致单文件巨型膨胀（`TOPIC_BLOAT`）** | `707` 条业务条目中 `kind: event` 高达 **`334` 条（占 `47.2%`）**；触发 `5` 个 `TOPIC_BLOAT` 告警，最重单文件仅 `71` 行却达 **`74,709 B`（`73.0 KiB`）**，另一项目文件 `24` 条中有 `20` 条标为 `event` 达 `36,169 B` | 日常迭代中将演进态架构改动误标为 `kind: event`，随后 `EVENT_PROTECTED` 守卫阻止常规 `operations[]` 对其删改或瘦身，形成只涨不消棘轮 |
| **2. 单行顶层 Bullet 塞入整篇报告（长行失控）** | 业务条目字节数 `P50 = 491 B`、**`P95 = 1,602 B`、最长单行达 `2,784 B`**；超过 `600 B` 上限的条目达 **`293` 条（占 `41.4%`）**，而使用缩进子块 `DetailLines` 的仅 `42` 条（`5.9%`） | `memctl add` 仅接收单行 `--fact`，促使模型将多波次改动硬塞进同一行超长文本，拉低 BM25 词项密度与可读性 |
| **3. 同主题高 IDF 极性/数值矛盾堆积（`CONTRADICTION_CANDIDATE`）** | 全库检出 **`358` 对冲突候选**（`doctor` 展示前 `50` 对并折叠剩余 `308` 对），涉及端口、版本号、路径与「严禁/允许」极性对立 | 状态演进时追加新条目却未原地替换或归档旧条目，使新旧状态并存 |
| **4. 冷归档反向泄漏进根索引与裸链接失联** | `MEMORY.md` `## Index` 中直接出现了 `[[notes/archive-...-p1]]` 冷归档裸链接，以及未写摘要和 `[project: <repo>]` 标签的新主题裸链接 | [`operations.go`](../../internal/dream/operations.go) 的 `linkAppendedFiles` 与 `memctl add` 会把未出现在 `MEMORY.md` 中的新建文件自动补入 `## Index`；若误用 `add` 创建冷归档，冷归档即被挂入根索引热区 |
| **5. 生命周期防腐元数据利用率极低** | `707` 条业务条目中：`until` **`0` 条**、`verified` **`0` 条**、`status: hypothesis` **`0` 条**、`anchors` 仅 **`40` 条（`5.7%`）**；另有 `156` 条缺失显式 `kind` | 写时缺少按领域补齐 `anchors`/`until`/`kind` 的整理闭环，使 `STALE_CODE_ANCHOR` 与到期隐藏能力在存量条目上未被激活 |

### 5.2 `memctl v0.20.0` 三大受管写入通道的精确边界与协同拓扑 `【源码/实测证实】`

核对 [`internal/app/session.go`](../../internal/app/session.go)、[`internal/dream/operations.go`](../../internal/dream/operations.go)、[`internal/dream/propose.go`](../../internal/dream/propose.go) 与 [`internal/vault/event.go`](../../internal/vault/event.go) 后，三个整理通道具有严格的互补能力边界：

| 对比维度 | 通道 A：`dream --propose` `operations[]` | 通道 B：`dream --propose` `files[]`（配 `--include-all-files`） | 通道 C：受管串行 `memctl write`（配四层沙箱门禁） |
| --- | --- | --- | --- |
| **核心适用任务** | **日常首选**：提炼未消费会话新记忆、原位改写/浓缩 `state` 与 `procedural`、跨条目静态归并（`targetEntryIds`）、更新 `DetailLines`/`anchors`/`verified`、删除过期或失效非事件条目、消费空会话（`reviewedSessionIndices`） | **结构分卷与索引治理提案**：将历史 `kind: event` **同提案无损跨文件迁移**至冷归档 `notes/archive-<slug>-p<N>.md`、修复 `MEMORY.md` `## Index` 裸链接/补 `[project: ...]`/移除根索引中的冷归档链接 | **用户显式授权的全库大修**：单批超过 `30` 条状态浓缩重构，或经用户明确审批清理历史误标的冗余 `kind: event`（`--force-delete-event`） |
| **能否无新会话改写存量 `factText`** | **能**（`replace_entry` 传 `targetEntryId` 或 `targetEntryIds`、省略 `sessionIndices` 时自动继承基线 `source` 并集与最新 `added`） | **不能**（`isBaselineDeduplicatedEntry` 要求未在 `newMemories[]` 申报的条目 `normalizeFact` 必须已存在于基线，否则拒绝） | **能**（须由外部门禁脚本校验 `source` 闭合、机器字面量与否定词不丢失） |
| **能否将 `kind: event` 移入冷归档** | **不能**（`operations.go` 对命中 `IsEvent()` 的目标直接返回 `EVENT_PROTECTED`，且新建文件会强制挂入 `MEMORY.md` `## Index`） | **能，且无需 `--force-delete-event`**：`verifyEventsKept` 跨提案内全部文件计算 `EventRemovals(before, after)`，同提案一删一增判定为合法无损迁移；由主热文件单向链接冷归档即满足可达性且不污染根索引 | 单文件逐次 `write` 移除原文件 `event` 时会触发单文件 `EventRemovals` 拦截，故优先推荐通道 B 提案化完成迁移 |
| **单次规模与人工确认** | 单提案最多 `30` 条 `operations`；生成 `ready` 提案由人工确认 `--apply` | 不受 `30` 行限制；生成整文件固定 Diff 提案由人工确认 `--apply` | 必须在 `/tmp` 隔离沙箱跑通 Gate 0/1/2 预检并获用户授权后串行写入（`AGENT_MEMORY_BACKGROUND=0`） |

> [!WARNING]
> **冷归档命名的启动热泄漏陷阱**：[`internal/app/session.go`](../../internal/app/session.go) 在组装 `CURRENT PROJECT MEMORY (<cwdBase>)` 时，会自动扫描全库所有满足 `vault.IsProjectNotePath`（即 `notes/<cwdBase>.md` 与 **`notes/<cwdBase>-*.md`**）的文件。尽管 `session.go` 已过滤 `entry.IsEvent()`，但若冷归档被命名为 `notes/<project>-archive.md` 或 `notes/<project>-history.md`，其中任何未显式标 `kind: event` 的历史条目都会在每次启动时被倒灌进热上下文。因此**所有冷归档必须统一命名为 `notes/archive-<slug>-p<N>.md`（或周归档 `notes/daily-work-log-YYYY-wNN.md`），单卷 `<= 14.2 KiB`，严禁以 `<project>-` 开头，且严禁挂入 `MEMORY.md` 的 `## Index`**，仅在主热文件顶部保留一行 `历史归档：[[notes/archive-<slug>-p1]]` 维持图谱可达与一跳邻居发现。

---

## 6. 标准记忆整理工作流与四层防退化门禁

上述完整方法论已落地为配套技能 [`skills/memctl-curation/`](../../skills/memctl-curation/SKILL.md)，由四步闭环执行：

1. **Step 1 — 只读全景体检与项目变更嗅探**：运行 [`inspect_curation_radar.py`](../../skills/memctl-curation/scripts/inspect_curation_radar.py) 扫描 `MEMORY.md` 热预算、`doctor` 告警、各文件领域分类、超长单行（`> 600 B`）与 `event` 堆积度；传入 `--workspace <repo>` 时自动对照 `git log` 提取锚点变更提交、高信噪比契约/依赖/测试变更与近期 Tag。
2. **Step 2 — 逐条分类账本裁决（100% Entry Disposition）**：按 `D1`–`D5` 规则对涉及基线条目做出 `kept`、`condensed`、`archived`、`purged` 四选一显式裁决。
3. **Step 3 — 双波次受管提案或沙箱草案**：常规整理先走 `Mode A`（`operations[]`）浓缩状态与消解冲突，应用后再走 `Mode B`（`files[]`）无损迁移 `kind: event` 冷归档并治理根索引；全库大修走 `Mode C` 隔离沙箱预检。
4. **Step 4 — 四层防自欺质量门禁（[`audit_curation_gates.py`](../../skills/memctl-curation/scripts/audit_curation_gates.py)）**：覆盖 Gate 0（7 类必败变异体植错自检）、Gate 1（基线台账 100% 闭合、事件守恒、机器字面量与否定词锁、热区密度约束）、Gate 2（`/tmp` 沙箱真实 `memctl start` 零截断/零冷泄漏与 BM25 检索回归）及 Gate 3（生产 `doctor` 与 `sync --wait` 收敛）。

---

## 7. 待拍板的 `memctl` 内核可选增强建议

以下三项已在 `memctl-curation` Skill 层通过规程与门禁脚本覆盖；未来是否下沉至 `memctl` Go 二进制内核，留待维护者评审拍板：

1. **条件触发型前瞻记忆（Event-Based Prospective Memory）**：在日历型 `until: YYYY-MM-DD` 之外，评估是否在 `doctor --workspace` 中支持条件解除探针（如上游依赖版本或临时兼容文件消失时提示清理）。
2. **`operations[]` 原生支持冷归档免挂根索引**：评估是否为 `append_entry` / `memctl add` 增加显式父主题链接参数（或对 `notes/archive-*` 自动跳过 `MEMORY.md` `## Index` 追加），使冷归档新建可在 `operations[]` 单通道内完成。
3. **`verified: true` 内核级间隔防抖**：评估是否在 `operations.go` 中对距 `max(added, verified) < 14` 天且无 `STALE_*` 告警的纯续期操作给出轻提示，避免短周期重复刷写元数据。
