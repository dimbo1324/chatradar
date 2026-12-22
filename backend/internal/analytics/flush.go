// Writing the in-memory deltas to Postgres: the sketches (merged with what is stored), the
// day's top-K terms in term_daily, and the day's line in chat_daily.

package analytics

import (
	"context"
	"math"
	"sync"
	"time"

	"homedeck-server/backend/internal/analytics/sketch"
	"homedeck-server/backend/internal/platform"
	"homedeck-server/backend/internal/store"
)

const flushInterval = time.Minute

type flusher struct {
	store    *store.Store
	counters *counters
	// gate lets one flush write at a time.
	gate sync.Mutex
}

// run flushes every interval until the context ends; the final flush belongs to the caller,
// after the consumers have stopped adding.
func (f *flusher) run(ctx context.Context) {
	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f.try(platform.WithTrace(context.WithoutCancel(ctx), platform.TraceOrNew(ctx)))
		}
	}
}

func (f *flusher) try(ctx context.Context) {
	if err := f.flush(ctx); err != nil {
		platform.Warn(ctx, target, "flushing the counters failed; the deltas stay in memory",
			platform.F("error", err))
	}
}

func (f *flusher) flushIfCrowded(ctx context.Context) {
	if f.counters.live() > maxLiveDeltas {
		f.try(ctx)
	}
}

// flush returns the first error after trying every delta; a delta that failed is put back.
func (f *flusher) flush(ctx context.Context) error {
	f.gate.Lock()
	defer f.gate.Unlock()
	deltas := f.counters.takeAll()
	level := platform.LevelInfo
	if len(deltas) == 0 {
		level = platform.LevelDebug
	}

	return platform.Process(ctx, level, "analytics.flush", func(ctx context.Context) error {
		if len(deltas) == 0 {
			platform.Skipped(ctx)

			return nil
		}
		written := 0
		var first error
		for key, delta := range deltas {
			err := f.store.WriteCounterDay(ctx, key.day, key.chatID, func(stored map[string][]byte) store.CounterDay {
				return mergedDay(ctx, key.chatID, stored, delta)
			})
			if err == nil {
				written++

				continue
			}
			platform.Warn(ctx, target, "a counter delta was not written", platform.F("chat_id", key.chatID),
				platform.F("day", key.day.Format(time.DateOnly)), platform.F("error", err))
			if lost := f.counters.restore(key, delta); lost != nil {
				platform.Error(ctx, target, "a delta could not be merged back; its counts are lost",
					platform.F("chat_id", key.chatID), platform.F("error", lost))
			}
			if first == nil {
				first = err
			}
		}
		platform.Note(ctx, "deltas", written)

		return first
	})
}

// merged is the stored sketch with the delta added. A stored value that cannot be read, or has
// another shape, is replaced by the delta rather than blocking the day for good.
func merged[S any](
	ctx context.Context, chatID int64, stored []byte, delta S,
	decode func([]byte) (S, error), merge func(into, from S) error,
) S {
	if stored == nil {
		return delta
	}
	existing, err := decode(stored)
	if err == nil {
		err = merge(existing, delta)
	}
	if err != nil {
		platform.Warn(ctx, target, "a stored sketch was unreadable and is replaced",
			platform.F("chat_id", chatID), platform.F("error", err))

		return delta
	}

	return existing
}

func clamp32(value uint64) int32 { return int32(min(value, math.MaxInt32)) }

// mergedDay only reads the delta, which is kept in case the write fails.
func mergedDay(ctx context.Context, chatID int64, stored map[string][]byte, delta *dayDelta) store.CounterDay {
	cms := merged(ctx, chatID, stored[store.SketchCMS], delta.cms, sketch.DecodeCountMin,
		(*sketch.CountMin).Merge)
	top := merged(ctx, chatID, stored[store.SketchTopK], delta.top, sketch.DecodeTopK,
		func(into, from *sketch.TopK) error {
			into.Merge(from)

			return nil
		})
	authors := merged(ctx, chatID, stored[store.SketchAuthors], delta.authors, sketch.DecodeHyperLogLog,
		func(into, from *sketch.HyperLogLog) error {
			into.Merge(from)

			return nil
		})
	day := store.CounterDay{
		Sketches: map[string][]byte{
			store.SketchCMS: cms.Encode(), store.SketchTopK: top.Encode(), store.SketchAuthors: authors.Encode(),
		},
		Terms: []string{}, Counts: []int32{},
		Messages: clamp32(delta.messages), Authors: clamp32(authors.Estimate()), Replies: clamp32(delta.replies),
		Views: delta.views, Forwards: delta.forwards, Reactions: delta.reactions,
	}
	for _, entry := range top.Top() {
		count := min(entry.Count, uint64(cms.Estimate([]byte(entry.Term))))
		if count == 0 {
			continue
		}
		day.Terms = append(day.Terms, entry.Term)
		day.Counts = append(day.Counts, clamp32(count))
	}

	return day
}
