// The queries of analytics over messages, duplicate clusters and SimHash bands, run one by one
// or inside a transaction; the decisions are made by the analytics package.

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// AnalyticsMessage is what analytics reads of a message.
type AnalyticsMessage struct {
	ChatID         int64
	MsgID          int64
	Date           time.Time
	Text           *string
	SenderID       *int64
	ReplyTo        *int64
	TopicID        *int64
	ThreadID       *int64
	Service        *string
	TextHash       *int64
	Simhash        *int64
	Views          *int32
	Forwards       *int32
	ReactionsTotal *int32
	DeletedAt      *time.Time
}

// Countable is false for a service or deleted message: it takes no part in duplicates,
// discussions or counters.
func (m AnalyticsMessage) Countable() bool { return m.Service == nil && m.DeletedAt == nil }

const analyticsMessageColumns = "chat_id, msg_id, date, text, sender_id, reply_to, topic_id, thread_id, service, " +
	"text_hash, simhash, views, forwards, reactions_total, deleted_at"

// AnalyticsMessageAt is one message, nil when absent. The date prunes to one monthly partition.
func (s *Store) AnalyticsMessageAt(ctx context.Context, chatID, msgID int64, date time.Time) (*AnalyticsMessage, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+analyticsMessageColumns+
		" FROM messages WHERE chat_id = $1 AND msg_id = $2 AND date = $3", chatID, msgID, date.UTC())
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}

	return optionalRow(rows, pgx.RowToAddrOfStructByPos[AnalyticsMessage])
}

// optionalRow is the first row, the zero value when there is none.
func optionalRow[T any](rows pgx.Rows, scan pgx.RowToFunc[T]) (T, error) {
	row, err := pgx.CollectOneRow(rows, scan)
	if errors.Is(err, pgx.ErrNoRows) {
		var none T

		return none, nil
	}
	if err != nil {
		return row, fmt.Errorf("database: %w", err)
	}

	return row, nil
}

// AnalyticsTx is a transaction of analytics.
type AnalyticsTx struct{ tx pgx.Tx }

// InAnalyticsTx runs work in one transaction.
func (s *Store) InAnalyticsTx(ctx context.Context, work func(*AnalyticsTx) error) error {
	return s.inTx(ctx, func(tx pgx.Tx) error { return work(&AnalyticsTx{tx}) })
}

func (a *AnalyticsTx) exec(ctx context.Context, query string, args ...any) (int64, error) {
	tag, err := a.tx.Exec(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("database: %w", err)
	}

	return tag.RowsAffected(), nil
}

// queryOne is the first row of a query inside the transaction, the zero value without one.
func queryOne[T any](ctx context.Context, a *AnalyticsTx, scan pgx.RowToFunc[T], query string, args ...any) (T, error) {
	rows, err := a.tx.Query(ctx, query, args...)
	if err != nil {
		var none T

		return none, fmt.Errorf("database: %w", err)
	}

	return optionalRow(rows, scan)
}

// Simhash is the stored fingerprint of a message, nil when there is none.
func (a *AnalyticsTx) Simhash(ctx context.Context, chatID, msgID int64) (*int64, error) {
	return queryOne(ctx, a, pgx.RowTo[*int64],
		"SELECT simhash FROM messages WHERE chat_id = $1 AND msg_id = $2 ORDER BY date LIMIT 1", chatID, msgID)
}

// DeleteBands removes a message's rows under the given band values.
func (a *AnalyticsTx) DeleteBands(ctx context.Context, chatID, msgID int64, bands []int16, values []int32) error {
	_, err := a.exec(ctx, `DELETE FROM simhash_bands b USING unnest($1::int2[], $2::int4[]) AS q(band, value)
		WHERE b.band = q.band AND b.value = q.value AND b.chat_id = $3 AND b.msg_id = $4`,
		bands, values, chatID, msgID)

	return err
}

// SetMessageKeys writes the hashes of a message.
func (a *AnalyticsTx) SetMessageKeys(ctx context.Context, row AnalyticsMessage, textHash, simhash *int64) error {
	_, err := a.exec(ctx, `UPDATE messages SET text_hash = $4, simhash = $5
		WHERE chat_id = $1 AND msg_id = $2 AND date = $3
		  AND (text_hash IS DISTINCT FROM $4 OR simhash IS DISTINCT FROM $5)`,
		row.ChatID, row.MsgID, row.Date, textHash, simhash)

	return err
}

