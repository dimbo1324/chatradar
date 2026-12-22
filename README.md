# chatradar

A pet project in Go and Python, being written from scratch. The idea (called HomeDeck Server in the documents): a
server for one owner, running on a laptop at home, that:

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

## Working on it

Needed: Go, [uv](https://docs.astral.sh/uv/), [just](https://just.systems) and golangci-lint.

```powershell
just setup           # install the dependencies
just check           # linters and tests
just fmt             # format
just go indexer      # run a Go program from backend/cmd
just py chatradar.linker    # run a Python service
```

## The services

```text
Telegram → collector → archive (JSONL) → indexer → Postgres ← analytics, enricher
                                            ↕ NATS                 ↑
                         transcriber, vision, linker        agent, control-api ← bot, hdctl, MCP
```

| Service       | Where                                | Does                                                            |
| ------------- | ------------------------------------ | --------------------------------------------------------------- |
| `collector`   | `python/src/chatradar/collector`     | Downloads and follows the chosen chats (only reads Telegram)    |
| `indexer`     | `backend/cmd/indexer`                | Archive → Postgres; announces messages, media and links         |
| `analytics`   | `backend/cmd/analytics`              | Copies, discussions, daily terms, hot topics                    |
| `agent`       | `backend/cmd/agent`                  | Search, answers with citations, MCP, digest drafts              |
| `control-api` | `backend/cmd/control-api`            | Chats, settings, schedule, digests, status; runs the migrations |
| `enricher`    | `python/src/chatradar/enricher`      | Embeddings, relevance to the interests, topic clusters          |
| `transcriber` | `python/src/chatradar/transcriber`   | Voice, video notes and audio → text                             |
| `vision`      | `python/src/chatradar/vision`        | OCR, picture descriptions, text of documents                    |
| `linker`      | `python/src/chatradar/linker`        | Text of web pages, YouTube subtitles                            |
| `bot`         | `python/src/chatradar/bot`           | The owner's interface in Telegram, publishes digests            |
| `hdctl`       | `backend/cmd/hdctl`                  | The command line                                                |

How they talk, their settings and the HTTP API: [contracts/services.md](contracts/services.md). How to start them:
[deploy/README.md](deploy/README.md). AI assistants read [AGENTS.md](AGENTS.md), a page of notes.

## The earlier implementation

There was one, in Rust, Go and Python. It was removed on 2026-12-22 and is in git history up to `e045a8d`. The documents
below describe it; they are a source of ideas, not a plan. Where one names a file, a command or a test, it means that code.

### Its services (then)

| Service       | Does                                                                              |
| ------------- | --------------------------------------------------------------------------------- |
| `collector`   | Downloads and follows the chats of `chats.toml` (only reads Telegram)             |
| `indexer`     | Archive → Postgres; emits message, media and link events                          |
| `control-api` | Settings, chats, collector commands, status, scheduler, wake-up, digests workflow |
| `agent`       | The answering loop, the tools, the MCP server                                     |
| `analytics`   | Duplicates, discussions, streaming counters, trends, hot items                    |
| `transcriber` | Voice, video notes and audio → text                                               |
| `hdctl`       | The command line over the control API                                             |
| `enricher`    | Embeddings, relevance to the interests profile, topic clusters                    |
| `vision`      | OCR, picture descriptions, text from PDF and DOCX                                 |
| `linker`      | Pages, YouTube metadata and subtitles (isolated: no database)                     |
| `bot`         | The owner's interface and the publisher of digests                                |

Infrastructure: NATS JetStream, Postgres 17 with pgvector, Valkey, LiteLLM, Ollama (optional), and for operations
Uptime Kuma, Dozzle and a Docker socket proxy.

### Its documents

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
| [contracts/http/](contracts/http)                                   | The HTTP contracts of the control API and the agent, MCP         |
| [docs/services/](docs/services)                                    | What each service does, and the command line `hdctl`             |
| [CHANGELOG.md](CHANGELOG.md)                                       | What changed, release by release                                 |

`internal/` holds the roadmap and the decisions of that attempt; none of it is in force.

## Licence

[MIT](LICENSE-MIT) or [Apache-2.0](LICENSE-APACHE).
