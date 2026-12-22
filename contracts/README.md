# Contracts

The shapes services agree on. The HTTP contracts are kept as documents:

- [`http/control-api.md`](http/control-api.md) — the control API.
- [`http/agent.md`](http/agent.md) — the agent's HTTP API and MCP endpoint.

The machine-readable part (JSON Schemas of the events, the storage keys, the log line, the shared fixtures) was removed
with the code on 2026-12-22 and is in git history at `e045a8d`. The events are described in `docs/SPEC.md` (5.4) and
`docs/architecture.md` ("The bus"), the log line in `docs/logging.md`.
