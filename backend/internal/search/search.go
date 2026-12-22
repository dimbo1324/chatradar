// Package search finds messages: by words, by similar spelling and by meaning, merged into one list.
package search

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dimbo1324/chatradar/backend/internal/bus"
	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/store"
	"github.com/dimbo1324/chatradar/backend/internal/text"
)

// Filter narrows a search. An empty field does not narrow it.
type Filter struct {
	From, To time.Time
	Chats    []int64
	Tags     []string
	Types    []string // Of media, or "link" and "text".
	// SkipLocal leaves out the chats only a local model may read.
	SkipLocal bool
}

// Hit is one found message.
type Hit struct {
	ChatID    int64     `json:"chat_id"`
	ChatTitle string    `json:"chat_title"`
	MsgID     int64     `json:"msg_id"`
	Date      time.Time `json:"date"`
	Snippet   string    `json:"snippet"`
	Link      string    `json:"link"`
	Copies    int       `json:"copies"`
	Score     float64   `json:"score"`
}

// Page is a part of the results.
type Page struct {
	Hits []Hit `json:"hits"`
	More bool  `json:"more"`
	// Degraded means that the search by meaning did not work, only the one by words.
	Degraded bool `json:"degraded"`
}

// Searcher searches the index.
type Searcher struct {
	db  *pgxpool.Pool
	bus *bus.Bus
	log *slog.Logger
}

// New returns a searcher. The enricher makes the vectors of questions, over the bus.
func New(db *pgxpool.Pool, b *bus.Bus, log *slog.Logger) *Searcher {
	return &Searcher{db: db, bus: b, log: log}
}

const (
	perList    = 100 // Candidates of each list.
	fewResults = 10  // With fewer found by words, look for misspellings as well.
	rrfK       = 60
)

// Limits of a page.
const (
	DefaultLimit = 10
	MaxLimit     = 50
)

type key struct{ chatID, msgID int64 }

// Search understands "phrases", -exclusions and OR. An empty question lists the latest messages.
func (s *Searcher) Search(ctx context.Context, question string, f Filter, limit, offset int) (Page, error) {
	question = strings.TrimSpace(question)
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit, offset = min(limit, MaxLimit), max(offset, 0)
	if question == "" {
		return s.latest(ctx, f, limit, offset)
	}

	byWords, err := s.words(ctx, question, f)
	if err != nil {
		return Page{}, fmt.Errorf("search by words: %w", err)
	}
	lists := [][]key{byWords}
	plain := !strings.ContainsAny(question, `"-`)
	if len(byWords) < fewResults && plain {
		similar, err := s.spelling(ctx, question, f)
		if err != nil {
			return Page{}, fmt.Errorf("search by spelling: %w", err)
		}
		lists = append(lists, similar)
	}
	page := Page{Hits: []Hit{}}
	if plain { // A meaning cannot exclude a word or hold a phrase.
		byMeaning, err := s.meaning(ctx, question, f)
		if err != nil {
			if ctx.Err() != nil {
				return Page{}, ctx.Err()
			}
			s.log.Warn("search by meaning is off", "error", err)
			page.Degraded = true
		}
		lists = append(lists, byMeaning)
	}

	found, scores := merge(lists)
	found, copies, err := s.collapse(ctx, found)
	if err != nil {
		return Page{}, err
	}
	page.More = len(found) > offset+limit
	found = found[min(offset, len(found)):min(offset+limit, len(found))]
	page.Hits, err = s.load(ctx, found, question)
	for i := range page.Hits {
		h := &page.Hits[i]
		h.Score, h.Copies = scores[key{h.ChatID, h.MsgID}], copies[key{h.ChatID, h.MsgID}]
	}
	return page, err
}

// merge joins ranked lists by Reciprocal Rank Fusion: a place in a list matters, not its incomparable score.
func merge(lists [][]key) ([]key, map[key]float64) {
	scores := map[key]float64{}
	for _, list := range lists {
		for rank, k := range list {
			scores[k] += 1 / float64(rrfK+rank+1)
		}
	}
	found := slices.SortedFunc(maps.Keys(scores), func(a, b key) int {
		return cmp.Or(cmp.Compare(scores[b], scores[a]), cmp.Compare(b.msgID, a.msgID), cmp.Compare(a.chatID, b.chatID))
	})
	return found, scores
}

// query builds the conditions of a filter with numbered arguments.
type query struct{ args []any }

func (q *query) arg(v any) string {
	q.args = append(q.args, v)
	return fmt.Sprintf("$%d", len(q.args))
}

