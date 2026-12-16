# Network Probe Rules

## Fake-IP & SSH Topology

- 旁路由 mihomo 开启 fake-IP 劫持时本地返回 198.18.0.x 虚假地址，排查域名解析异常必须登录远端跳板机或查服务端 ss 监听状态 [source: agent://mini/pi/s215; added: 2026-11-01; kind: procedural; status: verified]
- SSH config names Tailscale private hosts tailscale-<short> without -ts suffix and uses bare short names for public endpoints [source: agent://mini/pi/s216; added: 2026-11-01; kind: state; status: verified]
- WireGuard tunnel stalls on large HTTP responses when Path MTU drops below 1420; clamp MSS to 1280 on gateway egress [source: agent://mini/claude/s217; added: 2026-11-05; kind: state; status: verified]
