# 五大内容领域记忆整理手册与正反样例（Domain Playbooks）

本文档按「外部真源耦合度 × 认知生命周期原语」展开五大内容领域的具体裁决细则与整理前后（Before / After）对照样例，供执行 `memctl-curation` 第二步时按需查阅。

---

## 1. D1 软件工程项目域：开发迭代与代码耦合治理

### 1.1 项目四阶段整理重心

| 项目生命周期阶段 | 记忆腐化高发点 | 整理核心动作 |
| --- | --- | --- |
| **探索原型期（Bootstrap / Spike）** | 方案三天两头推翻，临时绕行路径被误写成永久架构规范 | 未跨会话复现的观察一律标 `status: hypothesis`；临时开关必带 `until: YYYY-MM-DD`；方向放弃时整批 `delete_entry` |
| **高速迭代期（Active Sprint / Refactor）** | 文件重命名、函数拆分导致旧锚点悬空；同一模块状态追加多条形成 `CONTRADICTION_CANDIDATE` | 先跑 `inspect_curation_radar.py --workspace <repo>`；命中 `STALE_CODE_ANCHOR` 的条目核对当前代码后原位改写或删除；已写入单测/Linter 的规则立即清理 |
| **发版与事故期（Release / Incident）** | 每次发版塞入上千字节流水账，滥用 `kind: event` 撑爆单文件 `16 KiB` 上限 | 单次重要发布最多凝聚为 1 条 `<= 600 B` 的封板 `kind: event`；排障过程编译为 `kind: procedural` + 2 空格缩进 `DetailLines`；历史 `event` 超 `8` 条拆入 `notes/archive-<repo>-p<N>.md` |
| **维护或退役期（Maintenance / Sunset）** | 长期不活跃项目霸占 `MEMORY.md` 前排索引，主文件残留早年迁移细节 | 主热文件收敛至 `<= 5` 条核心运行/发布/恢复红线；彻底退役项目移出 `MEMORY.md` `## Index` 转入冷归档 |

### 1.2 正反整理样例

#### 样例 D1-A：约束已被代码测试接管 $\to$ 彻底清理（`purged`）

- **代码仓迭代事实**：仓库已合入 `internal/app/status_budget_test.go` 与 `gofmt_test.go`，`make test` 会在字符超限或未格式化时第一秒报错并打印修复指引。
- **整理前（冗余散文占用热预算）**：
  ```markdown
  - 修改 Go 代码提交前必须手工运行 `gofmt -l cmd internal` 检查缩进，因为之前出现过结构体字段未对齐合入主干的问题 [source: agent://dev-host/claude-code/s-01; added: 2026-10-12; kind: procedural]
  ```
- **整理裁决**：`delete_entry`（Reason: `enforced automatically by internal/app/gofmt_test.go in make test`）。

#### 样例 D1-B：架构演进导致旧状态失效 $\to$ 原位改写（`condensed`，零新旧对照流水）

- **代码仓迭代事实**：Wave 1 已彻底删除 `internal/dream/remote.go` 与 `worker.go` 远端 GitHub Actions 轨道，收敛为本地单轨，但保留 `.github/` 目录禁写守卫。
- **整理前（命中 `STALE_CODE_ANCHOR`）**：
  ```markdown
  - Dreaming 包含本地交互与 GitHub Actions 远端 worker 双轨道，改动提案状态机时须同时兼容 `internal/dream/remote.go` 与 `internal/dream/local.go` [source: agent://dev-host/claude-code/s-11; added: 2026-10-20; kind: state; anchors: internal/dream/remote.go, internal/dream/local.go]
  ```
- **错误改法（反模式 — 制造前摄干扰）**：
  ```markdown
  - 以前 Dreaming 是远端和本地双轨道，现在已经删掉 `remote.go` 改成只保留本地单轨了……
  ```
- **正确整理后（只陈述当前唯一真值 + 负向边界 + 新锚点）**：
  ```markdown
  - Dreaming 仅保留本地单轨（`dream --prepare` -> `--propose` -> 人工确认 `--apply`），支持无未消费会话时通过 `replace_entry` `targetEntryIds` 静态归并；严禁向二进制重新引入内置模型客户端或放开 `vault` 对 `.github/` 目录的读写拒绝守卫 [source: agent://dev-host/claude-code/s-11; source: agent://dev-host/antigravity/s-48; added: 2026-12-16; kind: state; status: verified; anchors: internal/dream/local.go, internal/dream/scope.go]
  ```

#### 样例 D1-C：超长单行排障记录 $\to$ 编译为三要素顶层 + `DetailLines`（`condensed`）

- **整理前（1,100+ 字节单行塞满命令与过程）**：
  ```markdown
  - 手工升级 `~/.agent-memory/bin/memctl` 时如果后台有 `memctl ui` 进程持有 inode，直接执行 `cp bin/memctl ~/.agent-memory/bin/memctl` 会导致文件校验和虽然正确但一运行就被 macOS 内核代码签名缓存发送 SIGKILL 杀死，排查了半天发现必须先写同目录临时文件再用 `mv` 原子替换 inode，或者直接跑内置 `os.Rename` 的 `memctl update`…… [source: agent://dev-host/dsh/s-22; added: 2026-10-19]
  ```
