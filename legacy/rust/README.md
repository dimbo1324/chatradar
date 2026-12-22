# The Rust Implementation (frozen)

What HomeDeck Server ran on when it left homedeck on 2026-12-22, taken from homedeck at commit
`e6a04ac1`. It has two uses until it is gone:

1. it is what the images are built from (`deploy/docker/rust.Dockerfile`), so the system keeps running;
2. it is the reference of behaviour for the rewrite in Go (`internal/docs/go-port.md`).

**No new feature is written here.** A change is allowed only for a defect that hurts the running system, or for a
contract that every side follows.

| Folder                    | What it is                                                                                              |
| ------------------------- | ------------------------------------------------------------------------------------------------------- |
| `server/`                 | The services, the command line and their shared crates: a Cargo workspace of its own                    |
| `crates/`                 | Nine library crates of homedeck, unchanged. The root `Cargo.toml` here holds only what they inherit      |
| `tests/golden/chatimport` | Files recorded from ChatImport: the contract of the archive format                                       |

What differs from homedeck: the folders, and with them the paths to `contracts/`, `db/migrations/`, `deploy/` and the
golden files; the migrations moved to `db/migrations`; the messages of `hdctl doctor` name the new folders.

```powershell
go run ./backend/cmd/xtask legacy             # format, clippy, tests, cargo deny
go run ./backend/cmd/xtask legacy --docker    # with the tests that need Docker
```

One cargo build at a time: a build takes most of 16 GB of memory, and `server/target` grows by tens of gigabytes
(delete its `debug` folder after a round of work).

`cargo deny` reads `deny.toml` in this folder.
