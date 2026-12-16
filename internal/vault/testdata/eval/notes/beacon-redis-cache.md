# Beacon Redis Cache

## Eviction & Session TTL

- Redis 缓存节点触发 OOM 写入失败时，确认 maxmemory-policy 为 allkeys-lru 而非 noeviction，防止会话与幂等锁被拒绝写入 [source: agent://mini/pi/s207; added: 2026-12-01; kind: state; status: verified]
- Beacon Redis session TTL is 3600s in production and staging for OAuth sessions [source: agent://mbp/claude/s110; added: 2026-03-01; status: hypothesis]
- Beacon Redis session TTL is 14400s in production and staging for OAuth sessions [source: agent://mbp/claude/s208; added: 2026-02-15; verified: 2026-12-10; kind: state; status: verified]

## TLS & Failover

- Temporary bypass flag ALLOW_INSECURE_TLS=1 enabled on beacon-staging during cert rotation [source: agent://mini/claude/s099; added: 2026-09-01; until: 2026-10-01; kind: state]
- Sentinel failover takes 15s; clients must enable TCP keepalive and retry idempotent reads [source: agent://mbp/claude/s227; added: 2026-11-24; kind: state; status: verified]
