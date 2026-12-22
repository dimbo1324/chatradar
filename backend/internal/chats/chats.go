// Package chats is the owner's list of chats.
package chats

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/store"
)

// Chat is one entry of the list.
type Chat struct {
	ID        int64     `json:"id"`
	Ref       string    `json:"ref"`
	ChatID    *int64    `json:"chat_id"`
	Title     string    `json:"title"`
	Username  string    `json:"username"`
	Kind      string    `json:"kind"`
	Enabled   bool      `json:"enabled"`
	LocalOnly bool      `json:"local_only"`
	LangHint  string    `json:"lang_hint"`
	Tags      []string  `json:"tags"`
	Phase     string    `json:"phase"`
	LastMsgID int64     `json:"last_msg_id"`
	Problem   string    `json:"problem"`
	Messages  int64     `json:"messages"`
	AddedAt   time.Time `json:"added_at"`
}

// ErrNotFound means that there is no such chat.
var ErrNotFound = errors.New("чат не найден")

const columns = `c.id, c.ref, c.chat_id, c.title, c.username, c.kind, c.enabled, c.local_only, c.lang_hint, c.tags,
	c.phase, c.last_msg_id, c.problem,
	(SELECT count(*) FROM messages m WHERE m.chat_id = c.chat_id AND m.deleted_at IS NULL), c.added_at`

func scan(row pgx.CollectableRow) (Chat, error) {
	var c Chat
	err := row.Scan(&c.ID, &c.Ref, &c.ChatID, &c.Title, &c.Username, &c.Kind, &c.Enabled, &c.LocalOnly, &c.LangHint,
		&c.Tags, &c.Phase, &c.LastMsgID, &c.Problem, &c.Messages, &c.AddedAt)
	return c, err
}

