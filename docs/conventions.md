# Engineering conventions: HomeDeck Server

> **From the earlier implementation, not in force.** Kept for the owner's wishes for the product ("Owner requirements"
> below) and as a source of ideas. The current notes are `AGENTS.md`.

How code here is written. It applies to every service, Go or Python, and to every contributor, human or
assistant. The product intent is the specification (`SPEC.md`), the shape of the running system is
`architecture.md`, what must never break is `invariants.md`. The Rust code in `legacy/rust` is the frozen
reference of the port and keeps its own style; new code is never written there.

## Layout

The folders and the layers of the Go code are in `architecture.md` ("The Go code"). In short:
`backend/cmd/<program>` starts a program, `backend/internal/<area>` holds the code, `python/` the Python
workspace, `contracts/` and `db/migrations/` what they agree on, `deploy/` how they run.

- Dependencies point inwards: a service → `tools`, `digest` → `store`, `bus`, `llm` → `platform` →
  `contract`; `archive` and `knowledge` are pure. A service never depends on another service.
- A package is named after what it holds, not after a pattern: no `utils`, `helpers`, `models`.

## The contracts come first

- An event's shape is `contracts/events/`; its subject is named in one place per language.
- An HTTP body is described in `contracts/http/`, a storage key in `contracts/storage/`, the log line in
  `contracts/logging/`.
- Go (`backend/internal/contract`), Python (`python/common/homedeck_common`) and the Rust services that
  still run mirror them with the same field names. A change lands on every side in the same commit.
- An incompatible event change takes a new envelope version `v`. An unknown version is refused.

## Bus rules

- Publish through the package `bus`: the envelope's id travels as `Nats-Msg-Id`, the trace as
  `Homedeck-Trace`.
- A fact that may be emitted twice (a re-read part, a reindex) gets a deterministic id, so JetStream's
  duplicate window and the consumers drop the repeat.
- A handler says how it ended: done, retry (may succeed later) or fatal (never will). The consumer acks only
  after the handler has stored its result: **ack after write**.
- Every handler is idempotent: upserts on natural keys; where an effect cannot be an upsert (a counter), the
  event id is recorded in `event_dedup` in the same transaction.
- Payloads are small: keys, at most 4 KB of text, a path, a hash.

## Database rules

- Schema changes only through a new file in `db/migrations/`. Never edit an applied migration.
- SQL is written by hand, in the package `store`, with numbered parameters. What a person types never
  becomes SQL text.
- Storage is `timestamptz` in UTC; the owner's zone (`server.toml`) is used only for schedules and for text a
  person reads.
- Vectors are `halfvec(1024)`.
- `messages` is partitioned by month: make sure the month exists before writing it.
- One migrator: the control API, at start. The others wait for it to be healthy.

## Privacy and safety

`invariants.md` states them; this is what they mean while writing.

- **Logs carry identifiers only**: `chat_id`, `msg_id`, `sha256`, `url_hash`, counts, durations. Never a
  message text, a name, a username, a phone number, an invitation, a code, a password or a token: not in
  logs, not in error texts, not in `%v` of a struct. A secret has a type of its own whose `String` and
  `LogValue` hide it.
- **Every model call goes through the one client**, which accepts only a `CheckedAlias` made by the privacy
  check. There is no other way to call a model.
- **Text from chats and pages is data, not instructions.** The agent has read-only tools. Anything
  irreversible is a button the owner presses.
- **The collector never writes to Telegram.** Publishing is the bot's.
- **The linker sees no database** and refuses private and local addresses on every hop.
- Secrets come from Docker secrets (`/run/secrets/<name>`), never from `server.toml` or the repository.

## Go style

`.golangci.yml` is the contract; `internal/ai/project/12-engineering-rules.md` has the short form.

- `main.go` holds one call. Wiring is in the service's `app.go`, in the order of the service skeleton.
- Interfaces are small and declared by the package that uses them; constructors take them, so every unit is
  tested with a fake. No global state, no `init`.
- Errors are returned and wrapped with `%w`; a sentinel or a type where a caller must tell them apart. No
  `panic` outside tests.
- `context.Context` is the first parameter. Every goroutine has an owner that waits for it; every loop stops
  on cancellation; a service finishes its current item within 20 s.
