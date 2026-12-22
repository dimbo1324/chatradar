# The Port from Rust to Go

How the Rust services become Go services without losing a behaviour. The rules are in
`internal/ai/project/17-go-port.md`, the workflow in the skill `port-service`, the order and what is done in
`ROADMAP.md`. This file holds the map, the traps and the libraries.

The port changes the language, not the system: the same events, HTTP bodies, tables, archive bytes, settings,
log lines and container names. So one service is replaced at a time while the others keep running, and a wrong
step is undone by one line of `deploy/compose.yaml`.

## The size of it

Lines of Rust on 2026-12-22, code and tests apart. The tests are the list of behaviours to keep.

| Rust part (`legacy/rust/server`) | Code   | Tests  | Go package in `backend/internal`                                                                   |
| -------------------------------- | ------ | ------ | -------------------------------------------------------------------------------------------------- |
| `crates/server-common`           | 7,871  | 4,817  | `contract`, `platform`, `bus`, `privacy`, `llm`, `digest`                                          |
| `crates/server-db`               | 1,074  | 1,101  | `store`                                                                                            |
| `crates/knowledge-core`          | 784    | 858    | `knowledge`                                                                                        |
| `crates/server-tools`            | 4,869  | 2,484  | `tools`, its SQL in `store`                                                                        |
| `crates/server-digest`           | 2,040  | 2,046  | `digest`, its SQL in `store`                                                                       |
| `services/indexer`               | 3,421  | 3,344  | `indexer`                                                                                          |
| `services/analytics`             | 3,451  | 3,182  | `analytics`                                                                                        |
| `services/transcriber`           | 1,445  | 2,173  | `transcriber`                                                                                      |
| `services/agent`                 | 2,325  | 2,273  | `agent`                                                                                            |
| `services/control-api`           | 15,067 | 14,544 | `controlapi`, with a package per area (backup, reports, storage, cleanup, digests, scheduler, ...) |
| `services/collector`             | 2,236  | 2,492  | `collector`                                                                                        |
| `cli/hdctl`                      | 6,859  | 7,270  | `hdctl`                                                                                            |

The nine library crates in `legacy/rust/crates` hold 55,000 more lines, **but the services use little of them.**
Port what is used, not the crates:

| Crate                                                | What the server uses                                                                       | Go                      |
| ---------------------------------------------------- | ------------------------------------------------------------------------------------------ | ----------------------- |
| `homedeck-chats`                                     | nearly all: records, state, layout, writer, journal, recovery, reader, library, references | `archive`               |
| `homedeck-telegram`                                  | all of it, through its `TelegramService`                                                   | `telegram`, `collector` |
| `homedeck-knowledge`                                 | `query`, `period`, `dupes`                                                                 | `knowledge`             |
| `homedeck-security`                                  | `redact_secrets` with the detectors behind it                                              | `privacy`               |
| `homedeck-system`                                    | `list_ports`, `list_volumes` for `hdctl doctor`                                            | `hdctl`                 |
| `homedeck-core`                                      | paths, hashing, errors, cancellation, under the crates above                               | the standard library    |
| `homedeck-ai`, `homedeck-archive`, `homedeck-tokens` | nothing directly: `homedeck-knowledge` needs them to compile                               | not ported              |

## `server-common` in Go

