---
name: code-review
description: Use before finalizing any change that is not trivial — a structured review of the diff against the project rules, and the start of the reviewers.
---

# Code Review

1. Collect the diff: `git diff main...HEAD` and `git status --short`.
2. Run `xtask gate --quick`; a red one ends the review: fix it first.
3. Walk the list, most severe first:
   - **Privacy and Telegram**: `internal/ai/project/15-privacy-and-telegram.md`, line by line.
   - **Data**: ack after write, idempotent handlers, deterministic ids, a crash between two writes, an
     offline storage part.
   - **Parity**: for a ported part, every behaviour of the inventory is there and tested.
   - **Correctness**: error paths, cancellation, goroutines with an owner, closed rows and bodies, time zones.
   - **Contracts**: every side changed, documents included.
   - **Requirements**: the questions of `docs/conventions.md` ("Designing against the requirements").
   - **Design**: layers, small interfaces, no catch-all files, entry points stay small.
   - **Tests**: new behaviour and fixed bugs covered; invented data only.
   - **Logging**: one line per process, with outcome, duration and volumes; identifiers only.
   - **Scope and documents**: nothing unrelated, no leftovers; state documents true.
4. Start the reviewers with the task and the diff, without asking: `hd-quality-reviewer` when code changed,
   also `hd-security` when the task touched Telegram, models, privacy, secrets, the linker, the bot's access or
   cleanup (`internal/ai/project/18-agent-modes.md`).
5. Check every finding, fix what belongs to the task, run the gate again, list the remaining risks in the
   report.
