// The queries of analytics over discussions (messages.thread_id, thread_members, threads).

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// SetThreadID writes the discussion of a message.
func (a *AnalyticsTx) SetThreadID(ctx context.Context, row AnalyticsMessage, threadID int64) error {
	_, err := a.exec(ctx, `UPDATE messages SET thread_id = $4
		WHERE chat_id = $1 AND msg_id = $2 AND date = $3 AND thread_id IS DISTINCT FROM $4`,
		row.ChatID, row.MsgID, row.Date, threadID)

	return err
}

// ThreadOfMessage is the discussion of a message, nil when the message is unknown.
func (a *AnalyticsTx) ThreadOfMessage(ctx context.Context, chatID, msgID int64) (*int64, error) {
	return queryOne(ctx, a, pgx.RowTo[*int64],
		"SELECT COALESCE(thread_id, msg_id) FROM messages WHERE chat_id = $1 AND msg_id = $2 ORDER BY date LIMIT 1",
		chatID, msgID)
}

// TopicThread is the discussion of the first other message of a forum topic, nil without one.
func (a *AnalyticsTx) TopicThread(ctx context.Context, chatID, topicID, msgID int64) (*int64, error) {
	return queryOne(ctx, a, pgx.RowTo[*int64],
		`SELECT COALESCE(thread_id, msg_id) FROM messages
		WHERE chat_id = $1 AND topic_id = $2 AND msg_id <> $3 AND service IS NULL
		ORDER BY msg_id LIMIT 1`, chatID, topicID, msgID)
}

// PreviousMessage is the message before another one in its chat.
type PreviousMessage struct {
	SenderID *int64
	Date     time.Time
	Root     int64
}

// MessageBefore is nil for the first message of a chat.
func (a *AnalyticsTx) MessageBefore(ctx context.Context, chatID, msgID int64) (*PreviousMessage, error) {
	return queryOne(ctx, a, pgx.RowToAddrOfStructByPos[PreviousMessage],
		`SELECT sender_id, date, COALESCE(thread_id, msg_id) FROM messages
		WHERE chat_id = $1 AND msg_id < $2 AND service IS NULL
		ORDER BY msg_id DESC LIMIT 1`, chatID, msgID)
}

// ReplyThreads are the discussions of the replies to a message.
func (a *AnalyticsTx) ReplyThreads(ctx context.Context, chatID, msgID int64) ([]int64, error) {
	rows, err := a.tx.Query(ctx, `SELECT DISTINCT COALESCE(thread_id, msg_id) FROM messages
		WHERE chat_id = $1 AND reply_to = $2 AND service IS NULL`, chatID, msgID)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}

	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// RelabelThread moves everything of discussion old into root and says whether anything moved.
// The message whose own id is old may not carry a thread_id yet, so it is matched by id too.
func (a *AnalyticsTx) RelabelThread(ctx context.Context, chatID, old, root int64) (bool, error) {
	messages, err := a.exec(ctx, `UPDATE messages SET thread_id = $3
		WHERE chat_id = $1 AND (thread_id = $2 OR (msg_id = $2 AND thread_id IS NULL))`, chatID, old, root)
	if err != nil {
		return false, err
	}
	members, err := a.exec(ctx,
		"UPDATE thread_members SET thread_id = $3 WHERE chat_id = $1 AND thread_id = $2", chatID, old, root)
	if err != nil {
		return false, err
	}
	_, err = a.exec(ctx, "DELETE FROM threads WHERE chat_id = $1 AND thread_id = $2", chatID, old)

	return messages > 0 || members > 0, err
}

// MemberThread is the discussion a message is counted in, nil when in none.
func (a *AnalyticsTx) MemberThread(ctx context.Context, chatID, msgID int64) (*int64, error) {
	return queryOne(ctx, a, pgx.RowTo[*int64],
		"SELECT thread_id FROM thread_members WHERE chat_id = $1 AND msg_id = $2", chatID, msgID)
}

