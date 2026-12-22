// Command control-api is where the owner manages the server: chats, settings, schedule, digests and status.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/dimbo1324/chatradar/backend/internal/api"
	"github.com/dimbo1324/chatradar/backend/internal/backup"
	"github.com/dimbo1324/chatradar/backend/internal/bus"
	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/schedule"
	"github.com/dimbo1324/chatradar/backend/internal/service"
	"github.com/dimbo1324/chatradar/backend/internal/watch"
	"github.com/dimbo1324/chatradar/backend/internal/web"
)

func main() {
	service.Main("control-api", service.Options{Migrate: true}, func(ctx context.Context, app *service.App) error {
		var (
			addr      = app.Env.String("LISTEN_ADDR", ":8080")
			token     = app.Env.Required("INTERNAL_TOKEN")
			backupDir = app.Env.String("BACKUP_DIR", "")
			keep      = app.Env.String("BACKUP_KEEP", "14")
		)
		if err := app.Env.Err(); err != nil {
			return err
		}
		keepBackups, err := strconv.Atoi(keep)
		if err != nil || keepBackups < 1 {
			return errors.New("CHATRADAR_BACKUP_KEEP must be a number from 1")
		}
		watcher := watch.New(app.DB, app.Bus, app.Log)
		if err := watcher.Start(ctx); err != nil {
			return fmt.Errorf("watch: %w", err)
		}
		jobs := &schedule.Runner{Source: app.Name, DB: app.DB, Loc: app.Loc, Log: app.Log}
		if err := jobs.Setup(ctx); err != nil {
			return fmt.Errorf("schedule: %w", err)
		}
		backups := backup.New(backupDir, keepBackups, &app.DB.Config().ConnConfig.Config, app.Bus.Alert, app.Log)
		server := api.New(app.Name, app.DB, app.Bus, jobs, backups, watcher, app.Loc, app.Log)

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
		app.Consume(bus.Subscription{
			Stream: "JOB", Subjects: []string{event.JobBackupRun}, Handle: backups.Handler(ctx),
		})
		app.Serve(addr, root)
		return nil
	})
}
