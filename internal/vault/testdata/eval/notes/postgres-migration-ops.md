# Postgres Migration Ops

## Zero-Downtime DDL

- Postgres schema migrations run without lock_timeout during off-peak maintenance windows on ledger [source: agent://mbp/claude/s114; added: 2026-01-20]
- Postgres schema migrations set lock_timeout = '2s' and use CONCURRENTLY on ledger hot tables [source: agent://mbp/claude/s218; added: 2026-11-08; kind: procedural; status: verified]
- Autovacuum falling behind on append-only audit tables causes transaction ID wraparound alerts; lower autovacuum_vacuum_cost_limit and partition monthly [source: agent://mbp/claude/s219; added: 2026-11-28; kind: state; status: verified]
  Lock contention directly triggers gateway client timeouts in [[notes/atlas-gateway]]
