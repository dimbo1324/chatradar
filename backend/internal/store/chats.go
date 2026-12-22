package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ChatRow is a chat of the archive.
type ChatRow struct {
	ChatID       int64
	Title        *string
	Username     *string
	Kind         *string
	Folder       *string
	Enabled      bool
	LocalOnly    bool
	LangHint     *string
	Tags         []string
	MessageCount int64
	FirstAt      *time.Time
	LastAt       *time.Time
}

// DisplayTitle is the title, else the user name, else the id.
func (c ChatRow) DisplayTitle() string {
	switch {
	case c.Title != nil:
		return *c.Title
	case c.Username != nil:
		return "@" + *c.Username
	default:
		return strconv.FormatInt(c.ChatID, 10)
	}
}

const chatColumns = "chat_id, title, username, kind, folder, enabled, local_only, lang_hint, tags, " +
	"message_count, first_at, last_at"

// Chats are all chats by title.
func (s *Store) Chats(ctx context.Context) ([]ChatRow, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+chatColumns+" FROM chats ORDER BY title NULLS LAST, chat_id")
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}

	return pgx.CollectRows(rows, pgx.RowToStructByPos[ChatRow])
}

// Chat is one chat, nil when unknown.
func (s *Store) Chat(ctx context.Context, chatID int64) (*ChatRow, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+chatColumns+" FROM chats WHERE chat_id = $1", chatID)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	chat, err := pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByPos[ChatRow])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}

	return chat, err
}

// ChatIDsWithTags are the chats carrying any of the tags.
func (s *Store) ChatIDsWithTags(ctx context.Context, tags []string) ([]int64, error) {
	rows, err := s.pool.Query(ctx, "SELECT chat_id FROM chats WHERE tags && $1", tags)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}

	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// ArchiveChat is what the archive says about a chat.
type ArchiveChat struct {
	ChatID                int64
	Title, Username, Kind *string
	Folder                string
}

// UpsertChatFromArchive takes the archive's facts and the library's settings.
func (s *Store) UpsertChatFromArchive(ctx context.Context, chat ArchiveChat) error {
	_, err := s.exec(ctx, `INSERT INTO chats (chat_id, title, username, kind, folder) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (chat_id) DO UPDATE SET
			title = COALESCE(EXCLUDED.title, chats.title),
			username = COALESCE(EXCLUDED.username, chats.username),
			kind = COALESCE(EXCLUDED.kind, chats.kind),
			folder = EXCLUDED.folder,
			updated_at = now()`, chat.ChatID, chat.Title, chat.Username, chat.Kind, chat.Folder)
	if err != nil {
		return err
	}
	_, err = s.exec(ctx, `UPDATE chats c SET local_only = l.local_only, tags = l.tags,
			lang_hint = COALESCE(l.lang_hint, c.lang_hint), updated_at = now()
		FROM library_entries l
		WHERE l.chat_id = c.chat_id AND c.chat_id = $1
		AND (c.local_only, c.tags, c.lang_hint) IS DISTINCT FROM (l.local_only, l.tags, COALESCE(l.lang_hint, c.lang_hint))`,
		chat.ChatID)

	return err
}

// RefreshChatCounters recounts a chat's messages.
func (s *Store) RefreshChatCounters(ctx context.Context, chatID int64) error {
	_, err := s.exec(ctx, `UPDATE chats SET
			message_count = s.n, first_at = s.first_at, last_at = s.last_at, updated_at = now()
		FROM (SELECT count(*) AS n, min(date) AS first_at, max(date) AS last_at
			FROM messages WHERE chat_id = $1 AND deleted_at IS NULL) s
		WHERE chats.chat_id = $1`, chatID)

	return err
}

// NormalizeReference reduces the ways of writing a chat's address to one.
func NormalizeReference(reference string) string {
	path := strings.TrimSpace(reference)
	if rest, found := strings.CutPrefix(path, "https://"); found {
		path = rest
	} else {
		path = strings.TrimPrefix(path, "http://")
	}
	if rest, found := strings.CutPrefix(path, "t.me/"); found {
		path = rest
	} else {
		path = strings.TrimPrefix(path, "telegram.me/")
	}
	path = strings.TrimRight(path, "/")
	if hash, found := strings.CutPrefix(path, "+"); found {
		return "+" + hash
	}
	if hash, found := strings.CutPrefix(path, "joinchat/"); found {
		return "+" + hash
	}

	return asciiLower(strings.TrimLeft(path, "@"))
}

func asciiLower(text string) string {
	return strings.Map(func(char rune) rune {
		if char >= 'A' && char <= 'Z' {
			return char + ('a' - 'A')
		}

		return char
	}, text)
}

// ReferenceKey identifies a chat in the library without storing an invitation.
func ReferenceKey(reference string) string {
	sum := sha256.Sum256([]byte(NormalizeReference(reference)))

	return hex.EncodeToString(sum[:])
}

// DisplayReference shows a reference; an invitation's hash is never shown.
func DisplayReference(reference string) string {
	normalized := NormalizeReference(reference)
	switch {
	case strings.HasPrefix(normalized, "+"):
		return "https://t.me/+…"
	case strings.Trim(normalized, "0123456789-") == "":
		return normalized
	default:
		return "@" + normalized
	}
}

