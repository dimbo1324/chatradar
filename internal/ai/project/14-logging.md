# Logging and Observability

<!-- tier: extended -->

> **Essence.** `docs/logging.md` is binding. Every piece of work is a process that writes one JSON line when it ends, with its outcome, duration and volumes; `msg` is a fixed phrase and values are fields; a trace id follows the work across services. Identifiers only: never a message text, a name, a phone number, an invitation, a prompt, an answer, a URL, a key; never `fmt.Print`.

Logging of every process is a standing goal of the owner, wider and deeper step by step (Q71, and Q72
item 5: logs from which the evolution of the project can be judged months later).

## What every service does

- One line per finished process: `outcome` (`ok`, `skipped`, `retry`, `failed`, `unfinished`),
  `elapsed_ms`, and what a later analysis needs: volumes, the kind of error, the model alias and tokens.
- The shape is `contracts/logging/log-line.schema.json`, the same for Go, Python and the remaining Rust
  services. A new field is snake_case and is described in `docs/logging.md`.
- Processes are named `<area>.<verb or noun>` and nest (`within`). The trace id travels in the bus and
  HTTP headers.
- The settings (`[logging]` in `server.toml`) are read again while the service runs.

## In Go

- The logger is injected (`*slog.Logger`); no global one. Package `backend/internal/platform/logging`
  gives the process wrapper and the guard; it is the first thing ported (`internal/docs/ROADMAP.md`).
- `sloglint` in `.golangci.yml` refuses private field names at build time; the guard
  (`contracts/logging/guard.json`) redacts at run time. Both are a safety net, not permission.

## What must never be logged

A message text, a name, a user name of a group member, a phone number, an invitation hash, a login code,
a prompt, a question or an answer, a page's address (its hash may), a password, a key, a token. Not in
error texts either: wrap an error of a library that quotes its input. Log the fact and the size.
A test proves it for every service that touches texts.

## Developer runs

`out/logs/xtask/<command>-<UTC>.log` has every run of `xtask`, `out/test-results/go/junit.xml` the Go
tests, `out/reports/gate-latest.json` the last gate.