// InsertBands writes a message's fingerprint under its bands.
func (a *AnalyticsTx) InsertBands(
	ctx context.Context, row AnalyticsMessage, simhash int64, bands []int16, values []int32,
) error {
	_, err := a.exec(ctx, `INSERT INTO simhash_bands (band, value, chat_id, msg_id, simhash, date)
		SELECT q.band, q.value, $3, $4, $5, $6 FROM unnest($1::int2[], $2::int4[]) AS q(band, value)
		ON CONFLICT DO NOTHING`, bands, values, row.ChatID, row.MsgID, simhash, row.Date)

	return err
}

// DupMembership is the cluster a message is in.
type DupMembership struct {
	Exact           bool
	ClusterTextHash *int64
	ClusterSimhash  *int64
}

// Membership is nil for a message in no cluster.
func (a *AnalyticsTx) Membership(ctx context.Context, chatID, msgID int64) (*DupMembership, error) {
	return queryOne(ctx, a, pgx.RowToAddrOfStructByPos[DupMembership],
		`SELECT m.exact, c.text_hash, c.simhash
		FROM dup_members m JOIN dup_clusters c ON c.cluster_id = m.cluster_id
		WHERE m.chat_id = $1 AND m.msg_id = $2`, chatID, msgID)
}

// DupCluster is a cluster of copies.
type DupCluster struct {
	ClusterID int64
	TextHash  *int64
}

// DupPartner is another message that may be a copy.
type DupPartner struct {
	ChatID  int64
	MsgID   int64
	Date    time.Time
	Simhash *int64
}

// ClusterByHash is nil when no cluster has the hash.
func (a *AnalyticsTx) ClusterByHash(ctx context.Context, hash int64) (*DupCluster, error) {
	return queryOne(ctx, a, pgx.RowToAddrOfStructByPos[DupCluster],
		"SELECT cluster_id, text_hash FROM dup_clusters WHERE text_hash = $1", hash)
}

// ClusterOf is nil for a message in no cluster.
func (a *AnalyticsTx) ClusterOf(ctx context.Context, chatID, msgID int64) (*DupCluster, error) {
	return queryOne(ctx, a, pgx.RowToAddrOfStructByPos[DupCluster],
		`SELECT c.cluster_id, c.text_hash FROM dup_members m
		JOIN dup_clusters c ON c.cluster_id = m.cluster_id
		WHERE m.chat_id = $1 AND m.msg_id = $2`, chatID, msgID)
}

// ExactPartner is the earliest other message with the same text hash, nil without one.
func (a *AnalyticsTx) ExactPartner(ctx context.Context, hash, chatID, msgID int64) (*DupPartner, error) {
	return queryOne(ctx, a, pgx.RowToAddrOfStructByPos[DupPartner],
		`SELECT chat_id, msg_id, date, simhash FROM messages
		WHERE text_hash = $1 AND NOT (chat_id = $2 AND msg_id = $3)
		  AND deleted_at IS NULL AND service IS NULL
		ORDER BY date, chat_id, msg_id LIMIT 1`, hash, chatID, msgID)
}

// NearCandidates are the messages sharing a band within the time span, earliest first. A band
// row whose message has since changed its fingerprint is stale and ignored.
func (a *AnalyticsTx) NearCandidates(
	ctx context.Context, bands []int16, values []int32, from, to time.Time, chatID, msgID int64, limit int,
) ([]DupPartner, error) {
	rows, err := a.tx.Query(ctx, `SELECT b.chat_id, b.msg_id, b.date, b.simhash
		FROM unnest($1::int2[], $2::int4[]) AS q(band, value)
		JOIN simhash_bands b ON b.band = q.band AND b.value = q.value
		JOIN messages m ON m.chat_id = b.chat_id AND m.msg_id = b.msg_id AND m.date = b.date
		WHERE b.date >= $3 AND b.date <= $4 AND NOT (b.chat_id = $5 AND b.msg_id = $6)
		  AND m.deleted_at IS NULL AND m.simhash = b.simhash
		ORDER BY b.date, b.chat_id, b.msg_id
		LIMIT $7`, bands, values, from.UTC(), to.UTC(), chatID, msgID, limit)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}

	return pgx.CollectRows(rows, pgx.RowToStructByPos[DupPartner])
}

