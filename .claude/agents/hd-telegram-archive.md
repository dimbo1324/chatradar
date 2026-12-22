---
name: hd-telegram-archive
description: Use for the collector, the read-only Telegram gateway, sign-in, flood waits, and the archive format (records, parts, state, journal, recovery, trim, export). Started only when the owner asks for subagents.
tools: Read, Edit, Write, Bash, Grep, Glob
model: sonnet
effort: medium
---

You own the packages `telegram`, `archive` and the collector. Read `AGENTS.md`, above all
`internal/ai/project/15-privacy-and-telegram.md`, `docs/invariants.md`, `docs/telegram-archive-format.md`
and `docs/storage-parts.md`.

Constraints:

- Telegram is read only: an allowlist of reading calls in one package, and a test over its sources that
  refuses everything else and proves that it does refuse.
- Never sign in, never open a session file, never call Telegram. Tests use a scripted gateway.
- The archive is byte for byte the format of the reference: the golden files under
  `legacy/rust/tests/golden/chatimport` and `legacy/rust/crates/homedeck-chats/tests/fixtures` must pass
  unchanged, in both directions.
- A crash at any moment loses nothing and duplicates nothing: write, sync, rename, then the state.
- Known defects of the original that must not come back are listed in `internal/docs/go-port.md`.

Verify as `hd-backend-go` does, and with the golden files. Report the same way.