| Rust module                                                        | Go package             | Notes                                                                                                                                                                   |
| ------------------------------------------------------------------ | ---------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `events`, `subjects`, `api/*`, `ctl`, `cache_keys`, `ids`, `links` | `contract`             | Types only, compared with `contracts/` by tests                                                                                                                         |
| `storage/{keys,meta,registry,resolve}`                             | `contract`, `platform` | The key format is a contract; reading the registry is platform                                                                                                          |
| `config/*`, `env`, `secret`, `machine`, `version`                  | `platform`             | `server.toml` is read again while running (`[logging]` every 15 s)                                                                                                      |
| `logging/*`                                                        | `platform`             | First of all: nothing else is written without it                                                                                                                        |
| `health`, `heartbeat`, `shutdown`, `http`, `tree`, `time`          | `platform`             | `/healthz`, `/readyz` and the 30 s beat are what Compose and the monitor read                                                                                           |
| `bus`, `gpu_lock`                                                  | `bus`                  | Same streams, durables, pauses (10 s, 1 min, 5 min, 30 min), `failed_jobs`. The lock is the key `gpu` of the KV bucket `locks`, shared with the Python service `vision` |
| `privacy`                                                          | `privacy`              | `CheckedAlias` with a private field; the Python twin is `homedeck_common.privacy`                                                                                       |
| `llm`, `spending`                                                  | `llm`                  | One client; the ledger's upsert is shared with Python                                                                                                                   |
| `digest_render`, `report_render`                                   | `digest`, `controlapi` | Text the owner reads: compare with the Rust output, character by character                                                                                              |
| `selfcheck`                                                        | `contract`             | The invented chat's identity, shared by `hdctl check` and the purge                                                                                                     |

## Traps

Places where a port that looks right is wrong. Each needs its own test before the code.

**Hashes and ids**

- **XxHash64 with a seed** in `knowledge-core/src/simhash.rs` (seed `0x5eed0f517a5e`, the words of a shingle each
  followed by the byte `0x1f`) and in `analytics/src/sketch`. Stored fingerprints, bands and sketches must keep
  their meaning; another hash silently finds no duplicates. `github.com/cespare/xxhash/v2` has `NewWithSeed`.
- **Sketches** are stored as bytes in `sketches` (`sketch/codec.rs`): magic, version, shape, byte order.
- **Deterministic event ids** (`server-common/src/ids.rs`): the exact strings; both languages share JetStream's
  duplicate window while a service is being switched.
- **Text keys** (`homedeck-chats/src/textnorm`, `knowledge-core/src/text.rs`): Unicode normalisation, case folding and
  what counts as a letter come from tables of a Unicode version. Compare over all of Unicode once, and write
  the differences down.
- **Language detection** (`lingua`): the Go library of the same author is older. A different answer changes the
  full-text configuration of a message: measure over the invented corpus, and tell the owner the rate.

**The archive**

