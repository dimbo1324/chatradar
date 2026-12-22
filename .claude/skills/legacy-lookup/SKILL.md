---
name: legacy-lookup
description: Use when you need the exact behaviour, a constant, a format or a query of the Rust implementation, or of ChatImport, the Python program the archive format comes from.
---

# Consulting the Reference

1. `docs/` first: the architecture, the archive format, storage parts, backups and logging are written
   down. The code decides when they disagree, and the document is then repaired.
2. The map from Rust modules to Go packages is in `internal/docs/go-port.md`. Services are in
   `legacy/rust/server/{crates,services,cli}`, the libraries in `legacy/rust/crates`.
3. Read the tests beside the code: their names state the behaviour. Golden files are in
   `legacy/rust/tests/golden/chatimport` and in the `tests/fixtures` of the crates.
4. Run it when reading does not settle a question: `cargo test -p <crate> <name>` in
   `legacy/rust/server`, with invented data.
5. Why something is as it is: `git log -- legacy/rust/<path>` here; before 2026-12-22 the history is in the
   homedeck repository (`git log -- server/<path>`, `git log -- crates/<path>`), which is read only from
   here.
6. ChatImport, the origin of the archive format, is in homedeck's history: `git archive e2463be NEW`, into
   a temporary folder outside both repositories. Its defects that must not be ported are listed in
   `internal/docs/go-port.md`.

Take facts: values, formats, order, SQL, error cases. Do not carry Rust's structure into Go, and do not
change `legacy/rust` to make a question easier.
