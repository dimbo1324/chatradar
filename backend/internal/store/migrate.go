package store

import (
	"bytes"
	"context"
	"crypto/sha512"
	"fmt"
	"hash/crc32"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"homedeck-server/backend/internal/platform"
	"homedeck-server/db/migrations"
)

// The migrator keeps the book the Rust one kept (sqlx: the table _sqlx_migrations, SHA-384 of
// the file, the same advisory lock), so either side can run against the same database.

const (
	noTransaction = "-- no-transaction"
	lockFactor    = int64(0x3d32ad9e)
)

type migration struct {
	version     int64
	description string
	sql         string
	checksum    []byte
}

func readMigrations(files fs.FS) ([]migration, error) {
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return nil, err
	}
	all := make([]migration, 0, len(names))
	for _, name := range names {
		number, description, found := strings.Cut(strings.TrimSuffix(name, ".sql"), "_")
		version, err := strconv.ParseInt(number, 10, 64)
		if !found || err != nil {
			return nil, fmt.Errorf("migration %s is not named <version>_<description>.sql", name)
		}
		text, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, err
		}
		sum := sha512.Sum384(text)
		all = append(all, migration{version, strings.ReplaceAll(description, "_", " "), string(text), sum[:]})
	}
	slices.SortFunc(all, func(a, b migration) int { return int(a.version - b.version) })

	return all, nil
}

// Migrate applies what the database lacks.
func (s *Store) Migrate(ctx context.Context) error {
	return platform.Process(ctx, platform.LevelInfo, "db.migrate", func(ctx context.Context) error {
		all, err := readMigrations(migrations.Files)
		if err != nil {
			return err
		}
		connection, err := s.pool.Acquire(ctx)
		if err != nil {
			return fmt.Errorf("migration: %w", err)
		}
		defer connection.Release()

		return migrate(ctx, connection, all)
	})
}

func migrate(ctx context.Context, connection *pgxpool.Conn, all []migration) error {
	var database string
	if err := connection.QueryRow(ctx, "SELECT current_database()").Scan(&database); err != nil {
		return fmt.Errorf("migration: %w", err)
	}
	lock := lockFactor * int64(crc32.ChecksumIEEE([]byte(database)))
	if _, err := connection.Exec(ctx, "SELECT pg_advisory_lock($1)", lock); err != nil {
		return fmt.Errorf("migration lock: %w", err)
	}
	defer func() {
		_, _ = connection.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", lock)
	}()
	applied, err := appliedMigrations(ctx, connection)
	if err != nil {
		return err
	}
	known := map[int64]bool{}
	count := 0
	for _, next := range all {
		known[next.version] = true
		if checksum, done := applied[next.version]; done {
			if !bytes.Equal(checksum, next.checksum) {
				return fmt.Errorf("migration %d was applied and has changed since", next.version)
			}

			continue
		}
		if err := apply(ctx, connection, next); err != nil {
			return fmt.Errorf("migration %d: %w", next.version, err)
		}
		count++
	}
	for version := range applied {
		if !known[version] {
			return fmt.Errorf("migration %d is applied and unknown to this program", version)
		}
	}
	platform.Note(ctx, "applied", count)

	return nil
}

func appliedMigrations(ctx context.Context, connection *pgxpool.Conn) (map[int64][]byte, error) {
	_, err := connection.Exec(ctx, `CREATE TABLE IF NOT EXISTS _sqlx_migrations (
		version BIGINT PRIMARY KEY, description TEXT NOT NULL,
		installed_on TIMESTAMPTZ NOT NULL DEFAULT now(), success BOOLEAN NOT NULL,
		checksum BYTEA NOT NULL, execution_time BIGINT NOT NULL)`)
	if err != nil {
		return nil, fmt.Errorf("migration table: %w", err)
	}
	rows, err := connection.Query(ctx, "SELECT version, checksum, success FROM _sqlx_migrations")
	if err != nil {
		return nil, fmt.Errorf("migration table: %w", err)
	}
	applied := map[int64][]byte{}
	var (
		version  int64
		checksum []byte
		success  bool
	)
	_, err = pgx.ForEachRow(rows, []any{&version, &checksum, &success}, func() error {
		if !success {
			return fmt.Errorf("migration %d failed earlier and needs a hand", version)
		}
		applied[version] = slices.Clone(checksum)

		return nil
	})

	return applied, err
}

const recordMigration = `INSERT INTO _sqlx_migrations
	(version, description, success, checksum, execution_time) VALUES ($1, $2, TRUE, $3, $4)`

func apply(ctx context.Context, connection *pgxpool.Conn, next migration) error {
	started := time.Now()
	run := func(exec func(string) error, record func(int64) error) error {
		if err := exec(next.sql); err != nil {
			return err
		}

		return record(time.Since(started).Nanoseconds())
	}
	if strings.HasPrefix(next.sql, noTransaction) {
		return run(
			func(sql string) error { _, err := connection.Exec(ctx, sql); return err },
			func(took int64) error {
				_, err := connection.Exec(ctx, recordMigration, next.version, next.description, next.checksum, took)

				return err
			})
	}

	return pgx.BeginFunc(ctx, connection, func(tx pgx.Tx) error {
		return run(
			func(sql string) error { _, err := tx.Exec(ctx, sql); return err },
			func(took int64) error {
				_, err := tx.Exec(ctx, recordMigration, next.version, next.description, next.checksum, took)

				return err
			})
	})
}
