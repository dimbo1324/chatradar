# Project Commands and Quality Gates

<!-- tier: extended -->

> **Essence.** `xtask` in every rule stands for `go run ./backend/cmd/xtask`. Routine jobs go through it (gate, fmt, lint, test, …); the full `xtask gate` must be green before merging to `main`, the quick gate before any push; edit `internal/ai/` and `.claude/` sources, then `xtask sync-agents`. One heavy build at a time: the machine has 16 GB.

All commands run from the repository root (Windows: PowerShell or Git Bash).

## The xtask runner: the one door

```text
xtask gate            the full quality gate, mandatory before merging to main
xtask gate --quick    what the pre-push hook runs: rules in sync, formatting, linters, Compose files
xtask gate --docker   the full gate and the tests that start containers
xtask fmt             format Go, Python, Markdown, TOML, YAML, JSON, Dockerfiles
xtask fmt --check     verify the formatting without writing
xtask lint            golangci-lint, ruff, pyright
xtask test            the Go tests (gotestsum, -race) and the Python tests (--docker: all of them)
xtask deny            govulncheck and go-licenses: known vulnerabilities, licences
xtask python          only the checks of the Python services (--quick: no tests; --docker)
xtask legacy          fmt, clippy, tests and cargo deny of the Rust reference (--quick, --docker)
xtask sync-agents     regenerate AGENTS.md and .codex/ from internal/ai/ and .claude/ (--check)
xtask install-hooks   git hooks: format on commit, message check, quick gate on push
xtask commit-msg      check one commit message (the hook calls it)
xtask doctor          read-only diagnostics of the tools on this machine
```

Prefer these over hand-assembled command sequences. Every run leaves a transcript in
`out/logs/xtask/`, the gate leaves `out/reports/gate-latest.json`.

## Gate policy

- The full gate must be green before a merge into `main`; the quick gate is the minimum for any push.
  Changes of documents and configuration run it too.
- `SKIP` is not `PASS`: the gate names what it skipped and why. A missing `uv`, `dprint`, `docker` or
  `cargo` is a skip on a developer's machine and an error in the CI.
- The step `legacy rust` runs only when something the Rust code reads has changed since `main`: its own
  folder, `contracts/`, `db/migrations/`, `deploy/`, `CHANGELOG.md`. In the CI it is a job of its own.
- A task that changes how the project is built, checked or run changes `xtask`, this module and
  `16-command-reference.md` in the same commit.
- CI (`.github/workflows/ci.yml`) runs the same commands. A red run is read through the uploaded
  `out/` artifact before guessing.

## Sources and mirrors

- `internal/ai/{universal,project}/*.md` → `AGENTS.md`.
- `.claude/agents/*.md` → `.codex/agents/*.toml`; `.claude/skills/<name>/SKILL.md` →
  `.codex/skills/<name>/SKILL.md`.
- Edit only the sources, run `xtask sync-agents`, commit both sides. The gate fails on drift.
