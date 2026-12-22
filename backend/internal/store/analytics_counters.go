// The queries of analytics over the streaming counters (sketches, term_daily, chat_daily) and
// their weekly and monthly roll-ups. A day is a time at midnight UTC.

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// The kinds of the sketches table.
const (
	SketchCMS     = "cms"
	SketchTopK    = "topk"
	SketchAuthors = "hll_authors"
)

// CounterDay is what one chat-day is written as.
type CounterDay struct {
	// Sketches by kind: the whole merged value.
	Sketches map[string][]byte
	// Terms and Counts replace the day's rows of term_daily.
	Terms  []string
	Counts []int32
	// The rest is added to chat_daily; Authors is a maximum.
	Messages, Authors, Replies int32
	Views, Forwards, Reactions int64
}

// WriteCounterDay locks the stored sketches of a chat-day, lets build merge them with what is
// new and writes the result, all in one transaction.
func (s *Store) WriteCounterDay(
	ctx context.Context, day time.Time, chatID int64, build func(stored map[string][]byte) CounterDay,
) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		a := &AnalyticsTx{tx}
		kinds := []string{SketchCMS, SketchTopK, SketchAuthors}
		stored := map[string][]byte{}
		for _, kind := range kinds {
			data, err := queryOne(ctx, a, pgx.RowTo[[]byte],
				"SELECT data FROM sketches WHERE day = $1::date AND chat_id = $2 AND kind = $3 FOR UPDATE",
				day, chatID, kind)
			if err != nil {
				return err
			}
			if data != nil {
				stored[kind] = data
			}
		}
		write := build(stored)
		for _, kind := range kinds {
			if _, err := a.exec(ctx, `INSERT INTO sketches (day, chat_id, kind, data) VALUES ($1::date, $2, $3, $4)
				ON CONFLICT (day, chat_id, kind) DO UPDATE SET data = EXCLUDED.data`,
				day, chatID, kind, write.Sketches[kind]); err != nil {
				return err
			}
		}
		if _, err := a.exec(ctx, "DELETE FROM term_daily WHERE day = $1::date AND chat_id = $2", day, chatID); err != nil {
			return err
		}
		if _, err := a.exec(ctx, `INSERT INTO term_daily (day, chat_id, term, count)
			SELECT $1::date, $2, t.term, t.cnt FROM unnest($3::text[], $4::int4[]) AS t(term, cnt)
			ON CONFLICT (day, chat_id, term) DO UPDATE SET count = EXCLUDED.count`,
			day, chatID, write.Terms, write.Counts); err != nil {
			return err
		}
		_, err := a.exec(ctx, `INSERT INTO chat_daily (day, chat_id, messages, authors, replies, views, forwards, reactions)
			VALUES ($1::date, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (day, chat_id) DO UPDATE SET
				messages = chat_daily.messages + EXCLUDED.messages,
				authors = GREATEST(chat_daily.authors, EXCLUDED.authors),
				replies = chat_daily.replies + EXCLUDED.replies,
				views = chat_daily.views + EXCLUDED.views,
				forwards = chat_daily.forwards + EXCLUDED.forwards,
				reactions = chat_daily.reactions + EXCLUDED.reactions`,
			day, chatID, write.Messages, write.Authors, write.Replies, write.Views, write.Forwards, write.Reactions)

		return err
	})
}

// FillChatDaily writes the missing chat_daily lines of the span from the messages themselves.
func (s *Store) FillChatDaily(ctx context.Context, from, until time.Time) (int64, error) {
	return s.exec(ctx, `INSERT INTO chat_daily (day, chat_id, messages, authors, replies, views, forwards, reactions)
		SELECT (m.date AT TIME ZONE 'UTC')::date, m.chat_id,
			count(*)::int4,
			count(DISTINCT m.sender_id)::int4,
			(count(*) FILTER (WHERE m.reply_to IS NOT NULL))::int4,
			COALESCE(sum(m.views), 0)::int8,
			COALESCE(sum(m.forwards), 0)::int8,
			COALESCE(sum(m.reactions_total), 0)::int8
		FROM messages m
		WHERE m.date >= $1 AND m.date < $2 AND m.deleted_at IS NULL AND m.service IS NULL
		GROUP BY 1, 2
		ON CONFLICT (day, chat_id) DO NOTHING`, from.UTC(), until.UTC())
}

// RollUpTerms rebuilds one period of term_rollups, keeping the most frequent terms per chat.
func (s *Store) RollUpTerms(ctx context.Context, grain string, start, end time.Time, keep int) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM term_rollups WHERE grain = $1 AND period = $2::date",
			grain, start); err != nil {
			return fmt.Errorf("delete the roll-up: %w", err)
		}
		_, err := tx.Exec(ctx, `INSERT INTO term_rollups (grain, period, chat_id, term, count)
			SELECT $1::text, $2::date, ranked.chat_id, ranked.term, ranked.total
			FROM (
				SELECT chat_id, term, sum(count)::int4 AS total,
					row_number() OVER (PARTITION BY chat_id ORDER BY sum(count) DESC, term) AS rank
				FROM term_daily
				WHERE day >= $2::date AND day < $3::date
				GROUP BY chat_id, term
			) ranked
			WHERE ranked.rank <= $4`, grain, start, end, int64(keep))

		return err
	})
}
