# Atlas API Gateway

## Upload & Buffering

- Upstream 502 Bad Gateway under bursty uploads happens when proxy_request_buffering is disabled without raising client_max_body_size; keep request buffering enabled and set client_max_body_size 32m [source: agent://mbp/claude/s201; added: 2026-11-10; kind: state; status: verified]
  Symptom: nginx closes upstream connection prematurely with ECONNRESET during 12MB multipart POST
- 当网关日志出现大量 499 且上游无报错时，通常是客户端超时阈值（3s）短于后端慢查询，先排查 [[notes/postgres-migration-ops]] 慢锁而非盲目扩容网关 [source: agent://mini/claude/s202; added: 2026-11-18; kind: procedural; status: verified]

## Rate Limiting & Lifecycle

- 临时关闭 atlas 网关限流阈值进行压测验证 [source: agent://mbp/claude/s098; added: 2026-10-05; until: 2026-11-01; kind: state]
- Atlas gateway enforces token-bucket rate limits (限流) at 120 req/s per tenant key at the edge ingress [source: agent://mbp/codex/s224; added: 2026-11-28; kind: state; status: verified]