func (q *query) where(f Filter) string {
	parts := []string{"m.deleted_at IS NULL", "m.service IS NULL"}
	if !f.From.IsZero() {
		parts = append(parts, "m.date >= "+q.arg(f.From))
	}
	if !f.To.IsZero() {
		parts = append(parts, "m.date < "+q.arg(f.To))
	}
	if len(f.Chats) > 0 {
		parts = append(parts, "m.chat_id = ANY("+q.arg(f.Chats)+")")
	}
	if len(f.Tags) > 0 {
		parts = append(parts, "m.chat_id IN (SELECT chat_id FROM chats WHERE tags && "+q.arg(f.Tags)+")")
	}
	if f.SkipLocal {
		// A chat without an entry is private too.
		parts = append(parts, "m.chat_id IN (SELECT chat_id FROM chats WHERE NOT local_only AND chat_id IS NOT NULL)")
	}
	if len(f.Types) > 0 {
		var kinds []string
		if slices.Contains(f.Types, "link") {
			kinds = append(kinds, "EXISTS (SELECT 1 FROM message_links ml WHERE ml.chat_id = m.chat_id AND ml.msg_id = m.msg_id)")
		}
		if slices.Contains(f.Types, "text") {
			kinds = append(kinds, "NOT EXISTS (SELECT 1 FROM message_media mm WHERE mm.chat_id = m.chat_id AND mm.msg_id = m.msg_id)")
		}
		kinds = append(kinds, "EXISTS (SELECT 1 FROM message_media mm WHERE mm.chat_id = m.chat_id AND mm.msg_id = m.msg_id"+
			" AND mm.type = ANY("+q.arg(f.Types)+"))")
		parts = append(parts, "("+strings.Join(kinds, " OR ")+")")
	}
	return strings.Join(parts, " AND ")
}

// configs are the text-search configurations by the language of a message, as in the column tsv.
var configs = []struct{ lang, config string }{{"ru", "russian"}, {"es", "spanish"}, {"en", "english"}}

func (s *Searcher) words(ctx context.Context, question string, f Filter) ([]key, error) {
	var q query
	where := q.where(f)
	arg := q.arg(question)
	var matches, langs []string
	rank := "CASE m.lang"
	for _, c := range configs {
		tsquery := fmt.Sprintf("websearch_to_tsquery('%s', %s)", c.config, arg)
		matches = append(matches, fmt.Sprintf("(m.lang = '%s' AND m.tsv @@ %s)", c.lang, tsquery))
		langs = append(langs, "'"+c.lang+"'")
		rank += fmt.Sprintf(" WHEN '%s' THEN ts_rank_cd(m.tsv, %s, 1)", c.lang, tsquery)
	}
	simple := fmt.Sprintf("websearch_to_tsquery('simple', %s)", arg)
	matches = append(matches, fmt.Sprintf("(m.lang NOT IN (%s) AND m.tsv @@ %s)", strings.Join(langs, ", "), simple))
	rank += fmt.Sprintf(" ELSE ts_rank_cd(m.tsv, %s, 1) END", simple)

	return s.keys(ctx, s.db, fmt.Sprintf(`SELECT m.chat_id, m.msg_id FROM messages m WHERE %s AND (%s)
		ORDER BY %s DESC, m.date DESC LIMIT %d`, where, strings.Join(matches, " OR "), rank, perList), q.args)
}

func (s *Searcher) spelling(ctx context.Context, question string, f Filter) ([]key, error) {
	if len([]rune(question)) < 4 {
		return nil, nil
	}
	var q query
	where, arg := q.where(f), q.arg(question)
	return s.keys(ctx, s.db, fmt.Sprintf(`SELECT m.chat_id, m.msg_id FROM messages m WHERE %s AND %s <%% m.text
		ORDER BY word_similarity(%s, m.text) DESC, m.date DESC LIMIT %d`, where, arg, arg, perList), q.args)
}

func (s *Searcher) meaning(ctx context.Context, question string, f Filter) ([]key, error) {
	vector, err := s.embed(ctx, question)
	if err != nil {
		return nil, err
	}
	const closeEnough = 0.45 // Cosine. Below it bge-m3 sees only the same language, not the same meaning.
	var found []key
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// With a filter the index must go on until enough rows pass it.
		if _, err := tx.Exec(ctx, `SET LOCAL hnsw.iterative_scan = 'relaxed_order'`); err != nil {
			return err
		}
		var q query
		where, arg := q.where(f), q.arg(store.Vector(vector))
		found, err = s.keys(ctx, tx, fmt.Sprintf(`SELECT chat_id, msg_id FROM (
				SELECT e.chat_id, e.msg_id, e.vec <=> %s::halfvec AS distance
				FROM embeddings e JOIN messages m USING (chat_id, msg_id)
				WHERE %s ORDER BY distance LIMIT %d
			) nearest WHERE distance < %g ORDER BY distance`, arg, where, perList, 1-closeEnough), q.args)
		return err
	})
	return found, err
}

func (s *Searcher) embed(ctx context.Context, question string) ([]float32, error) {
	var reply event.EmbedReply
	err := s.bus.Request(ctx, event.RPCEmbed, event.EmbedRequest{Texts: []string{question}}, &reply, 10*time.Second)
	if err != nil {
		return nil, err
	}
	if reply.Error != "" || len(reply.Vectors) != 1 {
		return nil, fmt.Errorf("the enricher answered %q", reply.Error)
	}
	return reply.Vectors[0], nil
}

