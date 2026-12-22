package index

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/text"
)

const maxText = 20000

// HandleEnriched is the consumer of enrich.*: the workers have no access to the database.
func (ix *Indexer) HandleEnriched(ctx context.Context, e event.Envelope) error {
	switch e.Type {
	case event.EnrichMedia:
		r, err := event.Decode[event.MediaResult](e)
		if err != nil {
			return err
		}
		return ix.saveMedia(ctx, r)
	case event.EnrichLink:
		r, err := event.Decode[event.LinkResult](e)
		if err != nil {
			return err
		}
		return ix.saveLink(ctx, r)
	}
	return fmt.Errorf("unexpected event %s", e.Type)
}

func (ix *Indexer) saveMedia(ctx context.Context, r event.MediaResult) error {
	if err := checkStatus(r.Status); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, ix.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO media_blobs (sha256, status, text, description, model, error)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (sha256) DO UPDATE SET status = excluded.status, text = excluded.text,
				description = excluded.description, model = excluded.model, error = excluded.error, processed_at = now()`,
			r.SHA256, r.Status, text.Cut(clean(r.Text), maxText), text.Cut(clean(r.Description), maxText), r.Model, r.Error)
		if err != nil {
			return err
		}
		return announceEnriched(ctx, tx, `UPDATE message_media SET status = $2
			WHERE sha256 = $1 AND status <> 'skipped' RETURNING chat_id, msg_id`, r.SHA256, r.Status)
	})
}

func (ix *Indexer) saveLink(ctx context.Context, r event.LinkResult) error {
	if err := checkStatus(r.Status); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, ix.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE links SET status = $2, final_url = $3, title = $4, text = $5, lang = $6, error = $7,
			fetched_at = now() WHERE url_hash = $1`,
			r.URLHash, r.Status, clean(r.FinalURL), text.Cut(clean(r.Title), 500), text.Cut(clean(r.Text), maxText),
			r.Lang, r.Error)
		if err != nil {
			return err
		}
		return announceEnriched(ctx, tx, `SELECT chat_id, msg_id FROM message_links WHERE url_hash = $1`, r.URLHash)
	})
}

func checkStatus(status string) error {
	switch status {
	case event.StatusDone, event.StatusFailed, event.StatusSkipped:
		return nil
	}
	return fmt.Errorf("unknown status %q", status)
}

// announceEnriched refreshes the messages a query names and tells the others about those that got a new text.
func announceEnriched(ctx context.Context, tx pgx.Tx, query string, args ...any) error {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	var (
		byChat        = map[int64][]int64{}
		chatID, msgID int64
	)
	_, err = pgx.ForEachRow(rows, []any{&chatID, &msgID}, func() error {
		byChat[chatID] = append(byChat[chatID], msgID)
		return nil
	})
	if err != nil {
		return err
	}
	for chatID, ids := range byChat {
		changed, err := refresh(ctx, tx, chatID, ids)
		if err != nil {
			return err
		}
		if err := announceMessages(ctx, tx, event.MsgEnriched, chatID, changed); err != nil {
			return err
		}
	}
	return nil
}
