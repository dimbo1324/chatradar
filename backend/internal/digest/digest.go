// Package digest stores the digests and builds their drafts. A digest is published only by the bot, after the owner
// or the automatic mode approved it.
package digest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/outbox"
	"github.com/dimbo1324/chatradar/backend/internal/store"
)

// Statuses of a digest.
const (
	Draft     = "draft"
	Approved  = "approved"
	Published = "published"
	Rejected  = "rejected"
)

// Digest is a post about the hot topics of a period.
type Digest struct {
	ID           int64     `json:"id"`
	From         time.Time `json:"period_from"`
	To           time.Time `json:"period_to"`
	Target       string    `json:"target"`
	Status       string    `json:"status"`
	Title        string    `json:"title"`
	Items        []Item    `json:"items"`
	Model        string    `json:"model"`
	CreatedAt    time.Time `json:"created_at"`
	PublishedIDs []int64   `json:"published_ids"`
}

// Item is one topic of a digest.
type Item struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	Links []Link `json:"links"`
}

// Link leads to a source.
type Link struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Errors the caller tells the owner about.
var (
	ErrNotFound = errors.New("дайджест не найден")
	ErrStatus   = errors.New("дайджест уже в другом состоянии")
	ErrNoItem   = errors.New("такого пункта нет")
	ErrLastItem = errors.New("это последний пункт: отклоните дайджест целиком")
	ErrNoTarget = errors.New("не задан канал для публикации: /settings")
	ErrEmpty    = errors.New("дайджест пуст")
)

const columns = `id, period_from, period_to, target, status, title, items, model, created_at, published_ids`

func scan(row pgx.CollectableRow) (Digest, error) {
	var (
		d     Digest
		items []byte
	)
	err := row.Scan(&d.ID, &d.From, &d.To, &d.Target, &d.Status, &d.Title, &items, &d.Model, &d.CreatedAt, &d.PublishedIDs)
	if err != nil {
		return d, err
	}
	err = json.Unmarshal(items, &d.Items)
	return d, err
}

// Get returns one digest.
func Get(ctx context.Context, db store.DB, id int64) (Digest, error) {
	return get(ctx, db, `SELECT `+columns+` FROM digests WHERE id = $1`, id)
}

func get(ctx context.Context, db store.DB, sql string, id int64) (Digest, error) {
	rows, err := db.Query(ctx, sql, id)
	if err != nil {
		return Digest{}, err
	}
	d, err := pgx.CollectExactlyOneRow(rows, scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return Digest{}, ErrNotFound
	}
	return d, err
}

// List returns the latest digests, of one status when it is given.
func List(ctx context.Context, db store.DB, status string) ([]Digest, error) {
	rows, err := db.Query(ctx, `SELECT `+columns+` FROM digests WHERE $1 = '' OR status = $1 ORDER BY id DESC LIMIT 50`,
		status)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

// create stores a draft and shows it to the owner.
func create(ctx context.Context, pool *pgxpool.Pool, source string, d Digest) (int64, error) {
	items, err := json.Marshal(d.Items)
	if err != nil {
		return 0, err
	}
	var id int64
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO digests (period_from, period_to, target, title, items, model)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, d.From, d.To, d.Target, d.Title, string(items), d.Model).Scan(&id)
		if err != nil {
			return err
		}
		return outbox.Add(ctx, tx, source, event.DigestDraft, event.DigestRef{DigestID: id})
	})
	return id, err
}

// change edits a locked digest, stores it and announces the event the edit names, if any.
func change(
	ctx context.Context, pool *pgxpool.Pool, id int64, edit func(d *Digest) (subject string, err error),
) (Digest, error) {
	var d Digest
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var err error
		if d, err = get(ctx, tx, `SELECT `+columns+` FROM digests WHERE id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		subject, err := edit(&d)
		if err != nil {
			return err
		}
		items, err := json.Marshal(d.Items)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE digests SET status = $2, title = $3, items = $4, target = $5, published_ids = $6,
			decided_at = CASE WHEN status = 'draft' AND $2 <> 'draft' THEN now() ELSE decided_at END WHERE id = $1`,
			id, d.Status, d.Title, string(items), d.Target, d.PublishedIDs)
		if err != nil || subject == "" {
			return err
		}
		return outbox.Add(ctx, tx, "control-api", subject, event.DigestRef{DigestID: id})
	})
	return d, err
}

