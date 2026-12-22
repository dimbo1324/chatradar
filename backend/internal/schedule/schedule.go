package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dimbo1324/chatradar/backend/internal/event"
	"github.com/dimbo1324/chatradar/backend/internal/outbox"
	"github.com/dimbo1324/chatradar/backend/internal/period"
)

// What to do with a job whose time passed while the server slept.
const (
	Skip    = "skip"     // Go on to the next time.
	RunOnce = "run_once" // Run once late, however many times were missed.
)

const (
	onTime  = 5 * time.Minute    // A smaller delay is not a miss.
	maxLate = 3 * 24 * time.Hour // Later than that nobody needs it.
)

// Job is one line of the schedule.
type Job struct {
	Name      string     `json:"name"`
	Cron      string     `json:"cron"`
	Enabled   bool       `json:"enabled"`
	Misfire   string     `json:"misfire"`
	LastRunAt *time.Time `json:"last_run_at"`
	NextRunAt *time.Time `json:"next_run_at"`
}

// task is what a job does: it announces an event. at is the time the job was planned for.
type task struct {
	name, cron, misfire string
	subject             string
	payload             func(at time.Time) any
}

// Backup is the job that needs a setting of the server, so others ask for it by name.
const Backup = "backup"

var tasks = []task{
	{"analytics", "7 * * * *", Skip, event.JobAnalyticsRun, func(time.Time) any { return struct{}{} }},
	{"topics", "0 2 * * *", RunOnce, event.JobTopicsBuild, lastWeek},
	{"digest", "0 10 * * 0", RunOnce, event.JobDigestBuild, lastWeek},
	{Backup, "0 3 * * *", RunOnce, event.JobBackupRun, func(time.Time) any { return struct{}{} }},
}

func lastWeek(at time.Time) any {
	p := period.Last(7, at)
	return event.PeriodJob{From: p.From.UTC(), To: p.To.UTC()}
}

func find(name string) (task, bool) {
	for _, t := range tasks {
		if t.name == name {
			return t, true
		}
	}
	return task{}, false
}

// ErrNotFound means that there is no such job.
var ErrNotFound = errors.New("задание не найдено")

// Runner runs the jobs that are due.
type Runner struct {
	Source string // The service that runs them.
	DB     *pgxpool.Pool
	Loc    *time.Location
	Log    *slog.Logger
}

// Setup adds the jobs the schedule does not have yet. What the owner changed stays.
func (r *Runner) Setup(ctx context.Context) error {
	for _, t := range tasks {
		cron, err := Parse(t.cron, r.Loc)
		if err != nil {
			return fmt.Errorf("job %s: %w", t.name, err)
		}
		_, err = r.DB.Exec(ctx, `INSERT INTO schedules (name, cron, misfire, next_run_at) VALUES ($1, $2, $3, $4)
			ON CONFLICT (name) DO NOTHING`, t.name, t.cron, t.misfire, next(cron, time.Now()))
		if err != nil {
			return fmt.Errorf("job %s: %w", t.name, err)
		}
	}
	return nil
}

// Tick runs the jobs whose time has come.
func (r *Runner) Tick(ctx context.Context) error {
	var errs []error
	for _, t := range tasks {
		if err := r.tick(ctx, t, time.Now()); err != nil {
			errs = append(errs, fmt.Errorf("job %s: %w", t.name, err))
		}
	}
	return errors.Join(errs...)
}

// tick holds the row while it works, so two processes do not run a job twice. The event goes to the outbox together
// with the new plan: after a crash either both are there or none.
func (r *Runner) tick(ctx context.Context, t task, now time.Time) error {
	return pgx.BeginFunc(ctx, r.DB, func(tx pgx.Tx) error {
		var (
			spec, misfire string
			planned       *time.Time
		)
		err := tx.QueryRow(ctx, `SELECT cron, misfire, next_run_at FROM schedules
			WHERE name = $1 AND enabled AND (next_run_at IS NULL OR next_run_at <= $2) FOR UPDATE SKIP LOCKED`,
			t.name, now).Scan(&spec, &misfire, &planned)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		cron, err := Parse(spec, r.Loc)
		if err != nil {
			return err
		}
		var ranAt *time.Time
		if planned != nil {
			late := now.Sub(*planned)
			if runs(misfire, late) {
				ranAt = &now
				if err := outbox.Add(ctx, tx, r.Source, t.subject, t.payload(planned.In(r.Loc))); err != nil {
					return err
				}
			}
			r.Log.Info("job is due", "job", t.name, "runs", ranAt != nil, "late_s", int(late.Seconds()))
		}
		_, err = tx.Exec(ctx, `UPDATE schedules SET last_run_at = coalesce($2, last_run_at), next_run_at = $3
			WHERE name = $1`, t.name, ranAt, next(cron, now))
		return err
	})
}

// runs decides about a job that is late by so much.
func runs(misfire string, late time.Duration) bool {
	return late <= onTime || misfire == RunOnce && late <= maxLate
}

// next is Next for the database: nil when the time never comes.
func next(c Cron, after time.Time) *time.Time {
	t := c.Next(after)
	if t.IsZero() {
		return nil
	}
	return &t
}

const columns = `name, cron, enabled, misfire, last_run_at, next_run_at`

// List returns the schedule.
func (r *Runner) List(ctx context.Context) ([]Job, error) {
	rows, err := r.DB.Query(ctx, `SELECT `+columns+` FROM schedules ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Job])
}

// Run starts a job now. Its plan stays as it is.
func (r *Runner) Run(ctx context.Context, name string) error {
	t, ok := find(name)
	if !ok {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, r.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE schedules SET last_run_at = now() WHERE name = $1`, name); err != nil {
			return err
		}
		return outbox.Add(ctx, tx, r.Source, t.subject, t.payload(time.Now().In(r.Loc)))
	})
}

// Patch changes only the fields that are set.
type Patch struct {
	Cron    *string `json:"cron"`
	Enabled *bool   `json:"enabled"`
}

// Update changes a job and plans it anew. The expression must have been checked with Check.
func (r *Runner) Update(ctx context.Context, name string, p Patch) (Job, error) {
	var job Job
	err := pgx.BeginFunc(ctx, r.DB, func(tx pgx.Tx) error {
		var (
			spec    string
			enabled bool
		)
		err := tx.QueryRow(ctx, `SELECT cron, enabled FROM schedules WHERE name = $1 FOR UPDATE`, name).
			Scan(&spec, &enabled)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if p.Cron != nil {
			spec = *p.Cron
		}
		if p.Enabled != nil {
			enabled = *p.Enabled
		}
		cron, err := Parse(spec, r.Loc)
		if err != nil {
			return err
		}
		var planned *time.Time
		if enabled {
			planned = next(cron, time.Now())
		}
		rows, err := tx.Query(ctx, `UPDATE schedules SET cron = $2, enabled = $3, next_run_at = $4 WHERE name = $1
			RETURNING `+columns, name, spec, enabled, planned)
		if err != nil {
			return err
		}
		job, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Job])
		return err
	})
	return job, err
}

// Check says what is wrong with an expression.
func (r *Runner) Check(spec string) error {
	cron, err := Parse(spec, r.Loc)
	if err != nil {
		return err
	}
	if next(cron, time.Now()) == nil {
		return errors.New("cron: такая дата никогда не наступит")
	}
	return nil
}
