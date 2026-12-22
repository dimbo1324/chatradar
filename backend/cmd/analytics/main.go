// Command analytics finds copies and discussions and counts the terms of every day.
package main

import (
	"context"
	"time"

	"github.com/dimbo1324/chatradar/backend/internal/analytics"
	"github.com/dimbo1324/chatradar/backend/internal/bus"
	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/service"
)

func main() {
	service.Main("analytics", service.Options{}, func(_ context.Context, app *service.App) error {
		a := analytics.New(app.DB, app.Loc, app.Log)
		app.Consume(bus.Subscription{Stream: "MSG", Subjects: []string{"msg.>"}, Handle: a.HandleMessages})
		app.Consume(bus.Subscription{Stream: "JOB", Subjects: []string{event.JobAnalyticsRun}, Handle: a.HandleJob})
		app.Every("refresh", 5*time.Minute, a.Refresh)
		return nil
	})
}
