package index

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dimbo1324/chatradar/backend/internal/archive"
	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/outbox"
	"github.com/dimbo1324/chatradar/backend/internal/store"
	"github.com/dimbo1324/chatradar/backend/internal/text"
)

// wanted are the types of media a worker can turn into text.
var wanted = []string{"voice", "video_note", "audio", "photo", "document"}

// changes collects what a batch really changed: only that is announced.
type changes struct {
	ingested, edited, deleted []int64
	media                     []event.Media
	links                     []event.Link
	refresh                   []int64 // Messages whose media or links may already have a text.
}

// apply writes a batch of records of one chat, in their order.
func apply(
	ctx context.Context, tx pgx.Tx, chat chatInfo, records []archive.Record, files map[int64]file,
) error {
	var (
		batch  pgx.Batch
		done   changes
		chatID = chat.State.ChatID
	)
	for _, r := range records {
		switch r.Kind {
		case archive.KindMessage:
			queueMessage(&batch, &done, chatID, r)
			if f, ok := files[r.MsgID]; ok && r.Media != nil && r.Media.File != nil {
				queueFile(&batch, &done, chat, r.MsgID, f)
			}
		case archive.KindEdit:
			queueEdit(&batch, &done, chatID, r)
		case archive.KindDelete:
			batch.Queue(`UPDATE messages SET deleted_at = $3
				WHERE chat_id = $1 AND msg_id = ANY($2) AND deleted_at IS NULL RETURNING msg_id`,
				chatID, r.MsgIDs, r.FetchedAt).Query(func(rows pgx.Rows) error {
				ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
				done.deleted = append(done.deleted, ids...)
				return err
			})
		case archive.KindMediaSaved:
			if f, ok := files[r.MsgID]; ok {
				queueFile(&batch, &done, chat, r.MsgID, f)
			}
		}
	}
	if batch.Len() > 0 {
		if err := tx.SendBatch(ctx, &batch).Close(); err != nil {
			return fmt.Errorf("write records: %w", err)
		}
	}
	// New messages are announced with the texts that are already known, so there is no second event for them.
	if _, err := refresh(ctx, tx, chatID, done.refresh); err != nil {
		return err
	}
	return done.announce(ctx, tx, chatID)
}

func queueMessage(batch *pgx.Batch, done *changes, chatID int64, r archive.Record) {
	body := clean(r.Text)
	hash, simhash := text.Fingerprint(body)
	reactions := 0
	if r.Reactions != nil {
		reactions = r.Reactions.Total
	}
	// A record that was read before returns no row. A newer edit is never overwritten by an older copy.
	batch.Queue(`INSERT INTO messages (chat_id, msg_id, date, edit_date, sender_id, text, reply_to, topic_id, grouped_id,
			forwarded, service, link, views, forwards, reactions, lang, text_hash, simhash)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
		ON CONFLICT (chat_id, msg_id) DO UPDATE SET edit_date = excluded.edit_date, text = excluded.text,
			views = excluded.views, forwards = excluded.forwards, reactions = excluded.reactions, lang = excluded.lang,
			text_hash = excluded.text_hash, simhash = excluded.simhash, indexed_at = now()
		WHERE excluded.edit_date > coalesce(messages.edit_date, '-infinity')
		RETURNING xmax = 0`,
		chatID, r.MsgID, r.Date, r.EditDate, r.SenderID, body, r.ReplyTo, r.TopicID, r.GroupedID,
		r.Forwarded, r.Service, r.Link, value(r.Views), value(r.Forwards), reactions, text.Lang(body), hash, simhash,
	).QueryRow(func(row pgx.Row) error {
		var inserted bool
		err := row.Scan(&inserted)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil
		case err != nil:
			return err
		case inserted:
			done.ingested = append(done.ingested, r.MsgID)
		default:
			done.edited = append(done.edited, r.MsgID)
		}
		return nil
	})
	queueLinks(batch, done, chatID, r.MsgID, text.Links(body, r.URLs))

	if m := r.Media; m != nil {
		status := event.StatusAbsent
		if !slices.Contains(wanted, m.Type) {
			status = event.StatusSkipped
		}
		batch.Queue(`INSERT INTO message_media (chat_id, msg_id, type, mime, file_name, size, duration, status)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT DO NOTHING`,
			chatID, r.MsgID, m.Type, value(m.Mime), clean(value(m.FileName)), value(m.Size), int(value(m.Duration)), status)
	}
}

func queueEdit(batch *pgx.Batch, done *changes, chatID int64, r archive.Record) {
	body := clean(r.Text)
	hash, simhash := text.Fingerprint(body)
	at := r.FetchedAt
	if r.EditDate != nil {
		at = *r.EditDate
	}
	batch.Queue(`UPDATE messages SET text = $3, edit_date = $4, lang = $5, text_hash = $6, simhash = $7, indexed_at = now()
		WHERE chat_id = $1 AND msg_id = $2 AND text <> $3 AND $4 >= coalesce(edit_date, '-infinity')
		RETURNING msg_id`,
		chatID, r.MsgID, body, at, text.Lang(body), hash, simhash,
	).QueryRow(func(row pgx.Row) error {
		var id int64
		err := row.Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		done.edited = append(done.edited, id)
		return err
	})
	queueLinks(batch, done, chatID, r.MsgID, text.Links(body, nil))
}

