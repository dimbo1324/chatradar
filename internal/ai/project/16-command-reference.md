# Command Reference

<!-- tier: extended -->

> **Essence.** Lookup material: the narrow command of each layer, the stack on a developer's machine, containers in tests, platform notes and known traps.

## One layer at a time

```powershell
go build ./backend/...
go test ./backend/internal/<area>/...
go test -race -tags=integration ./backend/internal/store/...   # starts containers
golangci-lint run ./...
golangci-lint fmt
```

```powershell
cd python
uv sync --all-packages --locked
uv run --no-sync pytest bot/tests -q
uv run --no-sync ruff check
uv run --no-sync pyright
$env:HOMEDECK_INTEGRATION = "1"; uv run --no-sync pytest -q     # starts containers
```

```powershell
cd legacy/rust/server
cargo test -p indexer
cargo run -p hdctl -- doctor
```

## The stack

```powershell
.\deploy\setup.ps1                                  # once: .env, folders, internal secrets
docker compose -f deploy/compose.yaml build
docker compose -f deploy/compose.yaml up -d
docker compose -f deploy/compose.yaml ps
docker compose -f deploy/compose.yaml logs -f indexer
```

`docs/runbook.md` says what to do when something breaks. Without a bot token or the search model the
bot and the enricher restart for ever and take a core each: `docker compose stop bot enricher`.

## Memory and time

- 16 GB: one heavy build at a time, and ask the owner first whether the machine is free. For the Rust
  reference `CARGO_BUILD_JOBS=8`; its `target` grows by tens of gigabytes, delete `target/debug` after a
  round of work.
- The Rust tests with containers: `xtask legacy --docker`, about 15 minutes; run by hand they need
  `--test-threads=4`, or too many Postgres containers start.
- The enricher's topic tests take about five minutes the first time (numba compiles).

## Platform notes

- Target: Linux containers, on a Windows 11 host. The programs of the host side (`hdctl`, `setup.ps1`,
  `storage.ps1`) run on Windows.
- `go test -race` needs cgo; on Windows that is gcc from WinLibs on the `PATH`.
- Git Bash rewrites `/path` arguments of `docker run`: prefix the command with `MSYS_NO_PATHCONV=1`.
- `docker compose config` needs `--no-env-resolution` where there is no `deploy/.env`.
- The checksum of an applied migration is taken over its bytes: LF only, which `.gitattributes` keeps.

## Known traps

- An image that builds may still not run: start the program inside the image before calling it done.
- Tests with containers that nobody runs hide defects: run them all before a merge that touches the bus,
  the database or the deployment.
- LiteLLM needs two to three minutes for its first migrations.
- A deployment reached by another name than `localhost` or `agent` must be in `[mcp] allowed_hosts` of
  `server.toml`, or MCP answers 403.
