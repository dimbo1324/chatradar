---
name: project-maintenance
description: Use for upkeep the owner asked for — toolchain and dependency updates, the doctor check, stale documents, cleaning out/ and build caches.
---

# Project Maintenance

1. `xtask doctor`: every required tool and the git hooks are there.
2. Toolchains, one at a time: Go in `go.mod` and `deploy/docker/go.Dockerfile`; the Go tools in
   `.github/workflows/ci.yml`; Python in `python/.python-version` and `deploy/docker/python.Dockerfile`. A
   new golangci-lint is followed by `xtask fmt` in the same commit. The Rust toolchain stays.
3. Dependencies, one ecosystem per commit with the full gate green: `go get -u=patch ./...` and
   `go mod tidy`; `uv lock --upgrade` in `python/`; image tags in `deploy/`; the actions. `legacy/rust` is
   updated only when `cargo deny` reports a vulnerability that reaches the running services.
4. Documents: compare `docs/architecture.md`, `README.md`, `internal/docs/ROADMAP.md` and
   `internal/docs/handoff.md` with the code; repair the drift.
5. Space: `out/` may be deleted whole; `legacy/rust/server/target/debug` after a round of work. The
   stand's data in `C:\homedeck\data` are the owner's: never touch them.
6. A rule this work made false is repaired through the `rules-evolution` skill.
