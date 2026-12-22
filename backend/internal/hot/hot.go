// Package hot ranks the discussions and posts of a period.
package hot

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dimbo1324/chatradar/backend/internal/store"
	"github.com/dimbo1324/chatradar/backend/internal/text"
)

// Query chooses what to rank.
type Query struct {
	From, To  time.Time
	Chats     []int64
	Tags      []string
	SkipLocal bool // Leave out the chats only a local model may read.
	Limit     int
}

// Features are the numbers behind a score.
type Features struct {
	Msgs      int     `json:"msgs"`
	Authors   int     `json:"authors"`
	Replies   int     `json:"replies"`
	Views     int     `json:"views"`
	Forwards  int     `json:"forwards"`
	Reactions int     `json:"reactions"`
	Chats     int     `json:"chats"` // How many chats carry a copy.
	Trend     float64 `json:"trend"` // How far its words are above their own norm.
	Relevance float64 `json:"relevance"`
}

// Item is a discussion, named by its first message, or a single post.
type Item struct {
	Rank      int       `json:"rank"`
	ChatID    int64     `json:"chat_id"`
	ChatTitle string    `json:"chat_title"`
	MsgID     int64     `json:"msg_id"`
	Date      time.Time `json:"date"`
	Link      string    `json:"link"`
	Title     string    `json:"title"`
	Score     float64   `json:"score"`
	Features  Features  `json:"features"`

	Public    bool `json:"-"` // The chat has an address everybody can open.
	LocalOnly bool `json:"-"`
	topicID   int64
}

func (f Features) score() float64 {
	ln := func(n int) float64 { return math.Log1p(float64(max(n, 0))) }
	return 1.0*ln(f.Msgs) +
		1.5*ln(f.Authors) +
		1.0*ln(f.Replies) +
		0.05*ln(f.Views) + // Views are thousands where replies are tens.
		0.5*ln(f.Forwards) +
		0.5*ln(f.Reactions) +
		1.0*float64(max(f.Chats-1, 0)) +
		1.0*math.Log1p(max(f.Trend, 0)) +
		2.0*max(f.Relevance, 0)
}

// Find returns the hottest items, not too many of one chat or of one topic.
func Find(ctx context.Context, db store.DB, q Query) ([]Item, error) {
	trends, err := trends(ctx, db, q.From, q.To)
	if err != nil {
		return nil, fmt.Errorf("trends: %w", err)
	}
	items, err := candidates(ctx, db, q)
	if err != nil {
		return nil, fmt.Errorf("candidates: %w", err)
	}
	for i := range items {
		item := &items[i]
		for _, term := range text.Terms(item.Title) {
			item.Features.Trend = max(item.Features.Trend, trends[term])
		}
		item.Score = item.Features.score()
		item.Title = text.Cut(text.Line(item.Title), 160)
	}
	return choose(items, q.Limit), nil
}

func choose(items []Item, limit int) []Item {
	const perChat, perTopic = 3, 2
	slices.SortStableFunc(items, func(a, b Item) int { return cmp.Compare(b.Score, a.Score) })
	chats, topics := map[int64]int{}, map[int64]int{}
	chosen := []Item{}
	for _, item := range items {
		if len(chosen) == limit {
			break
		}
		if chats[item.ChatID] == perChat || item.topicID != 0 && topics[item.topicID] == perTopic {
			continue
		}
		chats[item.ChatID]++
		topics[item.topicID]++
		item.Rank = len(chosen) + 1
		chosen = append(chosen, item)
	}
	return chosen
}

