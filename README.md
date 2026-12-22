# HomeDeck Server

A server for one owner, running 24/7 on a separate laptop (Windows + Docker Desktop, an NVIDIA card if there is
one), that:

1. **collects** chosen Telegram groups and channels in full, then follows new messages, edits and deletions:
   reading only, never writing to Telegram;
2. **keeps everything locally**: a JSONL archive in ChatImport's format is the source of truth; Postgres, vectors
   and statistics are derived and can be rebuilt from it;
3. **understands the content**: voice messages transcribed, text and meaning of pictures, the text behind links,
   embeddings and topics;
4. **searches and analyses**: hybrid search over periods, statistics, hot topics, duplicates;
5. **answers questions** through a language model with read-only tools, also over MCP;
6. **publishes digests** of the most discussed topics to the owner's channel, only after the owner presses a button;
7. is **run from a Telegram bot** and a command line, `hdctl`;
8. **comes back by itself** after the laptop is switched on, and catches up.

> **State (2026-12-22).** The system is written and tested in Rust and Python, and has run as a whole without
> Telegram and without a model. It was a part of [homedeck], left it on this day, and its Rust services are being
> rewritten in Go. So far only the repository itself is ready for Go: **the images are still built from
> `legacy/rust`**. What was never tried is in `internal/docs/handoff.md`.

[homedeck]: https://github.com/dimbo1324/homedeck

## Services

| Service       | Today  | Later  | Does                                                                              |
| ------------- | ------ | ------ | --------------------------------------------------------------------------------- |
| `collector`   | Rust   | Go     | Downloads and follows the chats of `chats.toml` (only reads Telegram)             |
| `indexer`     | Rust   | Go     | Archive → Postgres; emits message, media and link events                          |
| `control-api` | Rust   | Go     | Settings, chats, collector commands, status, scheduler, wake-up, digests workflow |
| `agent`       | Rust   | Go     | The answering loop, the tools, the MCP server                                     |
| `analytics`   | Rust   | Go     | Duplicates, discussions, streaming counters, trends, hot items                    |
| `transcriber` | Rust   | Go     | Voice, video notes and audio → text                                               |
| `hdctl`       | Rust   | Go     | The command line over the control API                                             |
| `enricher`    | Python | Python | Embeddings, relevance to the interests profile, topic clusters                    |
| `vision`      | Python | Python | OCR, picture descriptions, text from PDF and DOCX                                 |
| `linker`      | Python | Python | Pages, YouTube metadata and subtitles (isolated: no database)                     |
| `bot`         | Python | Python | The owner's interface and the publisher of digests                                |

Infrastructure: NATS JetStream, Postgres 17 with pgvector, Valkey, LiteLLM, Ollama (optional), and for operations
Uptime Kuma, Dozzle and a Docker socket proxy.

## Running it

```powershell
# one time: picks the machine profile (NVIDIA card or not), writes deploy\.env, creates the data folder, the
# secrets folder and the internal secrets, and says what is left to fill in
powershell -ExecutionPolicy Bypass -File deploy\setup.ps1

cd deploy
docker compose up -d --build    # the compose files and profiles come from .env

# sign in to Telegram (the code is sent to your Telegram app)
docker compose exec control-api hdctl telegram login
```

What to do when something is wrong: [docs/runbook.md](docs/runbook.md).

## Working on it

Needed: Git, Go (the version of `go.mod`), Docker, [uv](https://docs.astral.sh/uv/) for Python,
[dprint](https://dprint.dev) and golangci-lint; Rust only for `legacy/rust`.

```powershell
go run ./backend/cmd/xtask doctor          # what is installed and what is missing
go run ./backend/cmd/xtask install-hooks   # once per clone
go run ./backend/cmd/xtask fmt             # format everything
go run ./backend/cmd/xtask gate --quick    # before a push
go run ./backend/cmd/xtask gate            # before a merge
```

`go run ./backend/cmd/xtask help` lists the rest. AI assistants start at [CLAUDE.md](CLAUDE.md) or
[AGENTS.md](AGENTS.md); their rules live in [internal/ai](internal/ai/README.md).

## Documents

| Document                                                           | What it holds                                                    |
| ------------------------------------------------------------------ | ---------------------------------------------------------------- |
| [docs/SPEC.md](docs/SPEC.md)                                       | The specification: goals, data, requirements, stages, acceptance |
| [docs/spec-changes.md](docs/spec-changes.md)                       | Where we depart from it, and who decided                         |
| [docs/architecture.md](docs/architecture.md)                       | The services, the bus, the data flow, the deployment, the layers |
| [docs/invariants.md](docs/invariants.md)                           | What must never break, and what enforces it                      |
| [docs/conventions.md](docs/conventions.md)                         | How code here is written; the owner's standing requirements      |
| [docs/logging.md](docs/logging.md)                                 | How every process is logged, and how to log more                 |
| [docs/runbook.md](docs/runbook.md)                                 | What to do when something is wrong                               |
| [docs/degradation.md](docs/degradation.md)                         | What works without what                                          |
| [docs/backups.md](docs/backups.md)                                 | Backups in volumes, and their restore                            |
| [docs/storage-parts.md](docs/storage-parts.md)                     | The data over several disks                                      |
| [docs/telegram-archive-format.md](docs/telegram-archive-format.md) | The archive on disk, byte for byte                               |
| [contracts/](contracts/README.md)                                  | Event schemas, HTTP contracts, the log line                      |
| [legacy/rust/](legacy/rust/README.md)                              | The Rust implementation, the reference of the rewrite            |
| [CHANGELOG.md](CHANGELOG.md)                                       | What changed, release by release                                 |

Whoever builds the product continues in `internal/docs`: the roadmap, the state between sessions, the plan of the
port, the decisions.

## Licences

Only MIT, Apache-2.0, BSD, PostgreSQL, ISC, Zlib, Unicode and similar in what is linked or imported; `xtask deny`
checks it. Programs used as separate processes are allowed beside that: ffmpeg, CrispASR. Not used: PyMuPDF
(AGPL), n8n, Redis ≥ 7.4.