func queueLinks(batch *pgx.Batch, done *changes, chatID, msgID int64, links []text.Link) {
	for _, l := range links {
		batch.Queue(`INSERT INTO links (url_hash, url, domain) VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING RETURNING url_hash`, l.Hash, l.URL, l.Domain,
		).QueryRow(func(row pgx.Row) error {
			var hash string
			err := row.Scan(&hash)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			done.links = append(done.links, event.Link{URLHash: hash, URL: l.URL})
			return err
		})
		batch.Queue(`INSERT INTO message_links (chat_id, msg_id, url_hash)
			SELECT chat_id, msg_id, $3 FROM messages WHERE chat_id = $1 AND msg_id = $2 ON CONFLICT DO NOTHING`,
			chatID, msgID, l.Hash)
	}
	if len(links) > 0 {
		done.refresh = append(done.refresh, msgID)
	}
}

// queueFile notes a downloaded file. A file that was processed before, in any message, is not processed again.
func queueFile(batch *pgx.Batch, done *changes, chat chatInfo, msgID int64, f file) {
	batch.Queue(`UPDATE message_media m SET path = $3, sha256 = $4, size = $5,
			status = CASE WHEN status = 'skipped' THEN status
				ELSE coalesce((SELECT b.status FROM media_blobs b WHERE b.sha256 = $4), 'pending') END
		WHERE chat_id = $1 AND msg_id = $2 AND (path <> $3 OR sha256 <> $4)
		RETURNING type, mime, duration, file_name, status, EXISTS (
			SELECT 1 FROM message_media o
			WHERE o.sha256 = $4 AND o.status = 'pending' AND (o.chat_id, o.msg_id) <> ($1, $2))`,
		chat.State.ChatID, msgID, f.path, f.sha256, f.size,
	).QueryRow(func(row pgx.Row) error {
		m := event.Media{
			ChatID: chat.State.ChatID, MsgID: msgID, Path: f.path, SHA256: f.sha256, Size: f.size,
			LangHint: chat.langHint, LocalOnly: chat.localOnly,
		}
		var (
			status string
			twin   bool // The same file is in the queue already.
		)
		err := row.Scan(&m.Type, &m.Mime, &m.Duration, &m.FileName, &status, &twin)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case status == event.StatusPending && !twin:
			done.media = append(done.media, m)
		case status == event.StatusDone:
			done.refresh = append(done.refresh, msgID)
		}
		return nil
	})
}

func (c changes) announce(ctx context.Context, tx pgx.Tx, chatID int64) error {
	for _, group := range []struct {
		subject string
		ids     []int64
	}{{event.MsgIngested, c.ingested}, {event.MsgEdited, c.edited}, {event.MsgDeleted, c.deleted}} {
		if err := announceMessages(ctx, tx, group.subject, chatID, group.ids); err != nil {
			return err
		}
	}
	for _, m := range c.media {
		if err := outbox.Add(ctx, tx, source, event.MediaPrefix+m.Type, m); err != nil {
			return err
		}
	}
	for _, l := range c.links {
		if err := outbox.Add(ctx, tx, source, event.LinkFound, l); err != nil {
			return err
		}
	}
	return nil
}

func announceMessages(ctx context.Context, db store.DB, subject string, chatID int64, ids []int64) error {
	const most = 200
	for part := range slices.Chunk(ids, most) {
		if err := outbox.Add(ctx, db, source, subject, event.Messages{ChatID: chatID, MsgIDs: part}); err != nil {
			return err
		}
	}
	return nil
}

// refresh copies the texts of media and links into their messages, where the full-text index sees them, and returns
// the messages that changed.
func refresh(ctx context.Context, tx pgx.Tx, chatID int64, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `
		WITH fresh AS (
			SELECT m.msg_id,
				coalesce((
					SELECT concat_ws(' ', nullif(b.text, ''), nullif(b.description, ''))
					FROM message_media mm JOIN media_blobs b USING (sha256)
					WHERE mm.chat_id = m.chat_id AND mm.msg_id = m.msg_id AND b.status = 'done'
				), '') AS media_text,
				coalesce((
					SELECT left(string_agg(concat_ws(' ', nullif(l.title, ''), l.text), ' ' ORDER BY l.url_hash), 40000)
					FROM message_links ml JOIN links l USING (url_hash)
					WHERE ml.chat_id = m.chat_id AND ml.msg_id = m.msg_id AND l.status = 'done'
				), '') AS link_text
			FROM messages m WHERE m.chat_id = $1 AND m.msg_id = ANY($2)
		)
		UPDATE messages m SET media_text = f.media_text, link_text = f.link_text, indexed_at = now()
		FROM fresh f
		WHERE m.chat_id = $1 AND m.msg_id = f.msg_id
			AND (m.media_text <> f.media_text OR m.link_text <> f.link_text)
		RETURNING m.msg_id, m.lang, left(m.media_text || ' ' || m.link_text, 2000)`, chatID, ids)
	if err != nil {
		return nil, fmt.Errorf("refresh texts: %w", err)
	}
	var (
		changed    []int64
		guessed    = map[int64]string{}
		id         int64
		lang, body string
	)
	_, err = pgx.ForEachRow(rows, []any{&id, &lang, &body}, func() error {
		changed = append(changed, id)
		if lang == "" {
			guessed[id] = text.Lang(body)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("refresh texts: %w", err)
	}
	// A message without words of its own speaks the language of its voice or picture.
	for id, lang := range guessed {
		if lang == "" {
			continue
		}
		_, err := tx.Exec(ctx, `UPDATE messages SET lang = $3 WHERE chat_id = $1 AND msg_id = $2`, chatID, id, lang)
		if err != nil {
			return nil, err
		}
	}
	return changed, nil
}

// clean removes what Postgres cannot store in a text.
func clean(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

func value[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// Interval is the pause between two passes: a mounted Windows folder does not report its changes.
const Interval = 15 * time.Second
