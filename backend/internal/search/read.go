package search

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/dimbo1324/chatradar/backend/internal/text"
)

// ErrNotFound means that the message is not in the index, or that the caller may not read its chat.
var ErrNotFound = errors.New("сообщение не найдено")

// Around returns a message with its neighbours, oldest first.
func (s *Searcher) Around(ctx context.Context, chatID, msgID int64, before, after int, f Filter) ([]Hit, error) {
	f.Chats = []int64{chatID}
	var q query
	where, id := q.where(f), q.arg(msgID)
	found, err := s.keys(ctx, s.db, fmt.Sprintf(`
		(SELECT m.chat_id, m.msg_id FROM messages m WHERE %[1]s AND m.msg_id <= %[2]s ORDER BY m.msg_id DESC LIMIT %[3]d)
		UNION ALL
		(SELECT m.chat_id, m.msg_id FROM messages m WHERE %[1]s AND m.msg_id > %[2]s ORDER BY m.msg_id LIMIT %[4]d)
		ORDER BY msg_id`, where, id, min(before, MaxLimit)+1, min(after, MaxLimit)), q.args)
	if err != nil {
		return nil, err
	}
	return s.required(ctx, found)
}

// Thread returns the discussion a message belongs to, oldest first.
func (s *Searcher) Thread(ctx context.Context, chatID, msgID int64, f Filter) ([]Hit, error) {
	f.Chats = []int64{chatID}
	var q query
	where, id := q.where(f), q.arg(msgID)
	found, err := s.keys(ctx, s.db, fmt.Sprintf(`
		SELECT m.chat_id, m.msg_id FROM thread_members t JOIN messages m USING (chat_id, msg_id)
		WHERE %s AND t.root_id = (SELECT r.root_id FROM thread_members r WHERE r.chat_id = m.chat_id AND r.msg_id = %s)
		ORDER BY m.msg_id LIMIT %d`, where, id, MaxLimit), q.args)
	if err != nil {
		return nil, err
	}
	return s.required(ctx, found)
}

func (s *Searcher) required(ctx context.Context, found []key) ([]Hit, error) {
	if len(found) == 0 {
		return nil, ErrNotFound
	}
	return s.load(ctx, found, "")
}

// Full is a message with everything that is known about it.
type Full struct {
	Hit
	Text      string   `json:"text"`
	MediaType string   `json:"media_type,omitempty"`
	MediaText string   `json:"media_text,omitempty"`
	Pages     []Linked `json:"pages,omitempty"`
}

// Linked is the page behind a link of a message.
type Linked struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Message returns one message in full.
func (s *Searcher) Message(ctx context.Context, chatID, msgID int64, f Filter) (Full, error) {
	f.Chats = []int64{chatID}
	var q query
	where, id := q.where(f), q.arg(msgID)
	found, err := s.keys(ctx, s.db, fmt.Sprintf(
		`SELECT m.chat_id, m.msg_id FROM messages m WHERE %s AND m.msg_id = %s`, where, id), q.args)
	if err != nil {
		return Full{}, err
	}
	hits, err := s.required(ctx, found)
	if err != nil {
		return Full{}, err
	}
	full := Full{Hit: hits[0]}
	err = s.db.QueryRow(ctx, `SELECT m.text, m.media_text, coalesce(mm.type, '') FROM messages m
		LEFT JOIN message_media mm USING (chat_id, msg_id) WHERE m.chat_id = $1 AND m.msg_id = $2`, chatID, msgID).
		Scan(&full.Text, &full.MediaText, &full.MediaType)
	if err != nil {
		return Full{}, err
	}
	rows, err := s.db.Query(ctx, `SELECT l.url, l.title, l.text FROM message_links ml JOIN links l USING (url_hash)
		WHERE ml.chat_id = $1 AND ml.msg_id = $2 AND l.status = 'done' ORDER BY l.url LIMIT 5`, chatID, msgID)
	if err != nil {
		return Full{}, err
	}
	full.Pages, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Linked, error) {
		var l Linked
		err := row.Scan(&l.URL, &l.Title, &l.Text)
		l.Text = text.Cut(l.Text, 4000)
		return l, err
	})
	full.MediaText = text.Cut(full.MediaText, 8000)
	return full, err
}