func (s *Searcher) keys(ctx context.Context, db store.DB, sql string, args []any) ([]key, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (key, error) {
		var k key
		err := row.Scan(&k.chatID, &k.msgID)
		return k, err
	})
}

// collapse leaves the best of the copies of one text and counts the copies in the whole index.
func (s *Searcher) collapse(ctx context.Context, found []key) ([]key, map[key]int, error) {
	copies := map[key]int{}
	if len(found) == 0 {
		return found, copies, nil
	}
	chatIDs, msgIDs := split(found)
	rows, err := s.db.Query(ctx, `
		SELECT k.chat_id, k.msg_id, coalesce(d.first_chat_id, k.chat_id), coalesce(d.first_msg_id, k.msg_id),
			(SELECT count(*) FROM duplicates o WHERE o.first_chat_id = coalesce(d.first_chat_id, k.chat_id)
				AND o.first_msg_id = coalesce(d.first_msg_id, k.msg_id))
		FROM unnest($1::bigint[], $2::bigint[]) AS k (chat_id, msg_id)
		LEFT JOIN duplicates d ON d.chat_id = k.chat_id AND d.msg_id = k.msg_id`, chatIDs, msgIDs)
	if err != nil {
		return nil, nil, fmt.Errorf("copies: %w", err)
	}
	var (
		k, first key
		count    int
		firsts   = map[key]key{}
	)
	_, err = pgx.ForEachRow(rows, []any{&k.chatID, &k.msgID, &first.chatID, &first.msgID, &count}, func() error {
		firsts[k], copies[k] = first, count
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("copies: %w", err)
	}
	taken := map[key]bool{}
	unique := slices.DeleteFunc(found, func(k key) bool {
		again := taken[firsts[k]]
		taken[firsts[k]] = true
		return again
	})
	return unique, copies, nil
}

func split(keys []key) (chatIDs, msgIDs []int64) {
	for _, k := range keys {
		chatIDs, msgIDs = append(chatIDs, k.chatID), append(msgIDs, k.msgID)
	}
	return chatIDs, msgIDs
}

func (s *Searcher) latest(ctx context.Context, f Filter, limit, offset int) (Page, error) {
	var q query
	where := q.where(f)
	found, err := s.keys(ctx, s.db, fmt.Sprintf(`SELECT m.chat_id, m.msg_id FROM messages m WHERE %s
		ORDER BY m.date DESC, m.msg_id DESC LIMIT %d OFFSET %d`, where, limit+1, offset), q.args)
	if err != nil {
		return Page{}, err
	}
	page := Page{More: len(found) > limit}
	page.Hits, err = s.load(ctx, found[:min(limit, len(found))], "")
	return page, err
}

// load reads the found messages in their order, each with the fragment that answers the question.
func (s *Searcher) load(ctx context.Context, found []key, question string) ([]Hit, error) {
	hits := []Hit{}
	if len(found) == 0 {
		return hits, nil
	}
	chatIDs, msgIDs := split(found)
	rows, err := s.db.Query(ctx, `
		SELECT m.chat_id, coalesce(c.title, ''), m.msg_id, m.date, coalesce(m.link, ''),
			CASE WHEN $3 = '' OR length(body) <= 400 THEN left(body, 1000) ELSE ts_headline(
				CASE m.lang WHEN 'ru' THEN 'russian'::regconfig WHEN 'es' THEN 'spanish'::regconfig
					WHEN 'en' THEN 'english'::regconfig ELSE 'simple'::regconfig END,
				body,
				CASE m.lang WHEN 'ru' THEN websearch_to_tsquery('russian', $3)
					WHEN 'es' THEN websearch_to_tsquery('spanish', $3)
					WHEN 'en' THEN websearch_to_tsquery('english', $3) ELSE websearch_to_tsquery('simple', $3) END,
				'StartSel="", StopSel="", MaxFragments=2, MaxWords=35, MinWords=15, FragmentDelimiter=" … "'
			) END
		FROM unnest($1::bigint[], $2::bigint[]) WITH ORDINALITY AS k (chat_id, msg_id, place)
		JOIN messages m ON m.chat_id = k.chat_id AND m.msg_id = k.msg_id
		LEFT JOIN chats c ON c.chat_id = m.chat_id
		CROSS JOIN LATERAL (SELECT left(concat_ws(' ', nullif(m.text, ''), nullif(m.media_text, ''),
			nullif(m.link_text, '')), 20000) AS body) t
		ORDER BY k.place`, chatIDs, msgIDs, question)
	if err != nil {
		return nil, fmt.Errorf("load messages: %w", err)
	}
	var h Hit
	_, err = pgx.ForEachRow(rows, []any{&h.ChatID, &h.ChatTitle, &h.MsgID, &h.Date, &h.Link, &h.Snippet}, func() error {
		h.Snippet = text.Cut(text.Line(h.Snippet), 500)
		hits = append(hits, h)
		return nil
	})
	return hits, err
}
