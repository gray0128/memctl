---
title: "下载与安装"
linkTitle: "下载与安装"
weight: 10
description: "下载对应平台的预编译候选二进制、校验 SHA-256 摘要，或从源码构建与执行自更新。"
icon: "fa-solid fa-download"
search_keywords: ["下载", "安装", "Releases", "SHA256SUMS", "update", "make build"]
---

`memctl` 以单文件 Go 二进制分发，运行时仅依赖系统 Git（`git` 命令在 `PATH` 中可用）。`version`、`help`、`install`、`dsh`、`pi`、`tag` 与 `update` 不访问记忆仓库，也不依赖 Git 或 Node.js。

## 从 GitHub Releases 下载

前往 [GitHub Releases](https://github.com/gray0128/memctl/releases) 下载对应平台的二进制与 `SHA256SUMS`：

```bash {tab="macOS (Apple Silicon)" group="install-os" value="darwin-arm64"}
mkdir -p ~/.agent-memory/bin
curl -fsSL -o ~/.agent-memory/bin/memctl \
  https://github.com/gray0128/memctl/releases/download/v0.18.0/memctl-darwin-arm64
curl -fsSL -o /tmp/SHA256SUMS \
  https://github.com/gray0128/memctl/releases/download/v0.18.0/SHA256SUMS
chmod +x ~/.agent-memory/bin/memctl
~/.agent-memory/bin/memctl version
```

```bash {tab="macOS (Intel)" value="darwin-amd64"}
mkdir -p ~/.agent-memory/bin
curl -fsSL -o ~/.agent-memory/bin/memctl \
  https://github.com/gray0128/memctl/releases/download/v0.18.0/memctl-darwin-amd64
curl -fsSL -o /tmp/SHA256SUMS \
  https://github.com/gray0128/memctl/releases/download/v0.18.0/SHA256SUMS
chmod +x ~/.agent-memory/bin/memctl
~/.agent-memory/bin/memctl version
```

```bash {tab="Linux (amd64)" value="linux-amd64"}
mkdir -p ~/.agent-memory/bin
curl -fsSL -o ~/.agent-memory/bin/memctl \
  https://github.com/gray0128/memctl/releases/download/v0.18.0/memctl-linux-amd64
curl -fsSL -o /tmp/SHA256SUMS \
  https://github.com/gray0128/memctl/releases/download/v0.18.0/SHA256SUMS
chmod +x ~/.agent-memory/bin/memctl
~/.agent-memory/bin/memctl version
```

```powershell {tab="Windows (amd64)" value="windows-amd64"}
New-Item -ItemType Directory -Force "$HOME\.agent-memory\bin" | Out-Null
Invoke-WebRequest -Uri "https://github.com/gray0128/memctl/releases/download/v0.18.0/memctl-windows-amd64.exe" `
  -OutFile "$HOME\.agent-memory\bin\memctl.exe"
& "$HOME\.agent-memory\bin\memctl.exe" version
```

也可使用 GitHub CLI 下载到临时目录并用 `SHA256SUMS` 校验后安装：

```bash
mkdir -p /tmp/memctl-release && cd /tmp/memctl-release
gh release download v0.18.0 --repo gray0128/memctl
shasum -a 256 -c SHA256SUMS --ignore-missing
```

> [!TIP] 将二进制加入 `PATH`
> 默认约定路径为 `~/.agent-memory/bin/memctl`。把 `"$HOME/.agent-memory/bin"` 加入 shell `PATH` 后，即可直接运行 `memctl`；`memctl install --status` 与 MCP 注册命令默认引用该路径或当前执行路径。

## 从源码构建

源码构建需要满足基线环境：**Go `1.27+`** 与 **Node.js `v26.10.0+` / npm `11.19.1+`**。内嵌 Web UI 的构建产物 `web/dist` 不提交到 Git 仓库，执行 `go build` 或 `go test` 前必须先执行 `make ui`。

1. 克隆仓库并构建前端静态资源与 Go 二进制：

   ```bash
   git clone https://github.com/gray0128/memctl.git
   cd memctl
   make build
   ```

1. 安装到默认路径 `~/.agent-memory/bin/memctl`：

   ```bash
   make install
   memctl version
   ```

1. 如需验证全量测试套件（含前端测试、插件测试与 Go 测试）：

   ```bash
   make test
   ```
{.steps}

## 自更新与升级注意事项

已安装的二进制支持直接从 GitHub Releases 查询并升级：

```bash
memctl update --check   # 只读检查最新版本，不下载也不修改二进制
memctl update           # 下载、校验 SHA-256 并原子替换当前可执行文件
```

> [!WARNING] 升级运行中的二进制不要使用 `cp`
> 若本机已有 `memctl ui` 等进程正在运行，手工用 `cp` 原地覆盖二进制文件会在 macOS 上触发内核 `SIGKILL` 导致进程被立即杀死。请使用 `memctl update`，或先写到同目录临时文件再通过 `mv` 执行原子替换。

- **Windows 限制**：Windows 系统不允许在进程运行中替换自身可执行文件，`memctl update` 会返回 `UNSUPPORTED` 并给出下载地址；只读命令 `memctl update --check` 仍可正常使用。
- **验证边界**：`memctl update` 的完整运行时与替换流程已在 `darwin/arm64` 实测；其余平台按交叉编译与单元测试覆盖记录。
