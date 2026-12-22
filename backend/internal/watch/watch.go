// Package watch follows the other services: their heartbeats, the state of the collector and the sleep of the server.
package watch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dimbo1324/chatradar/backend/internal/bus"
	"github.com/dimbo1324/chatradar/backend/internal/chats"
	"github.com/dimbo1324/chatradar/backend/internal/event"
)

// Watcher keeps what is known about the services.
type Watcher struct {
	db  *pgxpool.Pool
	bus *bus.Bus
	log *slog.Logger

	lastTick time.Time // Only Tick uses it.

	mu        sync.Mutex
	pulse     *pulse
	collector *Collector

	// The state of the chats that is in the database. Only the listener of the collector uses it.
	applied   []event.CollectorChatState
	appliedAt time.Time
}

// Collector is the last state the collector told.
type Collector struct {
	event.CollectorState
	At time.Time `json:"at"`
}

// New returns a watcher; Start begins the work.
func New(db *pgxpool.Pool, b *bus.Bus, log *slog.Logger) *Watcher {
	now := wallClock()
	return &Watcher{db: db, bus: b, log: log, lastTick: now, pulse: newPulse(now)}
}

// wallClock is the time without the monotonic part: that one stands still while the computer sleeps.
func wallClock() time.Time { return time.Now().Round(0) }

// Start tells the owner about a long pause and begins to listen. The old heartbeats are read first: the new ones
// overwrite them.
func (w *Watcher) Start(ctx context.Context) error {
	pause, err := w.recall(ctx)
	if err != nil {
		return fmt.Errorf("read heartbeats: %w", err)
	}
	if pause > wakeAfter {
		w.awake(ctx, pause)
	}
	if err := w.bus.Listen(event.Heartbeat, func(e event.Envelope) { w.onBeat(ctx, e) }); err != nil {
		return err
	}
	return w.bus.Listen(event.CollectorStatus, func(e event.Envelope) { w.onCollector(ctx, e) })
}

// recall loads the last heartbeats and returns the time since the latest one, or zero when there were none.
func (w *Watcher) recall(ctx context.Context) (time.Duration, error) {
	rows, err := w.db.Query(ctx, `SELECT service, at FROM heartbeats`)
	if err != nil {
		return 0, err
	}
	var (
		beats   = map[string]time.Time{}
		latest  time.Time
		service string
		at      time.Time
	)
	_, err = pgx.ForEachRow(rows, []any{&service, &at}, func() error {
		beats[service] = at
		if at.After(latest) {
			latest = at
		}
		return nil
	})
	if err != nil || latest.IsZero() {
		return 0, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for service, at := range beats {
		if latest.Sub(at) < 24*time.Hour { // The others were switched off long before.
			w.pulse.seen[service] = at
		}
	}
	return wallClock().Sub(latest), nil
}

func (w *Watcher) awake(ctx context.Context, pause time.Duration) {
	var enabled int
	err := w.db.QueryRow(ctx, `SELECT count(*) FROM chats WHERE enabled AND NOT removed`).Scan(&enabled)
	if err != nil {
		w.log.Error("chats were not counted", "error", err)
	}
	w.log.Info("awake after a pause", "pause_s", int(pause.Seconds()), "chats", enabled)
	w.bus.Alert(ctx, event.AlertBody{
		Level: "info", Code: "wake_up", Text: wakeText(pause, enabled),
		Details: map[string]any{"seconds": int(pause.Seconds()), "chats": enabled},
	})
}

// Tick notices that the computer slept, or that a service does not answer. It has to be called every few seconds.
func (w *Watcher) Tick(ctx context.Context) error {
	defer func() { w.lastTick = wallClock() }()
	now := wallClock()
	pause := now.Sub(w.lastTick)
	if pause > wakeAfter || !w.bus.Connected() {
		// Without the bus nobody can be heard.
		w.mu.Lock()
		w.pulse.since = now
		w.mu.Unlock()
	}
	if pause > wakeAfter {
		w.awake(ctx, pause)
		return nil
	}
	w.mu.Lock()
	lost := w.pulse.check(now)
	w.mu.Unlock()
	for _, service := range lost {
		w.log.Warn("service is silent", "about", service)
		w.bus.Alert(ctx, event.AlertBody{
			Level: "warning", Code: "service_silent",
			Text:    fmt.Sprintf("Сервис %s не отвечает больше %d мин.", service, int(SilentAfter.Minutes())),
			Details: map[string]any{"service": service},
		})
	}
	return nil
}

func (w *Watcher) onBeat(ctx context.Context, e event.Envelope) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	beat, err := event.Decode[event.Beat](e)
	if err != nil || beat.Service == "" {
		w.log.Warn("unreadable heartbeat", "source", e.Source)
		return
	}
	now := wallClock()
	w.mu.Lock()
	back := w.pulse.beat(beat.Service, now)
	w.mu.Unlock()
	if err := w.saveBeat(ctx, beat, now); err != nil && !errors.Is(ctx.Err(), context.Canceled) {
		w.log.Error("heartbeat was not saved", "about", beat.Service, "error", err)
	}
	if back {
		w.log.Info("service is back", "about", beat.Service)
		w.bus.Alert(ctx, event.AlertBody{
			Level: "info", Code: "service_back", Text: fmt.Sprintf("Сервис %s снова работает.", beat.Service),
			Details: map[string]any{"service": beat.Service},
		})
	}
}

func (w *Watcher) saveBeat(ctx context.Context, beat event.Beat, now time.Time) error {
	if beat.Details == nil {
		beat.Details = map[string]any{}
	}
	details, err := json.Marshal(beat.Details)
	if err != nil {
		return err
	}
	_, err = w.db.Exec(ctx, `INSERT INTO heartbeats (service, at, started_at, details) VALUES ($1, $2, $3, $4)
		ON CONFLICT (service) DO UPDATE SET at = excluded.at, started_at = excluded.started_at, details = excluded.details`,
		beat.Service, now, beat.StartedAt, string(details))
	return err
}

func (w *Watcher) onCollector(ctx context.Context, e event.Envelope) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	state, err := event.Decode[event.CollectorState](e)
	if err != nil {
		w.log.Warn("unreadable state of the collector")
		return
	}
	if state.Chats == nil {
		state.Chats = []event.CollectorChatState{}
	}
	w.mu.Lock()
	w.collector = &Collector{CollectorState: state, At: wallClock()}
	w.mu.Unlock()

	// The state comes every few seconds and is mostly the same. Now and then it is written anyway: the list of chats
	// may have changed.
	if time.Since(w.appliedAt) < time.Minute && reflect.DeepEqual(w.applied, state.Chats) {
		return
	}
	err = pgx.BeginFunc(ctx, w.db, func(tx pgx.Tx) error {
		for _, chat := range state.Chats {
			if err := chats.Resolve(ctx, tx, chat); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) {
			w.log.Error("state of the chats was not saved", "error", err)
		}
		return
	}
	w.applied, w.appliedAt = state.Chats, time.Now()
}

// Collector returns the last state of the collector, or nil when it has not told anything yet.
func (w *Watcher) Collector() *Collector {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.collector
}
