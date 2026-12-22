// Command control-api is where the owner manages the server: chats, settings, schedule, digests and status.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/dimbo1324/chatradar/backend/internal/api"
	"github.com/dimbo1324/chatradar/backend/internal/schedule"
	"github.com/dimbo1324/chatradar/backend/internal/service"
	"github.com/dimbo1324/chatradar/backend/internal/watch"
	"github.com/dimbo1324/chatradar/backend/internal/web"
)

func main() {
	service.Main("control-api", service.Options{Migrate: true}, func(ctx context.Context, app *service.App) error {
		var (
			addr  = app.Env.String("LISTEN_ADDR", ":8080")
			token = app.Env.Required("INTERNAL_TOKEN")
		)
		if err := app.Env.Err(); err != nil {
			return err
		}
		watcher := watch.New(app.DB, app.Bus, app.Log)
		if err := watcher.Start(ctx); err != nil {
			return fmt.Errorf("watch: %w", err)
		}
		jobs := &schedule.Runner{Source: app.Name, DB: app.DB, Loc: app.Loc, Log: app.Log}
		if err := jobs.Setup(ctx); err != nil {
			return fmt.Errorf("schedule: %w", err)
		}
		server := api.New(app.Name, app.DB, app.Bus, jobs, watcher, app.Loc, app.Log)

		mux := http.NewServeMux()
		server.Routes(mux)
		root := http.NewServeMux()
		web.Health(root, func(ctx context.Context) error {
			if !app.Bus.Connected() {
				return errors.New("no connection to nats")
			}
			if app.DB.Ping(ctx) != nil {
				return errors.New("no connection to postgres")
			}
			return nil
		})
		root.Handle("/v1/", web.Auth(token, mux))

		app.Every("watch", 15*time.Second, watcher.Tick)
		app.Every("schedule", 20*time.Second, jobs.Tick)
		app.Every("digests", 5*time.Minute, server.ApproveDigests)
		app.Serve(addr, root)
		return nil
	})
}
