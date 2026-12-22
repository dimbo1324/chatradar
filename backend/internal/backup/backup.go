// Package backup makes dumps of Postgres with pg_dump, one file each, and keeps the newest of them.
package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/dimbo1324/chatradar/backend/internal/event"
)

const (
	timeLimit = 2 * time.Hour
	// After so many failures of one event the owner is told, and the bus does not deliver it again. The bus itself
	// gives up after 5 and sends an alert of its own: with a smaller number here there is one alert, not two.
	attempts = 4
)

// ErrOff means that there is no folder for the backups.
var ErrOff = errors.New("резервные копии выключены: не задана переменная CHATRADAR_BACKUP_DIR")

// File is a finished dump. CreatedAt is the moment it was begun: what came later is not in it.
type File struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

// Maker makes the backups.
type Maker struct {
	dir   string // Empty: backups are off.
	keep  int
	alert func(ctx context.Context, body event.AlertBody)
	log   *slog.Logger

	// Tests replace it.
	dump func(ctx context.Context, to *os.File) error
	// By the id of the event. Only the consumer uses it.
	failures map[string]int
}

// New returns a maker that keeps so many dumps of a database in a folder. The folder must exist: one that is missing
// is a disk that is not connected, rather than a folder to create.
func New(
	dir string,
	keep int,
	db *pgconn.Config,
	alert func(ctx context.Context, body event.AlertBody),
	log *slog.Logger,
) *Maker {
	return &Maker{
		dir: dir, keep: max(keep, 1), alert: alert, log: log,
		dump: pgDump(environment(db)), failures: map[string]int{},
	}
}

// On tells whether there is a folder for the backups.
func (m *Maker) On() bool { return m.dir != "" }

// Handler handles job.backup.run. The bus lets the work in hand finish when the service stops; a dump may take too
// long for that, so stop ends it, and the next process gets the event again.
func (m *Maker) Handler(stop context.Context) func(ctx context.Context, e event.Envelope) error {
	return func(ctx context.Context, e event.Envelope) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(stop, cancel)()
		return m.handle(ctx, e, time.Now())
	}
}

func (m *Maker) handle(ctx context.Context, e event.Envelope, now time.Time) error {
	if !m.On() {
		m.log.Info("no backup: CHATRADAR_BACKUP_DIR is not set")
		return nil
	}
	err := m.answer(ctx, e.TS, now)
	if err == nil {
		delete(m.failures, e.ID)
		return nil
	}
	if ctx.Err() != nil {
		return err // The service stops: that is not a failure of the backup.
	}
	m.failures[e.ID]++
	if !lasting(err) && m.failures[e.ID] < attempts {
		return err
	}
	delete(m.failures, e.ID)
	m.log.Error("backup failed", "error", err)
	m.alert(ctx, event.AlertBody{
		Level: "warning", Code: "backup_failed", Text: "Резервная копия базы не сделана: " + reason(err) + ".",
	})
	return nil
}

// answer makes a dump, unless there is one that was begun after it had been asked for: then the event was delivered
// again, or it waited while a later one was handled.
func (m *Maker) answer(ctx context.Context, asked, now time.Time) error {
	files, err := m.List()
	if err != nil {
		return err
	}
	asked = asked.Truncate(time.Second) // As exact as the names.
	for _, f := range files {
		// A dump from the future is the trace of a wrong clock.
		if !f.CreatedAt.Before(asked) && !f.CreatedAt.After(now) {
			m.log.Info("backup is made already", "file", f.Name)
			return nil
		}
	}
	return m.make(ctx, now)
}

func (m *Maker) make(ctx context.Context, now time.Time) error {
	m.removeParts()
	started := time.Now()
	path := filepath.Join(m.dir, fileName(now))
	size, err := m.write(ctx, path+partSuffix)
	if err == nil {
		err = os.Rename(path+partSuffix, path)
	}
	if err != nil {
		m.removeParts()
		return err
	}
	m.log.Info("backup made", "file", filepath.Base(path), "size", size, "took_ms", time.Since(started).Milliseconds())
	m.rotate()
	return nil
}

// write returns when the dump is on the disk.
func (m *Maker) write(ctx context.Context, path string) (size int64, err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if err := m.dump(ctx, f); err != nil {
		return 0, err
	}
	if err := f.Sync(); err != nil {
		return 0, err
	}
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// List returns the finished dumps, the newest first.
func (m *Maker) List() ([]File, error) {
	if !m.On() {
		return nil, ErrOff
	}
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return nil, err
	}
	files := []File{}
	for _, entry := range entries {
		at, ok := parseName(entry.Name())
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue // It was removed a moment ago.
		}
		if err != nil {
			return nil, err
		}
		files = append(files, File{Name: entry.Name(), Size: info.Size(), CreatedAt: at})
	}
	slices.SortFunc(files, func(a, b File) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return files, nil
}

// rotate removes the dumps beyond the number to keep. The new dump is good without it, so an error is only logged.
func (m *Maker) rotate() {
	files, err := m.List()
	if err != nil {
		m.log.Warn("old backups were not removed", "error", err)
		return
	}
	for _, f := range files[min(m.keep, len(files)):] {
		m.remove(f.Name)
	}
}

// removeParts removes what unfinished dumps left.
func (m *Maker) removeParts() {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		m.log.Warn("unfinished backups were not removed", "error", err)
		return
	}
	for _, entry := range entries {
		name, part := strings.CutSuffix(entry.Name(), partSuffix)
		if _, ours := parseName(name); part && ours && entry.Type().IsRegular() {
			m.remove(entry.Name())
		}
	}
}

func (m *Maker) remove(name string) {
	if err := os.Remove(filepath.Join(m.dir, name)); err != nil {
		m.log.Warn("file was not removed", "file", name, "error", err)
		return
	}
	m.log.Info("file removed", "file", name)
}

const (
	namePrefix = "chatradar-"
	nameTime   = "20060102-150405"
	nameSuffix = ".dump"
	partSuffix = ".part" // After the whole name, while the dump is being written.
)

func fileName(at time.Time) string { return namePrefix + at.UTC().Format(nameTime) + nameSuffix }

// parseName knows the names fileName gives and no others: the folder is the owner's and may hold anything.
func parseName(name string) (time.Time, bool) {
	middle, ok := strings.CutPrefix(strings.TrimSuffix(name, nameSuffix), namePrefix)
	if !ok {
		return time.Time{}, false
	}
	at, err := time.Parse(nameTime, middle)
	return at, err == nil && fileName(at) == name
}

// lasting tells whether another attempt would end in the same way.
func lasting(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, context.DeadlineExceeded) || noFolder(err)
}

func noFolder(err error) bool { return errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) }

func reason(err error) string {
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "не найдена программа pg_dump"
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("pg_dump не закончил за %d ч", int(timeLimit.Hours()))
	case noFolder(err):
		return "папка для копий недоступна"
	}
	return "подробности в журнале control-api"
}