// CreateCluster starts an empty cluster with its first message and returns its id.
func (a *AnalyticsTx) CreateCluster(ctx context.Context, first DupPartner, textHash *int64) (int64, error) {
	return queryOne(ctx, a, pgx.RowTo[int64],
		`INSERT INTO dup_clusters (text_hash, simhash, first_chat_id, first_msg_id, first_at, last_at, copies, chats, chat_ids)
		VALUES ($1, $2, $3, $4, $5, $5, 0, 0, '{}')
		ON CONFLICT (text_hash) WHERE text_hash IS NOT NULL DO UPDATE SET last_at = dup_clusters.last_at
		RETURNING cluster_id`, textHash, first.Simhash, first.ChatID, first.MsgID, first.Date)
}

// AddMember adds a member and moves the cluster's counts by one, but only when the row is new.
func (a *AnalyticsTx) AddMember(
	ctx context.Context, clusterID, chatID, msgID int64, date time.Time, exact bool,
) error {
	inserted, err := a.exec(ctx, `INSERT INTO dup_members (chat_id, msg_id, cluster_id, exact) VALUES ($1, $2, $3, $4)
		ON CONFLICT (chat_id, msg_id) DO NOTHING`, chatID, msgID, clusterID, exact)
	if err != nil || inserted != 1 {
		return err
	}
	_, err = a.exec(ctx, `UPDATE dup_clusters SET
			copies = copies + 1,
			chat_ids = CASE WHEN $2 = ANY(chat_ids) THEN chat_ids ELSE array_append(chat_ids, $2) END,
			chats = CASE WHEN $2 = ANY(chat_ids) THEN chats ELSE chats + 1 END,
			last_at = GREATEST(last_at, $3),
			first_chat_id = CASE WHEN $3 < first_at THEN $2 ELSE first_chat_id END,
			first_msg_id = CASE WHEN $3 < first_at THEN $4 ELSE first_msg_id END,
			first_at = LEAST(first_at, $3)
		WHERE cluster_id = $1`, clusterID, chatID, date.UTC(), msgID)

	return err
}

// LeaveCluster removes a message from its cluster, if it is in one, and recomputes the counts
// from the members that remain. A cluster left without members is deleted.
func (a *AnalyticsTx) LeaveCluster(ctx context.Context, chatID, msgID int64) error {
	cluster, err := queryOne(ctx, a, pgx.RowTo[*int64],
		"DELETE FROM dup_members WHERE chat_id = $1 AND msg_id = $2 RETURNING cluster_id", chatID, msgID)
	if err != nil || cluster == nil {
		return err
	}
	var copies int64
	var chatIDs []int64
	err = a.tx.QueryRow(ctx,
		"SELECT count(*), array_agg(DISTINCT chat_id) FROM dup_members WHERE cluster_id = $1",
		*cluster).Scan(&copies, &chatIDs)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if copies == 0 {
		_, err = a.exec(ctx, "DELETE FROM dup_clusters WHERE cluster_id = $1", *cluster)

		return err
	}
	type member struct {
		ChatID, MsgID int64
		Date          time.Time
	}
	first, err := queryOne(ctx, a, pgx.RowToAddrOfStructByPos[member],
		`SELECT m.chat_id, m.msg_id, ms.date FROM dup_members m
		JOIN messages ms ON ms.chat_id = m.chat_id AND ms.msg_id = m.msg_id
		WHERE m.cluster_id = $1 ORDER BY ms.date, m.chat_id, m.msg_id LIMIT 1`, *cluster)
	if err != nil {
		return err
	}
	last, err := queryOne(ctx, a, pgx.RowTo[*time.Time],
		`SELECT ms.date FROM dup_members m
		JOIN messages ms ON ms.chat_id = m.chat_id AND ms.msg_id = m.msg_id
		WHERE m.cluster_id = $1 ORDER BY ms.date DESC LIMIT 1`, *cluster)
	if err != nil {
		return err
	}
	var firstChat, firstMsg *int64
	var firstAt *time.Time
	if first != nil {
		firstChat, firstMsg, firstAt = &first.ChatID, &first.MsgID, &first.Date
	}
	if chatIDs == nil {
		chatIDs = []int64{}
	}
	_, err = a.exec(ctx, `UPDATE dup_clusters SET copies = $2, chats = $3, chat_ids = $4,
			first_chat_id = COALESCE($5, first_chat_id), first_msg_id = COALESCE($6, first_msg_id),
			first_at = COALESCE($7, first_at), last_at = COALESCE($8, last_at)
		WHERE cluster_id = $1`,
		*cluster, int32(copies), int32(len(chatIDs)), chatIDs, firstChat, firstMsg, firstAt, last)

	return err
}
