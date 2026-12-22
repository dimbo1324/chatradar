# State and Handoff

The state of the project between sessions (owner's requirement Q73, item 6). Every session reads it first and leaves it
true at its end; history is in git, so nothing here is a log. The plan is `ROADMAP.md`, the decisions are
`open-questions.md`, the current task is `../task-checklist.md`. `xtask` is short for `go run ./backend/cmd/xtask`.

> **You are another assistant continuing this work? Start here.** In this order: read this file to the end;
> `docs/conventions.md` (above all the owner's requirements Q72 and Q73); `go-port.md`; `../task-checklist.md`; then
> `git log -15 --date=iso-strict --format="%h %cd %s"`. Commit small, never push to `main` without the owner's word, and leave
> this file true when you stop.

**State as of 2026-12-22, evening: documents only.** The owner had all code deleted; the documents with the business logic
stay. The last commit that holds the code is `e045a8d` (`git show e045a8d:<path>`, or `git checkout e045a8d` to look around).

- Gone: `backend/`, `python/` (but for the descriptions of the services), `db/`, `deploy/`, the JSON contracts, the git hooks,
  the CI workflows, Dependabot, the settings of the linters. With them `xtask`: no gate can be run.
- **Still there: `legacy/rust`.** The deny list of `.claude/settings.json` protects that folder, so its removal waits for the
  owner's word.
- The rules in `internal/ai/`, `.claude/` and `.codex/` still speak of `xtask`, Go, Python and the port. They were not changed:
  removing or loosening a rule is the owner's decision, and `AGENTS.md` cannot be regenerated without `xtask`.
- What comes next is the owner's to say. Everything below was written while the code was here and is kept as knowledge.

## What was checked on 2026-12-22, and what was not

Passed, on the owner's Windows machine:

- every one of the 938 files `server/` held in homedeck was compared with its copy: none is missing, 877 are
  identical, 61 were edited on purpose (paths, documents, settings). `docs/SPEC.md` is identical, and a test keeps it so;
- Go: formatting, `golangci-lint`, tests with the race detector, `govulncheck`, `go-licenses`; the image recipe was built with
  `xtask` as its service;
- Python: ruff, pyright and the tests without containers of all five packages;
- Rust: the manifests resolve with the lock, formatting, `cargo deny`, and each of the 23 paths compiled into the code exists;
- `docker compose config`; a rehearsal of `git init`, the hooks and the first commit in a throwaway copy.

Not done, so the first session should not take it for granted:

- **The Rust code was not compiled or tested at its new place.** It needs a free laptop: `go run ./backend/cmd/xtask legacy`;
- no image of the services was built from the new folders, and the stack was not started from them;
- the tests that need containers (`--docker`) were not run, in Python or in Rust;
- the workflows of `.github/` have never run: they need the remote repository;
- gitleaks, OSV-Scanner and zizmor are not installed here; they run in CI only.

## Where things are

- The layout: `docs/architecture.md`. Migrations 0001 to 0010 are applied; the next number is 0011.
- The stand of the owner's PC: data in `C:\homedeck\data`, secrets in `C:\homedeck\secrets`. `deploy/.env` is git-ignored:
  `deploy/setup.ps1` writes it in a checkout that has none.
- The history of the server before 2026-12-22 is in homedeck: `git log -- server/` there.

## The Rust system on 2026-12-21, the day before the move

The code of Q72 and Q73 had been written without a compiler (68 commits). It was built, tested, run and
repaired in one day:

- **Built**: the whole workspace compiles, clippy with warnings denied is clean. The production code
  compiled at the first try; the errors were in tests.
- **Tests**: 2,031 Rust tests with the container ones; 2,027 passed in the full run, the other four were
  repaired and passed on their own. Python 3.12: 3,028 passed, 1 skipped, the container ones included;
  ruff and pyright clean. The fixes made after those runs were tested in their own crates only.
- **Images**: all ten build, and each Python program and the speech engine start inside theirs.
- **The stack ran** on this PC (profile `cpu`, no keys, no models): migrations 0005 to 0010, `hdctl
  doctor` on the host and in a container, `hdctl check` ("All works", the question to the agent skipped for
  want of a key), a backup and its restore check, both reports, the Markdown export, `storage join`, a
  reindex, the daily secret check, a cleanup of the archive and the exports.
- **Found by running it, and repaired**: LiteLLM needs two to three minutes for its first migrations and
  was called unhealthy, so the agent was never created; `doctor` in a container measured the
  container's own disk; an empty provider key raised "no longer accepted"; an empty `tg_api_id` was an
  error instead of "not configured"; the agent did not mount `server.toml` and so ignored the spending
  limits; a digest item did not step down at the limit; history deleted by the disk guard raised no alert.
- **Written**: reports as text in the export, the alert `disk_freed` with its Russian text, tests of the
  secret check and of the digest's step down.

**Not run on that state: homedeck's full gate.** It last passed at homedeck's `2eb55ef`; the tests listed above ran after
it.

## Owner instructions in force

1. Building, container images, running and experiments are allowed (Q71); ask at the start of a session
   whether the laptop is free for it, because a build takes most of its 16 GB.
2. Logging of every process is a standing goal, wider and deeper step by step.
3. The likely server is an ASUS TUF Gaming F16 FX607VJ (Core 5 210H, 16 GB, RTX 3050 6 GB, one
   512 GB NVMe, Windows 11 Home without WSL; 35 GB free on `C:` and 13 GB on `D:`), and the same
   code runs on a PC without an NVIDIA card. The data stays on `C:` (2026-12-21). Below 15 GB free
   the collector deletes the oldest archive files, all but the last 30 days, until 17 GB are free (`disk`
   in `telegram.json`); the owner knows, and gets the alert `disk_freed` each time.
4. Cloud model APIs are always connected. A `local_only` chat never reaches a cloud model:
   without a local model its steps are skipped and reported as skipped (the lead's reading, the
   owner's to reverse).
5. The lead runs on Claude Opus 5.6 at effort `high`, implementing subagents on Claude Sonnet 5.6 at effort
   `medium` (owner, 2026-12-21). `.claude/agents` names them by the aliases `opus` and `sonnet`. Every delivery is
   strictly reviewed. When subagents are used at all: `internal/ai/project/18-agent-modes.md`, open question Q78.
6. Touch nothing of Telegram on this machine; stop no process that is not ours.
7. Reports to the owner are Russian, files are English.
8. `main` takes a merge on the owner's explicit word, after a green `xtask gate`.
9. Near the end of the 5-hour usage limit, bring the work to a logical end, update this file,
   and leave on the owner's desktop only a short Russian pointer to it.
10. The requirements of Q72 and Q73 bind every task.
11. The secrets folder is the owner's: never read or show a value. No model is downloaded without
    their yes.
12. The code is rewritten in Go; `legacy/rust` is frozen (2026-12-22).
13. The specification must not be lost (2026-12-22): `docs/SPEC.md` is never edited.

## Never tried

- **Collector and bot**: no keys (`tg_api_id`, `tg_api_hash`, `bot_token`), and `owner.telegram_ids` still
  has the example id.
- **Answers, digests, link summaries**: no model provider's key. LiteLLM's reply header
  `x-litellm-attempted-fallbacks` (`llm.rs`) was never seen; the answer of its `GET /health` was, with
  empty keys, and is read rightly.
- **Enricher** (search by meaning, topics): `BAAI/bge-m3`, about 2.3 GB, `docker compose --profile setup run
  --rm models`.
- **Transcriber**: the three speech files `setup.ps1` names.
- **`up` on an empty database with the longer start period of LiteLLM**, and the last rebuilt images: the
  stack that ran was built before the last fixes (`doctor`, `tg_api_id`, the secret check).
- **A switch of the archive to a second part on a live system** (the owner skipped it): `storage.ps1` was tried on real Docker
  with stand-in containers, the collector's and the control API's halves by their own tests;
  `refresh` after its last fix only with a stub docker.

## Left to write in the product

Written in Go, when the part is ported, not in Rust.

1. The Postgres tablespace of a part on a **Linux** host (`hdctl storage switch <n> --only database`,
   `docs/storage-parts.md`, "The database"). It has no use on Windows, and `storage.ps1` is Windows only:
   it needs a host script for Linux first. Worth doing only if the server moves to Linux.
2. Media files of the copied months are not copied at a switch (by design: they stay in the older part,
   and wait when it is offline).
3. Updates of `redis` and `reqwest`, as a task of their own (no advisory asks for them).

## Next, in order

1. The first commit (above), and the first run of the CI.
2. The open questions Q74 to Q78, above all Q77: prove the Rust system with real keys first, or port first.
3. `xtask gate` with the step `legacy` (it runs once `legacy/rust` or what it reads has changed against `main`; `xtask legacy`
   runs it at once), and `docker compose build`: the Rust code has not been compiled at its new place.
4. If the Rust system is proven first: with the owner's keys and `telegram_ids` the collector, bot, LiteLLM and agent, then
   `hdctl doctor --models` and `hdctl check`, whose question to the agent has been skipped so far; with their yes to the downloads
   the enricher and the transcriber, then the whole path: a voice message and a video note transcribed (Q72, item 2), a question
   answered with citations, a digest.
5. Step G1 of the roadmap.
6. The likely server: `setup.ps1` there, both watermarks looked at first (35 GB free).

## Waiting for the owner

- The keys (they put them into the secrets files themselves) and the model downloads named above.
- The disk space and WSL of the target machine (data and secrets live under `C:\homedeck`).
- The open questions: `open-questions.md`, "Waiting for the owner".

## Lessons

- One cargo build at a time (16 GB of memory), `CARGO_BUILD_JOBS` 8. In a worktree, share the cache:
  `CARGO_TARGET_DIR` at the main checkout's `legacy/rust/server/target`. It grows by tens of gigabytes: delete
  its `debug` folder after a round of work.
- `cargo clippy --fix` removes a re-export that only a test uses: build the tests after it.
- In `proptest`, `prop_assert!` puts its expression into a format string: braces inside it do not compile.
- Python: `uv sync --all-packages --locked` in `python`, then `uv run --no-sync …`. The enricher's
  topic tests take about five minutes the first time (numba compiles).
- Docker tests: `xtask legacy --docker`, `xtask python --docker`, or in `legacy/rust/server`
  `cargo test --workspace --no-fail-fast -- --include-ignored --test-threads=4` (about 15 minutes; more
  threads start too many Postgres containers); in `python` with `HOMEDECK_INTEGRATION=1`. Run them
  all: every one that had never been run hid something. `docker desktop start` starts the engine.
- The disk watch tells volumes apart on Unix only: its container test proves nothing on Windows, the
  running stack does.
- A deployment reached by another name than `localhost` or `agent` (a Tailscale address) must be
  listed in `[mcp] allowed_hosts` of `server.toml`, or MCP answers 403.
- An image that builds may still not run: run the program inside the image before calling it done.
  CrispASR is pinned (`CRISPASR_REF`); after raising it, do that again.
- Without a bot token or the search model the bot and the enricher restart for ever and take a core
  each: `docker compose stop bot enricher` until they have what they need.
- The pre-commit hook is not installed in a worktree: format by hand.
- `AGENTS.md` has a budget of 30 KiB: a long rule goes into an extended module.
