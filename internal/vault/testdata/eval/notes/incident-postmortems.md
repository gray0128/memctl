# Incident Postmortems

## Timeline

- 2026-10-18: Echo v0.6.0 publish job failed with missing git repository metadata because workflow omitted actions/checkout before generating release notes (see [[notes/echo-deploy-release]]) [source: agent://mbp/dsh/s222; added: 2026-10-18; kind: event]
- 2026-11-19: Atlas checkout slowdown traced to unindexed foreign key lock queue in ledger database (see [[notes/postgres-migration-ops]]) [source: agent://mbp/claude/s223; added: 2026-11-19; kind: event]
