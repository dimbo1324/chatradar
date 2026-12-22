package transcriber

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"homedeck-server/backend/internal/bus"
	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/platform"
	"homedeck-server/backend/internal/storage"
	"homedeck-server/backend/internal/store"
)

const (
	engineAttempts = 3
	gpuHolder      = "transcriber"
	target         = "transcriber"
)

// Worker does one recording at a time.
type Worker struct {
	store  *store.Store
	bus    *bus.Bus
	engine EngineConfig
	paths  platform.DataPaths
	// stop ends when the service stops; it kills tools and ends the wait for the GPU.
	stop context.Context
}

func (w *Worker) serverConfig(ctx context.Context) platform.ServerConfig {
	config, err := platform.LoadServerConfig(w.paths.ServerTOML())
	if err != nil {
		platform.Warn(ctx, target, "server.toml could not be read; using the defaults", platform.F("error", err))

		return platform.DefaultServerConfig()
	}

	return config
}

func inNightWindow(config platform.ServerConfig) bool {
	return platform.InDailyWindow(time.Now(), config.GPU.NightWindow, config.Timezone())
}

func shouldDefer(duration *float64, maxMinutes uint32, night bool) bool {
	return !night && duration != nil && *duration > float64(maxMinutes)*60
}

func mediaRef(job contract.MediaJob) contract.MediaRef {
	return contract.MediaRef{
		ChatID: job.ChatID, MsgID: job.MsgID, Date: job.Date, SHA256: job.SHA256, MediaType: job.MediaType,
	}
}

func (w *Worker) publish(ctx context.Context, job contract.MediaJob, event contract.EnrichDone) error {
	subject := event.Subject()
	envelope := contract.NewEnvelopeWithID(
		contract.MessageEventID(subject, job.ChatID, job.MsgID, 0), subject, w.bus.Source(), event)

	return bus.Retry(bus.Publish(ctx, w.bus, subject, envelope))
}

func (w *Worker) publishDone(
	ctx context.Context, job contract.MediaJob, model string, lang *string, text string,
) error {
	return w.publish(ctx, job, contract.EnrichTranscript{
		Media: mediaRef(job), Model: model, Lang: lang, Chars: utf8.RuneCountInString(text),
	})
}

// fail gives a recording up and says so; the error it returns is final.
func (w *Worker) fail(ctx context.Context, job contract.MediaJob, cause error) error {
	reason := cause.Error()
	ids := []platform.Field{platform.F("chat_id", job.ChatID), platform.F("msg_id", job.MsgID)}
	if err := w.store.MarkMediaFailed(ctx, job, reason); err != nil {
		platform.Warn(ctx, target, "could not mark a recording failed", append(ids, platform.F("error", err))...)
	}
	media := mediaRef(job)
	event := contract.EnrichFailed{Stage: "transcribe", Media: &media, Error: reason}
	if err := w.publish(ctx, job, event); err != nil {
		platform.Warn(ctx, target, "could not publish a failure", append(ids, platform.F("error", err))...)
	}

	return errors.New(reason)
}

// RunJob transcribes one recording. An error wrapped by bus.Retry is worth trying again.
func (w *Worker) RunJob(ctx context.Context, job contract.MediaJob, attempt int, night bool) error {
	return platform.Process(ctx, platform.LevelInfo, "transcriber.job", func(ctx context.Context) error {
		return w.work(ctx, job, attempt, night)
	}, platform.F("chat_id", job.ChatID), platform.F("msg_id", job.MsgID),
		platform.F("sha256", job.SHA256), platform.F("night", night))
}

func (w *Worker) work(ctx context.Context, job contract.MediaJob, attempt int, night bool) error {
	blob, err := w.store.TranscriptBlob(ctx, job.SHA256)
	if err != nil {
		return bus.Retry(err)
	}
	if blob != nil {
		if err := w.store.FinishTranscript(ctx, job, blob.Text, blob.Lang, blob.Model, false); err != nil {
			return bus.Retry(err)
		}
		platform.Note(ctx, "reused", true)

		return w.publishDone(ctx, job, blob.Model, blob.Lang, blob.Text)
	}
	parts, err := storage.Load(w.paths, storage.PartsRootFromEnv())
	if err != nil {
		return bus.Retry(err)
	}
	source, err := parts.ResolveMedia(job.FilePath)
	var offline *storage.PartOfflineError
	if errors.As(err, &offline) {
		if err := w.store.MarkMediaWaiting(ctx, job); err != nil {
			return bus.Retry(err)
		}
		platform.Note(ctx, "waiting", storage.OfflineReason)
		platform.Note(ctx, "part", offline.Part)
		platform.Skipped(ctx)

		return nil
	}
	if err != nil {
		return w.fail(ctx, job, errors.New("the recording is missing or is not a plain file"))
	}
	duration := job.DurationS
	if duration == nil || *duration <= 0 {
		duration = probeDuration(w.stop, w.engine, source)
	}
	if !night {
		config := w.serverConfig(ctx)
		if shouldDefer(duration, config.GPU.VoiceMaxMinutesDaytime, inNightWindow(config)) {
			if err := w.store.MarkMediaDeferred(ctx, job, duration); err != nil {
				return bus.Retry(err)
			}
			platform.Note(ctx, "deferred", true)
			platform.Skipped(ctx)

			return nil
		}
	}

	return w.hear(ctx, job, attempt, source, duration)
}

// hear converts the recording and runs the engine under the GPU lock.
func (w *Worker) hear(
	ctx context.Context, job contract.MediaJob, attempt int, source string, duration *float64,
) error {
	hint := job.LangHint
	if hint == nil {
		var err error
		if hint, err = w.store.LangHint(ctx, job.ChatID); err != nil {
			return bus.Retry(err)
		}
	}
	language := ""
	if hint != nil {
		language = *hint
	}
	model := choose(language, w.engine)
	platform.Note(ctx, "model", model.modelName())
	if info, err := os.Stat(model.path(w.engine)); err != nil || !info.Mode().IsRegular() {
		return w.fail(ctx, job, fmt.Errorf("the model file %s is missing", model.path(w.engine)))
	}
	work, err := os.MkdirTemp(w.engine.TempDir, "transcriber-")
	if err != nil {
		return bus.Retry(err)
	}
	defer func() {
		if err := os.RemoveAll(work); err != nil {
			platform.Warn(ctx, target, "could not remove a temporary folder", platform.F("error", err))
		}
	}()
	wav := filepath.Join(work, "audio.wav")
	if err := toWav(w.stop, w.engine, source, wav); errors.Is(err, errCancelled) {
		return bus.Retry(err)
	} else if err != nil {
		return w.fail(ctx, job, err)
	}

	waiting, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(w.stop, cancel)()
	guard, err := w.bus.AcquireGPU(waiting, gpuHolder)
	if err != nil {
		return bus.Retry(err)
	}
	heard, err := transcribe(w.stop, w.engine, model, wav, work, duration)
	guard.Release(ctx)
	switch {
	case errors.Is(err, errCancelled):
		return bus.Retry(err)
	case err != nil && attempt >= engineAttempts:
		return w.fail(ctx, job, err)
	case err != nil:
		return bus.Retry(err)
	}

	var lang *string
	if heard.lang != "" {
		lang = &heard.lang
	} else if model.language != "auto" {
		lang = &model.language
	}
	name := model.modelName()
	if err := w.store.FinishTranscript(ctx, job, heard.text, lang, name, true); err != nil {
		return bus.Retry(err)
	}
	platform.Note(ctx, "chars", utf8.RuneCountInString(heard.text))

	return w.publishDone(ctx, job, name, lang, heard.text)
}
