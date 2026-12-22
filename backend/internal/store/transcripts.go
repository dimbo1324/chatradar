package store

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5"

	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/storage"
)

// The transcriber's queries: transcripts by content hash and the state of a message's media.

const maxMediaErrorChars = 500

// Transcript is a recording already transcribed.
type Transcript struct {
	Text  string
	Lang  *string
	Model string
}

// TranscriptBlob is nil when the content was never transcribed.
func (s *Store) TranscriptBlob(ctx context.Context, sha256 string) (*Transcript, error) {
	var text, lang, model *string
	err := s.pool.QueryRow(ctx,
		"SELECT text, lang, model FROM media_blobs WHERE sha256 = $1 AND kind = 'transcript'",
		sha256).Scan(&text, &lang, &model)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && text == nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	blob := &Transcript{Text: *text, Lang: lang, Model: "unknown"}
	if model != nil {
		blob.Model = *model
	}

	return blob, nil
}

// LangHint is the chat's language, nil when unknown.
func (s *Store) LangHint(ctx context.Context, chatID int64) (hint *string, err error) {
	err = s.pool.QueryRow(ctx, "SELECT lang_hint FROM chats WHERE chat_id = $1", chatID).Scan(&hint)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}

	return hint, err
}

const upsertMediaState = `INSERT INTO message_media
		(chat_id, msg_id, date, type, mime, file_path, sha256, size, duration, status, text, model, processed_at, error)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::text, $11, $12,
		CASE WHEN $10::text = 'done' THEN now() END, $13)
	ON CONFLICT (chat_id, msg_id) DO UPDATE SET
		status = EXCLUDED.status,
		text = CASE WHEN EXCLUDED.status = 'done' THEN EXCLUDED.text ELSE message_media.text END,
		model = CASE WHEN EXCLUDED.status = 'done' THEN EXCLUDED.model ELSE message_media.model END,
		processed_at = CASE WHEN EXCLUDED.status = 'done' THEN now() ELSE message_media.processed_at END,
		error = EXCLUDED.error,
		attempts = message_media.attempts + CASE WHEN EXCLUDED.status = 'failed' THEN 1 ELSE 0 END,
		duration = COALESCE(EXCLUDED.duration, message_media.duration),
		sha256 = COALESCE(message_media.sha256, EXCLUDED.sha256),
		file_path = COALESCE(message_media.file_path, EXCLUDED.file_path),
		updated_at = now()`

func mediaStateArgs(job contract.MediaJob, status string, text, model, reason *string) []any {
	var size *int64
	if job.Size != nil && *job.Size <= math.MaxInt64 {
		value := int64(*job.Size)
		size = &value
	}

	return []any{
		job.ChatID, job.MsgID, job.Date.Time, string(job.MediaType), job.Mime, job.FilePath,
		job.SHA256, size, job.DurationS, status, text, model, reason,
	}
}

// MarkMediaDeferred leaves a long recording for the night.
func (s *Store) MarkMediaDeferred(ctx context.Context, job contract.MediaJob, duration *float64) error {
	if duration != nil {
		job.DurationS = duration
	}
	_, err := s.exec(ctx, upsertMediaState, mediaStateArgs(job, "deferred", nil, nil, nil)...)

	return err
}

// MarkMediaWaiting leaves a recording until its storage part is back.
func (s *Store) MarkMediaWaiting(ctx context.Context, job contract.MediaJob) error {
	reason := storage.OfflineReason
	_, err := s.exec(ctx, upsertMediaState, mediaStateArgs(job, "deferred", nil, nil, &reason)...)

	return err
}

// MarkMediaFailed records why a recording was given up.
func (s *Store) MarkMediaFailed(ctx context.Context, job contract.MediaJob, reason string) error {
	if runes := []rune(reason); len(runes) > maxMediaErrorChars {
		reason = string(runes[:maxMediaErrorChars])
	}
	_, err := s.exec(ctx, upsertMediaState, mediaStateArgs(job, "failed", nil, nil, &reason)...)

	return err
}

// FinishTranscript writes a message's transcript and, for a new one, the blob.
func (s *Store) FinishTranscript(
	ctx context.Context, job contract.MediaJob, text string, lang *string, model string, saveBlob bool,
) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if saveBlob {
			if _, err := tx.Exec(ctx, `INSERT INTO media_blobs (sha256, kind, text, lang, model, processed_at)
				VALUES ($1, 'transcript', $2, $3, $4, now())
				ON CONFLICT (sha256) DO UPDATE SET
					kind = EXCLUDED.kind, text = EXCLUDED.text, lang = EXCLUDED.lang,
					model = EXCLUDED.model, processed_at = now()`, job.SHA256, text, lang, model); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, upsertMediaState, mediaStateArgs(job, "done", &text, &model, nil)...)

		return err
	})
}

const deferredColumns = `SELECT mm.chat_id, mm.msg_id, mm.date, mm.type, mm.mime,
		mm.file_path, mm.sha256, mm.size, mm.duration, c.lang_hint
	FROM message_media mm LEFT JOIN chats c ON c.chat_id = mm.chat_id
	WHERE mm.status = 'deferred' AND mm.file_path IS NOT NULL AND mm.sha256 IS NOT NULL`

func (s *Store) mediaJobs(ctx context.Context, query string, args ...any) ([]contract.MediaJob, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}

	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (contract.MediaJob, error) {
		var job contract.MediaJob
		var kind string
		var size *int64
		err := row.Scan(&job.ChatID, &job.MsgID, &job.Date.Time, &kind, &job.Mime,
			&job.FilePath, &job.SHA256, &size, &job.DurationS, &job.LangHint)
		job.Date = contract.At(job.Date.Time)
		job.MediaType = contract.MediaType(kind)
		if size != nil && *size >= 0 {
			value := uint64(*size)
			job.Size = &value
		}

		return job, err
	})
}

// NextNightJob is the oldest recording left for the night, nil when none.
func (s *Store) NextNightJob(ctx context.Context) (*contract.MediaJob, error) {
	jobs, err := s.mediaJobs(ctx,
		deferredColumns+" AND mm.error IS DISTINCT FROM $1 ORDER BY mm.date, mm.msg_id LIMIT 1",
		storage.OfflineReason)
	if err != nil || len(jobs) == 0 {
		return nil, err
	}

	return &jobs[0], nil
}

// RecordingsWaitingForPart are the recordings whose part is not among the offline ones.
func (s *Store) RecordingsWaitingForPart(
	ctx context.Context, limit int, offline []uint32,
) ([]contract.MediaJob, error) {
	numbers := make([]int32, 0, len(offline))
	for _, number := range offline {
		numbers = append(numbers, int32(number))
	}

	return s.mediaJobs(ctx, deferredColumns+` AND mm.error = $1 AND mm.type IN ('voice', 'video_note', 'audio')
		AND hd_media_part(mm.file_path) <> ALL($3::int[])
		ORDER BY mm.date, mm.msg_id LIMIT $2`, storage.OfflineReason, limit, numbers)
}
