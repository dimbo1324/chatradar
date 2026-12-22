# chatradar: notes for AI agents

A pet project of one person, written from scratch in Go and Python. These are notes, not rules:
**the owner's prompt decides**. Where it differs from this file or from anything in `docs/`, follow the prompt.

## What it is

A personal server that collects chosen Telegram chats, turns everything in them into text, searches it, answers
questions about it and prepares digests. It is run from a Telegram bot.

There was an earlier implementation. Its documents stayed as a description of the idea, a place to look things up and
not a plan to obey. Its code is in git history, up to commit `e045a8d` (`git show e045a8d:<path>`).

## Where things are

| Path                      | What                                                                        |
| ------------------------- | --------------------------------------------------------------------------- |
| `backend/cmd/<program>/`  | Go programs                                                                 |
| `backend/internal/<area>` | Go packages                                                                 |
| `python/`                 | The Python project (uv): code in `src/chatradar/`, tests in `tests/`        |
| `docs/SPEC.md`            | The idea of the product in full; `docs/services/` describes the old parts   |
| `contracts/services.md`   | **How the services talk**: events, HTTP API, environment. Change it before the code |
| `backend/internal/store/migrations/` | The schema of Postgres |
| `deploy/`                 | Docker Compose and the images                                               |
| `contracts/http/`         | The HTTP API of the earlier implementation                                  |
| `internal/`               | Roadmap and decisions of the earlier attempt. **Not in force**, no need to read them |

The first version of every service is written but has not been run yet: expect mistakes. This layout is a start: change
it when something else fits better.

## Commands

```text
just setup    install the dependencies
just fmt      format
just check    linters and tests
just go <program>    just py <module>
```

## How to work

- Do what the prompt asks, in the simplest way that works. No checklists, state files or extra documents unless asked.
- When a detail is missing, pick a sensible default and say which. Ask when the choice would be hard to undo.
- After changing code, run `just check`. Add a test where it helps.
- Commit and push when asked.
- Talk to the owner in Russian. Code, comments and commit messages are in English.

## Worth some care

- Keys, tokens and Telegram session files stay out of git: `.env` and `*.session` are ignored.
- The Telegram account is the owner's real one and the chats hold other people's messages. Send nothing to Telegram and
  put no message texts into logs or test data unless the prompt asks for it.
