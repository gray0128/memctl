# Beacon Worker Queue

## Timeouts & Idempotency

- 长耗时导出任务触发消费者心跳超时导致重复投递，须将 visibility timeout 设为最大分片耗时的 3 倍（当前 180s）并开启幂等去重键 [source: agent://mini/claude/s205; added: 2026-11-15; kind: state; status: verified]
- Dead-letter queue spikes after schema deployment usually indicate missing default values on newly added protobuf enum fields [source: agent://mbp/claude/s206; added: 2026-11-22; kind: state; status: verified]
- Beacon worker drains in-flight jobs on SIGTERM for 45s before exiting and writes backoff state to [[notes/beacon-redis-cache]] [source: agent://mbp/codex/s226; added: 2026-12-01; kind: procedural; status: verified]
