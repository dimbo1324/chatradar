# Codex Project Configuration

Codex reads the rules through the generated `AGENTS.md` in the repository root.

- `config.toml`: project defaults, edited by hand; no secrets, no machine paths.
- `agents/*.toml`: **generated** from `.claude/agents/*.md`.
- `skills/<name>/SKILL.md`: **generated** from `.claude/skills/<name>/SKILL.md`; files to read.

Never edit the generated files. Change the source under `internal/ai/` or `.claude/`, then run:

```text
go run ./backend/cmd/xtask sync-agents
```

The quality gate fails when the generated files drift from their sources.
