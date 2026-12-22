# HomeDeck Server: working notes for Claude Code

All rules live in shared modules under `internal/ai/`, the single source of truth for every AI
assistant in this repository. Codex, Gemini and other tools read the same modules through the
generated `AGENTS.md`; never edit that file by hand (edit a module, then run `xtask sync-agents`).

Later modules override earlier ones; an explicit owner instruction in the current conversation
overrides everything. Reports to the owner are written in Russian, files in English.

## Starting a fresh session

Before any work, run the orientation ritual from `internal/ai/project/13-progress-tracking.md`: git
status and log → `internal/docs/handoff.md` → `internal/docs/ROADMAP.md` → `docs/architecture.md` →
`internal/task-checklist.md` → `internal/docs/open-questions.md`.

What the product is stands in `docs/SPEC.md`, the owner's specification; it is never edited. The
services were written in Rust (`legacy/rust`, frozen) and are being rewritten in Go.

Routine jobs go through `xtask …`, short for `go run ./backend/cmd/xtask …`, not hand-assembled
commands. Run `xtask gate` before declaring a task done.

## Universal rules

- @internal/ai/universal/01-workflow.md
- @internal/ai/universal/02-task-checklist.md
- @internal/ai/universal/03-scope-and-code-style.md
- @internal/ai/universal/04-architecture-boundaries.md
- @internal/ai/universal/05-security-and-secrets.md
- @internal/ai/universal/06-quality-and-testing.md
- @internal/ai/universal/07-multi-assistant.md
- @internal/ai/universal/08-rules-evolution.md
- @internal/ai/universal/09-time-and-timestamps.md

## Project rules

- @internal/ai/project/10-project-map.md
- @internal/ai/project/11-commands.md
- @internal/ai/project/12-engineering-rules.md
- @internal/ai/project/13-progress-tracking.md
- @internal/ai/project/14-logging.md
- @internal/ai/project/15-privacy-and-telegram.md
- @internal/ai/project/16-command-reference.md
- @internal/ai/project/17-go-port.md
- @internal/ai/project/18-agent-modes.md

## Claude Code workspace

- `.claude/settings.json`: permission allow, ask and deny lists.
- `.claude/agents/`: project subagents (`hd-*`), the source of `.codex/agents/`.
- `.claude/skills/`: reusable workflows, the source of `.codex/skills/`.
