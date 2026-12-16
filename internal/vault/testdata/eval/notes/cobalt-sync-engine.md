# Cobalt Sync Engine

## Rebase & Process Reaping

- Cobalt sync engine retry waits fixed 1s across 3 attempts on lock contention [source: agent://mbp/claude/s111; added: 2026-04-10; status: hypothesis]
- Cobalt sync engine retry uses exponential backoff across 5 attempts on lock contention [source: agent://mini/claude/s209; added: 2026-12-05; kind: state; status: verified]
- Cobalt sync engine reaps Setsid child processes via cmd.Wait() to prevent defunct zombies [source: agent://mini/claude/s230; added: 2026-12-05; kind: state; status: verified]
- 后台常驻进程长期运行后在 ps 中出现大量 <defunct> 僵尸子进程，原因是 Setsid 派生进程未在 goroutine 中调用 cmd.Wait() 回收退出状态 [source: agent://mini/claude/s210; added: 2026-12-11; kind: state; status: verified]
- Concurrent automerge replays sectioned bullet edits safely during rebase conflicts without losing index entries [source: agent://mini/claude/s228; added: 2026-12-09; kind: state; status: verified]
