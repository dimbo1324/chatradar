// The queries of the hot items: candidates of the three kinds, what enriches them, the trend
// counts, the owner's feedback and the hot_items table.

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const isSticker = "COALESCE(m.media ->> 'type', m.media ->> 'media_type') = 'sticker' AND COALESCE(m.text, '') = ''"

// collect runs a query and scans every row.
func collect[T any](ctx context.Context, s *Store, scan pgx.RowToFunc[T], query string, args ...any) ([]T, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	out, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}

	return out, nil
}

// HotThread is a discussion active in a window.
type HotThread struct {
	ChatID, ThreadID           int64
	Msgs, Authors, Replies     int64
	Views, Forwards, Reactions int64
	Repeats, Stickers          int64
}

// HotThreads are the most active discussions of the window.
func (s *Store) HotThreads(ctx context.Context, from, to time.Time, limit int) ([]HotThread, error) {
	return collect(ctx, s, pgx.RowToStructByPos[HotThread], `SELECT t.chat_id, t.thread_id,
			count(*)::int8,
			count(DISTINCT m.sender_id)::int8,
			(count(*) FILTER (WHERE m.reply_to IS NOT NULL))::int8,
			COALESCE(sum(m.views), 0)::int8,
			COALESCE(sum(m.forwards), 0)::int8,
			COALESCE(sum(m.reactions_total), 0)::int8,
			(count(m.text_hash) - count(DISTINCT m.text_hash))::int8,
			(count(*) FILTER (WHERE `+isSticker+`))::int8
		FROM threads t
		JOIN chats c ON c.chat_id = t.chat_id AND c.enabled
		JOIN messages m ON m.chat_id = t.chat_id AND m.thread_id = t.thread_id
		WHERE t.last_at >= $1 AND t.last_at < $2
		  AND m.date >= $1 AND m.date < $2 AND m.deleted_at IS NULL AND m.service IS NULL
		GROUP BY t.chat_id, t.thread_id
		ORDER BY count(*) + COALESCE(sum(m.forwards), 0) * 2 + COALESCE(sum(m.reactions_total), 0)
			+ COALESCE(sum(m.views), 0) / 200.0 DESC
		LIMIT $3`, from.UTC(), to.UTC(), limit)
}

// HotCluster is a cluster of duplicates active in a window.
type HotCluster struct {
	ClusterID                  int64
	Msgs, Authors              int64
	Views, Forwards, Reactions int64
	ChatIDs                    []int64
}

// HotClusters are the most active clusters of the window.
func (s *Store) HotClusters(ctx context.Context, from, to time.Time, limit int) ([]HotCluster, error) {
	return collect(ctx, s, pgx.RowToStructByPos[HotCluster], `SELECT c.cluster_id,
			count(*)::int8,
			count(DISTINCT m.sender_id)::int8,
			COALESCE(sum(m.views), 0)::int8,
			COALESCE(sum(m.forwards), 0)::int8,
			COALESCE(sum(m.reactions_total), 0)::int8,
			array_agg(DISTINCT m.chat_id)
		FROM dup_clusters c
		JOIN dup_members dm ON dm.cluster_id = c.cluster_id
		JOIN messages m ON m.chat_id = dm.chat_id AND m.msg_id = dm.msg_id
		JOIN chats ch ON ch.chat_id = m.chat_id AND ch.enabled
		WHERE c.copies >= 2 AND c.last_at >= $1 AND c.first_at < $2
		  AND m.date >= $1 AND m.date < $2 AND m.deleted_at IS NULL
		GROUP BY c.cluster_id
		HAVING count(*) >= 2
		ORDER BY count(*) * 2 + count(DISTINCT m.chat_id) * 5 + COALESCE(sum(m.forwards), 0) * 2
			+ COALESCE(sum(m.reactions_total), 0) + COALESCE(sum(m.views), 0) / 200.0 DESC
		LIMIT $3`, from.UTC(), to.UTC(), limit)
}

// HotTopic is a topic cluster active in a window.
type HotTopic struct {
	TopicID                    int64
	Label                      string
	Keywords                   []string
	Msgs, Replies              int64
	Views, Forwards, Reactions int64
	Services, Stickers         int64
	ChatIDs                    []int64
}

// HotTopics are the most active topics of the window.
func (s *Store) HotTopics(ctx context.Context, from, to time.Time, limit int) ([]HotTopic, error) {
	return collect(ctx, s, pgx.RowToStructByPos[HotTopic], `SELECT t.topic_id, t.label, t.keywords,
			count(*)::int8,
			(count(*) FILTER (WHERE m.reply_to IS NOT NULL))::int8,
			COALESCE(sum(m.views), 0)::int8,
			COALESCE(sum(m.forwards), 0)::int8,
			COALESCE(sum(m.reactions_total), 0)::int8,
			(count(*) FILTER (WHERE m.service IS NOT NULL))::int8,
			(count(*) FILTER (WHERE `+isSticker+`))::int8,
			array_agg(DISTINCT m.chat_id)
		FROM topics t
		JOIN message_topics mt ON mt.topic_id = t.topic_id
		JOIN messages m ON m.chat_id = mt.chat_id AND m.msg_id = mt.msg_id
		JOIN chats ch ON ch.chat_id = m.chat_id AND ch.enabled
		WHERE t.period_from < $2 AND t.period_to > $1
		  AND m.date >= $1 AND m.date < $2 AND m.deleted_at IS NULL
		GROUP BY t.topic_id, t.label, t.keywords
		HAVING count(*) >= 2
		ORDER BY count(*) + COALESCE(sum(m.forwards), 0) * 2 + COALESCE(sum(m.reactions_total), 0)
			+ COALESCE(sum(m.views), 0) / 200.0 DESC
		LIMIT $3`, from.UTC(), to.UTC(), limit)
}

