package agent

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dimbo1324/chatradar/backend/internal/llm"
	"github.com/dimbo1324/chatradar/backend/internal/period"
	"github.com/dimbo1324/chatradar/backend/internal/search"
	"github.com/dimbo1324/chatradar/backend/internal/tools"
	"github.com/dimbo1324/chatradar/backend/internal/web"
)

// Routes adds the HTTP API of the agent for the bot and hdctl. The owner's own search sees every chat.
func (a *Agent) Routes(mux *http.ServeMux, searcher *search.Searcher) {
	mux.HandleFunc("POST /v1/ask", web.Handle(func(r *http.Request) (any, error) {
		q, err := web.Read[Question](r)
		if err != nil {
			return nil, err
		}
		if q.Question = strings.TrimSpace(q.Question); q.Question == "" {
			return nil, web.BadRequest("пустой вопрос")
		}
		answer, err := a.Ask(r.Context(), q)
		return answer, explain(err)
	}))

	mux.HandleFunc("POST /v1/answers/{id}/rating", web.Handle(func(r *http.Request) (any, error) {
		id, err := web.ID(r, "id")
		if err != nil {
			return nil, err
		}
		body, err := web.Read[struct {
			Rating int `json:"rating"`
		}](r)
		if err != nil {
			return nil, err
		}
		if body.Rating < -1 || body.Rating > 1 {
			return nil, web.BadRequest("rating: 1, -1 или 0")
		}
		found, err := a.Rate(r.Context(), id, body.Rating)
		if err == nil && !found {
			err = web.NotFound("ответ не найден")
		}
		return web.OK, err
	}))

	mux.HandleFunc("GET /v1/search", web.Handle(func(r *http.Request) (any, error) {
		query := r.URL.Query()
		var f search.Filter
		if s := query.Get("period"); s != "" {
			p, err := period.Parse(s, time.Now().In(a.Loc))
			if err != nil {
				return nil, web.BadRequest(err.Error())
			}
			f.From, f.To = p.From, p.To
		}
		for _, s := range query["chat"] {
			id, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return nil, web.BadRequest("chat: нужен id")
			}
			f.Chats = append(f.Chats, id)
		}
		limit, err := web.Int(r, "limit", search.DefaultLimit)
		if err != nil {
			return nil, err
		}
		offset, err := web.Int(r, "offset", 0)
		if err != nil {
			return nil, err
		}
		return searcher.Search(r.Context(), query.Get("q"), f, limit, offset)
	}))

	mux.HandleFunc("GET /v1/tools", web.Handle(func(*http.Request) (any, error) { return a.Tools.Specs(), nil }))

	mux.HandleFunc("POST /v1/tools/{name}", web.Handle(func(r *http.Request) (any, error) {
		args, err := web.Read[json.RawMessage](r)
		if err != nil {
			return nil, err
		}
		result, err := a.Tools.Call(r.Context(), tools.Caller{}, r.PathValue("name"), args)
		return result.Value, explain(err)
	}))
}

// explain turns the errors the owner can do something about into answers.
func explain(err error) error {
	var mistake *tools.UserError
	switch {
	case errors.As(err, &mistake):
		return web.BadRequest(mistake.Message)
	case errors.Is(err, tools.ErrUnknown):
		return web.NotFound(err.Error())
	case errors.Is(err, llm.ErrBusy):
		return web.Unavailable(llm.ErrBusy.Error())
	case errors.Is(err, llm.ErrDown):
		slog.Warn("no model answered", "error", err)
		return web.Unavailable(llm.ErrDown.Error())
	case errors.Is(err, llm.ErrNoModel), errors.Is(err, ErrNoAnswer):
		return web.Unavailable(err.Error())
	}
	return err
}
