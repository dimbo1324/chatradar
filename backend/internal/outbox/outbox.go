// Package outbox makes a database change and its events one thing: the events are written in the same transaction
// and sent afterwards.
package outbox

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dimbo1324/chatradar/backend/internal/bus"
	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/store"
)

// Add puts an event into the outbox.
func Add(ctx context.Context, db store.DB, source, subject string, payload any) error {
	e, err := event.New(source, subject, payload)
	if err != nil {
		return err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `INSERT INTO outbox (subject, event) VALUES ($1, $2)`, subject, string(data))
	return err
}

// Relay sends the events of the outbox until ctx is done. Several services may do it at once.
func Relay(ctx context.Context, pool *pgxpool.Pool, b *bus.Bus, log *slog.Logger) error {
	for {
		sent, err := relay(ctx, pool, b)
		if err != nil && ctx.Err() == nil {
			log.Warn("outbox", "error", err)
		}
		if err == nil && sent == batch {
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

const batch = 200

func relay(ctx context.Context, pool *pgxpool.Pool, b *bus.Bus) (int, error) {
	var ids []int64
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, event FROM outbox ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, batch)
		if err != nil {
			return err
		}
		var (
			id     int64
			data   []byte
			events []event.Envelope
		)
		_, err = pgx.ForEachRow(rows, []any{&id, &data}, func() error {
			var e event.Envelope
			if err := json.Unmarshal(data, &e); err != nil {
				return err
			}
			ids = append(ids, id)
			events = append(events, e)
			return nil
		})
		if err != nil || len(ids) == 0 {
			return err
		}
		for _, e := range events {
			if err := b.Send(ctx, e); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `DELETE FROM outbox WHERE id = ANY($1)`, ids)
		return err
	})
	return len(ids), err
}
