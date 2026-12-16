# Kubernetes Ingress & TLS

## Certificates & gRPC

- cert-manager HTTP-01 challenge fails behind Cloudflare proxy when Always Use HTTPS redirects /.well-known/acme-challenge before ingress sees it [source: agent://mbp/codex/s220; added: 2026-11-14; kind: state; status: verified]
- gRPC streaming connections through Envoy ingress drop every 5 minutes unless max_connection_idle and HTTP/2 keepalive pings match [source: agent://mbp/claude/s221; added: 2026-11-29; kind: state; status: verified]
