# Decisions and Open Questions

What the owner decided, and what waits for them. A decision made in the chat is recorded here in the same task;
one that changes the specification also gets a row in `docs/spec-changes.md`. Newest decisions first.

Numbers Q70 to Q73 come from homedeck, where the server was planned; other Q, I and D numbers in their text are
homedeck's own. New ones here start at Q74.

## Waiting for the owner

- **Q74: the order of the port.** `ROADMAP.md` proposes: foundation, archive, indexer, analytics, transcriber, agent,
  control API, command line, collector last. The assistant's proposal, the owner's to change.
- **Q75: the Telegram session.** The Go collector cannot read the Rust one's session: a new sign-in, or a one-time
  import of the key? Needed before step G9.
- **Q76: the Python services.** The owner said "not Rust but Go"; the Python services were taken to stay. Should `bot`
  and `linker`, which need no Python library that Go lacks, move to Go later?
- **Q77: finish in Rust first, or port first?** The Rust system still lacks its live test (Telegram, keys, models). A test
  before the port gives a proven reference to compare with; without it, both are unproven together.
- **Q78: the rules taken from the sample repository**: one assistant alone by default (homedeck used a team of
  subagents), the two reviewers started without asking. See `internal/ai/CHANGELOG.md`.
- **The archive fields** `views`, `forwards`, `reactions`, `urls` (stage 4 of the specification, for the hot score) change
  a format promised byte for byte.
- **Signing in to Telegram through the bot**: keep it, or off by default?
- **The specification's §13**: the digest channel or channels; manual or automatic publication at the start; which chats
  are `local_only`; which free APIs are acceptable given their data policies; the time zone (America/Montevideo
  assumed); the names of the project and of the bot; Windows Pro or Home.
- **The lead's own readings under Q70 and Q71**, below: to confirm or to reverse.

## Decisions

### 2026-12-22, evening: the code is deleted, the documents stay

Owner instruction, given in the chat: delete all code, commit and push; only the documents with the business logic stay.
The code is in git history up to `e045a8d`. This stops the port (Q74 to Q77) until the owner says how the product goes on.

### 2026-12-22: a repository of its own, and Go

Owner instructions, given in the chat:

- **The server leaves homedeck** and is developed in its own repository. The owner creates the repository; the folder was
  prepared with its settings, documents and assistants' rules, after the pattern of `celeste-pos-dev`, above all its
  branch `main_2`.
- **The code will not be Rust: it is rewritten in Go.**
- The specification is not to be lost. It moved unchanged (`docs/SPEC.md`).

Taken by the assistant under that instruction, the owner's to reverse:

- The Rust code moved along into `legacy/rust`, frozen: it is the reference of the port and what the images are built from
  until a Go service replaces it. Nine library crates of homedeck came with it as copies of commit `e6a04ac1`.
- The port goes service by service behind unchanged contracts, not in one step.
- The history of the server before this day stays in homedeck's repository.

### Q70, 2026-12-20: a new track, its layout, and its rule deviations

Owner instructions of 2026-12-20, given in the chat. The layout and the paths are those of homedeck at that time;
the decision of 2026-12-22 replaced the layout.

