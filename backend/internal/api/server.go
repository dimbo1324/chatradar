// Package api is the HTTP API of control-api: everything the owner can see and change, except search and questions.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dimbo1324/chatradar/backend/internal/backup"
	"github.com/dimbo1324/chatradar/backend/internal/bus"
	"github.com/dimbo1324/chatradar/backend/internal/chats"
	"github.com/dimbo1324/chatradar/backend/internal/digest"
	"github.com/dimbo1324/chatradar/backend/internal/schedule"
	"github.com/dimbo1324/chatradar/backend/internal/watch"
	"github.com/dimbo1324/chatradar/backend/internal/web"
)

// Server answers the requests.
type Server struct {
	source  string // The name of the service, for its events.
	db      *pgxpool.Pool
	jobs    *schedule.Runner
	backups *backup.Maker
	watch   *watch.Watcher
	loc     *time.Location
	log     *slog.Logger

	// Tests replace them.
	request func(ctx context.Context, subject string, req, reply any, timeout time.Duration) error
	audit   func(ctx context.Context, e auditEntry)
}

// New returns a server.
func New(
	source string,
	db *pgxpool.Pool,
	b *bus.Bus,
	jobs *schedule.Runner,
	backups *backup.Maker,
	watcher *watch.Watcher,
	loc *time.Location,
	log *slog.Logger,
) *Server {
	s := &Server{
		source: source, db: db, jobs: jobs, backups: backups, watch: watcher, loc: loc, log: log, request: b.Request,
	}
	s.audit = s.saveAudit
	return s
}

// Routes adds the whole API.
func (s *Server) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/status", s.read(s.status))
	mux.HandleFunc("GET /v1/media", s.read(s.media))
	mux.HandleFunc("GET /v1/hot", s.read(s.hot))
	mux.HandleFunc("POST /v1/reindex", s.change("reindex", s.reindex))
	mux.HandleFunc("POST /v1/audit", web.Handle(s.addAudit))

	mux.HandleFunc("GET /v1/chats", s.read(s.listChats))
	mux.HandleFunc("POST /v1/chats", s.change("chat.add", s.addChat))
	mux.HandleFunc("PATCH /v1/chats/{id}", s.change("chat.update", s.updateChat))
	mux.HandleFunc("DELETE /v1/chats/{id}", s.change("chat.remove", s.removeChat))
	mux.HandleFunc("POST /v1/chats/{id}/recheck", s.change("chat.recheck", s.recheckChat))

	mux.HandleFunc("POST /v1/collector/pause", s.change("collector.pause", s.simpleCommand("pause")))
	mux.HandleFunc("POST /v1/collector/resume", s.change("collector.resume", s.simpleCommand("resume")))
	mux.HandleFunc("POST /v1/telegram/login/start", s.change("telegram.login.start", s.loginStart))
	mux.HandleFunc("POST /v1/telegram/login/code", s.change("telegram.login.code", s.loginCode))
	mux.HandleFunc("POST /v1/telegram/login/password", s.change("telegram.login.password", s.loginPassword))
	mux.HandleFunc("POST /v1/telegram/logout", s.change("telegram.logout", s.logout))
	mux.HandleFunc("GET /v1/telegram/dialogs", s.read(s.dialogs))

	mux.HandleFunc("GET /v1/digests", s.read(s.listDigests))
	mux.HandleFunc("GET /v1/digests/{id}", s.read(s.getDigest))
	mux.HandleFunc("POST /v1/digests", s.change("digest.create", s.createDigest))
	mux.HandleFunc("POST /v1/digests/{id}/publish", s.change("digest.publish", s.publishDigest))
	mux.HandleFunc("POST /v1/digests/{id}/reject", s.change("digest.reject", s.rejectDigest))
	mux.HandleFunc("POST /v1/digests/{id}/items/{n}/remove", s.change("digest.item.remove", s.removeDigestItem))
	mux.HandleFunc("PUT /v1/digests/{id}/content", s.change("digest.edit", s.editDigest))
	mux.HandleFunc("POST /v1/digests/{id}/feedback", s.change("digest.feedback", s.rateDigest))
	mux.HandleFunc("POST /v1/digests/{id}/published", s.change("digest.published", s.digestPublished))

	mux.HandleFunc("GET /v1/jobs", s.read(s.listJobs))
	mux.HandleFunc("PATCH /v1/jobs/{name}", s.change("job.update", s.updateJob))
	mux.HandleFunc("POST /v1/jobs/{name}/run", s.change("job.run", s.runJob))
	mux.HandleFunc("GET /v1/backups", s.read(s.listBackups))

	mux.HandleFunc("GET /v1/interests", s.read(s.listInterests))
	mux.HandleFunc("PUT /v1/interests/{name}", s.change("interest.save", s.saveInterest))
	mux.HandleFunc("DELETE /v1/interests/{name}", s.change("interest.remove", s.removeInterest))
	mux.HandleFunc("POST /v1/interests/{name}/examples", s.change("interest.example", s.addExample))

	mux.HandleFunc("GET /v1/settings", s.read(s.getSettings))
	mux.HandleFunc("PATCH /v1/settings", s.change("settings.update", s.updateSettings))
}

// params are the details of an action for the journal: ids, numbers and flags. Never names or texts.
type params map[string]any

func (s *Server) read(fn func(r *http.Request) (any, error)) http.HandlerFunc {
	return web.Handle(func(r *http.Request) (any, error) {
		value, err := fn(r)
		return value, explain(err)
	})
}

// change runs an action and writes it into the journal, whatever its end is.
func (s *Server) change(action string, fn func(r *http.Request, p params) (any, error)) http.HandlerFunc {
	return web.Handle(func(r *http.Request) (any, error) {
		p := params{}
		value, err := fn(r, p)
		err = explain(err)
		s.audit(r.Context(), auditEntry{Actor: web.Actor(r), Action: action, Result: result(err), Params: p})
		return value, err
	})
}

func result(err error) string {
	if err == nil {
		return "ok"
	}
	var known *web.Error
	if errors.As(err, &known) {
		return known.Code
	}
	return "internal"
}

// explain turns the errors the owner can do something about into answers.
func explain(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, chats.ErrNotFound), errors.Is(err, digest.ErrNotFound), errors.Is(err, digest.ErrNoItem),
		errors.Is(err, schedule.ErrNotFound):
		return web.NotFound(err.Error())
	case errors.Is(err, digest.ErrStatus), errors.Is(err, digest.ErrLastItem), errors.Is(err, digest.ErrNoTarget),
		errors.Is(err, digest.ErrEmpty), errors.Is(err, backup.ErrOff):
		return web.Conflict(err.Error())
	}
	return err
}

type auditEntry struct {
	Actor  string
	Action string
	Result string
	Params params
}

func (s *Server) saveAudit(ctx context.Context, e auditEntry) {
	// The action has happened, even if the client did not wait for the answer.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.insertAudit(ctx, e); err != nil {
		s.log.Error("action was not written into the journal", "action", e.Action, "error", err)
	}
}

func (s *Server) insertAudit(ctx context.Context, e auditEntry) error {
	if e.Params == nil {
		e.Params = params{}
	}
	data, err := json.Marshal(e.Params)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `INSERT INTO audit_log (actor, action, params, result) VALUES ($1, $2, $3, $4)`,
		e.Actor, e.Action, string(data), e.Result)
	return err
}