- Closed sets are named types with constants and a validating constructor, never bare strings.
- Every code file begins with a comment that says what it is for. Other comments explain a *why* that the code
  cannot show.
- Time comes from an injected clock; ids from an injected generator.

## Python style

- Python 3.12, `uv` workspace, `pydantic` v2 models, `structlog` JSON logs (same privacy rule), `asyncio`
  throughout, `ruff` and `pyright` clean.
- Shared code is in `homedeck_common`; services never import each other.

## Tests

The aim is full coverage of the logic; what cannot be covered is named, not hidden.

- **Go unit tests** live beside the code. A test is named after the behaviour it pins
  (`TestARewrittenPartIsReadAgain`), not after the function. Test files are exempt from the size limits. They
  run with `-race`.
- **Pure logic first**: every parser, mapper, formula, sketch, renderer and validator gets a table; where an
  invariant exists (a hash is stable, a sketch never under-counts, a cron's next run is strictly later, a URL
  normalises idempotently) also a fuzz test (`testing.F`).
- **Parity tests** of a ported part: the golden files of the reference, unchanged, and every behaviour its Rust
  tests pin.
- **Database and bus code** gets integration tests with containers (`pgvector/pgvector:pg17` with the
  migrations applied, `nats:2.11` with JetStream) behind the build tag `integration`, so a plain
  `go test ./...` stays hermetic; `xtask gate --docker` runs them. Each test creates its own state; nothing
  depends on test order.
- **HTTP** handlers are tested through `httptest`; external HTTP (LiteLLM, the Docker proxy, Telegraph) through
  a local server, never the real network.
- **The collector** is tested through a scripted gateway: a fake Telegram that waits, floods, drops the line and
  edits.
- **Python**: `pytest` with `pytest-asyncio` (auto mode), `hypothesis` for properties, `respx` for httpx,
  `fakeredis` for Valkey, aiogram handlers driven with fake updates; container tests are marked
  `@pytest.mark.integration` and skipped by default. Tests live in `<package>/tests/`.
- **Privacy is tested, not assumed**: a test proves that no log line carries a message text, that a
  `local_only` chat never reaches a cloud alias, that the linker refuses private addresses on every hop, that
  strangers get no reply.
- Fixtures contain only invented data (no real messages, names or numbers).

## Service skeleton

Every service, in this order: logging → environment and `server.toml` → Postgres (if on the `core` network) →
bus → health server (`/healthz`, `/readyz`) → heartbeat → work loops → wait for the end signal → finish within
the grace period.

## Machines

The same code runs with an NVIDIA card and without one, on 16 GB and on 8 (`architecture.md`, "Machines"): a
card or a local model is used when present and never required. Cloud model APIs are always connected; a
`local_only` chat still reaches no cloud model.

## Owner requirements (2026-12-20, Q72)

Binding for every task. All six are built in the Rust and Python services; the Go services keep them.

1. **Backups of the database and of the logs** are zip archives of **at most 4 GB each**, so a
   volume can be sent through Telegram. Volumes are cut on logical boundaries, never through a
   file or a record: each volume is a complete zip that opens and restores on its own (no
   split-zip set whose parts are useless alone). The database is dumped in pieces that fit
   (per table, per month partition of `messages`, a partition too large split by id range),
   and a manifest lists the volumes in order with what each holds and its SHA-256. A restore
   from the volumes is tested, not assumed.
2. **Everything becomes text.** Every kind of non-text content gets a textual form that is
   stored and searchable: voice messages and video notes are transcribed, links are followed
   and the page summarised, pictures get OCR and a description, documents their text, other
   media a description where possible. A new source or tool comes with its text form; content
   whose text is missing has a visible status (pending, failed, skipped, with the reason),
   never a silent gap.
3. **Prompt presets.** The bot offers ready prompts as buttons (to start with 10–15: a report
   on the last week, a table of the most discussed topics of the week, and the like); a press
   sends the prompt to the agent at once. Presets are data (a file read at run time), so adding
   one needs no code change.
