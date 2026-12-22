package store

import (
	"context"
	"math"

	"github.com/jackc/pgx/v5"
)

// The deletions of [retention]; 0 days keeps for ever.

func (s *Store) prune(ctx context.Context, olderThanDays uint32, queries ...string) (int64, error) {
	if olderThanDays == 0 {
		return 0, nil
	}
	days := int32(min(uint64(olderThanDays), math.MaxInt32))
	var total int64
	for _, query := range queries {
		deleted, err := s.exec(ctx, query, days)
		if err != nil {
			return total, err
		}
		total += deleted
	}

	return total, nil
}

// PruneFigures drops old process figures and storage samples.
func (s *Store) PruneFigures(ctx context.Context, olderThanDays uint32) (int64, error) {
	return s.prune(ctx, olderThanDays,
		"DELETE FROM process_figures WHERE day < (now() AT TIME ZONE 'UTC')::date - $1::int",
		"DELETE FROM storage_samples WHERE day < (now() AT TIME ZONE 'UTC')::date - $1::int")
}

// PruneReports drops old system reports.
func (s *Store) PruneReports(ctx context.Context, olderThanDays uint32) (int64, error) {
	return s.prune(ctx, olderThanDays,
		"DELETE FROM system_reports WHERE at < now() - make_interval(days => $1)")
}

// PruneSpending drops old spending days.
func (s *Store) PruneSpending(ctx context.Context, olderThanDays uint32) (int64, error) {
	return s.prune(ctx, olderThanDays,
		"DELETE FROM model_spending WHERE day < (now() AT TIME ZONE 'UTC')::date - $1::int",
		"DELETE FROM model_chain_days WHERE day < (now() AT TIME ZONE 'UTC')::date - $1::int")
}

// PruneTranscripts clears old transcripts with what was derived from them.
func (s *Store) PruneTranscripts(ctx context.Context, olderThanDays uint32) (cleared int64, err error) {
	if olderThanDays == 0 {
		return 0, nil
	}
	days := int32(min(uint64(olderThanDays), math.MaxInt32))
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE message_media
				SET text = NULL, error = 'transcript removed by the retention setting',
					updated_at = now()
			WHERE type IN ('voice', 'video_note', 'audio')
				AND text IS NOT NULL
				AND date < now() - make_interval(days => $1)
			RETURNING chat_id, msg_id`, days)
		if err != nil {
			return err
		}
		var chatIDs, messageIDs []int64
		var chatID, messageID int64
		if _, err := pgx.ForEachRow(rows, []any{&chatID, &messageID}, func() error {
			chatIDs, messageIDs = append(chatIDs, chatID), append(messageIDs, messageID)

			return nil
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM media_blobs
			WHERE kind = 'transcript' AND processed_at < now() - make_interval(days => $1)`, days); err != nil {
			return err
		}
		cleared = int64(len(chatIDs))
		if cleared == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM embeddings e USING UNNEST($1::bigint[], $2::bigint[]) AS k(chat_id, msg_id)
			WHERE e.chat_id = k.chat_id AND e.msg_id = k.msg_id AND e.kind = 'media'`, chatIDs, messageIDs); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "SELECT hd_rebuild_aux($1, $2)", chatIDs, messageIDs)

		return err
	})

	return cleared, err
}
