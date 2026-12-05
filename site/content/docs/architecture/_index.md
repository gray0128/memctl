---
title: "架构与安全"
linkTitle: "架构与安全"
weight: 40
description: "深入了解 memctl 的分层设计、内核锁与 WAL 事务、os.Root 路径边界、错误码语义与开源贡献指南。"
icon: "fa-solid fa-shield-halved"
search_keywords: ["架构", "安全", "os.Root", "错误码", "贡献", "构建"]
---

本节面向希望理解内部机制、评估安全边界或参与源码贡献的开发者：

- [系统架构与工作原理](/docs/architecture/how-it-works/) — 分层调用图、启动注入时序、内核 OFD 排他锁、WAL 事务与有意非目标
- [安全边界、错误码与契约](/docs/architecture/security-and-contracts/) — `os.Root` 路径校验、凭据传递白名单、稳定错误码与核心 REST / SSE 语义
- [开发构建与社区贡献](/docs/architecture/contributing/) — 源码目录布局、本地构建与测试命令、上游格式归属及权威设计文档索引
{.cards}