// List returns the chats by title.
func List(ctx context.Context, db store.DB) ([]Chat, error) {
	rows, err := db.Query(ctx, `SELECT `+columns+` FROM chats c WHERE NOT c.removed ORDER BY lower(c.title), c.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

// Get returns one chat.
func Get(ctx context.Context, db store.DB, id int64) (Chat, error) {
	rows, err := db.Query(ctx, `SELECT `+columns+` FROM chats c WHERE c.id = $1 AND NOT c.removed`, id)
	if err != nil {
		return Chat{}, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return Chat{}, ErrNotFound
	}
	return c, err
}

// New is what the owner says about a chat when adding it.
type New struct {
	Ref       string   `json:"ref"`
	LocalOnly bool     `json:"local_only"`
	Tags      []string `json:"tags"`
	LangHint  string   `json:"lang_hint"`
}

// Add puts a chat on the list. A chat that was removed comes back with its history.
func Add(ctx context.Context, db store.DB, n New) (Chat, error) {
	ref, err := Normalize(n.Ref)
	if err != nil {
		return Chat{}, err
	}
	// A discovered or removed entry may be under another spelling: find it by the id or the username.
	var id int64
	err = db.QueryRow(ctx, `SELECT id FROM chats
		WHERE lower(ref) = lower($1) OR chat_id::text = $1 OR (username <> '' AND '@' || lower(username) = lower($1))
		ORDER BY ref = $1 DESC LIMIT 1`, ref).Scan(&id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		err = db.QueryRow(ctx, `INSERT INTO chats (ref, local_only, tags, lang_hint) VALUES ($1, $2, $3, $4) RETURNING id`,
			ref, n.LocalOnly, tags(n.Tags), n.LangHint).Scan(&id)
	case err == nil:
		_, err = db.Exec(ctx, `UPDATE chats SET enabled = true, removed = false, discovered = false, local_only = $2,
			tags = $3, lang_hint = $4 WHERE id = $1`, id, n.LocalOnly, tags(n.Tags), n.LangHint)
	}
	if err != nil {
		return Chat{}, err
	}
	return Get(ctx, db, id)
}

// Patch changes only the fields that are set.
type Patch struct {
	Enabled   *bool     `json:"enabled"`
	LocalOnly *bool     `json:"local_only"`
	Tags      *[]string `json:"tags"`
	LangHint  *string   `json:"lang_hint"`
}

// Update changes the settings of a chat.
func Update(ctx context.Context, db store.DB, id int64, p Patch) (Chat, error) {
	var newTags []string
	if p.Tags != nil {
		newTags = tags(*p.Tags)
	}
	_, err := db.Exec(ctx, `UPDATE chats SET enabled = coalesce($2, enabled), local_only = coalesce($3, local_only),
		tags = coalesce($4, tags), lang_hint = coalesce($5, lang_hint) WHERE id = $1 AND NOT removed`,
		id, p.Enabled, p.LocalOnly, newTags, p.LangHint)
	if err != nil {
		return Chat{}, err
	}
	return Get(ctx, db, id)
}

// Remove takes a chat off the list. purge also removes it from the index; the archive always stays.
func Remove(ctx context.Context, db store.DB, id int64, purge bool) error {
	c, err := Get(ctx, db, id)
	if err != nil {
		return err
	}
	if c.ChatID == nil {
		_, err := db.Exec(ctx, `DELETE FROM chats WHERE id = $1`, id)
		return err
	}
	if _, err := db.Exec(ctx, `UPDATE chats SET enabled = false, removed = true WHERE id = $1`, id); err != nil {
		return err
	}
	if purge {
		return store.PurgeChat(ctx, db, *c.ChatID)
	}
	return nil
}

// Resolve writes what the collector knows about a chat. db must be a transaction.
func Resolve(ctx context.Context, db store.DB, s event.CollectorChatState) error {
	if s.ChatID != nil {
		// The indexer may have found the folder before the collector reported whose it is.
		_, err := db.Exec(ctx, `DELETE FROM chats WHERE chat_id = $1 AND ref <> $2 AND discovered
			AND EXISTS (SELECT 1 FROM chats WHERE ref = $2)`, *s.ChatID, s.Ref)
		if err != nil {
			return err
		}
	}
	// Two references to one chat: the second stays without an id and says why.
	_, err := db.Exec(ctx, `UPDATE chats c SET
			chat_id = CASE WHEN x.taken THEN c.chat_id ELSE coalesce($2, c.chat_id) END,
			problem = CASE WHEN x.taken THEN 'duplicate' ELSE $8 END,
			title = coalesce(nullif($3, ''), c.title), username = $4, kind = coalesce(nullif($5, ''), c.kind),
			phase = $6, last_msg_id = greatest(c.last_msg_id, $7)
		FROM (SELECT EXISTS (SELECT 1 FROM chats WHERE chat_id = $2 AND ref <> $1) AS taken) x
		WHERE c.ref = $1`,
		s.Ref, s.ChatID, s.Title, s.Username, s.Kind, s.Phase, s.LastMsgID, s.Problem)
	return err
}

var (
	username = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,31}$`)
	invite   = regexp.MustCompile(`^(?:\+|joinchat/)([A-Za-z0-9_-]{8,64})$`)
)

// Normalize gives one spelling to the ways of naming a chat: @name, a t.me address, an invite link or an id.
func Normalize(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil && id < 0 {
		return ref, nil
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(ref, "https://"), "http://")
	for _, host := range []string{"t.me/", "telegram.me/", "www.t.me/"} {
		if path, ok := strings.CutPrefix(rest, host); ok {
			path = strings.TrimSuffix(strings.TrimPrefix(path, "s/"), "/")
			if m := invite.FindStringSubmatch(path); m != nil {
				return "https://t.me/+" + m[1], nil
			}
			if id, ok := strings.CutPrefix(path, "c/"); ok {
				id, _, _ = strings.Cut(id, "/")
				if n, err := strconv.ParseInt(id, 10, 64); err == nil && n > 0 {
					return strconv.FormatInt(-1_000_000_000_000-n, 10), nil
				}
			}
			rest, _, _ = strings.Cut(path, "/")
			break
		}
	}
	rest = strings.TrimPrefix(rest, "@")
	if !username.MatchString(rest) {
		return "", errors.New("не похоже на чат: нужен @username, ссылка t.me или id чата")
	}
	return "@" + rest, nil
}

func tags(in []string) []string {
	out := []string{}
	for _, t := range in {
		if t = strings.ToLower(strings.Trim(t, " #")); t != "" {
			out = append(out, t)
		}
	}
	return out
}
