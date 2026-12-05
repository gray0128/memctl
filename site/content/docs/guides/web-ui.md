---
title: "本地 Web 控制台"
linkTitle: "Web 控制台"
weight: 50
description: "使用 memctl ui 提供的八个内嵌控制台视图管理记忆仓库，并了解回环监听、Session Token 与只读模式安全边界。"
icon: "fa-solid fa-window-maximize"
search_keywords: ["ui", "Web UI", "18420", "readonly", "Session Token", "SSE", "知识图谱"]
---

`memctl ui` 启动一个基于 Preact 的内嵌单页 Web 控制台（静态资源全部打包在二进制中，不依赖外部 CDN），适合人工浏览知识图谱、批量检索条目、可视化解决变基冲突与审阅 Dreaming 提案。

## 启动方式

```bash
memctl ui                  # 默认监听 127.0.0.1:18420 并尝试打开默认浏览器
memctl ui --no-open        # 仅启动服务并打印访问 URL，不自动打开浏览器
memctl ui --port 19000     # 指定其他本地端口
memctl ui --readonly       # 只读模式：服务端中间件拦截一切写操作
```

## 八大功能视图

| 视图 | 核心功能 | 说明与状态处理 |
| --- | --- | --- |
| 概览 | 入口摘要、修订号、文件/条目计数、图谱与诊断统计 | 指标卡片支持键盘回车/空格跳转至对应视图 |
| 知识图谱 | 可视化 `MEMORY.md` 可达关系、断链与孤立文件 | 支持将单条记忆跨文件「拆分」为新主题文件（原子事务） |
| 条目浏览 | 按关键词、Agent、设备、日期筛选，支持按日期倒序切换 | 支持原文编辑、条目移动与删除；显示被隐藏的过期条目计数 |
| 冲突解决 | 展示三方冲突上下文、文本合并与阶段进度 | 与 CLI `resolve` 共用多阶段状态机，支持中止恢复 |
| 审计回滚 | 按本地日期分组的时间轴、逐文件 Diff 与来源标签 | 游标分页（每页 20 条）；支持对单父提交执行 `revert` |
| 诊断 | 按错误、告警、信息分组展示健康检查结果 | 对具备确定性规则的问题提供一键修复（`doctor --fix`） |
| 整理 | 按创建时间倒序列出所有提案（含本地与远端提案） | 展示扫描会话数、增删行数与逐文件 Diff；未就绪远端仍可审阅本地提案 |
| 客户端接入 | 展示 `memctl mcp` 探针结果与 12 个宿主的适配状态 | 提供配置补丁预览、安装（基于配置修订校验）与 MCP 命令一键复制 |

## 本地安全模型

`memctl ui` 定位于**当前操作系统用户的本机控制台**，而不是面向公网的多用户认证系统：

1. **回环地址与 Host 严格匹配**：仅绑定 `127.0.0.1`（端口被占用时直接报错，不复用未知服务也不切换公网地址），并要求 `Host` 头精确匹配实际监听的 `127.0.0.1:<port>` 或 `localhost:<port>`。
1. **每次启动随机 Session Token**：服务启动时生成 32 字节随机 Token 并注入首页 `<meta>`；所有 API 请求（含 `GET`、`PATCH` 与 SSE）都必须携带 `X-Memctl-Token` 请求头。Token 不进入 URL、日志或 `localStorage`。
1. **同源防跨站与严格响应头**：带有 `Origin` 的浏览器请求必须与当前页面来源精确一致，拒绝 `null` 与跨站来源（不开放 CORS）。首页与 API 设置 `Cache-Control: no-store`、`X-Content-Type-Options: nosniff`，首页额外设置 `Referrer-Policy: no-referrer` 与 `frame-ancestors 'none'`，禁止被第三方网页嵌入。
1. **服务端只读执行**：传入 `--readonly` 时，路由中间件会在服务端拦截所有 `POST`、`PUT`、`PATCH` 与 `DELETE` 请求并返回 `READ_ONLY`（`403`），不仅依赖前端隐藏按钮。
1. **SSE 仅作失效通知**：前端通过 `fetch` 携带 Token 读取 `/api/v1/events` 事件流。SSE 只通知页面「快照可能已过期」，不作为事实来源；遇到缓冲溢出时发出 `resync.required` 触发全量重拉。
{.steps}

> [!WARNING] 威胁边界提示
> Session Token 用于防御网页跨站请求伪造（CSRF / 恶意网页探测），不能隔离同一操作系统用户下本机其他有权读取该进程或本地环境的程序。如在远端无头机器使用，请通过 SSH 本地端口转发（例如将远端 `127.0.0.1:18420` 映射至本机端口）访问。
