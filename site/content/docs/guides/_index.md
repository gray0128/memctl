---
title: "核心指南"
linkTitle: "核心指南"
weight: 20
description: "深入了解受管写入事务、记忆生命周期规则、上下文注入与检索、跨会话整理（Dreaming）以及本地 Web 控制台。"
icon: "fa-solid fa-compass"
search_keywords: ["指南", "写入", "生命周期", "检索", "Dreaming", "Web UI"]
---

本节说明日常使用 `memctl` 时的核心工作流与安全边界：

- [受管写入、同步与冲突恢复](/docs/guides/managed-writes/) — 选择 `add` 或 `write --base`、处理 `REVISION_MISMATCH`、WAL 事务恢复与三方冲突解决
- [记忆生命周期与保护守卫](/docs/guides/memory-lifecycle/) — 区分 `state`、`event`、`procedural`、`until` 30 天隐藏闸门与 `hypothesis` 待复核流程
- [上下文注入与检索](/docs/guides/search-and-context/) — 了解启动注入预算、项目预加载、无锁快照回退与中英文混合分词 BM25 检索
- [跨会话记忆整理（Dreaming）](/docs/guides/dreaming/) — 本地确定性蒸馏与 `prepare` / `propose` / `apply` 提案工作流
- [本地 Web 控制台](/docs/guides/web-ui/) — 使用八个控制台视图与理解回环地址及 Session Token 安全边界
{.cards}
