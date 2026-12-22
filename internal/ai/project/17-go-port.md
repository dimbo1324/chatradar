# The Port from Rust to Go

Owner decision, 2026-12-22: the code will not be Rust; it is rewritten in Go. The plan and the map
of modules are in `internal/docs/go-port.md`, the order in `internal/docs/ROADMAP.md`.

- **The Rust code is the reference of behaviour, not of structure.** Take from it values, formats, order of
  steps, SQL, error cases and tests; write Go as Go.
- **`legacy/rust` is frozen.** It changes only for a defect that hurts the running system or a contract
  that both sides follow. No new feature is written in Rust.
- **One service at a time.** The contracts stay the same, so a Go service replaces its Rust image in
  `deploy/compose.yaml` while the others keep running, and can be switched back.
- **Parity is proven, not assumed.** Before the switch: the Rust tests of the part have a Go
  counterpart, the golden files pass byte for byte, and both implementations give the same result on the
  same input.
- **Delete after the switch.** The Rust code of a part goes when its Go version has run on the owner's
  machine and the owner has agreed; what the port still needs (golden files) moves out first.
- A difference found in the Rust code is reported, not copied silently and not repaired silently: the
  owner decides which behaviour is right.
- The Python services stay in Python unless the owner decides otherwise.
