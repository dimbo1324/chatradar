# Roadmap

Two lines of work. The **stages** SV0 to SV6 are the product, from the specification (§11), and their order is
binding. The **steps** G0 to G10 are the rewrite in Go. A finished stage or step has a `**Status.**` line that says
what shipped and what checked it; **the first step without one is next.** When the plan and the code disagree,
the code is the fact and the plan the intent.

## The product: SV0 to SV6

| #   | Stage                                                                                           | Acceptance (short; the full list is in the specification, §11)                                                                                                                                                                                      |
| --- | ----------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| SV0 | Server prepared (Windows, WSL2, Docker, GPU, power, remote access, backup)                      | `nvidia-smi` in a container; Docker up after a reboot without a login; SSH over Tailscale; a first Kopia snapshot                                                                                                                                   |
| SV1 | Collection and control: collector, indexer, control API, bot, `hdctl`, Postgres, NATS           | sign-in; a large chat downloaded with FloodWait handled; a new message in Postgres within 60 s; edits and deletions reflected; archive on the Windows folder checked; wake-up summary after a power-off; a stranger gets no answer and an audit row |
| SV2 | Search, model, MCP: FTS + trigram + vectors, enricher, LiteLLM + Ollama, agent                  | search with a period ≤ 1 s; answers with checked citations; MCP from the working laptop; provider fallback; a `local_only` chat never reaches a cloud model                                                                                         |
| SV3 | Media and links: transcriber, vision, linker, GPU lock, night queue                             | voice, screenshot text and article text found by search; SSRF refused; never two GPU jobs at once                                                                                                                                                   |
| SV4 | Hot topics and digests: archive fields, analytics, topics, interests, digest workflow           | Sunday draft arrives; publish, remove item and rewrite work; no names; a missed Sunday is caught up                                                                                                                                                 |
| SV5 | Efficiency and quality: sketches, semantic cache, reranker, golden set, fitted weights          | statistics grow with top-K; cache hit rate ≥ 30 % on repeated questions; golden-set accuracy tracked with an alert                                                                                                                                  |
| SV6 | Knowledge and clean-up: facts with validity, summary pyramid, value-based clean-up, new sources | none written yet                                                                                                                                                                                                                                    |

**Progress on 2026-12-21, in Rust and Python.** The code of SV1 to SV5 and of the owner's requirements Q72 and Q73 is
written, built and tested, against real Postgres and NATS too. The stack ran on the owner's PC without an NVIDIA card,
and `hdctl check` said "All works" with an invented chat. No stage has a status yet: the acceptance of SV1 needs a
Telegram sign-in, that of the others the owner's keys and the models. SV6 is not started.

## The rewrite: G0 to G10

Proposed by the assistant on 2026-12-22 (open question Q74). The idea of the order: first what everything stands on; then
the services that only read, where a mistake is repaired by a reindex; the collector last, because a mistake
there touches the owner's Telegram account and the only data that cannot be rebuilt. How a step is done: the
skill `port-service` and `go-port.md`.

### G0. The repository

Settings, gate, CI, rules, documents; the Rust and Python code runs from its new place.

**Status.** Prepared on 2026-12-22, before `git init`. What was checked, and what was not, is in `handoff.md`.

### G1. Foundation

`contract`, `platform` (logging first), `bus`, `store` with the migrator, `privacy`, `llm`.

Accepted when: the Go types are compared with every schema of `contracts/`; a log line passes
`contracts/logging/log-line.schema.json` and the guard's tests; the migrator starts on a database the Rust one
made, and on an empty one, with the same schema; an event published by Go is handled by a Rust service and
the other way round; no combination of chats and aliases sends a `local_only` chat to a cloud alias.

### G2. Archive and knowledge

`archive` (records, parts, state, journal, recovery, library) and `knowledge` (text keys, SimHash, periods, the query
language).

Accepted when: the golden files of ChatImport pass byte for byte; an archive written by Go is read by Rust and
the other way round; a crash at every write of the journal is recovered; the fingerprints of the invented corpus are
equal in both.

### G3. Indexer

Accepted when: a reindex of the same archive gives the same rows and the same events in Go and in Rust; it takes
no longer; it runs in the stack in the place of the Rust one.

### G4. Analytics

Accepted when: counters, sketches, duplicates, discussions and hot items over the invented archive are equal; a redelivery
counts nothing twice.

### G5. Transcriber

Accepted when: the same job ends in the same row and event, on the card and on the processor; the GPU lock is shared with
the Python service `vision`; the night queue and an offline storage part behave as before.

### G6. Agent, tools, digest

Accepted when: every tool gives the same answer for the same arguments; MCP works from Claude Code; the citation check and
the digest's guard pass the Rust tests; a question about private chats reaches no cloud model.

### G7. Control API

The largest part: settings, scheduler, wake-up, backups, reports, storage, cleanup, digests workflow. Split into slices
in its checklist, but switched at once: it is the only migrator.

Accepted when: the bot and `hdctl` work without a change; a backup made by one is restored by the other; the cron
tests pass, both clock changes of a year included.

### G8. The command line

`hdctl` with `doctor` and `check`, for the host and inside the images.

### G9. Collector

`telegram` and `collector`. Needs the owner's answer to Q75 and their sign-in.

Accepted when: the allowlist test refuses every writing call; the scripted gateway passes the tests of the Rust worker (flood
waits, dropped lines, edits, deletions, recheck); an archive continued by Go is what Rust would have written;
then a day beside the owner's real chats without a restriction.

### G10. The end of Rust

`legacy/rust`, `rust.Dockerfile`, the CI job and the gate step `legacy` are removed on the owner's word, after every
Go service has run on their machine.
