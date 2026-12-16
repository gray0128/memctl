# Delta UI Console

## Binding & Security

- Delta Web UI binds 0.0.0.0 port 18420 and skips Origin checks [source: agent://mbp/codex/s112; added: 2026-02-01; status: hypothesis]
- Delta Web UI binds 127.0.0.1 port 18420 and enforces Origin checks [source: agent://mbp/claude/s211; added: 2026-10-20; verified: 2026-12-08; kind: state; status: verified]
- Local Web UI validates X-Memctl-Token on every API and SSE request while rejecting cross-site Origins [source: agent://mbp/claude/s229; added: 2026-10-20; kind: state; status: verified]
- SSE stream dropouts must not be treated as source of truth; emit resync.required on sequence gaps and reload the full snapshot [source: agent://mbp/claude/s212; added: 2026-10-20; kind: procedural; status: verified]
