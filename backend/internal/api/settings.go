package api

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dimbo1324/chatradar/backend/internal/backup"
	"github.com/dimbo1324/chatradar/backend/internal/digest"
	"github.com/dimbo1324/chatradar/backend/internal/schedule"
	"github.com/dimbo1324/chatradar/backend/internal/settings"
	"github.com/dimbo1324/chatradar/backend/internal/web"
)

func (s *Server) getSettings(r *http.Request) (any, error) {
	return settings.Load(r.Context(), s.db)
}

func (s *Server) updateSettings(r *http.Request, p params) (any, error) {
	body, err := web.Read[settings.Patch](r)
	if err != nil {
		return nil, err
	}
	p["digest_target"], p["digest_tags"] = body.DigestTarget != nil, body.DigestTags != nil // Only that they changed.
	if body.DigestTopN != nil {
		p["digest_top_n"] = *body.DigestTopN
	}
	if body.DigestTarget != nil {
		clean, err := target(*body.DigestTarget)
		if err != nil {
			return nil, err
		}
		body.DigestTarget = &clean
	}
	if body.DigestTags != nil {
		clean := cleanTags(*body.DigestTags)
		body.DigestTags = &clean
	}

	var set settings.Settings
	ctx := r.Context()
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		old, err := settings.Load(ctx, tx)
		if err != nil {
			return err
		}
		if set, err = body.Apply(old); err != nil {
			return web.BadRequest(err.Error())
		}
		if err := checkSettings(old, set, body.Confirm); err != nil {
			return err
		}
		return settings.Save(ctx, tx, set)
	})
	if err != nil {
		return nil, err
	}
	p["digest_mode"] = set.DigestMode
	return set, nil
}

// checkSettings guards the automatic mode: in it the digests go to the channel without a question.
func checkSettings(old, set settings.Settings, confirmed bool) error {
	if set.DigestMode != settings.Auto {
		return nil
	}
	if set.DigestTarget == "" {
		return web.Conflict("для режима auto нужен digest_target")
	}
	if old.DigestMode != settings.Auto || old.DigestTarget != set.DigestTarget {
		return web.Confirm(confirmed)
	}
	return nil
}

// approveAfter is the time the owner has to reject a draft in the automatic mode.
const approveAfter = 6 * time.Hour

// ApproveDigests publishes the drafts the owner left without an answer, when the mode is automatic.
func (s *Server) ApproveDigests(ctx context.Context) error {
	set, err := settings.Load(ctx, s.db)
	if err != nil || set.DigestMode != settings.Auto {
		return err
	}
	n, err := digest.ApproveOld(ctx, s.db, approveAfter, set.DigestTarget)
	if n > 0 {
		s.log.Info("digests approved by the automatic mode", "count", n)
	}
	return err
}

func (s *Server) listJobs(r *http.Request) (any, error) {
	return s.jobs.List(r.Context())
}

func (s *Server) updateJob(r *http.Request, p params) (any, error) {
	body, err := web.Read[schedule.Patch](r)
	if err != nil {
		return nil, err
	}
	p["cron"] = body.Cron != nil
	if body.Enabled != nil {
		p["enabled"] = *body.Enabled
	}
	if body.Cron != nil {
		if err := s.jobs.Check(*body.Cron); err != nil {
			return nil, web.BadRequest(err.Error())
		}
	}
	job, err := s.jobs.Update(r.Context(), r.PathValue("name"), body)
	if err != nil {
		return nil, err
	}
	p["job"] = job.Name
	return job, nil
}

func (s *Server) runJob(r *http.Request, p params) (any, error) {
	name := r.PathValue("name")
	if name == schedule.Backup && !s.backups.On() {
		return nil, backup.ErrOff
	}
	if err := s.jobs.Run(r.Context(), name); err != nil {
		return nil, err
	}
	p["job"] = name
	return web.OK, nil
}