- **正确整理后（顶层 `<= 320 B` 高密度三要素 + 缩进步骤块，保留全部机器字面量）**：
  ```markdown
  - 手工替换本机 `~/.agent-memory/bin/memctl` 必须采用同目录临时文件 + `mv` 原子替换（或运行内置 `os.Rename` 的 `memctl update`），严禁直接 `cp` 原地覆盖：当 `memctl ui` 或 `memctl mcp` 持有旧 inode 时，原地覆写会触发 macOS 内核代码签名页校验失效并直接 `SIGKILL` 新进程。 [source: agent://dev-host/dsh/s-22; added: 2026-10-19; kind: procedural; status: verified; anchors: internal/update/update.go]
    1. `install -m 0755 bin/memctl ~/.agent-memory/bin/.memctl.tmp.$$`
    2. `mv -f ~/.agent-memory/bin/.memctl.tmp.$$ ~/.agent-memory/bin/memctl`
    3. `memctl version` 校验退出码为 `0`
  ```

---

## 2. D2 基础设施、多机拓扑与工具运维域

### 核心治理原则
1. **区分「观测假象」与「真实拓扑」**：本机受透明代理、旁路由 Fake-IP 或沙箱隔离影响时，严禁把本机失真探测输出写为远端故障事实；必须记录交叉验证节点与一手探测判据。
2. **低频高危不设短过期时间**：网关恢复、证书续期、包发布 2FA 职责边界、进程锁安全规程即使半年未触发，也严禁按「长期未访问」清理；跨 `>= 14` 天巡检实测依然成立时，用 `verified: true` 刷新 `verified: YYYY-MM-DD`。
3. **散落运维碎片三段式折叠**：同一主机或网络链路的零散笔记超过 10 条时，按 `## Topology & Entrypoints`（现行地址/端口/入口契约）、`## Redlines`（严禁事项与陷阱）、`## Runbooks`（`procedural` 恢复步骤）三节归并。

---

## 3. D3 个人生活习惯、日常偏好与协作风格域

### 核心治理原则（严防四大个人助手记忆翻车模式）

1. **防单次偶发过度泛化（One-Off Over-Generalization）**：
   - **案例**：用户某晚 23:30 说「今晚胃不舒服，帮我点清淡白粥，不要辣和咖啡」。
   - **错误整理**：写入永久偏好 `- 用户饮食偏好清淡白粥，忌辛辣与咖啡因`。
   - **正确整理**：识别为急性瞬态身体状态，**不写入长期语义偏好**（若需跨次日跟进，仅写带 3 天 `until: YYYY-MM-DD` 的临时条目，到期自动隐藏）。
2. **防跨场景语境坍塌（Context Collapse）——冲突时优先「情境条件分裂」**：
   - **案例**：既有记忆写「上午 10:30 前为深度专注块，不排日程提醒」；近期连续 3 个周六用户都在 08:30 安排晨跑与家庭采购。
   - **错误整理**：像修代码 Bug 一样把旧条目硬覆盖为「用户习惯 08:30 起接受早间日程提醒」。
   - **正确整理（Contextual Split）**：识别「工作日 vs 周末」正交情境维度，原位精炼为：
     ```markdown
     - 日程提醒按工作日与周末分治：工作日 10:30 前固定留作免打扰深度专注时段，不排会议或杂务提醒；周末 08:30 起安排晨跑与家庭采购，可正常推送早间生活待办。 [source: ...; added: 2026-09-15; kind: state; status: verified; verified: 2026-12-20]
     ```
3. **防多轮转述传话筒失真（Paraphrase Drift）**：
   - 用户带限定条件的生活习惯（如「周五晚上如果不加班且第二天不早起，偶尔喝一点低度白葡萄酒」），在合并时**必须完整保留前置条件与频次副词（「偶尔」「仅限…」）**，严禁压缩为无条件断言。
4. **多观测频次门控（$N=1 \to$ `hypothesis`，$N \ge 3 \to$ `verified`）**：
   - 用户未说「以后都这样」「记住我习惯…」时，首次从对话行为推测出的生活习惯一律标 `status: hypothesis` 并放入 `notes/personal-*.md`（绝不直接塞入 `MEMORY.md` 全局热区）；满 21 天无后续复现证据则在整理时清理。

---

## 4. D4 领域知识与业务词典域

- **单点权威定义（Single Source of Truth）**：跨多个业务子项目共用的核心领域模型、专有术语表、组织权限规范，必须抽离到独立的 `notes/<domain>-glossary.md`。
- **禁止跨项目复制粘贴**：各具体业务项目文件（`notes/<project-a>.md`、`notes/<project-b>.md`）遇到共享术语时，用 `replace_entry` 将重复解释替换为单行引用说明并指向 `[[notes/<domain>-glossary]]`，消除一处修改、多处失步的 `CONTRADICTION_CANDIDATE`。

---

## 5. D5 滚动工作日志与前瞻待办域

1. **`notes/todo.md`（前瞻意图记忆）**：
   - 任务一旦在后续会话或代码仓提交中确认完结，整理时**立即 `delete_entry`**（不保留 `[x]` 已完成历史行，历史在 Git 中可查），彻底消除模型误将已完成事项当作待办重复执行的风险。
2. **`notes/daily-work-log.md`（按期滚动封卷）**：
   - 单日单项目仅保留 1–2 句「核心产出 + 关键版本号 + 收尾状态」（`kind: event`），剔除具体文件名、函数名与排障中间枝节（技术细节归入对应项目的 `notes/<repo>.md`）。
   - 当 `notes/daily-work-log.md` 超过 `12 KiB`（或跨周/跨双周）时，通过 **Mode A（`dream --propose` `operations[]` 的 `archive_entries`）** 将已封周的历史 `kind: event` 条目逐字无损迁入 `notes/daily-work-log-YYYY-wNN.md`（原生 `TOPIC_BLOAT` 阈值 `400` 行 / `48 KiB`，建议单卷 `<= 40 KiB`），在 `notes/daily-work-log.md` 顶部链接 `[[notes/daily-work-log-YYYY-wNN]]`，**不挂入 `MEMORY.md` 的 `## Index`**。
