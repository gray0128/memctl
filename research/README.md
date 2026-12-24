# 调研与运行审计报告目录（`research/`）

本目录集中保存 `memctl` 的真实宿主运行审计、外部方案对照与架构演进调研报告，与正式规范图目录 [`docs/`](../docs/) 及阶段验收归档目录 [`docs/validation/`](../docs/validation/) 物理隔离。按 [方案索引](../docs/README.md) 的规范图规则，本目录文档不添加 spec graph frontmatter。

## 强制纪律

> [!IMPORTANT]
> 1. **调研与分析报告仅作评审与决策参考，严禁直接作为开发实施依据**。
> 2. 只有经过项目负责人明确拍板，并将确定的契约、数据结构、接口边界、错误处理与验收场景并入 `docs/` 权威文档且完成代码验证后，方可归档转化。
> 3. 按转化状态物理分目录保存：
>    - `research/pending/`：待拍板或尚未转化为正式规范与代码实现的报告（及配套审查记录）。
>    - `research/converted/`：已全部拍板并转化为 `docs/` 规范或代码实现的报告（仅留档追溯；若与源码或 `docs/` 存在差异，一律以源码与 `docs/` 为准）。

## 调研与评审台账

| 编号 | 日期 | 报告文件 | 状态 | 转化进展与待拍板项 | 摘要 |
| --- | --- | --- | :---: | --- | --- |
| `RES-20261224-MEMORY-CURATION` (`v1.0`) | 2026-12-24 | [AI Agent 分场景记忆整理方法论与 `memctl` 治理体系](./pending/2026-12-24-memory-curation-methodology.md) | `Pending` | 配套整理技能 [`skills/memctl-curation/`](../skills/memctl-curation/SKILL.md)（含只读体检/项目变更收割雷达与四层沙箱门禁脚本）已在工作树落地并通过植错自检与三通道沙箱实测；报告第 7 节涉及 `memctl` Go 内核的 3 项可选增强（条件型前瞻探针、`operations[]` 冷归档免挂根索引、`verified` 14 天间隔防抖）待负责人评审拍板。 | 从信息论上下文力学（Context Rot、前摄干扰对数线性衰减、KV-Cache 10 倍前缀经济学、写时有损压缩陷阱）与认知科学（Tulving 五类记忆、CLS 互补学习系统、预测误差门控再巩固、Bjork 存储/检索强度解耦）出发，横向对标 2024–2026 前沿研究与生产系统（Copilot Agentic Memory、Claude Code Dreams、Zep/Graphiti、Letta MemFS、FadeMem、Karpathy LLM Wiki、ChatGPT Memory），结合 `memctl v0.20.0` 源码边界与真实生产记忆库（`64` 文件 / `745` 条目）审计，建立「五大内容领域 × 五种认知表征」二轴正交整理方法论、软件开发迭代四象限与五通道收割规程及四层确定性门禁体系。 |
| `RES-20261224-AGY-RUNTIME` (`v1.1`) | 2026-12-24 | [Antigravity Desktop 真实项目会话下 `memctl` 运行情况分析](./converted/2026-12-24-antigravity-desktop-runtime-analysis.md) | `Converted` | `OD-01` 至 `OD-04` 与 `C-01` 至 `C-06` 的 Wave 1–3 代码实现与 `docs/02/03/04/05/09/10/12`、`SKILL.md`、CLI 帮助已于 `T149` 落地并完成验证；本机 `~/.agent-memory/bin/memctl` 与 `~/.gemini/config/hooks.json` 升级待负责人确认后执行。 | 基于 `macOS` 笔记本开发环境（`darwin/arm64`）上 `ConfigurationTool` 工作区全部 `52` 个会话、`~/.agent-memory/` 缓存/遥测/提案与 `~/memory` 提交记录，评估 `memctl v0.19.1` 真实运行表现并定稿三波次治理规格：事务安全与进程回收正常（`0` 违规直写、`0` 僵尸子进程、CAS 与 `EVENT_PROTECTED` 均准确拦截）；针对 `8` 项缺陷与瓶颈确立显式 `project` 绑定与存量裸链接补标、原生隔离非主会话与移除 `PostInvocation`、纯 Go 工具路径回退嗅探、MCP 精简投影（保护共享 DTO）、遥测空哈希修复、`doctor --workspace` 按项目过滤、`kind: event` 指引收紧、`sid` URI 解包与陈旧提案无锁漂移跳过方案。 |