func candidates(ctx context.Context, db store.DB, q Query) ([]Item, error) {
	rows, err := db.Query(ctx, `
		WITH allowed AS (
			SELECT chat_id, title, username, local_only FROM chats
			WHERE chat_id IS NOT NULL AND NOT removed AND (NOT $5 OR NOT local_only)
				AND (cardinality($3::bigint[]) = 0 OR chat_id = ANY($3))
				AND (cardinality($4::text[]) = 0 OR tags && $4)
		), period AS (
			SELECT m.chat_id, m.msg_id, m.sender_id, m.reply_to, m.views, m.forwards, m.reactions, t.root_id,
				coalesce((SELECT max(r.score) FROM relevance r
					WHERE r.chat_id = m.chat_id AND r.msg_id = m.msg_id), 0) AS relevance
			FROM messages m JOIN allowed USING (chat_id)
			LEFT JOIN thread_members t ON t.chat_id = m.chat_id AND t.msg_id = m.msg_id
			WHERE m.date >= $1 AND m.date < $2 AND m.deleted_at IS NULL AND m.service IS NULL
		), groups AS (
			SELECT chat_id, root_id, count(*) AS msgs, count(DISTINCT sender_id) AS authors, count(reply_to) AS replies,
				max(views) AS views, sum(forwards) AS forwards, sum(reactions) AS reactions, max(relevance) AS relevance
			FROM period WHERE root_id IS NOT NULL GROUP BY chat_id, root_id HAVING count(*) >= 3
			UNION ALL
			(SELECT chat_id, msg_id, 1, 1, 0, views, forwards, reactions, relevance
			FROM period p WHERE root_id IS NULL AND NOT EXISTS (
				SELECT 1 FROM duplicates d WHERE d.chat_id = p.chat_id AND d.msg_id = p.msg_id)
			ORDER BY forwards + reactions DESC, views DESC LIMIT 500)
		)
		SELECT g.chat_id, a.title, g.root_id, m.date, coalesce(m.link, ''), left(concat_ws(' ', m.text, m.media_text), 1000),
			g.msgs, g.authors, g.replies, g.views, g.forwards, g.reactions,
			1 + (SELECT count(DISTINCT d.chat_id) FROM duplicates d
				WHERE d.first_chat_id = g.chat_id AND d.first_msg_id = g.root_id AND d.chat_id <> g.chat_id),
			g.relevance::float8, a.username <> '', a.local_only,
			coalesce((SELECT max(topic_id) FROM message_topics mt
				WHERE mt.chat_id = g.chat_id AND mt.msg_id = g.root_id), 0)
		FROM groups g
		JOIN allowed a USING (chat_id)
		JOIN messages m ON m.chat_id = g.chat_id AND m.msg_id = g.root_id
		WHERE length(m.text) + length(m.media_text) >= 15`,
		q.From, q.To, list(q.Chats), list(q.Tags), q.SkipLocal)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Item, error) {
		var i Item
		f := &i.Features
		err := row.Scan(&i.ChatID, &i.ChatTitle, &i.MsgID, &i.Date, &i.Link, &i.Title, &f.Msgs, &f.Authors, &f.Replies,
			&f.Views, &f.Forwards, &f.Reactions, &f.Chats, &f.Relevance, &i.Public, &i.LocalOnly, &i.topicID)
		return i, err
	})
}

// list keeps a nil slice from becoming NULL.
func list[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// trends compares the terms of a period with the eight periods of the same length before it. The word "bank" is
// not hot in a chat about banks: only a deviation from its own norm counts.
func trends(ctx context.Context, db store.DB, from, to time.Time) (map[string]float64, error) {
	days := max(1, int(math.Round(to.Sub(from).Hours()/24)))
	rows, err := db.Query(ctx, `
		WITH now AS (
			SELECT term, sum(count)::float8 AS n FROM term_daily WHERE day >= $1::date AND day <= $2::date
			GROUP BY term HAVING sum(count) >= 5
		), past AS (
			SELECT term, sum(count)::float8 AS n FROM term_daily JOIN now USING (term)
			WHERE day < $1::date AND day >= $1::date - 8 * $3::int
			GROUP BY term, ($1::date - day - 1) / $3::int
		), norm AS (
			SELECT term, sum(n) / 8 AS mean, sum(n * n) / 8 AS squares FROM past GROUP BY term
		)
		SELECT now.term,
			(now.n - coalesce(mean, 0)) / (sqrt(greatest(coalesce(squares - mean * mean, 0), 0)) + 1) AS z
		FROM now LEFT JOIN norm USING (term) ORDER BY z DESC LIMIT 1000`,
		from.Format(time.DateOnly), to.Format(time.DateOnly), days)
	if err != nil {
		return nil, err
	}
	var (
		out  = map[string]float64{}
		term string
		z    float64
	)
	_, err = pgx.ForEachRow(rows, []any{&term, &z}, func() error {
		out[term] = z
		return nil
	})
	return out, err
}
