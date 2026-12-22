---
name: rules-evolution
description: Use when a rule proved stale, missing, contradictory or harmful, or the owner stated a constraint that must bind future sessions — changes the rule modules safely.
---

# Evolving the Rules

Read `internal/ai/universal/08-rules-evolution.md` first; it is binding. Only Claude Code changes the
rules (`internal/ai/project/18-agent-modes.md`); another assistant reports what it found.

1. Decide whether the change only clarifies or corrects (allowed) or loosens, removes or changes policy
   (needs the owner's explicit approval: ask and stop).
2. Edit exactly one concern in `internal/ai/universal/` (portable, nothing of this project) or
   `internal/ai/project/`.
3. Add an entry to `internal/ai/CHANGELOG.md`: date, what, why, who decided.
4. Agents and skills are edited in `.claude/` only.
5. Run `xtask sync-agents`, then `xtask sync-agents --check`, and commit the module, the changelog and the
   generated files together.