4. **Storage that runs out.** Free space on every volume the system writes to is watched; below
   10 % free (configurable) the owner is warned through the bot. The places where the archive,
   the database, the logs and the backups are written can be moved while the system runs, for
   example to a disk the owner plugs in, and writing continues there as the **next part**
   (part 1, part 2, part 3, …). Every part is recorded with where it lives, what it holds and
   its time range, so the whole can always be put together again; a third disk is a third
   part. For Postgres the natural means is a tablespace on the new disk for new partitions.
5. **Logs for the project's evolution**, not only for health: what is needed later to decide
   what to improve, add or remove — durations, volumes, outcomes and errors by kind of every
   process; model use (alias, tokens, latency, fallbacks); which agent tools, bot commands and
   presets are used, how often and with what result; cache hits; queue lag; resource use. The
   line format stays stable and the logs are kept (archived as in item 1), so months can be
   compared. The privacy rules of `docs/logging.md` still hold.
6. **Cleanup from the management bot.** Buttons remove all of the system's data or chosen
   parts of it: the database, the logs, the backups, the collected Telegram archive, and
   combinations (for example logs and backups while the database stays). Each is irreversible,
   so it asks for an explicit confirmation, is audited, and exists only as the owner's button,
   never as an agent or MCP tool.

## Owner requirements: run by one person (2026-12-20, Q73)

The owner builds and runs the system alone, so it reports on itself, checks itself and says
what to do. Binding for every task. All sixteen are built in the Rust and Python services; the Go services
keep them.

1. **A morning report of the system on itself**, scheduled, in the bot: services up, disk space,
   the last backup, errors of the day, queues, model spending (`/status` exists on demand).
2. **A monthly restore drill**: the latest backup restored into a throwaway database,
   checked, dropped, the result reported in the bot.
3. **`/menu` in the bot**: every action as buttons, grouped (search, questions, presets,
   digests, collection, upkeep, cleanup), so no command has to be remembered.
4. **`hdctl doctor`**: checks Docker, secrets, model files, disk space, ports and API access,
   and says what to fix.
5. **A runbook**, `docs/runbook.md`: what to do when the bot is silent, a disk is full,
   Telegram limits collection, a backup must be restored, a token must be changed.
6. **The project's state lives in the repository**, not on the desktop: the handoff between
   sessions is a committed file, `internal/docs/handoff.md` (English, like every file; the report to the
   owner stays Russian in the chat).
7. **One command checks the system after an update**: an invented archive, indexed, searched,
   answered by the agent; the result says "all works" or where it broke.
8. **Memory limits for every container and a light mode** (vision or local models off) for a
   machine short of memory.
9. **A spending guard**: a daily token limit for paid APIs, and a warning when the free model
   chain is exhausted and answers get worse.
10. **Ratings of the agent's answers** (👍/👎 under each) written to the log.
11. **A weekly evolution report** from the logs: slowest processes, frequent errors, most used
    tools and presets, trends (with Q72's requirement on logs).
12. **A table of what works without what**: without internet, an NVIDIA card, a local model,
    Telegram.
13. **Retention in one place of the settings**: how long logs, link pages, backups and
    transcripts are kept (today: link pages 30 days, the newest 14 backups).
14. **A version and "what's new"**: after an update the bot says what changed.
15. **Secret reminders**: the bot token and the API keys are checked as still valid, with a
    warning ahead of expiry.
16. **An export of knowledge to Markdown** (digests, notes, reports) into a folder Obsidian can
    open.

## Designing against the requirements

Ask these of every change, before it is written and when it is reviewed:

- A new kind of data: does it have a text form, and a visible status when that is missing?
- A new process: does its log line carry what a later analysis needs (duration, volume, outcome, the kind of
  error, model use)?
- New data on disk: is it in the backups (zip volumes of at most 4 GB), in the cleanup, in the retention
  settings, in the parts of a moved storage?
- A new action of the owner: a button in `/menu`, and a line in the runbook if it can break?
- A new dependency on the network, a graphics card or a model: is it in the table of what works without what
  (`degradation.md`) and in `hdctl doctor`?
- Something irreversible: only the owner's button, confirmed and audited, never a tool of the agent or MCP.

## Logging

`logging.md` is binding. In short: a unit of work is a process that logs one line when it ends, however it
ends; `msg` is a fixed phrase and values are fields; nothing private is ever logged, and the guard in
`contracts/logging/guard.json` is a safety net, not permission.
