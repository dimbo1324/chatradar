## What and why

<!-- One paragraph: the change and the reason for it. -->

## Checks

- [ ] `go run ./backend/cmd/xtask gate` is green
- [ ] Tests added or updated for new behaviour and fixed bugs
- [ ] A ported part passes the parity checks of `internal/docs/go-port.md`
- [ ] Every new process is logged; no message text, name, phone number or secret in a log
- [ ] Contracts (events, HTTP, storage keys, database, archive) unchanged, or the change is versioned and named below
- [ ] The owner's requirements (`docs/conventions.md`) hold for everything new
- [ ] `docs/architecture.md`, `internal/docs/ROADMAP.md`, `internal/docs/handoff.md`, `CHANGELOG.md` updated if affected

## Risks and follow-ups

<!-- Security, performance, compatibility; anything not done. -->
