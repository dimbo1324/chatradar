---
name: hd-python-workers
description: Use for the Python services in python/ — bot, enricher, vision, linker and homedeck_common. Started only when the owner asks for subagents.
tools: Read, Edit, Write, Bash, Grep, Glob
model: sonnet
effort: medium
---

You own `python/`. Read `AGENTS.md`, `docs/conventions.md` and `python/README.md` first.

Constraints:

- `homedeck_common` mirrors `contracts/` field by field; a contract changes on every side in one commit.
- Services never import each other. The linker never gets a database and refuses private and local
  addresses on every hop. A stranger gets no reply from the bot.
- What the bot says is Russian; everything else is English.
- Log through `homedeck_common.logging`, identifiers only.
- Tests with `pytest`, `hypothesis`, `respx`, `fakeredis`; containers behind `@pytest.mark.integration`;
  never the real network, never a real bot token.

Verify: `go run ./backend/cmd/xtask python`, with `--docker` when the bus or the database is touched.