- JSON byte for byte: key order, escapes, no HTML escaping (Go's default changes `<`, `>` and `&`), numbers beyond 2^53,
  unknown fields kept. A record is not a map.
- Write, `fsync`, rename, `fsync` of the folder, then the state. On Windows a rename over an open file fails, and
  the archive lies in a Windows folder mounted into a container: keep the retries of the Rust code.
- `chats.toml` is edited in place and keeps the owner's comments and order (`library/edit.rs`, over `toml_edit`). Go
  has no such library among the candidates below: this needs an editor of its own over the text.
- Windows reserved names, long paths and the folder names of chats: `homedeck-chats/src/layout.rs`.

**The database**

- `_sqlx_migrations` holds SHA-384 checksums of the applied files, over bytes with LF ends. The Go migrator reads that
  table, verifies it and continues at 0011 in it, so that both can still start on the same database. sqlx takes
  an advisory lock while it migrates: never let the Rust and the Go migrator run at the same time.
- `timestamptz` has microseconds, Go's `time.Time` nanoseconds: round where a value is compared after reading.
- Counters are in a transaction with `event_dedup`. The indexer writes the rows of a batch in one transaction and
  only then publishes the events: keep that order.

**Time**

- The cron of `control-api/src/cron.rs` has six fields, Vixie's rule for the two day fields, and its own answer at the
  two clock changes of a year. No library does exactly this; its tests are the specification.
- Images need `tzdata` (the recipe installs it).

**Telegram**

- The session of the Rust collector (grammers, in SQLite) is not a session of an MTProto library in Go. Either the
  owner signs in once more, or a one-time import carries the key over. **The owner decides** before step G9;
  nothing of it is tried on a developer's machine.
- Flood waits, the back-off, the order head → catch-up → live → tail, and the recheck window are behaviour that
  protects the account: port the tests of `homedeck-telegram/src/tests` first.
- Defects of ChatImport, the Python origin, that must not come back: a merged export that publishes partial data
  (A1); a first month held in memory (A2); edits and deletions lost on a full live buffer (A3); deletions never
  recorded when a recheck window comes back empty (A4); media visible before it is made safe or beyond its size
  limit (SEC-1, SEC-2); a failed permission change on the session ignored (SEC-3).

**Processes and images**

- `control-api` needs `pg_dump` and `pg_restore` of Postgres 17 in its image, `transcriber` needs ffmpeg and the
  CrispASR engine (with and without CUDA), `agent` and `control-api` carry `hdctl`. `go.Dockerfile` builds a bare service:
  these get a stage each, taken from `rust.Dockerfile`.
- Go's collector does not know the memory limit of its container: set `GOMEMLIMIT` below `mem_limit` in Compose.
- `encoding/json` matches keys in any case and gives a missing field its zero value. The Rust types refuse a missing
  required field, ignore an unknown one and match the case exactly: check what is required after decoding.

**Tests that read Rust sources**

- `python/common/tests/test_cleanup_api.py` and `test_settings.py` compare the Python side with Rust sources
  (`server-common/src/api`, `src/env.rs`): point them at `contracts/` or at the Go source when that part is ported.
- `python/bot/tests/test_bot_whats_new.py` reads the version from `legacy/rust/server/Cargo.toml`: the version moves
  to the Go code when `control-api` does.

## Libraries to consider

Nothing is chosen; `go.mod` has no requirement yet. Versions and licences were read from the Go module proxy and
the modules' own licence files on 2026-12-22. Look again before adding one, and name it in the report.

| For                 | Candidate                                     | Version | Licence                   | Remark                                                 |
| ------------------- | --------------------------------------------- | ------- | ------------------------- | ------------------------------------------------------ |
| NATS JetStream      | `github.com/nats-io/nats.go`                  | 1.56.0  | Apache-2.0                | The official client                                    |
| Postgres            | `github.com/jackc/pgx/v5`                     | 5.13.0  | MIT                       | With `pgxpool`, without an ORM                         |
| pgvector            | `github.com/pgvector/pgvector-go`             | 0.4.1   | MIT                       | Has `HalfVector`                                       |
| Valkey              | `github.com/redis/go-redis/v9`                | 9.24.1  | BSD-2-Clause              | Or `valkey-io/valkey-go` 1.0.81 (licence not read yet) |
| Telegram (MTProto)  | `github.com/gotd/td`                          | 0.180.0 | MIT                       | Below 1.0: pin it, read its changes                    |
| MCP server          | `github.com/modelcontextprotocol/go-sdk`      | 1.9.1   | MIT, moving to Apache-2.0 | The official SDK                                       |
| ULID                | `github.com/oklog/ulid/v2`                    | 2.1.2   | Apache-2.0                |                                                        |
| XxHash64            | `github.com/cespare/xxhash/v2`                | 2.3.0   | MIT                       | Seeds since this version                               |
| Language detection  | `github.com/pemistahl/lingua-go`              | 1.4.0   | Apache-2.0                | Last release in 2023                                   |
| TOML                | `github.com/BurntSushi/toml`                  | 1.6.0   | MIT                       | Reads; does not keep comments when writing             |
| Command line        | `github.com/spf13/cobra`                      | 1.10.2  | Apache-2.0                | Or the standard `flag`, as `xtask` does                |
| Containers in tests | `github.com/testcontainers/testcontainers-go` | 0.45.0  | MIT                       | Tests only                                             |

Not to be used without the owner's word: `pgregory.net/rapid` for property tests, because MPL-2.0 is outside the
licence list; the standard library's fuzzing covers the need. The standard library also does HTTP
(`net/http` with patterns), logging (`log/slog` with a handler of our own for the line format), zip and SHA.