- **The track.** The owner's specification "HomeDeck Server" (collection, analysis and
  publication from Telegram on a dedicated server) becomes a track of its own outside S0–S14
  and T0–T7: `ROADMAP.md` §17, stages SV0–SV6 (the spec's stages 0–6, in binding order). The
  specification moves into the repository in English as `server/docs/SPEC.md`; the Russian
  original stays out of git.
- **Layout.** `server/` at the repository root is a **separate Cargo workspace** (the root
  manifest excludes it) that reuses homedeck's library crates by path, with the Python
  services in a uv workspace under `server/python/`. Chosen over the spec's `apps/server`
  inside the root workspace, whose network-isolation gate forbids network runtimes there.
- **Code first, build later.** Business logic and basic documentation are written without
  compiling, running or building images (the machine is short of memory; the owner builds and
  fixes later). Tests follow the business logic, aiming at full coverage, also without running.
  Intermediate commits are pushed to the task branch; merging into `main` still waits for a
  green gate.
- **Team.** Implementation by Sonnet 5.5 subagents, every hand-back reviewed strictly by the
  lead; the lead works autonomously, without questions.

Deviations from homedeck's rules for the server, as the spec proposes in its §2.1, taken by the
lead under the instruction to proceed without asking; each is the owner's to reverse:

- **I11 is kept for the collector.** Publishing is a separate bot with its own Bot API token.
- **I1:** cloud models are allowed; a chat marked `local_only` is read only by the local model.
  The rule is a type, not a convention: `server_common::privacy::CheckedAlias` can only be made
  by the check, and the model client takes nothing else. A chat added by invitation link is
  `local_only` by default, and a chat the database does not know yet counts as `local_only`.
- **D8:** `api_hash` comes from a Docker secret; a container has no OS credential store.
- **I12:** the MCP tool `draft_digest` requests a draft; only the owner's button publishes.
- **D11** (no automatic model calls, no schedules) does not apply to the server: scheduled
  digests and enrichment levels 4–5 call models without a button, within the spec's §6.3.
- **Plain HTTP to LiteLLM** inside the Docker network goes through the server's own client
  (`server_common::llm`); `homedeck-ai-api`'s loopback-only rule is not widened.
- `tokio-cron-scheduler` (named by the spec) is replaced by the control API's own scheduler
  over `jiff` and the `schedules` table; `xxhash-rust` (BSL-1.0) by `twox-hash` (MIT).

Still the owner's (spec §13): the digest channel or channels; manual or auto publication at the
start; which chats are `local_only`; which free APIs are acceptable given their data policies;
the time zone (America/Montevideo assumed); the names of the project and the bot; Windows Pro or
Home.

### Q71, 2026-12-20: building allowed, machines, logging

Owner instructions of 2026-12-20, given in the chat after the code base was written:

- **Building and running are allowed**: compiling, container images, debugging, experiments.
  This ends Q70's "code first, build later".
- **Machines.** The likely server is an ASUS TUF Gaming F16 FX607VJ (Core 5 210H, 8 cores and
  12 threads, 16 GB in two modules, up to 64 GB; RTX 3050 with 6 GB; one 512 GB NVMe; Wi-Fi;
  Windows 11 Home), not the machine of the specification's §3.1. The system must also run on a
  PC without an NVIDIA card, so the workers adapt to the machine they are on.
- **Cloud model APIs are connected in every case**, so a local model becomes optional.
- **Logging** of every process is a standing goal, introduced step by step, in a form that can
  later be made wider (more processes) and deeper (more detail).

Taken by the lead, the owner's to reverse:

- **A `local_only` chat is still never sent to a cloud model.** On a machine without a local
  model the steps that need one are skipped for such a chat and reported as skipped; "the API is
  always connected" is not read as consent to send private chats to it.

The machine's own state, for stage SV0: WSL is not installed, and 35 GB on `C:` and 13 GB on
`D:` are free on a single disk, while the specification's §3.2 expects 25–40 GB for images alone.

### Q72, 2026-12-20: backups, text, presets, storage, logs, cleanup

Owner requirements given in the chat on 2026-12-20, recorded as binding rules in
`docs/conventions.md` ("Owner requirements"):

1. Backups of the database and of the logs as zip volumes of at most 4 GB (to send through
   Telegram), cut on logical boundaries, each volume complete on its own.
2. All information kept as text: voice and video notes transcribed, links summarised, other
   non-text content described.
3. 10–15 prompt presets to start, as buttons in the bot, added later without code changes.
4. Free disk space watched, the owner warned below 10 % free; storage paths movable to another
   disk while running, continuing as numbered parts with a record of where each part lives.
5. Logs detailed enough to analyse the project's evolution later, not only its health.
6. Cleanup buttons in the management bot: everything, or chosen parts (database, logs,
   backups, the Telegram archive) in combinations.

What exists on that date: a nightly `pg_dump -Fc` into one file, the newest fourteen kept
(`control-api/src/backup.rs`); the transcriber, linker, vision and enricher services; disk
alerts in the collector and the control API's monitor; the process logging of
`docs/logging.md`. Not built: zip volumes, presets, movable storage with parts, cleanup buttons.

### 2026-12-21: the data folder

The data folder is `C:\homedeck\data` and the secrets are in `C:\homedeck\secrets`; these are now the
defaults of `setup.ps1` and `compose.yaml` (told to the console session, about 18:20 -03:00). It
replaces the specification's `D:\homedeck-data`. A second disk comes in as a storage part (Q72, item 4).

### Q73, 2026-12-20: run by one person

The owner, who builds and runs the system alone, accepted all sixteen of the lead's proposals
in the chat on 2026-12-20; they are binding rules in `docs/conventions.md` ("Owner
requirements: run by one person"): a morning self-report, a monthly restore drill, `/menu`,
`hdctl doctor`, a runbook, the session handoff committed in `docs/__arch__/` (English), a
one-command check after an update, container memory limits and a light mode, a spending guard,
ratings of the agent's answers, a weekly evolution report from the logs, a table of what works
without what, retention settings in one place, a version with "what's new", secret reminders,
and an export of knowledge to Markdown. Item 6 changes how sessions hand over: from the next
handoff on, the state file is in the repository, not on the desktop.

## Closed questions

None yet.
