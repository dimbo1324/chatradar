# HomeDeck Server: instructions for GitHub Copilot

Follow `AGENTS.md` in the repository root: the complete, generated rule set shared by every AI assistant
here (sources in `internal/ai/`). The essentials:

- Privacy first: never log a message text, a name, a phone number, an invitation, a prompt or a key;
  every model call goes through the one client and its privacy check; Telegram is read only.
- New services are written in Go; `legacy/rust` is the frozen reference; the workers in `python/` stay.
- Contracts (`contracts/`, `db/migrations/`, the archive format) change on every side in one commit.
- `docs/SPEC.md` is never edited.
- Formatting is mechanical: `go run ./backend/cmd/xtask fmt`; the gate is
  `go run ./backend/cmd/xtask gate`.
- English in code, documents and commits.

Claude Code is the main assistant of this repository: do not change the rules or the assistants'
configuration, and leave the merge into `main` to it or the owner.
