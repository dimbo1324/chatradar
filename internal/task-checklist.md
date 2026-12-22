# Task: prepare the repository of HomeDeck Server

Owner's task, 2026-12-22: separate the server from homedeck into a folder for a repository of its own, with the settings
for the repository and the AI assistants made for Go, all documentation, and the specification kept. No `git init`.

## Separation

- [+] The server's code, contracts, migrations, deployment and documents copied from homedeck at `e6a04ac1`
- [+] The nine homedeck crates it uses, and the golden files of the archive format, copied into `legacy/rust`
- [+] Paths repaired: Cargo manifests, image recipes, Compose, Python tests, `hdctl doctor`, scripts
- [+] The specification moved unchanged, guarded by a test

## Repository for Go

- [+] `go.mod`, layout, `golangci-lint`, formatting, hooks, CI, Dependabot, image recipe
- [+] `xtask`: gate, doctor, formatting, rules sync, checks of Python, Rust and Compose
- [+] Rules, agents and skills for Claude Code; generated `AGENTS.md` and Codex mirrors

## Documentation

- [+] README, architecture with the Go layers, invariants, conventions, deviations from the specification
- [+] Roadmap of the port, map from Rust to Go with traps and libraries, decisions, handoff

## Verification

- [+] Copies compared with the export of homedeck, file by file; the specification is byte for byte the same
- [+] Go: format, lint, tests with the race detector, vulnerabilities, licences
- [+] Python: ruff, pyright, tests without containers
- [+] Rust: lock, formatting, `cargo deny`, compiled-in paths
- [-] Rust: not compiled or tested at the new place (a cold build of several gigabytes, on a laptop short of memory)
- [+] Compose file; the Go image recipe
- [-] Images of the services, the stack, tests with containers: not run from the new folders
- [+] Rehearsal of `git init`, hooks and the first commit in a throwaway copy
- [-] The CI workflows: they need the remote repository

## Left to the owner

- [-] `git init`, the first commit and the remote (the owner does it)
