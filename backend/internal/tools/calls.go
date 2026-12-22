package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dimbo1324/chatradar/backend/internal/chats"
	"github.com/dimbo1324/chatradar/backend/internal/digest"
	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/hot"
	"github.com/dimbo1324/chatradar/backend/internal/period"
	"github.com/dimbo1324/chatradar/backend/internal/search"
	"github.com/dimbo1324/chatradar/backend/internal/text"
)

func (r *Registry) listSources(ctx context.Context, c Caller, _ struct{}) (Result, error) {
	all, err := chats.List(ctx, r.db)
	if err != nil {
		return Result{}, err
	}
	rows, err := r.db.Query(ctx, `SELECT chat_id, min(date), max(date) FROM messages GROUP BY chat_id`)
	if err != nil {
		return Result{}, err
	}
	var (
		dates       = map[int64][2]string{}
		id          int64
		first, last time.Time
	)
	_, err = pgx.ForEachRow(rows, []any{&id, &first, &last}, func() error {
		dates[id] = [2]string{first.In(r.loc).Format(time.DateOnly), last.In(r.loc).Format(time.DateOnly)}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	type source struct {
		ID       int64    `json:"id"`
		Title    string   `json:"title"`
		Username string   `json:"username,omitempty"`
		Kind     string   `json:"kind"`
		Tags     []string `json:"tags"`
		Messages int64    `json:"messages"`
		First    string   `json:"first"`
		Last     string   `json:"last"`
	}
	out := []source{}
	for _, chat := range all {
		if c.sees(chat) {
			d := dates[*chat.ChatID]
			out = append(out, source{*chat.ChatID, chat.Title, chat.Username, chat.Kind, chat.Tags, chat.Messages, d[0], d[1]})
		}
	}
	return Result{Value: out}, nil
}

func (r *Registry) resolvePeriod(_ context.Context, _ Caller, a struct {
	Text string `json:"text"`
}) (Result, error) {
	p, err := period.Parse(a.Text, time.Now().In(r.loc))
	if err != nil {
		return Result{}, wrong("%v", err)
	}
	return Result{Value: p}, nil
}

func (r *Registry) searchMessages(ctx context.Context, c Caller, a struct {
	Query  string   `json:"query"`
	Period string   `json:"period"`
	Chats  []string `json:"chats"`
	Tags   []string `json:"tags"`
	Types  []string `json:"types"`
	Limit  int      `json:"limit"`
	Offset int      `json:"offset"`
}) (Result, error) {
	f, err := r.filter(ctx, c, a.Period, a.Chats)
	if err != nil {
		return Result{}, err
	}
	f.Tags, f.Types = a.Tags, a.Types
	if a.Limit <= 0 {
		a.Limit = 15
	}
	page, err := r.search.Search(ctx, a.Query, f, a.Limit, a.Offset)
	if err != nil {
		return Result{}, err
	}
	return Result{
		Value: map[string]any{"messages": r.view(page.Hits), "more": page.More},
		Hits:  page.Hits,
	}, nil
}

type messageRef struct {
	Chat  string `json:"chat"`
	MsgID int64  `json:"msg_id"`
}

func (r *Registry) one(ctx context.Context, c Caller, ref messageRef) (int64, search.Filter, error) {
	f := search.Filter{SkipLocal: c.SkipLocal}
	ids, err := r.resolve(ctx, c, []string{ref.Chat})
	if err != nil {
		return 0, f, err
	}
	if len(ids) != 1 {
		return 0, f, wrong("%q fits %d chats: give the id", ref.Chat, len(ids))
	}
	return ids[0], f, nil
}

func (r *Registry) getContext(ctx context.Context, c Caller, a struct {
	messageRef
	Before *int `json:"before"`
	After  *int `json:"after"`
}) (Result, error) {
	chatID, f, err := r.one(ctx, c, a.messageRef)
	if err != nil {
		return Result{}, err
	}
	count := func(n *int) int {
		if n == nil {
			return 10
		}
		return max(0, min(*n, 30))
	}
	hits, err := r.search.Around(ctx, chatID, a.MsgID, count(a.Before), count(a.After), f)
	return Result{Value: r.view(hits), Hits: hits}, err
}

func (r *Registry) getThread(ctx context.Context, c Caller, a messageRef) (Result, error) {
	chatID, f, err := r.one(ctx, c, a)
	if err != nil {
		return Result{}, err
	}
	hits, err := r.search.Thread(ctx, chatID, a.MsgID, f)
	return Result{Value: r.view(hits), Hits: hits}, err
}

func (r *Registry) getMessage(ctx context.Context, c Caller, a messageRef) (Result, error) {
	chatID, f, err := r.one(ctx, c, a)
	if err != nil {
		return Result{}, err
	}
	m, err := r.search.Message(ctx, chatID, a.MsgID, f)
	if err != nil {
		return Result{}, err
	}
	for i := range m.Pages {
		m.Pages[i].Text = text.Mask(m.Pages[i].Text)
	}
	return Result{
		Value: map[string]any{
			"cite": Cite(m.ChatID, m.MsgID), "chat": m.ChatTitle, "date": m.Date.In(r.loc).Format("2006-01-02 15:04"),
			"text": text.Mask(m.Text), "media_type": m.MediaType, "media_text": text.Mask(m.MediaText), "pages": m.Pages,
		},
		Hits: []search.Hit{m.Hit},
	}, nil
}

type bucket struct {
	Key      string `json:"key"`
	Messages int64  `json:"messages"`
	Authors  int64  `json:"authors"`
}

// count groups messages. word, when it is not empty, leaves only the messages with it.
func (r *Registry) count(ctx context.Context, f search.Filter, groupBy, word string) (Result, error) {
	var key string
	switch groupBy {
	case "", "day", "week", "month":
		if groupBy == "" {
			groupBy = "day"
		}
		key = fmt.Sprintf(`to_char(date_trunc('%s', m.date AT TIME ZONE $6::text), 'YYYY-MM-DD')`, groupBy)
	case "chat":
		key = `coalesce(max(c.title), '') || ' (' || m.chat_id || ')'`
	default:
		return Result{}, wrong("group_by: day, week, month or chat")
	}
	group := key
	if groupBy == "chat" {
		group = "m.chat_id"
	}
	var from, to *time.Time
	if !f.From.IsZero() {
		from, to = &f.From, &f.To
	}
	rows, err := r.db.Query(ctx, `SELECT `+key+` AS key, count(*), count(DISTINCT m.sender_id)
		FROM messages m LEFT JOIN chats c ON c.chat_id = m.chat_id
		WHERE m.deleted_at IS NULL AND m.service IS NULL
			AND ($1::timestamptz IS NULL OR m.date >= $1) AND ($2::timestamptz IS NULL OR m.date < $2)
			AND (coalesce(cardinality($3::bigint[]), 0) = 0 OR m.chat_id = ANY($3))
			AND (NOT $4::bool OR NOT coalesce(c.local_only, true))
			AND ($5 = '' OR m.tsv @@ phraseto_tsquery('russian', $5) OR m.tsv @@ phraseto_tsquery('spanish', $5)
				OR m.tsv @@ phraseto_tsquery('english', $5) OR m.tsv @@ phraseto_tsquery('simple', $5))
			AND $6 <> ''
		GROUP BY `+group+` ORDER BY 1 DESC LIMIT 400`,
		from, to, f.Chats, f.SkipLocal, word, r.loc.String())
	if err != nil {
		return Result{}, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (bucket, error) {
		var b bucket
		err := row.Scan(&b.Key, &b.Messages, &b.Authors)
		return b, err
	})
	return Result{Value: out}, err
}

func (r *Registry) messageStats(ctx context.Context, c Caller, a struct {
	Period  string   `json:"period"`
	Chats   []string `json:"chats"`
	GroupBy string   `json:"group_by"`
}) (Result, error) {
	f, err := r.filter(ctx, c, a.Period, a.Chats)
	if err != nil {
		return Result{}, err
	}
	return r.count(ctx, f, a.GroupBy, "")
}

func (r *Registry) topicTimeline(ctx context.Context, c Caller, a struct {
	Query   string   `json:"query"`
	Period  string   `json:"period"`
	Chats   []string `json:"chats"`
	GroupBy string   `json:"group_by"`
}) (Result, error) {
	if strings.TrimSpace(a.Query) == "" {
		return Result{}, wrong("query is empty")
	}
	f, err := r.filter(ctx, c, a.Period, a.Chats)
	if err != nil {
		return Result{}, err
	}
	if a.GroupBy == "" {
		a.GroupBy = "week"
	}
	return r.count(ctx, f, a.GroupBy, a.Query)
}

func (r *Registry) hotTopics(ctx context.Context, c Caller, a struct {
	Period string   `json:"period"`
	Chats  []string `json:"chats"`
	Limit  int      `json:"limit"`
}) (Result, error) {
	if a.Period == "" {
		a.Period = "week"
	}
	f, err := r.filter(ctx, c, a.Period, a.Chats)
	if err != nil {
		return Result{}, err
	}
	if a.Limit <= 0 || a.Limit > 20 {
		a.Limit = 10
	}
	items, err := hot.Find(ctx, r.db, hot.Query{
		From: f.From, To: f.To, Chats: f.Chats, SkipLocal: f.SkipLocal, Limit: a.Limit,
	})
	if err != nil {
		return Result{}, err
	}
	type topic struct {
		Cite     string       `json:"cite"`
		Chat     string       `json:"chat"`
		Title    string       `json:"first_message"`
		Score    float64      `json:"score"`
		Features hot.Features `json:"features"`
	}
	var (
		topics = []topic{}
		hits   []search.Hit
	)
	for _, i := range items {
		topics = append(topics, topic{Cite(i.ChatID, i.MsgID), i.ChatTitle, text.Mask(i.Title), i.Score, i.Features})
		hits = append(hits, search.Hit{
			ChatID: i.ChatID, ChatTitle: i.ChatTitle, MsgID: i.MsgID, Date: i.Date, Snippet: i.Title, Link: i.Link, Score: i.Score,
		})
	}
	return Result{Value: topics, Hits: hits}, nil
}

func (r *Registry) listDigests(ctx context.Context, c Caller, a struct {
	Status string `json:"status"`
}) (Result, error) {
	if c.SkipLocal && a.Status != digest.Published {
		// A draft may retell a private chat. What is published everybody can read.
		if a.Status != "" {
			return Result{}, wrong("only published digests can be read here")
		}
		a.Status = digest.Published
	}
	list, err := digest.List(ctx, r.db, a.Status)
	return Result{Value: list}, err
}

func (r *Registry) draftDigest(ctx context.Context, _ Caller, a struct {
	Period string `json:"period"`
}) (Result, error) {
	p, err := period.Parse(a.Period, time.Now().In(r.loc))
	if err != nil {
		return Result{}, wrong("%v", err)
	}
	if err := r.bus.Publish(ctx, event.JobDigestBuild, event.PeriodJob{From: p.From, To: p.To}); err != nil {
		return Result{}, err
	}
	return Result{Value: map[string]string{"status": "requested: the owner will get the draft in the bot"}}, nil
}
