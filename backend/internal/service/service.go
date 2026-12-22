// Package service is the life of a server process: settings, logs, connections, heartbeat and a clean stop.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dimbo1324/chatradar/backend/internal/bus"
	"github.com/dimbo1324/chatradar/backend/internal/config"
	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/outbox"
	"github.com/dimbo1324/chatradar/backend/internal/store"
)

// App is what every service has.
type App struct {
	Name      string
	StartedAt time.Time
	Log       *slog.Logger
	Env       *config.Env
	Loc       *time.Location
	DB        *pgxpool.Pool
	Bus       *bus.Bus

	ctx    context.Context
	cancel context.CancelCauseFunc
	wg     sync.WaitGroup
}

// Options changes how a service starts.
type Options struct {
	// Migrate applies the migrations. Exactly one service does it, the others wait.
	Migrate bool
}

// Main runs a service until it is told to stop. start reads its settings from app.Env, begins the work with app.Go
// and returns.
func Main(name string, opts Options, start func(ctx context.Context, app *App) error) {
	env := &config.Env{}
	log := newLogger(name, env.String("LOG_LEVEL", "info"))
	slog.SetDefault(log)
	if err := run(name, opts, env, log, start); err != nil {
		log.Error("stopped", "error", err)
		os.Exit(1)
	}
	log.Info("stopped")
}

func newLogger(name, level string) *slog.Logger {
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l})).With("service", name)
}

func run(
	name string,
	opts Options,
	env *config.Env,
	log *slog.Logger,
	start func(ctx context.Context, app *App) error,
) error {
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancelCause(signals)
	defer cancel(nil)

	app := &App{Name: name, StartedAt: time.Now().UTC(), Log: log, Env: env, ctx: ctx, cancel: cancel}
	app.Loc = env.Location()
	natsURL := env.String("NATS_URL", "nats://localhost:4222")
	databaseURL := env.Required("DATABASE_URL")
	if err := env.Err(); err != nil {
		return err
	}

	var err error
	if app.DB, err = store.Open(ctx, databaseURL, log); err != nil {
		return ignoreStop(ctx, err)
	}
	defer app.DB.Close()
	if opts.Migrate {
		err = store.Migrate(ctx, app.DB, log)
	} else {
		err = store.WaitForSchema(ctx, app.DB, log)
	}
	if err != nil {
		return ignoreStop(ctx, err)
	}
	if app.Bus, err = bus.Connect(ctx, natsURL, name, log); err != nil {
		return ignoreStop(ctx, err)
	}
	defer app.Bus.Close()
	app.Bus.OnDead = app.saveFailed

	if err := start(ctx, app); err != nil {
		cancel(err)
		app.wait()
		return ignoreStop(signals, err)
	}
	app.Go("heartbeat", app.heartbeat)
	app.Go("outbox", func(ctx context.Context) error { return outbox.Relay(ctx, app.DB, app.Bus, log) })
	log.Info("started")

	<-ctx.Done()
	app.wait()
	if signals.Err() != nil {
		return nil
	}
	return context.Cause(ctx)
}

// ignoreStop hides the errors that are only the echo of a requested stop.
func ignoreStop(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// Go runs a part of the service. When one part fails, the whole service stops and Docker starts it again.
func (a *App) Go(name string, fn func(ctx context.Context) error) {
	a.wg.Go(func() {
		err := fn(a.ctx)
		if err != nil && a.ctx.Err() == nil {
			a.cancel(fmt.Errorf("%s: %w", name, err))
		}
	})
}

// Every calls fn now and then after each interval. An error is logged and does not stop the service.
func (a *App) Every(name string, interval time.Duration, fn func(ctx context.Context) error) {
	a.Go(name, func(ctx context.Context) error {
		for {
			if err := fn(ctx); err != nil && ctx.Err() == nil {
				a.Log.Error("periodic work failed", "work", name, "error", err)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(interval):
			}
		}
	})
}

// Consume handles the events of a stream in the background.
func (a *App) Consume(sub bus.Subscription) {
	a.Go("events of "+sub.Stream, func(ctx context.Context) error { return a.Bus.Consume(ctx, sub) })
}

// Serve answers HTTP requests until the service stops.
func (a *App) Serve(addr string, handler http.Handler) {
	a.Go("http", func(ctx context.Context) error {
		server := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
		closed := make(chan struct{})
		context.AfterFunc(ctx, func() {
			defer close(closed)
			grace, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_ = server.Shutdown(grace)
		})
		a.Log.Info("listening", "addr", addr)
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		<-closed // The requests in hand are answered.
		return nil
	})
}

func (a *App) wait() {
	done := make(chan struct{})
	go func() {
		a.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		a.Log.Warn("some work did not finish in time")
	}
}

func (a *App) heartbeat(ctx context.Context) error {
	for {
		err := a.Bus.Announce(event.Heartbeat, event.Beat{
			Service: a.Name, StartedAt: a.StartedAt, Details: map[string]any{},
		})
		if err != nil {
			a.Log.Warn("heartbeat was not sent", "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(30 * time.Second):
		}
	}
}

func (a *App) saveFailed(ctx context.Context, subject string, data []byte, cause error) {
	_, err := a.DB.Exec(ctx,
		`INSERT INTO failed_jobs (service, subject, event, error) VALUES ($1, $2, to_jsonb($3::text), $4)`,
		a.Name, subject, string(data), cause.Error())
	if err != nil {
		a.Log.Error("failed event was not saved", "subject", subject, "error", err)
	}
}
