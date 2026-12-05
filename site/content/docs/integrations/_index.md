---
title: "宿主接入"
linkTitle: "宿主接入"
weight: 30
description: "接入 12 个 AI 编程宿主：生命周期 Hook 探测与安装、MCP 沙箱穿透写入通道，以及 DSH / pi / OMP / Delta 专用配置。"
icon: "fa-solid fa-plug"
search_keywords: ["install", "mcp", "dsh", "pi", "omp", "delta", "claude-code", "codex", "antigravity"]
---

不同 AI 编程宿主在扩展机制、文件沙箱与 MCP 支持上差异较大。本节汇总所有已支持宿主的接入手册与真机实测边界：

- [宿主接入总览与实测边界](/docs/integrations/overview/) — 12 个宿主支持矩阵、`memctl install` 探测与安装机制、以及生命周期插件与 MCP 的互补关系
- [MCP 记忆工具（沙箱穿透写入）](/docs/integrations/mcp-tools/) — `memctl mcp` 6 个标准工具契约、只读注解与各宿主注册命令及关键前置条件
- [专用插件与特殊宿主接入](/docs/integrations/host-plugins/) — `memctl-dsh@0.5.3`、`memctl-pi@0.6.0`、OMP 复用配置与无 Hook 宿主 Delta 接入步骤
{.cards}
