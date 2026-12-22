// Command agent searches, answers questions, serves the tools over MCP and writes digest drafts.
package main

import (
	"context"
	"errors"
	"net/http"

	"github.com/dimbo1324/chatradar/backend/internal/agent"
	"github.com/dimbo1324/chatradar/backend/internal/bus"
	"github.com/dimbo1324/chatradar/backend/internal/digest"
	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/llm"
	"github.com/dimbo1324/chatradar/backend/internal/mcp"
	"github.com/dimbo1324/chatradar/backend/internal/search"
	"github.com/dimbo1324/chatradar/backend/internal/service"
	"github.com/dimbo1324/chatradar/backend/internal/tools"
	"github.com/dimbo1324/chatradar/backend/internal/web"
)

func main() {
	service.Main("agent", service.Options{}, func(_ context.Context, app *service.App) error {
		var (
			addr     = app.Env.String("LISTEN_ADDR", ":8090")
			token    = app.Env.Required("INTERNAL_TOKEN")
			mcpToken = app.Env.String("MCP_TOKEN", "")
			card     llm.Lock
		)
		if app.Env.Bool("GPU_LOCK", false) {
			card = func(ctx context.Context) (func(), error) { return app.Bus.Lock(ctx, bus.GPU) }
		}
		models := llm.FromEnv(app.Env, card)
		if err := app.Env.Err(); err != nil {
			return err
		}
		searcher := search.New(app.DB, app.Bus, app.Log)
		registry := tools.New(app.DB, app.Bus, searcher, app.Loc)
		a := &agent.Agent{DB: app.DB, Tools: registry, Models: models, Loc: app.Loc, Log: app.Log}
		builder := &digest.Builder{
			Source: app.Name, DB: app.DB, Bus: app.Bus, Models: models, Loc: app.Loc, Log: app.Log,
		}

		api := http.NewServeMux()
		a.Routes(api, searcher)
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
		root.Handle("/v1/", web.Auth(token, api))
		if mcpToken != "" {
			root.Handle("/mcp", web.Auth(mcpToken, mcp.Handler(registry, app.Log)))
		}
		app.Serve(addr, root)
		app.Consume(bus.Subscription{Stream: "JOB", Subjects: []string{event.JobDigestBuild}, Handle: builder.HandleJob})
		return nil
	})
}
