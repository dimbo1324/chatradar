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

> **State (2026-12-22): documents only.** The owner had the code removed; this repository keeps what the product is and
> how it must behave. The Go and Python services, the database schema, the deployment and the machine-readable
> contracts are in git history: commit `e045a8d` is the last one that holds them. Where a document names a source file,
> a command or a test, look for it there. What is still left is said in `internal/docs/handoff.md`.

## Services

| Service       | Was in | Target | Does                                                                              |
| ------------- | ------ | ------ | --------------------------------------------------------------------------------- |
| `collector`   | Rust   | Go     | Downloads and follows the chats of `chats.toml` (only reads Telegram)             |
| `indexer`     | Rust   | Go     | Archive → Postgres; emits message, media and link events                          |
| `control-api` | Rust   | Go     | Settings, chats, collector commands, status, scheduler, wake-up, digests workflow |
| `agent`       | Rust   | Go     | The answering loop, the tools, the MCP server                                     |
| `analytics`   | Go     | Go     | Duplicates, discussions, streaming counters, trends, hot items                    |
| `transcriber` | Go     | Go     | Voice, video notes and audio → text                                               |
| `hdctl`       | Rust   | Go     | The command line over the control API                                             |
| `enricher`    | Python | Python | Embeddings, relevance to the interests profile, topic clusters                    |
| `vision`      | Python | Python | OCR, picture descriptions, text from PDF and DOCX                                 |
| `linker`      | Python | Python | Pages, YouTube metadata and subtitles (isolated: no database)                     |
| `bot`         | Python | Python | The owner's interface and the publisher of digests                                |

Infrastructure: NATS JetStream, Postgres 17 with pgvector, Valkey, LiteLLM, Ollama (optional), and for operations
Uptime Kuma, Dozzle and a Docker socket proxy.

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
| [contracts/](contracts/README.md)                                  | The HTTP contracts of the control API and the agent, MCP         |
| [legacy/rust/](legacy/rust/README.md)                              | The Rust implementation, the reference of the rewrite            |
| [CHANGELOG.md](CHANGELOG.md)                                       | What changed, release by release                                 |

Whoever builds the product continues in `internal/docs`: the roadmap, the state between sessions, the plan of the
port, the decisions.

## Licences

Only MIT, Apache-2.0, BSD, PostgreSQL, ISC, Zlib, Unicode and similar in what is linked or imported; `xtask deny`
checks it. Programs used as separate processes are allowed beside that: ffmpeg, CrispASR. Not used: PyMuPDF
(AGPL), n8n, Redis ≥ 7.4.
