# Memory

## Working preferences

- Always validate external JSON payloads once at the HTTP handler boundary and pass typed structs internally [source: agent://mbp/claude/s101; added: 2026-10-12; kind: procedural; status: verified]
- MacMini 本机因旁路由 fake-IP 劫持 DNS，禁止用本地 dig 或 nc 判定外网端口存活，须从远端探针交叉验证，详情见 [[notes/network-probe-rules]] [source: agent://mini/pi/s102; added: 2026-11-01; kind: procedural; status: verified]
- Never overwrite an active binary in place with cp on macOS; stage to a temp file and atomically mv to avoid SIGKILL from inode cache mismatch [source: agent://mbp/codex/s103; added: 2026-10-19; kind: procedural; status: verified]
- Keep startup context static-first and volatile-last so repeated agent turns preserve prefix KV-cache hits [source: agent://mini/claude/s104; added: 2026-11-20; kind: state; status: verified]

## Index

- [[notes/atlas-gateway]] — Atlas API gateway routing, upload buffering, and timeout policy [project: atlas; project: atlas-gw]
- [[notes/atlas-auth-tokens]] — Atlas JWT signing keys, refresh rotation, and OAuth callback rules [project: atlas]
- [[notes/beacon-worker-queue]] — Beacon background job queue, retry backoff, and dead-letter handling [project: beacon]
- [[notes/beacon-redis-cache]] — Beacon Redis eviction policy, session TTLs, and cluster failover [project: beacon]
- [[notes/cobalt-sync-engine]] — Cobalt git rebase automerge, lock timeout, and child process reaping [project: cobalt]
- [[notes/delta-ui-console]] — Delta local Web UI host binding, CSRF token header, and SSE reconnect [project: delta]
- [[notes/echo-deploy-release]] — Echo release tag pipeline, npm staged publish, and binary checksums [project: echo]
- [[notes/network-probe-rules]] — Side-router fake-IP caveats, Tailscale SSH naming, and MTU diagnostics
- [[notes/postgres-migration-ops]] — Zero-downtime Postgres schema migration, lock_timeout, and vacuum tuning [project: ledger]
- [[notes/k8s-ingress-tls]] — Kubernetes ingress cert-manager renewal and gRPC keepalive thresholds [project: pulsar]
- [[notes/incident-postmortems]] — Append-only production incident log and root-cause timeline
