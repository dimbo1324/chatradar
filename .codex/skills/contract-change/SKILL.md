---
name: contract-change
description: Use whenever an event, a subject, an HTTP body, a storage key, the log line, the database schema, the archive format or a setting changes — keeps Go, Python, the remaining Rust code and the documents consistent.
---

# Changing a Contract

Contracts: `contracts/events`, `contracts/http`, `contracts/storage`, `contracts/logging`,
`db/migrations`, `docs/telegram-archive-format.md`, `deploy/config`.

1. Name the contract, every producer and every consumer: Go, `python/common/homedeck_common`, the bot,
   and the Rust services that still run.
2. Prefer an additive change: a new optional field, a new subject. Never rename a field in place and
   never give an old one another meaning.
3. A breaking change takes a new envelope version `v` (events), and the owner's decision in
   `internal/docs/open-questions.md`. The archive format is promised byte for byte: it changes only by the
   owner's decision.
4. Database: a new file in `db/migrations/` with the next number. An applied file is never edited, not
   even its line ends: the checksum is stored.
5. Change every side in one commit, with a test on each. A Rust consumer that still runs gets the smallest
   change that keeps it right.
6. Update the schema or document in `contracts/` or `docs/`, and `CHANGELOG.md` if the owner will notice.
7. Name the change in the final report, and whether it is breaking.