// IsInvitation says the reference is a private invitation.
func IsInvitation(reference string) bool {
	return strings.HasPrefix(NormalizeReference(reference), "+")
}

// LibraryRow is a chat the owner added.
type LibraryRow struct {
	RefKey     string
	RefDisplay string
	Name       *string
	ChatID     *int64
	LocalOnly  bool
	Tags       []string
	LangHint   *string
	Resolution *string
}

// Library is the chats in the order they were added.
func (s *Store) Library(ctx context.Context) ([]LibraryRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT ref_key, ref_display, name, chat_id, local_only, tags, lang_hint, resolution
		FROM library_entries ORDER BY added_at`)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}

	return pgx.CollectRows(rows, pgx.RowToStructByPos[LibraryRow])
}

// NewLibraryEntry is a chat to add.
type NewLibraryEntry struct {
	Reference string
	Name      *string
	LocalOnly bool
	Tags      []string
	LangHint  *string
	AddedBy   string
}

// InsertLibraryEntry adds or updates a chat and returns its key.
func (s *Store) InsertLibraryEntry(ctx context.Context, entry NewLibraryEntry) (string, error) {
	key := ReferenceKey(entry.Reference)
	tags := slices.Concat([]string{}, entry.Tags) // never NULL
	_, err := s.exec(ctx, `INSERT INTO library_entries (ref_key, ref_display, name, local_only, tags, lang_hint, added_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (ref_key) DO UPDATE SET
			name = COALESCE(EXCLUDED.name, library_entries.name),
			local_only = EXCLUDED.local_only, tags = EXCLUDED.tags,
			lang_hint = COALESCE(EXCLUDED.lang_hint, library_entries.lang_hint),
			updated_at = now()`,
		key, DisplayReference(entry.Reference), entry.Name, entry.LocalOnly, tags, entry.LangHint, entry.AddedBy)

	return key, err
}

// ResolveLibraryEntry records what a reference turned out to be and settles the chat's flags.
func (s *Store) ResolveLibraryEntry(ctx context.Context, refKey string, chatID *int64, resolution string) error {
	_, err := s.exec(ctx, `UPDATE library_entries SET chat_id = COALESCE($2, chat_id), resolution = $3, updated_at = now()
		WHERE ref_key = $1`, refKey, chatID, resolution)
	if err != nil || chatID == nil {
		return err
	}
	_, err = s.exec(ctx, `INSERT INTO chats (chat_id, local_only, tags, lang_hint)
		SELECT $1, local_only, tags, lang_hint FROM library_entries WHERE ref_key = $2
		ON CONFLICT (chat_id) DO UPDATE SET
			local_only = EXCLUDED.local_only, tags = EXCLUDED.tags,
			lang_hint = COALESCE(EXCLUDED.lang_hint, chats.lang_hint), updated_at = now()`, *chatID, refKey)

	return err
}

// DeleteLibraryEntry says whether there was one.
func (s *Store) DeleteLibraryEntry(ctx context.Context, refKey string) (bool, error) {
	deleted, err := s.exec(ctx, "DELETE FROM library_entries WHERE ref_key = $1", refKey)

	return deleted == 1, err
}

// ChatSettings are the changes to a chat; nil leaves a value as it is.
type ChatSettings struct {
	LocalOnly *bool
	Tags      []string
	LangHint  *string
	Enabled   *bool
}

// UpdateChatSettings changes the library entry and the chat together.
func (s *Store) UpdateChatSettings(ctx context.Context, refKey string, chatID *int64, change ChatSettings) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE library_entries SET
				local_only = COALESCE($2, local_only), tags = COALESCE($3, tags),
				lang_hint = COALESCE($4, lang_hint), updated_at = now()
			WHERE ref_key = $1`, refKey, change.LocalOnly, change.Tags, change.LangHint)
		if err != nil || chatID == nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE chats SET
				local_only = COALESCE($2, local_only), tags = COALESCE($3, tags),
				lang_hint = COALESCE($4, lang_hint), enabled = COALESCE($5, enabled), updated_at = now()
			WHERE chat_id = $1`, *chatID, change.LocalOnly, change.Tags, change.LangHint, change.Enabled)

		return err
	})
}

// AnyLocalOnly makes the store a privacy.LocalOnlyLookup. A chat not known yet counts as
// local only.
func (s *Store) AnyLocalOnly(ctx context.Context, chatIDs []int64) (bool, error) {
	var known, local int
	err := s.pool.QueryRow(ctx,
		"SELECT count(*), count(*) FILTER (WHERE local_only) FROM chats WHERE chat_id = ANY($1)",
		chatIDs).Scan(&known, &local)
	if err != nil {
		return false, fmt.Errorf("database: %w", err)
	}
	distinct := len(slices.Compact(slices.Sorted(slices.Values(chatIDs))))

	return local > 0 || known < distinct, nil
}

// AnyLocalOnlyAnywhere says whether any chat is local only.
func (s *Store) AnyLocalOnlyAnywhere(ctx context.Context) (exists bool, err error) {
	err = s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM chats WHERE local_only)").Scan(&exists)

	return exists, err
}
