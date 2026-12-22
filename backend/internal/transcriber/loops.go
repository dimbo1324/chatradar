package transcriber

import (
	"context"
	"errors"
	"math"
	"time"

	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/platform"
	"homedeck-server/backend/internal/storage"
)

// The two loops beside the consumer: the night queue and the recordings waiting for a part.

const (
	checkEvery = time.Minute
	lookAt     = 200
	// finalAttempt makes an engine failure final: these jobs come from the database, not the bus.
	finalAttempt = math.MaxInt
)

// every runs work each minute until the context ends.
func every(ctx context.Context, work func(context.Context)) {
	ticker := time.NewTicker(checkEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		work(platform.WithTrace(context.WithoutCancel(ctx), platform.TraceOrNew(ctx)))
	}
}

// tried runs a job and says whether the loop may go on to the next.
func (w *Worker) tried(ctx context.Context, job contract.MediaJob, night bool) bool {
	err := w.RunJob(ctx, job, finalAttempt, night)
	var retryable platform.Retryable
	if errors.As(err, &retryable) && retryable.Retryable() {
		platform.Warn(ctx, target, "a queued recording could not run; will try again",
			platform.F("chat_id", job.ChatID), platform.F("msg_id", job.MsgID), platform.F("reason", err))

		return false
	}

	return true
}

func (w *Worker) drainNight(ctx context.Context) {
	if !inNightWindow(w.serverConfig(ctx)) {
		return
	}
	job, err := w.store.NextNightJob(ctx)
	if err != nil {
		platform.Warn(ctx, target, "could not read the night queue", platform.F("error", err))
	}
	if job == nil {
		return
	}
	_ = platform.Process(ctx, platform.LevelInfo, "transcriber.night_drain", func(ctx context.Context) error {
		processed := 0
		for job != nil && w.stop.Err() == nil && inNightWindow(w.serverConfig(ctx)) {
			if !w.tried(ctx, *job, true) {
				break
			}
			processed++
			if job, err = w.store.NextNightJob(ctx); err != nil {
				return err
			}
		}
		platform.Note(ctx, "jobs", processed)

		return nil
	})
}

func (w *Worker) resumeParts(ctx context.Context) {
	parts, err := storage.Load(w.paths, storage.PartsRootFromEnv())
	if err != nil {
		platform.Warn(ctx, target, "the storage registry cannot be read; the waiting recordings stay",
			platform.F("error", err))

		return
	}
	waiting, err := w.store.RecordingsWaitingForPart(ctx, lookAt, parts.OfflineParts())
	if err != nil {
		platform.Warn(ctx, target, "could not read the recordings waiting for a part", platform.F("error", err))

		return
	}
	var ready []contract.MediaJob
	for _, job := range waiting {
		number, _, err := storage.ParseMediaPath(job.FilePath)
		_, listed := parts.Registry.Part(number)
		if err != nil || !listed || parts.IsOnline(number) {
			ready = append(ready, job)
		}
	}
	if len(ready) == 0 {
		return
	}
	_ = platform.Process(ctx, platform.LevelInfo, "transcriber.part_resume", func(ctx context.Context) error {
		ended := 0
		for _, job := range ready {
			if w.stop.Err() != nil || !w.tried(ctx, job, false) {
				break
			}
			ended++
		}
		platform.Note(ctx, "ready", len(ready))
		platform.Note(ctx, "jobs", ended)

		return nil
	})
}
