# `memctl` 二进制实现方案

`memctl` 用 Go 二进制管理独立的 Git 记忆仓库：向 Agent 提供上下文，接收记忆变更，协调本地提交与远端同步，并内嵌 Web UI、诊断、冲突处理、记忆整理和 Agent 接入功能。Markdown 与 Git 是事实来源，派生索引和缓存可重建；恢复记录与待审阅提案按架构要求持久保存。

本目录同时维护目标契约与已实现的验收结果。实现状态、任务与未验证项以 [开发状态](./STATUS.md) 为准；契约与代码不一致时先明确差异，不以任何一方自动覆盖另一方。先阅读架构边界，再按契约和流程实现；验收矩阵用于判断功能是否可以发布。

项目介绍见 [根 README](../README.md)。开始修改时先读 [开发循环](./06-development-loop.md) 和 [当前状态](./STATUS.md)，再按下表读取与本轮目标相关的契约。

## 文档导航

| 文档 | 权威定义 |
| --- | --- |
| [00. 目标与需求](./00-goal-and-requirements.md) | 产品目标、问题、受众、能力索引、非目标与设计原则 |
| [01. 架构与模块](./01-architecture-and-modules.md) | 写入模型、仓库及路径边界、模块依赖、运行依赖、平台边界 |
| [02. 模型与契约](./02-domain-models-and-contracts.md) | 修订标识、状态模型、模块接口、REST、错误、SSE |
| [03. 流程与恢复](./03-workflows-and-dataflows.md) | 初始化、写入事务、同步、冲突恢复、Dreaming、安装事务 |
| [04. CLI 与 UI](./04-ui-and-cli-specification.md) | 命令、环境变量、Hook 协议、交互、HTTP 安全、打包 |
| [05. 验收与交付](./05-validation-and-delivery.md) | 测试场景、性能测量、发布门槛、审查问题追踪 |
| [06. 开发循环](./06-development-loop.md) | 执行步骤、任务状态、完成条件、交接方式 |
| [07. dsh 专用插件](./07-dsh-plugin.md) | 分发、安装、生命周期、上下文注入、实现状态与验收 |
| [08. pi 专用插件](./08-pi-plugin.md) | 调研结论、成熟项目对照、事件映射、分发、插件设计与适配器改动 |
| [09. MCP 记忆工具](./09-mcp-memory-tools.md) | 受沙箱宿主下的写入通道：`memctl mcp` 子命令、工具契约、宿主注册与验收 |
| [10. 记忆更新与过期](./10-memory-lifecycle.md) | 记忆分类、更新与删除规则、时间线边界、调研结论与后续验收要点 |
| [11. GitHub Actions Dreaming](./11-github-actions-dreaming.md) | （已按 Wave 1 退役，移出规范图）原基于 GitHub Actions 的远端整理方案；现行单轨本地方案见 [12](./12-session-corpus-dreaming.md) 与 [20](./20-dream-v2-antirot-and-eval-plan.md) |
| [12. 跨会话新记忆提炼](./12-session-corpus-dreaming.md) | 单轨本地 Dreaming：会话确定性蒸馏与 `PreCompact` 抢救、`dream --prepare`/`--propose`（含静态归并）、MCP 工具与 `scripts/dream-headless.sh` 无头异步调度 |
| [13. Delta 宿主接入](./13-delta-integration.md) | Delta 的接入面调研、无 Hook 下的接入方案、`DELTA_CURRENT_THREAD_ID` 会话身份、适配器契约与验收 |
| [14. Delta cwd 可行性](./14-delta-cwd-feasibility.md) | Delta 会话蒸馏的项目归属：cwd 归一化到项目根、实测证据、与现有实现的差距、风险与验收 |
| [15. Delta 会话蒸馏适配](./15-delta-corpus-adaptation.md) | Delta 采集的读取路径（`thread watch`）、项目归属、回合与限额、采集器契约、失败处置与验收 |
| [16. MCP 工具注解与宿主审批](./16-mcp-tool-annotations.md) | `tools/list` 的注解契约、宿主审批判定顺序与只读工具免审方案 |
| [17. OMP 宿主接入](./17-omp-integration.md) | OMP（Oh My Pi）接入调研、复用 `memctl-pi` 的宿主识别与适配器契约、验证矩阵与实现记录 |
| [18. 实现审查与记忆架构优化方案](./18-agent-memory-review-and-optimization.md) | `v0.16.0` 代码实现审查、Anthropic 记忆组件对照与 P0–P3 分阶段演进方案（已于阶段 I 落地） |
| [20. Dreaming v2 去远端化与防腐评测方案](./20-dream-v2-antirot-and-eval-plan.md) | `v0.18.1` 远端轨道退役、本地 7 项缺陷修复、纵深防腐锚点与四层检索评测演进方案（已于 `v0.19.0` 落地） |
| [21. 条目级写原语、一等冷归档与检索分层演进方案](./21-curation-primitives-and-archive-tier-plan.md) | 基于分场景整理调研的 `v0.20.0` 内核演进方案（已落地，不进入规范图）：条目级 `replace`/`rm`、`add --detail`、一等冷归档与 BM25 分层降权、`archive_entries` 与提案文件级解耦 |
| [开发状态](./STATUS.md) | 当前事实、任务总表与最近一轮完成记录 |

