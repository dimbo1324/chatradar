# Claude Code Project Configuration

The rules live in the shared modules under `internal/ai/`; `CLAUDE.md` imports them. Codex, Gemini and
other tools read the same modules through the generated `AGENTS.md`.

- `settings.json`: allows routine reading and checking; asks before foreign code, downloads and the
  removal of data; denies destructive git operations, skipping the hooks, publishing by force and
  reading secrets.
- `agents/`: the subagents. **The source**: `go run ./backend/cmd/xtask sync-agents` generates
  `.codex/agents/*.toml` from them.
- `skills/`: reusable workflows. **The source** of `.codex/skills/`.

The main thread does the task itself. The two reviewers check it without asking; the other agents are
started only when the owner asks for subagents (`internal/ai/project/18-agent-modes.md`).

| Agent                 | Use for                                                          |
| --------------------- | ---------------------------------------------------------------- |
| `hd-stage-planner`    | scope a step of the roadmap before coding                        |
| `hd-backend-go`       | the Go services and shared packages                              |
| `hd-telegram-archive` | the collector, the Telegram gateway, the archive format          |
| `hd-python-workers`   | bot, enricher, vision, linker                                    |
| `hd-platform-devops`  | Compose, images, NATS, Postgres, LiteLLM, CI, the host's scripts |
| `hd-parity-checker`   | what the Rust reference does, and whether the Go port does it    |
| `hd-quality-reviewer` | review of a diff (read-only)                                     |
| `hd-security`         | review of privacy, Telegram safety, secrets, access (read-only)  |
| `hd-ci-triage`        | a red gate step or CI job                                        |
| `hd-repo-maintainer`  | rules sync, state documents, dependency updates                  |

Skills: `stage-episode`, `port-service`, `legacy-lookup`, `contract-change`, `code-review`, `ci-fix`,
`rules-evolution`, `project-maintenance`.

Personal overrides go to `settings.local.json` (git-ignored).
