// Package store is Postgres: the connection, the migrations and the repositories. SQL is written
// by hand, with parameters; storage is UTC.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"homedeck-server/backend/internal/platform"
)

const (
	acquireTimeout = 10 * time.Second
	firstDelay     = time.Second
	lastDelay      = 30 * time.Second
	uniqueCode     = "23505"
)

// Store is a pool of connections with the repositories as its methods.
type Store struct{ pool *pgxpool.Pool }

// IsUniqueViolation says the row is already there.
func IsUniqueViolation(err error) bool {
	var postgres *pgconn.PgError

	return errors.As(err, &postgres) && postgres.Code == uniqueCode
}

// Connect retries while Postgres starts.
func Connect(ctx context.Context, env platform.PostgresEnv, application string) (store *Store, err error) {
	err = platform.Process(ctx, platform.LevelInfo, "db.connect", func(ctx context.Context) error {
		config, err := pgxpool.ParseConfig(env.URL().Expose())
		if err != nil {
			// The parser's error may quote the connection string.
			return errors.New("database configuration does not parse")
		}
		config.MaxConns = int32(env.MaxConnections)
		config.ConnConfig.ConnectTimeout = acquireTimeout
		config.ConnConfig.RuntimeParams["application_name"] = application
		delay := firstDelay
		for attempts := 1; ; attempts++ {
			pool, err := open(ctx, config)
			if err == nil {
				platform.Note(ctx, "attempts", attempts)
				store = &Store{pool}

				return nil
			}
			if delay > lastDelay {
				return fmt.Errorf("connect to Postgres: %w", err)
			}
			platform.Warn(ctx, "db", "Postgres not ready",
				platform.F("error", err), platform.F("retry_in_s", int(delay.Seconds())))
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
			delay *= 2
		}
	}, platform.F("host", env.Host), platform.F("database", env.Database),
		platform.F("application", application))

	return store, err
}

func open(ctx context.Context, config *pgxpool.Config) (*pgxpool.Pool, error) {
	pool, err := pgxpool.NewWithConfig(ctx, config.Copy())
	if err != nil {
		return nil, err
	}
	ping, cancel := context.WithTimeout(ctx, acquireTimeout)
	defer cancel()
	if err := pool.Ping(ping); err != nil {
		pool.Close()

		return nil, err
	}

	return pool, nil
}

// Close closes the pool.
func (s *Store) Close() { s.pool.Close() }

// Ready is the readiness check.
func (s *Store) Ready(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, "SELECT 1")

	return err
}

// exec runs a statement and returns the rows it changed.
func (s *Store) exec(ctx context.Context, query string, args ...any) (int64, error) {
	tag, err := s.pool.Exec(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("database: %w", err)
	}

	return tag.RowsAffected(), nil
}

// inTx runs work in a transaction.
func (s *Store) inTx(ctx context.Context, work func(pgx.Tx) error) error {
	if err := pgx.BeginFunc(ctx, s.pool, work); err != nil {
		return fmt.Errorf("database: %w", err)
	}

	return nil
}
