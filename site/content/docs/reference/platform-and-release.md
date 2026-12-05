---
title: "平台支持与发布矩阵"
linkTitle: "平台与发布"
weight: 30
description: "公开四平台验证边界、已知结构性限制，以及基于 v* 标签的 GitHub Actions 自动发布与校验方式。"
icon: "fa-solid fa-layer-group"
search_keywords: ["平台", "darwin", "linux", "windows", "限制", "发布", "SHA256SUMS"]
---

`memctl` 坚持以真实运行实测界定支持承诺，不从交叉编译通过推导目标平台运行时等价。

## 目标平台验证状态（`v0.18.0`）

| 平台 | 二进制产物 | 构建状态 | 运行时、文件锁、生命周期与自更新验证状态 |
| --- | --- | --- | --- |
| `darwin/arm64` | `memctl-darwin-arm64` | 已构建并校验 | **已完成全量测试、发布二进制冒烟与浏览器验证** |
| `darwin/amd64` | `memctl-darwin-amd64` | 交叉编译通过 | 运行时、文件锁、生命周期与 `update` 未在真机实测 |
| `linux/amd64` | `memctl-linux-amd64` | 交叉编译通过 | 运行时、文件锁、生命周期与 `update` 未在真机实测 |
| `windows/amd64` | `memctl-windows-amd64.exe` | 交叉编译通过 | `update` 返回 `UNSUPPORTED`（`--check` 可用）；其余运行时未实测 |

## 已知结构性限制

- **MCP 会话归属**：当宿主未在启动参数固定 `--sid` 而由模型工具参数传入 `sid` 时，提交记录为 `Session-Origin: model`，服务端无法跨进程证明会话真实归属。
- **沙箱边界**：`workspace-write` 模式下 shell 无法写 `~/memory`，须走 `memctl mcp`；Grok `workspace` profile 须配置 `read_write`（会同时放开 shell）。
- **部分宿主覆盖边界**：
  - `omp -p --no-session` 无转录文件；OMP 无 `sections` 回退整段替换 `systemPrompt`。
  - `pi` 前台 in-process 子代理不触发会话注入事件。
  - `commandcode`、`grok` 与 `opencode` 不参与 `dream --prepare` 自动存量补扫；`antigravity`、`codebuddy`、`workbuddy` 暂不提取 `toolOutcomes`。
- **到期重复行**：同一文件内存在两条字节完全相同的已到期条目且仅删去其中一条时，集合比对不会拦截。

## 发布流程与产物校验

`memctl` 的唯一正式发布入口是在仓库推送 `v*` Git 标签。GitHub Actions（`.github/workflows/build.yml`）会在 `macos-latest` 上并行执行 4 分片测试与跨平台打包，通过后发布 GitHub Release 并通过 OIDC Trusted Publishing 将未上架的 `memctl-pi` / `memctl-dsh` 版本自动推送至 npm。

每次 Release 均附带以下文件供独立校验：

- 四平台二进制可执行文件
- `memctl-dsh-<version>.tgz` 与 `memctl-pi-<version>.tgz`（注：`memctl-pi` 的 tarball 仅用于 npm 发布与审计，不作 `pi install` 输入）
- `SHA256SUMS`、`THIRD_PARTY_LICENSES.txt` 与 `RELEASE-INFO.txt`
