---
title: "开发构建与社区贡献"
linkTitle: "贡献与构建"
weight: 30
description: "了解 memctl 的源码目录布局、本地构建与测试入口、权威设计契约位置以及上游规范归属。"
icon: "fa-solid fa-code-pull-request"
search_keywords: ["构建", "测试", "贡献", "Makefile", "MIT", "AgentMemoryRepo"]
---

欢迎通过 Issue 与 Pull Request 参与 `memctl` 改进。提交代码前请先在本地运行完整测试与格式化检查。

## 源码目录结构

```filetree {title="memctl 仓库结构"}
- cmd/memctl/           # CLI 进程入口与版本注入
- internal/             # 核心应用服务、CLI、MCP、自更新、格式解析、Git、锁、WAL、HTTP、适配器、诊断与 Dreaming
- web/                  # Preact 前端源码（web/dist 由 make ui 生成，不提交到 Git）
- plugins/dsh/          # memctl-dsh Host 插件源码、Node 单测与 go:embed 入口
- plugins/pi/           # memctl-pi 扩展源码、Node 单测与 go:embed 入口
- tests/integration/    # CLI 二进制与跨模块集成测试
- skills/memctl/        # 面向 Agent 的使用 Skill
- scripts/              # 发布打包、测试分片与轮次校验脚本
- docs/                 # 详细架构设计契约、验收矩阵与阶段归档
- site/                 # 本在线文档站（Hugo + OINK v1.8.0）
```

## 本地开发环境与构建测试

- **工具基线**：Go `1.27+`、Node.js `v26.10.0+` / npm `11.19.1+` 与系统 Git。
- **内嵌前端约定**：`internal/server` 通过 `web/embed.go` 内嵌 `web/dist`。由于 `web/dist` 不入库，直接执行 `go build` 或 `go test` 前须先运行 `make ui`（`make build` 与 `make test` 已包含此步骤）。

```bash
make ui             # 安装前端依赖并构建 web/dist
make build          # 生成 bin/memctl
make test           # 运行 web 单测、dsh/pi 插件 Node 单测与全量 Go 测试
./bin/memctl version
```

- **发版说明**：正式发布产物仅由 GitHub Actions 在推送 `v*` 标签后从干净检出构建，并自动校验后发布到 GitHub Releases 与 npm（OIDC Trusted Publishing）；本地 `make release` 仅用于调试验证构建链路。

## 权威设计契约与上游边界

- **仓内设计契约**：涉及命令参数、REST 协议、事务恢复与各宿主调研证据的完整规格位于仓库 [`docs/README.md`](https://github.com/gray0128/memctl/blob/main/docs/README.md) 索引下。
- **上游格式归属**：`memctl` 兼容 [AgentMemoryRepo/agentmemoryrepo](https://github.com/AgentMemoryRepo/agentmemoryrepo) 的基础格式规范（`MEMORY.md`、单行条目、可选开放元数据与根相对 `[[path]]` 链接），并在其上扩展了受管写入、生命周期插件、MCP 工具、Web UI 与整理工作流，不宣称为上游官方二进制。
- **许可证**：本项目采用 [MIT License](https://github.com/gray0128/memctl/blob/main/LICENSE)。