// HotMember is a message that shows what a candidate is about.
type HotMember struct{ ChatID, MsgID int64 }

func (s *Store) maxRelevance(ctx context.Context, query string, args ...any) (float64, error) {
	var score *float64
	if err := s.pool.QueryRow(ctx, query, args...).Scan(&score); err != nil {
		return 0, fmt.Errorf("database: %w", err)
	}
	if score == nil {
		return 0, nil
	}

	return *score, nil
}

// ThreadRelevance is the best relevance of a discussion's messages, 0 without one.
func (s *Store) ThreadRelevance(ctx context.Context, chatID, threadID int64) (float64, error) {
	return s.maxRelevance(ctx, `SELECT max(r.score)::float8 FROM thread_members tm
		JOIN relevance r ON r.chat_id = tm.chat_id AND r.msg_id = tm.msg_id
		WHERE tm.chat_id = $1 AND tm.thread_id = $2`, chatID, threadID)
}

// ThreadTexts are the first texts of a discussion within the window.
func (s *Store) ThreadTexts(
	ctx context.Context, chatID, threadID int64, from, to time.Time, limit int,
) ([]string, error) {
	return collect(ctx, s, pgx.RowTo[string], `SELECT text FROM messages
		WHERE chat_id = $1 AND thread_id = $2 AND date >= $3 AND date < $4
		  AND deleted_at IS NULL AND text IS NOT NULL
		ORDER BY msg_id LIMIT $5`, chatID, threadID, from.UTC(), to.UTC(), limit)
}

// ThreadMembersTop are the most noticed messages of a discussion.
func (s *Store) ThreadMembersTop(
	ctx context.Context, chatID, threadID int64, from, to time.Time, limit int,
) ([]HotMember, error) {
	return collect(ctx, s, pgx.RowToStructByPos[HotMember], `SELECT chat_id, msg_id FROM messages
		WHERE chat_id = $1 AND thread_id = $2 AND date >= $3 AND date < $4
		  AND deleted_at IS NULL AND service IS NULL
		ORDER BY COALESCE(views, 0) / 100 + COALESCE(forwards, 0) * 2 + COALESCE(reactions_total, 0) DESC, msg_id
		LIMIT $5`, chatID, threadID, from.UTC(), to.UTC(), limit)
}

// ClusterRelevance is the best relevance of a cluster's members, 0 without one.
func (s *Store) ClusterRelevance(ctx context.Context, clusterID int64) (float64, error) {
	return s.maxRelevance(ctx, `SELECT max(r.score)::float8 FROM dup_members dm
		JOIN relevance r ON r.chat_id = dm.chat_id AND r.msg_id = dm.msg_id
		WHERE dm.cluster_id = $1`, clusterID)
}

