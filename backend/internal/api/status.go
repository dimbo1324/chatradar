package api

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"runtime/debug"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/hot"
	"github.com/dimbo1324/chatradar/backend/internal/outbox"
	"github.com/dimbo1324/chatradar/backend/internal/watch"
	"github.com/dimbo1324/chatradar/backend/internal/web"
)

// status is the answer of GET /v1/status. The room on the disk is not in it: this service does not see the disk.
type status struct {
	Version   string           `json:"version"`
	Services  []serviceStatus  `json:"services"`
	Collector *watch.Collector `json:"collector"`
	Queues    []queue          `json:"queues"`
	Messages  int64            `json:"messages"`
}

type serviceStatus struct {
	Name      string         `json:"name"`
	Alive     bool           `json:"alive"`
	At        time.Time      `json:"at"` // The last heartbeat.
	StartedAt time.Time      `json:"started_at"`
	Details   map[string]any `json:"details"`
}

// queue is work that waits and work that failed for good. The names: media.<type>, link, outbox (events that are not
// sent yet) and events (those no service could handle, in the last week).
type queue struct {
	Name    string `json:"name"`
	Pending int64  `json:"pending"`
	Failed  int64  `json:"failed"`
}

func (s *Server) status(r *http.Request) (any, error) {
	ctx := r.Context()
	services, err := s.services(ctx)
	if err != nil {
		return nil, err
	}
	queues, err := s.queues(ctx)
	if err != nil {
		return nil, err
	}
	out := status{Version: version(), Services: services, Collector: s.watch.Collector(), Queues: queues}
	err = s.db.QueryRow(ctx, `SELECT count(*) FROM messages WHERE deleted_at IS NULL`).Scan(&out.Messages)
	return out, err
}

func (s *Server) services(ctx context.Context) ([]serviceStatus, error) {
	rows, err := s.db.Query(ctx, `SELECT service, at, started_at, details FROM heartbeats ORDER BY service`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (serviceStatus, error) {
		var (
			one     serviceStatus
			details []byte
		)
		if err := row.Scan(&one.Name, &one.At, &one.StartedAt, &details); err != nil {
			return one, err
		}
		one.Alive = time.Since(one.At) <= watch.SilentAfter
		err := json.Unmarshal(details, &one.Details)
		return one, err
	})
}

func (s *Server) queues(ctx context.Context) ([]queue, error) {
	rows, err := s.db.Query(ctx, `
		SELECT 'media.' || type, count(DISTINCT sha256) FILTER (WHERE status = 'pending'),
			count(DISTINCT sha256) FILTER (WHERE status = 'failed')
		FROM message_media WHERE status IN ('pending', 'failed') GROUP BY type
		UNION ALL SELECT 'link', count(*) FILTER (WHERE status = 'pending'), count(*) FILTER (WHERE status = 'failed')
		FROM links
		UNION ALL SELECT 'outbox', count(*), 0 FROM outbox
		UNION ALL SELECT 'events', 0, count(*) FROM failed_jobs WHERE at > now() - interval '7 days'
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[queue])
}

// version is the commit the program was built from, when the build knew it.
func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" && len(setting.Value) >= 7 {
			return setting.Value[:7]
		}
	}
	return "dev"
}

type mediaCount struct {
	Type   string `json:"type"`
	Status string `json:"status"`
	Count  int64  `json:"count"`
}

func (s *Server) media(r *http.Request) (any, error) {
	rows, err := s.db.Query(r.Context(),
		`SELECT type, status, count(*) FROM message_media GROUP BY type, status ORDER BY type, status`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[mediaCount])
}

func (s *Server) hot(r *http.Request) (any, error) {
	chosen, err := s.period(r.URL.Query().Get("period"))
	if err != nil {
		return nil, err
	}
	limit, err := web.Int(r, "limit", 10)
	if err != nil {
		return nil, err
	}
	if limit < 1 || limit > 50 {
		return nil, web.BadRequest("limit: от 1 до 50")
	}
	return hot.Find(r.Context(), s.db, hot.Query{From: chosen.From, To: chosen.To, Limit: limit})
}

func (s *Server) reindex(r *http.Request, p params) (any, error) {
	body, err := web.Read[event.IndexRebuild](r)
	if err != nil {
		return nil, err
	}
	p["all"] = body.ChatID == nil
	if body.ChatID != nil {
		p["chat_id"] = *body.ChatID
	}
	return web.OK, outbox.Add(r.Context(), s.db, s.source, event.JobIndexRebuild, body)
}

var word = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

// addAudit writes what the bot did by itself, such as refusing a stranger.
func (s *Server) addAudit(r *http.Request) (any, error) {
	body, err := web.Read[struct {
		Action string `json:"action"`
		Result string `json:"result"`
		Params params `json:"params"`
	}](r)
	if err != nil {
		return nil, err
	}
	if body.Result == "" {
		body.Result = "ok"
	}
	if !word.MatchString(body.Action) || !word.MatchString(body.Result) {
		return nil, web.BadRequest("action и result: короткие слова латиницей")
	}
	if !plain(body.Params) {
		return nil, web.BadRequest("params: только числа, флаги и короткие слова латиницей")
	}
	return web.OK, s.insertAudit(r.Context(), auditEntry{
		Actor: web.Actor(r), Action: body.Action, Result: body.Result, Params: body.Params,
	})
}

// plain keeps texts and names out of the journal.
func plain(p params) bool {
	if len(p) > 20 {
		return false
	}
	for key, value := range p {
		if !word.MatchString(key) {
			return false
		}
		switch v := value.(type) {
		case nil, bool, float64:
		case string:
			if !word.MatchString(v) {
				return false
			}
		default:
			return false
		}
	}
	return true
}
