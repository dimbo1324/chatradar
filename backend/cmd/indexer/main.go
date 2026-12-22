// Command indexer copies the archive into Postgres and announces new messages, media and links.
package main

import (
	"context"

	"github.com/dimbo1324/chatradar/backend/internal/bus"
	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/index"
	"github.com/dimbo1324/chatradar/backend/internal/service"
)

func main() {
	service.Main("indexer", service.Options{}, func(_ context.Context, app *service.App) error {
		root := app.Env.String("ARCHIVE_DIR", "data/archive")
		if err := app.Env.Err(); err != nil {
			return err
		}
		ix := index.New(app.DB, root, app.Log)
		app.Every("archive", index.Interval, ix.Pass)
		app.Consume(bus.Subscription{Stream: "ENRICH", Subjects: []string{"enrich.>"}, Handle: ix.HandleEnriched})
		app.Consume(bus.Subscription{Stream: "JOB", Subjects: []string{event.JobIndexRebuild}, Handle: ix.HandleJob})
		return nil
	})
}
