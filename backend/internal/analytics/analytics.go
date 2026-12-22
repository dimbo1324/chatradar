// Package analytics keeps the derived statistics: copies, discussions and the terms of a day.
package analytics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/text"
)

// Analytics updates the statistics of one database.
type Analytics struct {
	db  *pgxpool.Pool
	loc *time.Location // A day begins at the owner's midnight.
	log *slog.Logger
	mu  sync.Mutex // One recomputation at a time.
}

// New returns the statistics of a database.
func New(db *pgxpool.Pool, loc *time.Location, log *slog.Logger) *Analytics {
	return &Analytics{db: db, loc: loc, log: log}
}

// HandleMessages is the consumer of msg.*: it finds copies at once and leaves the rest to Refresh.
func (a *Analytics) HandleMessages(ctx context.Context, e event.Envelope) error {
	m, err := event.Decode[event.Messages](e)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO analytics_dirty (chat_id, day)
			SELECT DISTINCT chat_id, (date AT TIME ZONE $3::text)::date FROM messages WHERE chat_id = $1 AND msg_id = ANY($2)
			ON CONFLICT DO NOTHING`, m.ChatID, m.MsgIDs, a.loc.String())
		if err != nil {
			return fmt.Errorf("mark days: %w", err)
		}
		if err := findCopies(ctx, tx, m.ChatID, m.MsgIDs); err != nil {
			return fmt.Errorf("find copies: %w", err)
		}
		return nil
	})
}

// similar tells whether the texts of two messages, o and m, are nearly the same. The bands let it use the indexes.
const similar = `o.simhash <> 0 AND m.simhash <> 0 AND (
		(o.simhash & 65535) = (m.simhash & 65535) OR
		((o.simhash >> 16) & 65535) = ((m.simhash >> 16) & 65535) OR
		((o.simhash >> 32) & 65535) = ((m.simhash >> 32) & 65535) OR
		((o.simhash >> 48) & 65535) = ((m.simhash >> 48) & 65535)
	) AND bit_count((o.simhash # m.simhash)::bit(64)) <= 3`

// findCopies points every copy to the earliest message with its text. A new message may be earlier than the ones
// that are here already, when old history is being loaded: so its later twins are decided again too.
func findCopies(ctx context.Context, tx pgx.Tx, chatID int64, msgIDs []int64) error {
	rows, err := tx.Query(ctx, `
		SELECT chat_id, msg_id FROM messages WHERE chat_id = $1 AND msg_id = ANY($2)
		UNION
		SELECT o.chat_id, o.msg_id FROM messages m JOIN messages o ON `+similar+`
			WHERE m.chat_id = $1 AND m.msg_id = ANY($2) AND o.date >= m.date
		UNION
		SELECT chat_id, msg_id FROM duplicates WHERE first_chat_id = $1 AND first_msg_id = ANY($2)`, chatID, msgIDs)
	if err != nil {
		return err
	}
	var (
		chats, ids []int64
		chat, id   int64
	)
	_, err = pgx.ForEachRow(rows, []any{&chat, &id}, func() error {
		chats, ids = append(chats, chat), append(ids, id)
		return nil
	})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM duplicates d USING unnest($1::bigint[], $2::bigint[]) AS k (chat_id, msg_id)
		WHERE d.chat_id = k.chat_id AND d.msg_id = k.msg_id`, chats, ids)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO duplicates (chat_id, msg_id, first_chat_id, first_msg_id, distance)
		SELECT m.chat_id, m.msg_id, f.chat_id, f.msg_id, f.distance
		FROM unnest($1::bigint[], $2::bigint[]) AS k (chat_id, msg_id)
		JOIN messages m ON m.chat_id = k.chat_id AND m.msg_id = k.msg_id AND m.deleted_at IS NULL
		CROSS JOIN LATERAL (
			SELECT o.chat_id, o.msg_id, bit_count((o.simhash # m.simhash)::bit(64)) AS distance
			FROM messages o
			WHERE `+similar+` AND o.deleted_at IS NULL
				AND (o.date, o.chat_id, o.msg_id) < (m.date, m.chat_id, m.msg_id)
			ORDER BY o.date, o.chat_id, o.msg_id LIMIT 1
		) f
		ON CONFLICT DO NOTHING`, chats, ids)
	return err
}

// Refresh recomputes the discussions and the terms of everything that changed.
func (a *Analytics) Refresh(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	rows, err := a.db.Query(ctx, `SELECT DISTINCT chat_id FROM analytics_dirty`)
	if err != nil {
		return err
	}
	chats, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	var errs []error
	for _, chatID := range chats {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		started := time.Now()
		days, err := a.refreshChat(ctx, chatID)
		if err != nil {
			errs = append(errs, fmt.Errorf("chat %d: %w", chatID, err))
			continue
		}
		a.log.Info("statistics refreshed", "chat_id", chatID, "days", days, "took_ms", time.Since(started).Milliseconds())
	}
	return errors.Join(errs...)
}

// HandleJob is the consumer of job.analytics.run.
func (a *Analytics) HandleJob(ctx context.Context, _ event.Envelope) error {
	return a.Refresh(ctx)
}

func (a *Analytics) refreshChat(ctx context.Context, chatID int64) (int, error) {
	var days []time.Time
	err := pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		// Taken off first: a day that changes meanwhile is marked again and waits for the next time.
		rows, err := tx.Query(ctx, `DELETE FROM analytics_dirty WHERE chat_id = $1 RETURNING day`, chatID)
		if err != nil {
			return err
		}
		if days, err = pgx.CollectRows(rows, pgx.RowTo[time.Time]); err != nil {
			return err
		}
		for _, day := range days {
			if err := a.terms(ctx, tx, chatID, day); err != nil {
				return fmt.Errorf("terms: %w", err)
			}
		}
		if err := threads(ctx, tx, chatID); err != nil {
			return fmt.Errorf("discussions: %w", err)
		}
		return nil
	})
	return len(days), err
}

