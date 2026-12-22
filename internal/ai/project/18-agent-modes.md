# Agent Modes

<!-- tier: extended -->

> **Essence.** Claude Code is the main assistant and keeps the rules; one assistant does a task itself. Two read-only reviewers (Opus, high) check code before a merge without asking; other subagents (Sonnet, medium) start only on the owner's request, each on a branch of its own, and the lead reviews every hand-back strictly.

## The main assistant

Claude Code keeps the rules and the configuration: `internal/ai/`, `.claude/` and what is generated from
them. Another assistant (Codex, Gemini, Copilot) does the task it was given on a branch of its own, does
not change the rules, and leaves the merge to Claude Code or the owner. The owner's word is above all.

## Modes

- **Standard mode** is the default: one assistant, one branch, the whole task.
- **Multi-agent mode** starts only when the owner asks for it ("с субагентами", "multi-agent"). "Without
  subagents" in the same conversation always wins.

## Reviewers

An author sees their own mistakes badly, so a finished task is checked by a fresh subagent before the
merge into `main`, in both modes and without asking.

| Reviewer              | When                                                                              |
| --------------------- | --------------------------------------------------------------------------------- |
| `hd-quality-reviewer` | every task that changed code                                                      |
| `hd-security`         | also when it touched Telegram, model calls, privacy, secrets, the linker, cleanup |

A reviewer gets the task and the diff, not the conversation; it reads and reports, and changes nothing.
The author checks every finding and fixes what belongs to the task. No reviewer when only documents or
rules changed. An assistant that cannot start one goes through the `code-review` skill and says so.

## Models and effort (owner, 2026-12-21)

| Role                                        | Model  | Effort |
| ------------------------------------------- | ------ | ------ |
| Lead assistant (the one the owner talks to) | Opus   | High   |
| Reviewers                                   | Opus   | High   |
| Every other subagent                        | Sonnet | Medium |

Named by the aliases `opus` and `sonnet` in `.claude/agents/` (on 2026-12-22: Opus 5.6 and Sonnet 5.6), so a
newer version is taken by itself. Another vendor's assistant uses its strongest model for the lead and
the reviewers and its middle one for the rest.

## Working with several agents

- Two for a small task, three for a large one; more only on the owner's word.
- Each gets one independent piece with acceptance criteria, its own branch from the lead's integration
  branch and its own git worktree. Two agents never get the same files.
- Builds take most of the machine's memory: one at a time across all agents.
- A report is a claim, not a proof: the lead reads the diff and runs the checks before merging it. A
  finished agent gets the next piece only after its last one was accepted.
- The lead alone merges, runs the full gate and decides what reaches `main`, on the owner's word.
