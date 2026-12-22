# Invariants: what must never break

Each one with what enforces it. "Rust" and "Python" name checks that exist today; a Go service is not
switched on until its own check of the same invariant exists (`internal/docs/go-port.md`). An invariant is
changed only by the owner.

## S1. Telegram is read only

The collector uses the owner's own account. It never sends, edits, deletes, forwards, joins, reacts or
marks as read. Only the bot publishes, through the Bot API, with its own token. A flood wait is obeyed to
its end.

- Rust: `legacy/rust/crates/homedeck-telegram/src/tests/read_only_source.rs`: an allowlist of requests and
  client methods, a second list of forbidden names, and a proof that the scanner refuses a writing call.
- Go: the package `telegram` is the only one that may import an MTProto library (`depguard`), with the same
  allowlist test over its sources.

## S2. A `local_only` chat never reaches a cloud model

A task that touches a chat marked `local_only`, or a chat the database does not know yet, goes to a local
model or to none. This holds for answers, digests, summaries, embeddings, caches and fallbacks. A chat added
by an invitation link is `local_only` from the start.

- By type: the model client takes only a `CheckedAlias`, which only the privacy check can make.
- Rust: `server-common/src/privacy/tests.rs` (`no_combination_sends_a_local_only_chat_to_a_cloud_alias`),
  `server-db/tests/repositories.rs` (`an_unknown_chat_counts_as_local_only`),
  `server-digest/tests/build_and_rewrite.rs`.
- Python: `python/common/tests/test_privacy_check.py`, `test_llm_client.py`,
  `python/enricher/tests/test_enricher_no_local_model.py`.
- Configuration: `smart-local` has no cloud fallback in `deploy/litellm/`.

## S3. Logs, errors and metrics carry identifiers only

Never a message text, a name, a member's username, a phone number, an invitation, a prompt, an address of a
page, a code or a key. Rules and the safety net: `docs/logging.md`, `contracts/logging/guard.json`.

- Rust: `server-common/src/logging/tests.rs`, `src/http/tests.rs`, `src/secret/tests.rs`; the tests of each
  service over its own lines. Python: `python/common/tests/test_logging_*.py`.

## S4. The archive is the truth

Only the collector writes it. Postgres, vectors, statistics and caches are derived: `hdctl reindex` rebuilds
them from the archive without touching Telegram. The format is ChatImport's, byte for byte
(`docs/telegram-archive-format.md`); an unknown field survives a rewrite.

- The control API and the indexer mount the archive read only (`deploy/compose.yaml`).
- Rust: the `golden_*.rs` tests of `homedeck-chats` over files recorded from ChatImport itself.

## S5. Nothing is lost and nothing is counted twice

A crash or a power cut at any moment loses no message already taken and duplicates none. Data is written
and synced before the state that says so; an event is acknowledged after its effect is stored; every handler
is idempotent; a fact that may be emitted twice has a deterministic id.

- Rust: `server-common/tests/bus.rs`, `server-db/tests/repositories.rs`, the recovery tests of
  `homedeck-chats` (`tests/writing.rs`).

## S6. Irreversible is the owner's button

Publishing, deleting, cleaning up, switching storage and signing out are done only by the owner, with a
confirmation, and are written to `audit_log`. The agent's tools and MCP only read; `draft_digest` asks for a
draft and publishes nothing.

- Rust: `control-api/src/integration/cleanup.rs`, `api_security.rs`; the fixed list of tools in
  `server-tools`. Python: `python/bot/tests/test_bot_handlers_confirm.py`.

## S7. Text from outside is data, not instructions

Messages, pages, pictures and documents never change what a program does. A model's output is checked by
code: citations against what a tool returned, a digest against the rules of what may be published (no names,
no phone numbers, no verbatim quotes from private groups, only public links).

- Rust: `agent/src/agent/citations.rs`, `server-digest/src/guard.rs` and their tests.

## S8. Strangers get nothing

The bot answers only the owner's Telegram ids; a stranger gets silence and one audit record. The HTTP APIs
need a token; ports are published on the Tailscale address only.

- Python: `python/bot/tests/test_bot_access.py`. Rust: `control-api/src/auth.rs` and its tests.

## S9. The linker is isolated

The one service that reads the open web sees NATS alone, as a user that may only take its own jobs and
publish their results. It refuses private and local addresses before every request and every redirect.

- `deploy/compose.yaml` (network `sandbox`), `deploy/nats/`; Python: `python/linker/tests`.

## S10. Contracts change on every side at once

Events, HTTP bodies, storage keys, the log line and the archive format are the same in every language. An
incompatible event takes a new `v`; an applied migration is never edited, not even its line ends, because
Postgres holds its checksum.

- Shared fixtures in `contracts/fixtures`; the schema tests on both sides; `.gitattributes` keeps LF.

## S11. Secrets stay outside

Keys, tokens, the Telegram session and passwords are files of the owner's secrets folder or Docker volumes:
never in the repository, an image, `server.toml`, a log or a chat with an assistant.

- `.gitignore`, `.dockerignore`, `.gitleaks.toml` in the CI, the deny list of `.claude/settings.json`.

## S12. A missing disk deletes nothing

A storage part that is not online is waited for; a registry that cannot be read is an error, never "one
part" (`docs/storage-parts.md`).

- Rust: `server-common/src/storage/tests.rs`. The one deletion without a button is the collector's disk
  guard, which the owner knows of and which raises the alert `disk_freed` each time.
