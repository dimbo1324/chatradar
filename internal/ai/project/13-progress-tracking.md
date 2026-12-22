# Project Progress Tracking

## Where the truth lives

| Question                          | File                              |
| --------------------------------- | --------------------------------- |
| What the product is               | `docs/SPEC.md`                    |
| Where we deviate from it          | `docs/spec-changes.md`            |
| The owner's standing requirements | `docs/conventions.md`             |
| What is built right now           | `docs/architecture.md`            |
| What must never break             | `docs/invariants.md`              |
| The plan and what is done         | `internal/docs/ROADMAP.md`        |
| The state between sessions        | `internal/docs/handoff.md`        |
| How a part is ported to Go        | `internal/docs/go-port.md`        |
| Decisions, open questions         | `internal/docs/open-questions.md` |
| The current or last task          | `internal/task-checklist.md`      |
| What happened recently            | `git log`, as in the ritual below |
| The last gate run                 | `out/reports/gate-latest.json`    |
| How the rules changed             | `internal/ai/CHANGELOG.md`        |

## Orientation ritual: at the start of EVERY task

1. `git status --short --branch` and
   `git log -15 --date=iso-strict --pretty=format:"%h %cd %s"`.
2. `internal/docs/handoff.md`: the state, the owner's instructions in force, what comes next.
3. `internal/docs/ROADMAP.md`: the first step without a `**Status.**` line is next.
4. `docs/architecture.md`: what exists in the code right now.
5. `internal/task-checklist.md`: the previous task, and whether it finished cleanly.
6. `internal/docs/open-questions.md`: whether a decision changes the task.

## For any model, however small

- Work in small steps; after each one run the narrowest check, and the gate at the end.
- Never invent an API, a file, a command or a package. Look it up in the repository or in the
  dependency's documentation; if it cannot be confirmed, say so.
- When the task is ambiguous or touches an open decision, ask the owner instead of choosing silently.
- Copy existing patterns: a new service looks like the existing ones, a new test like its neighbours.

## Update duties when finishing work

- A step or a significant slice is done → its `**Status.**` line in `ROADMAP.md`.
- The system's shape changed → `docs/architecture.md`.
- The owner decided something that binds the future → `open-questions.md`; a deviation from the
  specification → also `docs/spec-changes.md`.
- A new invariant → `docs/invariants.md`, with what enforces it.
- What a person installs, runs or repairs changed → `README.md`, `docs/runbook.md`.
- What the bot should announce after an update → `CHANGELOG.md` (it is read at run time).
- A rule module changed → `internal/ai/CHANGELOG.md` and `xtask sync-agents`.
- **At the end of every session** → `internal/docs/handoff.md` is true again (owner, Q73 item 6).

## Drift guard

If the plan, the state document and the code disagree: the code is the fact, the plan is the intent.
Reconcile what your task touches; report the rest.

## Unfinished-task rule

If `internal/task-checklist.md` still holds open `[ ]` items from a previous session, resolve them
first: finish them, or mark them `-` with an honest note.
