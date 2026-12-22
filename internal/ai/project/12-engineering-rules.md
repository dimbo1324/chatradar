# Engineering Rules and House Style

These sharpen the universal rules for this codebase; `docs/conventions.md` has the details. Stricter
wins.

## Priorities, in order

1. **Privacy and safety**: other people's messages, and the owner's Telegram account
   (`15-privacy-and-telegram.md`).
2. **Correctness**: nothing is lost and nothing is counted twice after a restart or a redelivery.
3. **Clean, readable code**: small cohesive types, clear names, mechanical formatting.
4. **Observability**: every process is logged (`14-logging.md`).
5. **Performance**: measured, never guessed; the server is a laptop with 16 GB.

## Design

- Dependencies point inwards: `cmd` → a service → `tools`, `digest` → `store`, `bus`, `llm` →
  `platform` → `contract`; `archive` and `knowledge` are pure. A service never imports another one.
- Depend on small interfaces declared by the package that uses them (repositories, clients, clocks, ID
  generators), passed through constructors, so every unit is tested with a fake.
- Make illegal states unrepresentable: constructors that validate, closed sets of named constants,
  `CheckedAlias` made only by the privacy check.
- One responsibility per type; private fields, explicit methods.

## Go

- `.golangci.yml` is the contract: size and complexity limits, and in `depguard` who may import NATS,
  Postgres or MTProto. A `//nolint` names its linter and the reason.
- Errors are returned, wrapped with `%w`, told apart with `errors.Is`/`As`; no `panic` outside tests, no
  `unsafe`, no `init`, no global state.
- Every goroutine has an owner that ends it; `context.Context` is the first parameter, never a field.
  Every loop stops on cancellation, and a service finishes its current item within 20 s.
- `main.go` holds the entry marker and one call. Settings are read only by `platform/settings`; output
  goes through the injected `slog.Logger`, never `fmt.Print`.
- SQL is written by hand in `store`, with parameters; storage is UTC.
- Unmarshal with explicit types; an unknown event version is refused, never guessed.

## Python

- 3.12, `uv`, `pydantic` v2, `asyncio`, `ruff` and `pyright` clean. Shared code is in `homedeck_common`;
  services never import each other.

## Bus and database

- Ack after write. Every handler is idempotent; a fact that may be emitted twice has a deterministic id.
- The schema changes only through a new file in `db/migrations/`. The next number is 0011.

## Dependencies and licences

- Each new dependency is justified in the final report: why, maintenance, licence. Check its newest
  version and its licence in the source, never from memory.
- Allowed licences are listed in `backend/internal/xtask/golang.go`; copyleft needs the owner's decision.
- Model weights have licences of their own, and none is downloaded without the owner's yes.
