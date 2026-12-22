---
name: port-service
description: Use to rewrite one Rust crate or service of legacy/rust in Go — inventory of behaviour, tests first, implementation, parity check, switch in Compose, and the removal of the Rust code.
---

# Porting One Part from Rust to Go

Read `internal/docs/go-port.md` first: the target package, the traps and the libraries to consider.

1. **Inventory.** List the modules, public functions, SQL statements, subjects, HTTP routes, settings and
   log processes of the Rust part, and its tests. The list goes into the checklist; nothing is dropped
   silently.
2. **Contracts.** They stay as they are. What the Go side needs from a Rust-only definition moves to
   `contracts/` first (`contract-change` skill).
3. **Tests first.** Carry over every Rust test by its behaviour, the golden files unchanged. Add the
   cases of the trap list. They fail before the code exists.
4. **Code.** Write Go as Go, inside the layers of `docs/architecture.md`. A library is chosen by its
   current version, maintenance and licence, looked up in its source.
5. **Parity.** Run both implementations on the same invented input: the archive's bytes, the rows of the
   database, the events, the HTTP answers. Every difference is reported to the owner.
6. **Image.** Change the `build` of the service in `deploy/compose.yaml` to `docker/go.Dockerfile`; start
   the program inside its image; run `hdctl check` on a stand with invented data.
7. **Switch.** The Rust image stays one line away until the Go service has run on the owner's machine and
   the owner has agreed.
8. **Clean up.** Then delete the Rust service, and a crate nothing uses any more; move golden files that are
   still needed to `contracts/`. Update the map in `internal/docs/go-port.md`, `docs/architecture.md`, the
   roadmap, and `legacyInputs` in `backend/internal/xtask/legacy.go` with `.github/workflows/ci.yml` if
   the inputs changed.
