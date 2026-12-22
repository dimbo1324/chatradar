// Package store opens Postgres and keeps its schema up to date.
package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// DB is what both a pool and a transaction can do.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Open connects and waits until Postgres answers.
func Open(ctx context.Context, url string, log *slog.Logger) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		// The error of a bad address quotes it, with the password.
		return nil, fmt.Errorf("CHATRADAR_DATABASE_URL is not a valid address")
	}
	err = wait(ctx, log, "waiting for postgres", func() error { return pool.Ping(ctx) })
	if err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func wait(ctx context.Context, log *slog.Logger, what string, ready func() error) error {
	for {
		err := ready()
		if err == nil {
			return nil
		}
		log.Warn(what, "error", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

type migration struct {
	version int
	name    string
	sql     string
}

func list() ([]migration, error) {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	out := make([]migration, 0, len(files))
	for _, file := range files {
		name := strings.TrimPrefix(file, "migrations/")
		number, _, _ := strings.Cut(name, "_")
		version, err := strconv.Atoi(number)
		if err != nil {
			return nil, fmt.Errorf("migration %s: the name must begin with a number", name)
		}
		if version != len(out)+1 {
			return nil, fmt.Errorf("migration %s: expected number %d", name, len(out)+1)
		}
		data, err := migrations.ReadFile(file)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: version, name: name, sql: string(data)})
	}
	return out, nil
}

// Migrate applies the migrations that are missing, each in a transaction of its own.
func Migrate(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	all, err := list()
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version integer PRIMARY KEY, name text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`)
	if err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	for _, m := range all {
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `LOCK TABLE schema_migrations IN EXCLUSIVE MODE`); err != nil {
				return err
			}
			var done bool
			err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, m.version).
				Scan(&done)
			if err != nil || done {
				return err
			}
			// Without arguments pgx sends the text as it is, so a file may hold many statements.
			if _, err := tx.Conn().PgConn().Exec(ctx, m.sql).ReadAll(); err != nil {
				return err
			}
			log.Info("migration applied", "name", m.name)
			_, err = tx.Exec(ctx, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, m.version, m.name)
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %s: %w", m.name, err)
		}
	}
	return nil
}

// WaitForSchema waits until control-api has applied every migration this program knows.
func WaitForSchema(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	all, err := list()
	if err != nil {
		return err
	}
	return wait(ctx, log, "waiting for the migrations of control-api", func() error {
		var version int
		err := pool.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&version)
		if err == nil && version < len(all) {
			err = fmt.Errorf("schema version %d of %d", version, len(all))
		}
		return err
	})
}

// Vector writes a vector the way pgvector reads it; use it with a cast: $1::halfvec.
func Vector(v []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'g', 6, 32))
	}
	b.WriteByte(']')
	return b.String()
}