// ClusterReplies counts the replies to a cluster's members within the window.
func (s *Store) ClusterReplies(ctx context.Context, clusterID int64, from, to time.Time) (count int64, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*)::int8 FROM dup_members dm
		JOIN messages r ON r.chat_id = dm.chat_id AND r.reply_to = dm.msg_id
		WHERE dm.cluster_id = $1 AND r.date >= $2 AND r.date < $3 AND r.deleted_at IS NULL`,
		clusterID, from.UTC(), to.UTC()).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("database: %w", err)
	}

	return count, nil
}

// ClusterMembersTop are the earliest members of a cluster within the window.
func (s *Store) ClusterMembersTop(
	ctx context.Context, clusterID int64, from, to time.Time, limit int,
) ([]HotMember, error) {
	return collect(ctx, s, pgx.RowToStructByPos[HotMember], `SELECT m.chat_id, m.msg_id FROM dup_members dm
		JOIN messages m ON m.chat_id = dm.chat_id AND m.msg_id = dm.msg_id
		WHERE dm.cluster_id = $1 AND m.date >= $2 AND m.date < $3 AND m.deleted_at IS NULL
		ORDER BY m.date, m.chat_id, m.msg_id LIMIT $4`, clusterID, from.UTC(), to.UTC(), limit)
}

// TopicRelevance is the best relevance of a topic's messages, 0 without one.
func (s *Store) TopicRelevance(ctx context.Context, topicID int64) (float64, error) {
	return s.maxRelevance(ctx, `SELECT max(r.score)::float8 FROM message_topics mt
		JOIN relevance r ON r.chat_id = mt.chat_id AND r.msg_id = mt.msg_id
		WHERE mt.topic_id = $1`, topicID)
}

// TopicSenders is the sender of every message of a topic within the window.
func (s *Store) TopicSenders(ctx context.Context, topicID int64, from, to time.Time) ([]int64, error) {
	return collect(ctx, s, pgx.RowTo[int64], `SELECT m.sender_id FROM message_topics mt
		JOIN messages m ON m.chat_id = mt.chat_id AND m.msg_id = mt.msg_id
		WHERE mt.topic_id = $1 AND m.date >= $2 AND m.date < $3
		  AND m.deleted_at IS NULL AND m.sender_id IS NOT NULL`, topicID, from.UTC(), to.UTC())
}

// TopicMembersTop are the messages closest to a topic.
func (s *Store) TopicMembersTop(
	ctx context.Context, topicID int64, from, to time.Time, limit int,
) ([]HotMember, error) {
	return collect(ctx, s, pgx.RowToStructByPos[HotMember], `SELECT m.chat_id, m.msg_id FROM message_topics mt
		JOIN messages m ON m.chat_id = mt.chat_id AND m.msg_id = mt.msg_id
		WHERE mt.topic_id = $1 AND m.date >= $2 AND m.date < $3 AND m.deleted_at IS NULL
		ORDER BY mt.score DESC, m.msg_id LIMIT $4`, topicID, from.UTC(), to.UTC(), limit)
}

// TermBucket is a term's count in one period before a day.
type TermBucket struct {
	Term   string
	Bucket int32
	Total  int64
}

// TermBuckets counts terms in periods of length days, going back span days from endDay.
func (s *Store) TermBuckets(
	ctx context.Context, chatIDs []int64, terms []string, endDay time.Time, length, span int32,
) ([]TermBucket, error) {
	return collect(ctx, s, pgx.RowToStructByPos[TermBucket],
		`SELECT term, (($3::date - day) / $4::int4)::int4 AS bucket, sum(count)::int8
		FROM term_daily
		WHERE chat_id = ANY($1) AND term = ANY($2)
		  AND day <= $3::date AND day > ($3::date - $5::int4)
		GROUP BY term, bucket`, chatIDs, terms, endDay, length, span)
}

// CopyBucket is a cluster's copies in one period.
type CopyBucket struct {
	Bucket int32
	Total  int64
}

// ClusterBuckets counts a cluster's copies in periods of length seconds before end.
func (s *Store) ClusterBuckets(
	ctx context.Context, clusterID int64, end time.Time, length float64, earliest time.Time,
) ([]CopyBucket, error) {
	return collect(ctx, s, pgx.RowToStructByPos[CopyBucket],
		`SELECT FLOOR(EXTRACT(EPOCH FROM ($2::timestamptz - m.date))::float8 / $3::float8)::int4 AS bucket,
			count(*)::int8
		FROM dup_members dm
		JOIN messages m ON m.chat_id = dm.chat_id AND m.msg_id = dm.msg_id
		WHERE dm.cluster_id = $1 AND m.date >= $4 AND m.date < $2 AND m.deleted_at IS NULL
		GROUP BY 1`, clusterID, end.UTC(), length, earliest.UTC())
}

// Feedback is one of the owner's verdicts with the digest's items.
type Feedback struct {
	ItemNo  int32
	Verdict string
	Items   json.RawMessage
}

// DigestVerdicts are all thumbs up and down.
func (s *Store) DigestVerdicts(ctx context.Context) ([]Feedback, error) {
	return collect(ctx, s, pgx.RowToStructByPos[Feedback],
		`SELECT f.item_no, f.verdict, d.items FROM digest_feedback f
		JOIN digests d ON d.id = f.digest_id
		WHERE f.verdict IN ('up', 'down')`)
}

// HotItem is a scored row of hot_items; Features is a JSON object.
type HotItem struct {
	Type, ID string
	Score    float64
	Features []byte
}

// ReplaceHotItems writes a window's items and drops the rows of the same window an earlier run
// left behind, in one transaction: a reader never sees the period half-written.
func (s *Store) ReplaceHotItems(ctx context.Context, from, to time.Time, items []HotItem) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		for _, item := range items {
			_, err := tx.Exec(ctx,
				`INSERT INTO hot_items (period_from, period_to, item_type, item_id, score, features, computed_at)
				VALUES ($1, $2, $3, $4, $5, $6, now())
				ON CONFLICT (period_from, period_to, item_type, item_id) DO UPDATE SET
					score = EXCLUDED.score, features = EXCLUDED.features, computed_at = now()`,
				from.UTC(), to.UTC(), item.Type, item.ID, item.Score, string(item.Features))
			if err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx,
			"DELETE FROM hot_items WHERE period_from = $1 AND period_to = $2 AND computed_at < now()",
			from.UTC(), to.UTC())

		return err
	})
}

// PruneHotItems drops the rows computed more than days ago.
func (s *Store) PruneHotItems(ctx context.Context, days int32) (int64, error) {
	return s.exec(ctx, "DELETE FROM hot_items WHERE computed_at < now() - make_interval(days => $1)", days)
}