同一规则只在表中对应文档定义，其他文档通过链接引用。流程变更需同步调整契约和验收项。

中文正文的引号基线为直角引号「」，嵌套引用使用『』；代码、路径、命令、字段名、JSON 与配置示例等机器可读内容保持原样。

## 规范图

本目录的权威文档同时是规范图（spec graph）的节点：frontmatter 携带 `id` 与 `type`，`parent` 组成层级，`depends-on` 表达实现依赖，`references` 表达文内引用。图根是 [00. 目标与需求](./00-goal-and-requirements.md)；定位与遍历用 `spec_get` 与 `spec_graph`，结构校验用 `spec_validate`，正文仍用普通读写工具修改。

进图判定：

- **进图**：长期有效、描述世界现状的契约——目标与需求、架构与边界、领域契约、流程、接口面、验收门槛、模块设计。
- **不进图**：过程规范（[06](./06-development-loop.md)）、台账与本目录的验收归档（`STATUS.md`、`validation/`），以及未实现的行为方案与可行性记录。这类文档在正文首段用 `> 图位置：` 声明自己的位置与当前权威所在，示例见 [14](./14-delta-cwd-feasibility.md) 与 [16](./16-mcp-tool-annotations.md)。
- **方案落地**：把其中的契约并入它声明的那篇所属节点，在同一次变更里完成；方案文档不因落地而变成规范。

`status` 表示节点在效力中的状态：`draft` 待复核、`active` 在效力中、`stale` 已与代码漂移。改变边界、契约或决策的变更，必须在同一次变更里更新所属节点的正文与 `status`。

## 上游与参考边界

- 格式基线固定为上游提交 [`8798cb26c817d451a5ed6cba0ad8d9eca8d5ec3e`](https://github.com/AgentMemoryRepo/agentmemoryrepo/tree/8798cb26c817d451a5ed6cba0ad8d9eca8d5ec3e) 的 [`SPEC.md`](https://github.com/AgentMemoryRepo/agentmemoryrepo/blob/8798cb26c817d451a5ed6cba0ad8d9eca8d5ec3e/SPEC.md)：入口为 `MEMORY.md`，单行条目、可选开放元数据、根相对 `[[path]]` 链接，以及非 Markdown 资产。
- 上游 [`README.md`](https://github.com/AgentMemoryRepo/agentmemoryrepo/blob/8798cb26c817d451a5ed6cba0ad8d9eca8d5ec3e/README.md) 描述记忆循环、Dreaming 和多仓库组合。首版每次命令绑定一个仓库，不自动把多个所有者的记忆合并。
- 上游随附 Skill 的本地优先、私有远端确认和谨慎写入是本项目安全策略的参考，不将它与格式标准混为一谈。自动 Hook、Web UI、后台同步和人工确认的 Dreaming 属于本项目扩展。
- `source`、`added` 是推荐元数据，不是格式必填项。`MEMORY.md` 超过 100 行是本项目的提示阈值，不是上游规范错误。
- `脚本化实现参考/` 仅提供命令习惯和适配样例；不修改该目录，不承诺逐行为复刻。兼容范围以 [CLI 与 Hook 契约](./04-ui-and-cli-specification.md) 为准。

## 设计取舍

1. 保留既定功能范围，以分阶段验收控制发布，不将未验证能力写成已具备的保证。
2. 并发写入采用受管事务：Agent 与 UI 先读取修订标识，再通过 `memctl` 写入。为此新增最小的 `read`、`write` 命令；它们不依赖运行 Web 服务。
3. 原有直接编辑文件的习惯仅在串行场景支持，由显式 `sync --capture` 接收。自动 Hook 不再无条件提交工作树里的全部变化。这是有意的行为调整。
4. 同步只在干净工作树上运行，不用 autostash 隐藏未提交变化。人工解冲突期间暂停自动写入和同步。
5. 保留 Go、系统 Git 和内嵌前端方案；「单文件分发」不等于不依赖 Git，也不等于内置 AI 模型。
6. macOS、Linux、Windows 均为目标平台，后台派生按平台验收；Dreaming 统一在本地单轨执行（由当前活跃 Agent 会话交互运行 `dream --prepare`/`--propose`，或由外部调度器通过 `scripts/dream-headless.sh` 拉起本机非交互 Agent），不依赖内置模型 API 客户端、GitHub Actions 远端运行器或平台沙箱。未验证组合标为不支持，不通过放宽安全边界补齐功能。

这些取舍改变的是实现约束和适配指引，不是记忆文件格式。若后续要求多个 Agent 无改造地同时直接写同一目录，需要重新选择独立工作树等隔离模型，不能仅依靠本方案中的文件锁。
