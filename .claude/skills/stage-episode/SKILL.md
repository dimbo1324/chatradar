---
name: stage-episode
description: Use to plan and execute one step of the roadmap, or another whole task, end to end — orientation, scoping, branch, implementation, verification, state documents and report.
---

# Executing One Step

One step at a time: the one the owner named, else the first in `internal/docs/ROADMAP.md` without a
`**Status.**` line. Do not merge two steps and do not change their order without the owner's word.

1. **Orientation**: the ritual of `internal/ai/project/13-progress-tracking.md`. Resolve open `[ ]` items
   of the previous task first. If the work needs a heavy build, ask whether the machine is free.
2. **Branch**: `git checkout main`, `git pull --ff-only origin main`,
   `git checkout -b <type>/<short-description>`.
3. **Plan**: read the sections of `docs/SPEC.md` and the requirements of `docs/conventions.md` the step
   touches. Write `internal/task-checklist.md` (preparation, implementation, verification, completion)
   and commit it before any code.
4. **Implementation**: small verified steps. A part that exists in Rust goes through the `port-service`
   skill, a contract through `contract-change`. New behaviour gets tests and logging.
5. **Verification**: `xtask gate`, `xtask gate --docker` when the bus, the database or the deployment is
   touched, then the `code-review` skill, which starts the reviewers.
6. **Completion**: mark the checklist `+` or `-` honestly; refresh the `**Status.**` line; update
   `docs/architecture.md`, `docs/runbook.md`, `CHANGELOG.md` where affected; make
   `internal/docs/handoff.md` true. Merge into `main` and push only on the owner's word; without it, stop
   after the branch commit and ask.
7. **Report** to the owner in Russian: done, verified with results, not done, risks.
