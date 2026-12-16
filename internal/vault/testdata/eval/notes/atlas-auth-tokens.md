# Atlas Auth & Tokens

## OAuth & Session Cookies

- OAuth2 callback fails with invalid_state behind corporate SSO when SameSite=Strict strips the state cookie across top-level redirects; use SameSite=Lax on the oauth_state cookie [source: agent://mbp/codex/s203; added: 2026-11-12; kind: state; status: verified]
- Refresh token rotation rejects parallel browser tabs if reuse grace window is zero; keep a 10s idempotency leeway in Redis (see [[notes/beacon-redis-cache]]) [source: agent://mbp/claude/s204; added: 2026-11-25; kind: procedural; status: verified]
- JWKS key rotation publishes the new public key 24h before signing switches so edge gateways in [[notes/atlas-gateway]] warm their cache cleanly [source: agent://mbp/claude/s225; added: 2026-11-27; kind: procedural; status: verified]