// terms counts in how many messages of a day a term occurs, and keeps the most frequent.
func (a *Analytics) terms(ctx context.Context, tx pgx.Tx, chatID int64, day time.Time) error {
	const keep, atLeast = 200, 2
	y, m, d := day.Date()
	from := time.Date(y, m, d, 0, 0, 0, 0, a.loc)
	rows, err := tx.Query(ctx, `SELECT text || ' ' || media_text FROM messages m
		WHERE chat_id = $1 AND date >= $2 AND date < $3 AND deleted_at IS NULL AND service IS NULL
			AND NOT EXISTS (SELECT 1 FROM duplicates d WHERE d.chat_id = m.chat_id AND d.msg_id = m.msg_id)`,
		chatID, from, from.AddDate(0, 0, 1))
	if err != nil {
		return err
	}
	var (
		counts = map[string]int{}
		body   string
	)
	_, err = pgx.ForEachRow(rows, []any{&body}, func() error {
		found := text.Terms(body)
		slices.Sort(found)
		for _, term := range slices.Compact(found) { // One message is one voice.
			if len(term) <= 200 {
				counts[term]++
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM term_daily WHERE chat_id = $1 AND day = $2`, chatID, day); err != nil {
		return err
	}
	var top []string
	for term, n := range counts {
		if n >= atLeast {
			top = append(top, term)
		}
	}
	slices.SortFunc(top, func(x, y string) int {
		if counts[x] != counts[y] {
			return counts[y] - counts[x]
		}
		return strings.Compare(x, y)
	})
	top = top[:min(keep, len(top))]
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"term_daily"}, []string{"day", "chat_id", "term", "count"},
		pgx.CopyFromSlice(len(top), func(i int) ([]any, error) {
			return []any{day, chatID, top[i], int32(counts[top[i]])}, nil
		}))
	return err
}

// message is what a discussion is made of.
type message struct {
	id      int64
	replyTo int64 // 0: answers nothing.
	sender  int64
	date    time.Time
}

type thread struct {
	root        int64
	members     []int64
	authors     int
	first, last time.Time
}

func threads(ctx context.Context, tx pgx.Tx, chatID int64) error {
	// In a forum every message "answers" the first one of its topic: that is no discussion.
	rows, err := tx.Query(ctx, `
		WITH answers AS (
			SELECT msg_id, reply_to FROM messages WHERE chat_id = $1 AND reply_to IS NOT NULL
				AND reply_to IS DISTINCT FROM topic_id AND deleted_at IS NULL AND service IS NULL
		)
		SELECT m.msg_id, coalesce(a.reply_to, 0), coalesce(m.sender_id, 0), m.date
		FROM messages m LEFT JOIN answers a USING (msg_id)
		WHERE m.chat_id = $1 AND (a.msg_id IS NOT NULL OR m.msg_id IN (SELECT reply_to FROM answers))
		ORDER BY m.msg_id`, chatID)
	if err != nil {
		return err
	}
	messages, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (message, error) {
		var m message
		err := row.Scan(&m.id, &m.replyTo, &m.sender, &m.date)
		return m, err
	})
	if err != nil {
		return err
	}
	found := group(messages)

	for _, table := range []string{"threads", "thread_members"} {
		if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE chat_id = $1`, chatID); err != nil {
			return err
		}
	}
	var members [][]any
	for _, t := range found {
		for _, id := range t.members {
			members = append(members, []any{chatID, id, t.root})
		}
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"threads"},
		[]string{"chat_id", "root_id", "msgs", "authors", "first_at", "last_at"},
		pgx.CopyFromSlice(len(found), func(i int) ([]any, error) {
			t := found[i]
			return []any{chatID, t.root, int32(len(t.members)), int32(t.authors), t.first, t.last}, nil
		}))
	if err != nil {
		return err
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"thread_members"}, []string{"chat_id", "msg_id", "root_id"},
		pgx.CopyFromRows(members))
	return err
}

// group follows the replies to the message each discussion began with. messages are sorted by id, and an answer
// always has a greater id than its question, so one pass is enough.
func group(messages []message) []thread {
	var (
		roots   = map[int64]int64{}
		byRoot  = map[int64]*thread{}
		authors = map[int64]map[int64]bool{}
		order   []int64
	)
	for _, m := range messages {
		root, ok := roots[m.replyTo]
		if !ok {
			root = m.id // It answers nothing, or a message that is not in the archive.
		}
		roots[m.id] = root
		t := byRoot[root]
		if t == nil {
			t = &thread{root: root, first: m.date}
			byRoot[root], authors[root] = t, map[int64]bool{}
			order = append(order, root)
		}
		t.members = append(t.members, m.id)
		t.last = m.date
		authors[root][m.sender] = true
	}
	var out []thread
	for _, root := range order {
		t := byRoot[root]
		if len(t.members) < 2 {
			continue
		}
		t.authors = len(authors[root])
		out = append(out, *t)
	}
	return out
}