// PutMember counts a message into a discussion. The result is nil when nothing changed, true
// for a new member, false for a moved one.
func (a *AnalyticsTx) PutMember(ctx context.Context, chatID, threadID, msgID int64) (*bool, error) {
	return queryOne(ctx, a, pgx.RowTo[*bool],
		`INSERT INTO thread_members (chat_id, thread_id, msg_id) VALUES ($1, $2, $3)
		ON CONFLICT (chat_id, msg_id) DO UPDATE SET thread_id = EXCLUDED.thread_id
			WHERE thread_members.thread_id <> EXCLUDED.thread_id
		RETURNING (xmax = 0)`, chatID, threadID, msgID)
}

// DropMember removes a message from its discussion and returns the discussion, nil when none.
func (a *AnalyticsTx) DropMember(ctx context.Context, chatID, msgID int64) (*int64, error) {
	return queryOne(ctx, a, pgx.RowTo[*int64],
		"DELETE FROM thread_members WHERE chat_id = $1 AND msg_id = $2 RETURNING thread_id", chatID, msgID)
}

// AppendToThread counts a new member into an existing discussion; false when the discussion
// has no row yet and must be built from its members.
func (a *AnalyticsTx) AppendToThread(ctx context.Context, row AnalyticsMessage, root int64) (bool, error) {
	reply := int32(0)
	if row.ReplyTo != nil {
		reply = 1
	}
	updated, err := a.exec(ctx, `UPDATE threads SET
			msg_count = msg_count + 1,
			authors = authors + CASE
				WHEN $4::bigint IS NOT NULL AND NOT EXISTS (
					SELECT 1 FROM messages WHERE chat_id = $1 AND thread_id = $2 AND sender_id = $4 AND msg_id <> $3)
				THEN 1 ELSE 0 END,
			replies = replies + $5,
			first_at = LEAST(first_at, $6),
			last_at = GREATEST(last_at, $6),
			root_msg_id = LEAST(root_msg_id, $3),
			updated_at = now()
		WHERE chat_id = $1 AND thread_id = $2`,
		row.ChatID, root, row.MsgID, row.SenderID, reply, row.Date)

	return updated == 1, err
}

// RefreshThread rebuilds a discussion's row from its members; one without members is deleted.
func (a *AnalyticsTx) RefreshThread(ctx context.Context, chatID, threadID int64) error {
	var count, authors, replies int64
	var root *int64
	var first, last *time.Time
	err := a.tx.QueryRow(ctx, `SELECT count(*), count(DISTINCT m.sender_id),
			count(*) FILTER (WHERE m.reply_to IS NOT NULL),
			min(m.msg_id), min(m.date), max(m.date)
		FROM thread_members t
		JOIN messages m ON m.chat_id = t.chat_id AND m.msg_id = t.msg_id
		WHERE t.chat_id = $1 AND t.thread_id = $2 AND m.deleted_at IS NULL`,
		chatID, threadID).Scan(&count, &authors, &replies, &root, &first, &last)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if root == nil || first == nil || last == nil {
		_, err = a.exec(ctx, "DELETE FROM threads WHERE chat_id = $1 AND thread_id = $2", chatID, threadID)

		return err
	}
	_, err = a.exec(ctx, `INSERT INTO threads (thread_id, chat_id, root_msg_id, msg_count, authors, replies, first_at, last_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
		ON CONFLICT (chat_id, thread_id) DO UPDATE SET
			root_msg_id = EXCLUDED.root_msg_id, msg_count = EXCLUDED.msg_count,
			authors = EXCLUDED.authors, replies = EXCLUDED.replies,
			first_at = EXCLUDED.first_at, last_at = EXCLUDED.last_at, updated_at = now()`,
		threadID, chatID, *root, int32(count), int32(authors), int32(replies), *first, *last)

	return err
}