// Approve hands a draft to the bot for publishing. An approved digest may be handed over again, after a failure.
func Approve(ctx context.Context, pool *pgxpool.Pool, id int64, defaultTarget string) (Digest, error) {
	return approve(ctx, pool, id, defaultTarget, Draft, Approved)
}

func approve(ctx context.Context, pool *pgxpool.Pool, id int64, defaultTarget string, from ...string) (Digest, error) {
	return change(ctx, pool, id, func(d *Digest) (string, error) {
		if !slices.Contains(from, d.Status) {
			return "", ErrStatus
		}
		if len(d.Items) == 0 {
			return "", ErrEmpty
		}
		if d.Target == "" {
			d.Target = defaultTarget
		}
		if d.Target == "" {
			return "", ErrNoTarget
		}
		d.Status = Approved
		return event.DigestPublish, nil
	})
}

// Reject closes a draft.
func Reject(ctx context.Context, pool *pgxpool.Pool, id int64) (Digest, error) {
	return change(ctx, pool, id, func(d *Digest) (string, error) {
		if d.Status != Draft {
			return "", ErrStatus
		}
		d.Status = Rejected
		return event.DigestRejected, nil
	})
}

// RemoveItem takes an item, counted from 1, out of a draft.
func RemoveItem(ctx context.Context, pool *pgxpool.Pool, id int64, n int) (Digest, error) {
	return change(ctx, pool, id, func(d *Digest) (string, error) {
		switch {
		case d.Status != Draft:
			return "", ErrStatus
		case n < 1 || n > len(d.Items):
			return "", ErrNoItem
		case len(d.Items) == 1:
			return "", ErrLastItem
		}
		d.Items = slices.Delete(d.Items, n-1, n)
		return "", nil
	})
}

// Edit replaces the text of a draft.
func Edit(ctx context.Context, pool *pgxpool.Pool, id int64, title string, items []Item) (Digest, error) {
	return change(ctx, pool, id, func(d *Digest) (string, error) {
		if d.Status != Draft {
			return "", ErrStatus
		}
		if len(items) == 0 {
			return "", ErrEmpty
		}
		if title != "" {
			d.Title = title
		}
		d.Items = items
		return "", nil
	})
}

// MarkPublished notes the messages of a finished post. The bot may report it twice.
func MarkPublished(ctx context.Context, pool *pgxpool.Pool, id int64, messageIDs []int64) (Digest, error) {
	return change(ctx, pool, id, func(d *Digest) (string, error) {
		if d.Status == Published {
			return "", nil
		}
		if d.Status != Approved {
			return "", ErrStatus
		}
		d.Status, d.PublishedIDs = Published, append([]int64{}, messageIDs...)
		return event.DigestPublished, nil
	})
}

// Rate keeps the owner's opinion of an item.
func Rate(ctx context.Context, db store.DB, id int64, item, verdict int) error {
	d, err := Get(ctx, db, id)
	if err != nil {
		return err
	}
	if item < 1 || item > len(d.Items) {
		return ErrNoItem
	}
	_, err = db.Exec(ctx, `INSERT INTO digest_feedback (digest_id, item, verdict) VALUES ($1, $2, $3)
		ON CONFLICT (digest_id, item) DO UPDATE SET verdict = excluded.verdict, at = now()`, id, item, verdict)
	return err
}

// ApproveOld publishes the drafts the owner left without an answer, in the automatic mode. A draft that fails does not
// hold the others.
func ApproveOld(ctx context.Context, pool *pgxpool.Pool, age time.Duration, target string) (int, error) {
	rows, err := pool.Query(ctx, `SELECT id FROM digests WHERE status = 'draft' AND created_at < $1
		AND created_at > now() - interval '3 days' AND jsonb_array_length(items) > 0 ORDER BY id`, time.Now().Add(-age))
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return 0, err
	}
	approved := 0
	var failed []error
	for _, id := range ids {
		// Only a draft: the owner may have published it a moment ago, and it must not be handed over twice.
		_, err := approve(ctx, pool, id, target, Draft)
		switch {
		case err == nil:
			approved++
		case !errors.Is(err, ErrStatus):
			failed = append(failed, fmt.Errorf("digest %d: %w", id, err))
		}
	}
	return approved, errors.Join(failed...)
}
