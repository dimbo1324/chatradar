# AI Assistant Rule Modules

The single source of truth for the rules that govern every AI assistant (Claude Code, Codex, Gemini CLI,
GitHub Copilot, any future one) in this repository.

```text
internal/ai/universal/*.md   Portable rules, valid for any project: no project names, paths or stack.
internal/ai/project/*.md     The rules of HomeDeck Server: map, commands, engineering, progress, logging,
                             privacy and Telegram, command reference, the port to Go, agent modes.
CLAUDE.md                    Entry point of Claude Code; imports every module with @path.
AGENTS.md                    Entry point of the others. GENERATED from the modules, never edited by hand.
internal/ai/CHANGELOG.md     The history of the rules: what, why, when, who decided.
```

Modules load in the order of their names: `universal/01..09`, then `project/10..`. A later one overrides
an earlier one, so the project's rules win.

## Changing a rule

1. Edit or add a module.
2. Record the change in `internal/ai/CHANGELOG.md`.
3. Run `go run ./backend/cmd/xtask sync-agents`.
4. Commit the module, the changelog entry and the regenerated files together.

A new module also needs its line in `CLAUDE.md`. The protocol is `universal/08-rules-evolution.md`.

## Size and tiers

Codex reads at most 32 KiB of project instructions; the sync fails above 30 KiB.

- **inline** (default): the module stands in `AGENTS.md` in full.
- **extended**: only its title, path and one-line essence do. Opt in with `<!-- tier: extended -->` in the
  first five lines and a one-line `> **Essence.** …` after the title.

Extended rules bind exactly like inline ones. `CLAUDE.md` imports every module in full.
