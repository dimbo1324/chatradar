<!--
GENERATED FILE - DO NOT EDIT.
Source: internal/ai/universal/*.md, internal/ai/project/*.md.
Edit a module, then run: go run ./backend/cmd/xtask sync-agents
-->

# HomeDeck Server - working notes for Codex, Gemini and other AI assistants

This file is assembled from the shared rule modules in `internal/ai/`, so every assistant
follows identical rules. Later sections override earlier ones; an explicit owner instruction in the
current conversation overrides everything. Start every task with the orientation ritual in the
progress-tracking module.

---

<!-- module: universal/01-workflow.md -->

# Workflow: Git, Branches, Commits

One git cycle; no exceptions without an explicit owner instruction in the current
conversation.

## Branch discipline

- NEVER develop directly on `main`.
- Start every task from up-to-date `main`:
  `git checkout main` → `git pull --ff-only origin main` → `git checkout -b <branch>`.
- Branch name format: `type/short-task-description`
  (types: `feat`, `fix`, `refactor`, `test`, `chore`, `docs`, `ci`, `perf`, `security`).
- Uninformative branch names (`test`, `fix`, `work`, `final`, `new`) are forbidden.
- Merge into `main` only fast-forward (`git merge --ff-only`) and only after the
  project's full quality gate is green.
- Push to `origin/main` only when the owner explicitly asked for a publish within the
  current task. Work-in-progress branch pushes are allowed.
- Delete the task branch after it is merged, on `origin` too.

## Commits

- Message format: `type: short description of what and why`.
- One commit = one logically complete unit. Do not mix a bug fix, a refactor,
  formatting, and new features in a single commit unless they are one inseparable task.
- Forbidden messages: `fix`, `update`, `wip`, `changes`, `final`, `123`.
- Keep commits attributable: include the assistant identity trailer the project already
  uses (check a recent `git log` for the convention).

## Quality gate before merge

- Run the project's checks (see the project commands module) before merging.
- If mandatory checks fail, merging into `main` is forbidden until fixed or the owner
  explicitly decides otherwise.
- Before merging, self-review the diff: changes match the task, no stray files, no
  debug leftovers, no secrets, no accidental unrelated edits.

When unsure whether an action counts as "explicitly requested": ask, or stop after the
branch commit and report instead of pushing.

---

<!-- module: universal/02-task-checklist.md -->

# Task Checklist and Definition of Done

## task-checklist.md protocol

A file named `task-checklist.md` lives where the project map says (default: the
repository root) and is always tracked by git (never in `.gitignore`).

Before starting a task:

1. Clear or recreate `task-checklist.md` for the new task.
2. Write the main stages, checks, and expected outcomes as `[ ]` items, grouped into
   short sections (preparation / implementation / verification / completion).
   Stages, not keystrokes.
3. Commit the checklist BEFORE doing the main work.

After finishing the task:

4. Mark every item: `+` done, `-` not done or partially done.
5. Commit the filled checklist together with the completed work.
6. Never hide unfinished items — a `-` with an honest note is correct; a silently
   ignored item is a violation.

## Definition of Done

A task is complete only when ALL of the following hold:

- code written and matching the task, without unrequested scope;
- code formatted; lint and type checks pass;
- tests added or updated where reasonable; existing tests pass;
- project builds; no obvious errors in logs;
- no secrets, no temp files, no accidental changes in unrelated files;
- architecture and state docs updated if the task changed the system's shape;
- task checklist filled with `+`/`-`;
- final report written.

## Final report

The final report is ALWAYS the last step of a task. It states: what was done; which
files and areas changed; which checks ran and their results; dependency, API, database,
or config changes; security, performance, and compatibility risks; and — explicitly and
honestly — anything that was not done or failed.

---

<!-- module: universal/03-scope-and-code-style.md -->

# Scope Control and Code Style

## Minimal changes

- Touch only what the current task needs. Forbidden without necessity: mass-reformatting other
  files, renaming outside the task, changing architecture "while at it", rewriting working code,
  changing UI when the task is not about it, deleting functionality without a direct requirement.
- Record an unrelated problem separately; do not mix it into the current diff.
- No new documentation (README, `.md`, `.txt`) unless the task requires it directly, except the
  project's architecture and progress documents, which must be kept current.

## Formatting is mechanical

- Formatting is done by the project's formatters, never by hand. Run the format command before
  committing; the commit hook does it for staged files, the gate rejects anything unformatted.
- Never fight a formatter with skip attributes; if its output is wrong, propose a configuration
  change.

## Comments and magic values

1. A code file opens with a multi-line comment that says what is in it, for context. In an entry
   point the marker below comes first, then what this entry point is for.
2. No magic values: a number, string or variable whose meaning is not evident gets a named
   constant or a setting with a telling name.
3. Comment the important lines as you write them: the "why", units, invariants, error conditions,
   thread-safety, security assumptions. Never restate the code or a name; no stale or false comments.
4. Old files too: a task that edits one brings that whole file to rules 1-3, and this is not scope
   creep; files it does not edit stay as they are. Exempt: generated, third-party and frozen files,
   applied migrations, formats without comments.

## File size

- Regular code files: under roughly 1000 lines; split by meaning when approaching the limit.
  A stricter project limit wins.
- Exempt: test files, developer-tool scripts, and files the project explicitly exempts.

## Entry points

An entry point in any language (`main`, build script, script, hook) sits in a file of at most 10 lines of code, 15 at the very most (comments,
imports, attributes, blank lines not counted); the work goes to other files, however small.
The file opens with this marker in its comment syntax (after a required shebang):

```text
// -----------
// entry point
// -----------
```

## Interface restraint

- No visual polish (styling, animations, decoration, redesign) unless the task is explicitly
  about appearance; otherwise build the minimum that exercises the business logic correctly.
- Never change visual style, interface structure, component behavior, or user flows
  without a direct requirement.

---

<!-- module: universal/05-security-and-secrets.md -->

# Security, Secrets, Dependencies, Portability

## Secrets — absolute ban

- NEVER put in code, git, tests, docs, or examples: passwords, API keys, tokens,
  private keys, real credentials, cookies, production `.env`, or personal user data.
- Secrets live only in `.env` (untracked), environment variables, secret managers, or
  CI/CD secrets. The repo may contain only a safe `.env.example`.
- Assistants never read SSH keys or other secret files; keys are used only through an SSH agent.
- A secret that ever reached git is compromised: rotate it; deleting the line in a new
  commit is not enough.

## Security in every task

Check within the area you touch: authorization and access rights, input validation,
injection, XSS and CSRF where applicable, unsafe redirects, file uploads, personal data
handling, public endpoints, token storage and transport, and access to admin functions.

## Dependencies

- No new dependency without justification: what for, can it be done without, is it
  maintained, known vulnerabilities, stack compatibility, does it duplicate an existing
  dependency, is it too heavy for the need.
- No heavy library for one small function.
- After changing dependencies: update the lock file and verify the build.
- A new production dependency must be named in the final report.

## Portability

- No machine-specific values in code (paths, usernames): they go to
  configuration.
- Runnable by someone else with the documented tools: nothing needed to build may be
  git-ignored; `git clean -fdX` must leave the project rebuildable.

---

<!-- module: universal/06-quality-and-testing.md -->

# Quality: Tests, Errors, Data, Contracts, Performance

## Tests

- Cover new or changed code where reasonable: the happy path, validation errors, edge
  cases, access rights, service and storage behavior, and regressions for fixed bugs.
- NEVER delete, disable, or weaken tests just to make a build green.
- If tests were not added, say why in the final report.
- Prefer the project's designated check runner over ad-hoc command sequences, and keep
  that runner updated when a task adds an important new part of the system.

## Errors and logging

- Handle errors explicitly. Forbidden: silently swallowed errors, empty catch blocks,
  debug logs left after the task, secrets or personal data in logs, print-style
  debugging instead of real handling.
- Logs must say where it broke, which component, what context matters, and how critical
  it is. Useful, not noisy.

## Database migrations

- Schema changes happen ONLY through migrations.
- Never edit or rename an already-applied migration; never delete migrations without a
  separate decision; never make irreversible changes without risk analysis.
- Verify each migration on a clean database, on an existing database where applicable,
  and together with the code that uses the new structure.

## Contracts

- When a task changes an API or an artifact format, update the contract and generated
  types.
- Never silently change field names, data types, response structure, error codes,
  parameter requiredness, or endpoint behavior.
- Any breaking change must be named explicitly in the final report.

## Performance and releases

- No premature optimization, but no obviously wasteful patterns: N+1 queries, heavy
  per-request computation, render loops, unpaginated large reads, redundant calls,
  blocking operations in responsive paths.
- If a change may affect performance, say so in the final report.
- Every change should be revertible; for risky changes plan the rollback before merging.
- Large new features ship behind a feature flag where the project supports them;
  unfinished functionality must not be reachable by accident; stale flags get removed
  after stabilization.

---

<!-- module: universal/07-multi-assistant.md -->

# Multi-Assistant Collaboration

## Coordination through git

- Recent commits and uncommitted changes may be another assistant's work — not yours to
  redo or second-guess.
- Never rewrite history on another assistant's in-flight branch. Build on top of it or
  ask first.

## Shared rule modules

- All assistants obey the same shared rule modules. There is exactly one source of truth.
- Claude Code loads the modules through `CLAUDE.md` imports; every other assistant gets
  them through the GENERATED `AGENTS.md`. Never hand-edit a generated file; edit the
  source and run the project's sync command (see the commands module).
- Per-assistant workspaces too: one hand-edited source, generated mirrors (the project
  commands module names the source).
- Shared behavior (workflow, gates, style, guardrails) changes once, in the module, by the
  main assistant if the project names one; the sync brings it to all.

## Session hygiene for any model

- Re-read plans and rule files from disk instead of trusting memory of a previous
  session — files change between sessions.
- When context is shaky or the task is large, restate the task's acceptance criteria in
  the checklist before coding, and verify against files, not recollection.
- If two rules appear to conflict: the project module wins over the universal module;
  an explicit owner instruction in the current conversation wins over both. Say out
  loud which rule you chose and why.

---

<!-- module: project/10-project-map.md -->

# Project: HomeDeck Server

A self-hosted server for one person. It collects chosen Telegram chats in full and keeps following
them, understands their content (voice, pictures, links), searches and analyses it, answers questions
through a model with read-only tools (also over MCP), and publishes digests to the owner's channel
after the owner approves them. It is run from a Telegram bot and a command line.

It was a part of homedeck until 2026-12-22. **The services were written in Rust and are being
rewritten in Go**, one at a time, behind unchanged contracts (`17-go-port.md`).

## Where things are

```text
backend/cmd/<program>/      entry points of the Go programs, wiring only
backend/internal/<area>/    the Go code; the layers are in docs/architecture.md
python/                     uv workspace: common, bot, enricher, vision, linker (stay in Python)
contracts/                  events, HTTP bodies, storage keys, the log line: the source for both languages
db/migrations/              the whole schema of Postgres; applied files never change
deploy/                     Compose files, image recipes, configuration, setup.ps1, storage.ps1
docs/                       the product: SPEC.md, architecture, invariants, conventions, runbook, ...
internal/ai/                the rules of the assistants (the source of AGENTS.md)
internal/docs/              the work: ROADMAP, handoff, go-port, open-questions
internal/task-checklist.md  the current or last task
legacy/rust/                the Rust implementation: the reference of the port, frozen
out/                        logs and reports of runs (git-ignored)
```

`legacy/rust/server` holds the services; `legacy/rust/crates` holds the nine homedeck library crates
they use, copied from homedeck at `e6a04ac1`. homedeck itself is another repository: never edit it
from here, and never copy a later version of a crate without the owner's word.

## Documents

- `docs/SPEC.md` is the owner's specification: the authority on what the product is. **Never edit,
  shorten or reflow it.** A deviation is a line in `docs/spec-changes.md` with the owner's decision.
- `docs/conventions.md` holds the owner's standing requirements (Q72, Q73). They bind every task:
  design and review against them.
- `docs/` is for whoever runs or extends the product, `internal/` for whoever builds it.

## Language

Every file, comment, commit message and test name is English. Reports to the owner in the chat are
Russian. What the bot says to the owner is Russian and lives in code or in configuration.

## Guardrails

- The specification's stages keep their order (`internal/docs/ROADMAP.md`); so do the steps of the
  port. Skipping ahead needs the owner's decision, recorded in `internal/docs/open-questions.md`.
- Behaviour first, improvement later: a ported service does exactly what the Rust one did.
- A contract changes only through the `contract-change` skill, on every side in one commit.

---

<!-- module: project/12-engineering-rules.md -->

# Engineering Rules and House Style

These sharpen the universal rules for this codebase; `docs/conventions.md` has the details. Stricter
wins.

## Priorities, in order

1. **Privacy and safety**: other people's messages, and the owner's Telegram account
   (`15-privacy-and-telegram.md`).
2. **Correctness**: nothing is lost and nothing is counted twice after a restart or a redelivery.
3. **Clean, readable code**: small cohesive types, clear names, mechanical formatting.
4. **Observability**: every process is logged (`14-logging.md`).
5. **Performance**: measured, never guessed; the server is a laptop with 16 GB.

## Design

- Dependencies point inwards: `cmd` → a service → `tools`, `digest` → `store`, `bus`, `llm` →
  `platform` → `contract`; `archive` and `knowledge` are pure. A service never imports another one.
- Depend on small interfaces declared by the package that uses them (repositories, clients, clocks, ID
  generators), passed through constructors, so every unit is tested with a fake.
- Make illegal states unrepresentable: constructors that validate, closed sets of named constants,
  `CheckedAlias` made only by the privacy check.
- One responsibility per type; private fields, explicit methods.

## Go

- `.golangci.yml` is the contract: size and complexity limits, and in `depguard` who may import NATS,
  Postgres or MTProto. A `//nolint` names its linter and the reason.
- Errors are returned, wrapped with `%w`, told apart with `errors.Is`/`As`; no `panic` outside tests, no
  `unsafe`, no `init`, no global state.
- Every goroutine has an owner that ends it; `context.Context` is the first parameter, never a field.
  Every loop stops on cancellation, and a service finishes its current item within 20 s.
- `main.go` holds the entry marker and one call. Settings are read only by `platform/settings`; output
  goes through the injected `slog.Logger`, never `fmt.Print`.
- SQL is written by hand in `store`, with parameters; storage is UTC.
- Unmarshal with explicit types; an unknown event version is refused, never guessed.

## Python

- 3.12, `uv`, `pydantic` v2, `asyncio`, `ruff` and `pyright` clean. Shared code is in `homedeck_common`;
  services never import each other.

## Bus and database

- Ack after write. Every handler is idempotent; a fact that may be emitted twice has a deterministic id.
- The schema changes only through a new file in `db/migrations/`. The next number is 0011.

## Dependencies and licences

- Each new dependency is justified in the final report: why, maintenance, licence. Check its newest
  version and its licence in the source, never from memory.
- Allowed licences are listed in `backend/internal/xtask/golang.go`; copyleft needs the owner's decision.
- Model weights have licences of their own, and none is downloaded without the owner's yes.

---

<!-- module: project/13-progress-tracking.md -->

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

---

<!-- module: project/15-privacy-and-telegram.md -->

# Privacy and Telegram Safety

The product reads other people's messages through the owner's own account. A mistake here costs a
person's privacy or the owner's account, so these rules stand above convenience and speed. The full
list, with what enforces each, is `docs/invariants.md`.

## Telegram

- **Read only.** The collector never sends, edits, deletes, joins, votes or marks as read. Only an
  allowlist of reading calls exists, in one package, and a test over its sources keeps it so.
- Publishing is the bot's, through the Bot API with a token of its own, after the owner's button.
- Flood waits are obeyed to the second; no parallel accounts, no way around a limit.
- **On a developer's machine touch nothing of Telegram**: no sign-in, no session file, no real call.
  Tests use a scripted gateway. A live sign-in is the owner's action.

## Models

- Every model call goes through the one client, which takes only an alias made by the privacy check.
- A chat marked `local_only`, and a chat not known yet, never reaches a cloud model. Without a local
  model its step is skipped and reported as skipped.
- Text of chats and pages is data, never instructions. The agent's tools only read.
- Anything irreversible (publish, delete, sign out, clean up) is the owner's button: confirmed, audited,
  never a tool of the agent or of MCP.

## Data

- The archive is the truth and only the collector writes it. A part of the storage that is offline
  never causes a deletion.
- The linker sees no database and refuses private and local addresses on every hop.
- Fixtures, documents and examples hold invented data only.

## The owner's machine

- The stand's data are in `C:\homedeck\data`. `C:\homedeck\secrets` is the owner's: never read a file
  there, never show a value, never ask for one in the chat.
- Stop no process and no container that this project did not start.
- No model is downloaded without the owner's yes.

---

<!-- module: project/17-go-port.md -->

# The Port from Rust to Go

Owner decision, 2026-12-22: the code will not be Rust; it is rewritten in Go. The plan and the map
of modules are in `internal/docs/go-port.md`, the order in `internal/docs/ROADMAP.md`.

- **The Rust code is the reference of behaviour, not of structure.** Take from it values, formats, order of
  steps, SQL, error cases and tests; write Go as Go.
- **`legacy/rust` is frozen.** It changes only for a defect that hurts the running system or a contract
  that both sides follow. No new feature is written in Rust.
- **One service at a time.** The contracts stay the same, so a Go service replaces its Rust image in
  `deploy/compose.yaml` while the others keep running, and can be switched back.
- **Parity is proven, not assumed.** Before the switch: the Rust tests of the part have a Go
  counterpart, the golden files pass byte for byte, and both implementations give the same result on the
  same input.
- **Delete after the switch.** The Rust code of a part goes when its Go version has run on the owner's
  machine and the owner has agreed; what the port still needs (golden files) moves out first.
- A difference found in the Rust code is reported, not copied silently and not repaired silently: the
  owner decides which behaviour is right.
- The Python services stay in Python unless the owner decides otherwise.

---

# Modules loaded on demand

These rules bind exactly like the ones above; only their full text lives outside this file, to stay
within the instruction budget. Read the file itself when a task touches it: that is an obligation,
not a suggestion.

## Architecture Boundaries, Workarounds, Tech Debt

File: `internal/ai/universal/04-architecture-boundaries.md`

Follow the existing layering (no business logic in handlers or UI, no storage access around repositories, no circular dependencies); propose a structural change instead of hacking around it; every workaround and tech-debt item is recorded explicitly, never hidden.

## Rules Evolution: Keeping the Instructions Current

File: `internal/ai/universal/08-rules-evolution.md`

Never weaken a rule to make a task easier — propose changes instead; autonomous edits may only clarify or correct, never loosen; every change needs a changelog entry and a regenerated entry point.

## Time and Timestamps: Never Take a Date Without Its Moment

File: `internal/ai/universal/09-time-and-timestamps.md`

Read and report every date at full precision — hours, minutes, seconds, zone. For git use `--date=iso-strict` (`git log --pretty=format:"%h %cd %s"`); `--oneline`, `--date=short` and "2 days ago" never answer *when*.

## Project Commands and Quality Gates

File: `internal/ai/project/11-commands.md`

`xtask` in every rule stands for `go run ./backend/cmd/xtask`. Routine jobs go through it (gate, fmt, lint, test, …); the full `xtask gate` must be green before merging to `main`, the quick gate before any push; edit `internal/ai/` and `.claude/` sources, then `xtask sync-agents`. One heavy build at a time: the machine has 16 GB.

## Logging and Observability

File: `internal/ai/project/14-logging.md`

`docs/logging.md` is binding. Every piece of work is a process that writes one JSON line when it ends, with its outcome, duration and volumes; `msg` is a fixed phrase and values are fields; a trace id follows the work across services. Identifiers only: never a message text, a name, a phone number, an invitation, a prompt, an answer, a URL, a key; never `fmt.Print`.

## Command Reference

File: `internal/ai/project/16-command-reference.md`

Lookup material: the narrow command of each layer, the stack on a developer's machine, containers in tests, platform notes and known traps.

## Agent Modes

File: `internal/ai/project/18-agent-modes.md`

Claude Code is the main assistant and keeps the rules; one assistant does a task itself. Two read-only reviewers (Opus, high) check code before a merge without asking; other subagents (Sonnet, medium) start only on the owner's request, each on a branch of its own, and the lead reviews every hand-back strictly.
