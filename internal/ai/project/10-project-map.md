# Project: HomeDeck Server

A self-hosted server for one person. It collects chosen Telegram chats in full and keeps following
them, understands their content (voice, pictures, links), searches and analyses it, answers questions
through a model with read-only tools (also over MCP), and publishes digests to the owner's channel
after the owner approves them. It is run from a Telegram bot and a command line.

It was a part of homedeck until 2026-12-22. **The services were written in Rust and are being
rewritten in Go**, one at a time, behind unchanged contracts (`17-go-port.md`).

## Where things are

```text
backend/cmd/<program>/      entry points of the Go programs, wiring only
backend/internal/<area>/    the Go code; the layers are in docs/architecture.md
python/                     uv workspace: common, bot, enricher, vision, linker (stay in Python)
contracts/                  events, HTTP bodies, storage keys, the log line: the source for both languages
db/migrations/              the whole schema of Postgres; applied files never change
deploy/                     Compose files, image recipes, configuration, setup.ps1, storage.ps1
docs/                       the product: SPEC.md, architecture, invariants, conventions, runbook, ...
internal/ai/                the rules of the assistants (the source of AGENTS.md)
internal/docs/              the work: ROADMAP, handoff, go-port, open-questions
internal/task-checklist.md  the current or last task
legacy/rust/                the Rust implementation: the reference of the port, frozen
out/                        logs and reports of runs (git-ignored)
```

`legacy/rust/server` holds the services; `legacy/rust/crates` holds the nine homedeck library crates
they use, copied from homedeck at `e6a04ac1`. homedeck itself is another repository: never edit it
from here, and never copy a later version of a crate without the owner's word.

## Documents

- `docs/SPEC.md` is the owner's specification: the authority on what the product is. **Never edit,
  shorten or reflow it.** A deviation is a line in `docs/spec-changes.md` with the owner's decision.
- `docs/conventions.md` holds the owner's standing requirements (Q72, Q73). They bind every task:
  design and review against them.
- `docs/` is for whoever runs or extends the product, `internal/` for whoever builds it.

## Language

Every file, comment, commit message and test name is English. Reports to the owner in the chat are
Russian. What the bot says to the owner is Russian and lives in code or in configuration.

## Guardrails

- The specification's stages keep their order (`internal/docs/ROADMAP.md`); so do the steps of the
  port. Skipping ahead needs the owner's decision, recorded in `internal/docs/open-questions.md`.
- Behaviour first, improvement later: a ported service does exactly what the Rust one did.
- A contract changes only through the `contract-change` skill, on every side in one commit.
