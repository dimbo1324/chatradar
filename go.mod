// The one Go module of HomeDeck Server. It sits in the root of the repository so that go:embed can
// reach db/migrations; the root folders that hold no Go code of the product are ignored.

module homedeck-server

go 1.27.0

toolchain go1.27.5

ignore (
	./deploy
	./dist
	./internal
	./legacy
	./out
	./python
)

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/cespare/xxhash/v2 v2.3.0
	github.com/jackc/pgx/v5 v5.13.0
	github.com/nats-io/nats.go v1.56.0
	github.com/oklog/ulid/v2 v2.1.2
	github.com/pemistahl/lingua-go v1.4.0
	github.com/pgvector/pgvector-go v0.4.1
	golang.org/x/net v0.65.0
	golang.org/x/text v0.45.0
)
