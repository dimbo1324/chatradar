package backup

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dimbo1324/chatradar/backend/internal/event"
)

var night = time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)

// fake is a maker without a database: a dump is one word.
type fake struct {
	*Maker
	dumps  int
	broken error
	alerts []event.AlertBody
}

func newFake(t *testing.T, keep int, files ...string) *fake {
	t.Helper()
	f := &fake{}
	alert := func(_ context.Context, body event.AlertBody) { f.alerts = append(f.alerts, body) }
	f.Maker = New(t.TempDir(), keep, &pgconn.Config{}, alert, slog.New(slog.DiscardHandler))
	f.dump = func(_ context.Context, to *os.File) error {
		f.dumps++
		if _, err := to.WriteString("dump"); err != nil {
			return err
		}
		return f.broken
	}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(f.dir, name), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *fake) files(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names // Sorted by ReadDir.
}

func asked(id string, at time.Time) event.Envelope {
	return event.Envelope{V: 1, ID: id, Type: event.JobBackupRun, TS: at}
}

func TestNames(t *testing.T) {
	at := night.Add(1234 * time.Millisecond).In(time.FixedZone("", -3*60*60))
	const name = "chatradar-20261222-060001.dump"
	if got := fileName(at); got != name {
		t.Errorf("got %s", got)
	}
	if got, ok := parseName(name); !ok || !got.Equal(night.Add(time.Second)) {
		t.Errorf("got %s, %v", got, ok)
	}
	for _, foreign := range []string{
		"", "chatradar-.dump", "chatradar-20261222-060001", "chatradar-20261222-060001.dump.part",
		"chatradar-20261222-060001.dump.dump", "chatradar-20261322-060001.dump", "chatradar-2026-12-22.dump",
		"chatradar-20261222-060001.5.dump", "my-chatradar-20261222-060001.dump", "chatradar-20261222-060001 copy.dump",
	} {
		if _, ok := parseName(foreign); ok {
			t.Errorf("%q was taken for a dump", foreign)
		}
	}
}

func TestRotation(t *testing.T) {
	foreign := []string{"chatradar-2026-12-01.dump", "notes.part", "notes.txt"}
	f := newFake(t, 2, append([]string{
		"chatradar-20261219-060000.dump", "chatradar-20261220-060000.dump", "chatradar-20261221-060000.dump",
		"chatradar-20261221-070000.dump.part",
	}, foreign...)...)
	const folder = "chatradar-20261201-060000.dump"
	if err := os.Mkdir(filepath.Join(f.dir, folder), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := f.handle(t.Context(), asked("a", night), night); err != nil {
		t.Fatal(err)
	}
	want := append([]string{folder, "chatradar-20261221-060000.dump", "chatradar-20261222-060000.dump"}, foreign...)
	slices.Sort(want)
	if got := f.files(t); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	files, err := f.List()
	if err != nil || len(files) != 2 || files[0] != (File{Name: fileName(night), Size: 4, CreatedAt: night}) {
		t.Errorf("got %+v, %v", files, err)
	}
}

func TestSecondDelivery(t *testing.T) {
	f := newFake(t, 14, "chatradar-20271222-060000.dump") // Made when the clock was wrong.
	first := asked("a", night.Add(300*time.Millisecond))
	for _, c := range []struct {
		e     event.Envelope
		after time.Duration
		dumps int
	}{
		{first, 500 * time.Millisecond, 1},
		{first, time.Hour, 1},
		{asked("late", night.Add(-24*time.Hour)), 2 * time.Hour, 1},
		{asked("b", night.Add(3*time.Hour)), 3 * time.Hour, 2},
	} {
		if err := f.handle(t.Context(), c.e, night.Add(c.after)); err != nil || f.dumps != c.dumps {
			t.Errorf("%s after %s: %d dumps, %v", c.e.ID, c.after, f.dumps, err)
		}
	}
}

func TestFailure(t *testing.T) {
	const old = "chatradar-20261221-060000.dump"
	f := newFake(t, 1, old)
	f.broken = errors.New("connection refused")
	for n := 1; n <= attempts; n++ {
		err := f.handle(t.Context(), asked("a", night), night)
		if last := n == attempts; (err == nil) != last || (len(f.alerts) == 1) != last {
			t.Errorf("attempt %d: %v, %d alerts", n, err, len(f.alerts))
		}
	}
	if got := f.files(t); !slices.Equal(got, []string{old}) {
		t.Errorf("left %q", got)
	}
	if f.alerts[0].Code != "backup_failed" || strings.Contains(f.alerts[0].Text, "connection") {
		t.Errorf("got %+v", f.alerts[0])
	}
}

func TestLastingFailure(t *testing.T) {
	for _, broken := range []error{&exec.Error{Name: "pg_dump", Err: exec.ErrNotFound}, context.DeadlineExceeded} {
		f := newFake(t, 1)
		f.broken = broken
		if err := f.handle(t.Context(), asked("a", night), night); err != nil || len(f.alerts) != 1 {
			t.Errorf("%v: %v, %d alerts", broken, err, len(f.alerts))
		}
	}
	f := newFake(t, 1)
	f.dir = filepath.Join(f.dir, "lost")
	if err := f.handle(t.Context(), asked("a", night), night); err != nil || len(f.alerts) != 1 || f.dumps != 0 {
		t.Errorf("no folder: %v, %d alerts, %d dumps", err, len(f.alerts), f.dumps)
	}
}

func TestStop(t *testing.T) {
	f := newFake(t, 1)
	f.dump = func(ctx context.Context, _ *os.File) error {
		<-ctx.Done()
		return ctx.Err()
	}
	stop, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.Handler(stop)(t.Context(), asked("a", night)); err == nil || len(f.alerts) != 0 {
		t.Errorf("got %v, %d alerts", err, len(f.alerts))
	}
}

func TestOff(t *testing.T) {
	f := newFake(t, 1)
	f.dir = ""
	if err := f.handle(t.Context(), asked("a", night), night); err != nil || f.dumps != 0 || len(f.alerts) != 0 {
		t.Errorf("%v, %d dumps, %d alerts", err, f.dumps, len(f.alerts))
	}
	if _, err := f.List(); !errors.Is(err, ErrOff) {
		t.Errorf("got %v", err)
	}
}

func TestPasswordIsNotInArguments(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://reader:not-a-secret@db.example:6543/things?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	cmd := command(t.Context(), environment(&cfg.ConnConfig.Config))
	for _, want := range []string{
		"PGHOST=db.example", "PGPORT=6543", "PGUSER=reader", "PGPASSWORD=not-a-secret", "PGDATABASE=things",
		"PGSSLMODE=disable",
	} {
		if !slices.Contains(cmd.Env, want) {
			t.Errorf("no %s", want)
		}
	}
	if args := strings.Join(cmd.Args, " "); strings.Contains(args, "not-a-secret") || strings.Contains(args, "reader") {
		t.Errorf("arguments: %s", args)
	}
}

func TestSSLMode(t *testing.T) {
	for _, mode := range []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"} {
		cfg, err := pgxpool.ParseConfig("postgres://reader@db.example/things?sslmode=" + mode)
		if err != nil {
			t.Fatal(err)
		}
		if got := sslMode(&cfg.ConnConfig.Config); got != mode {
			t.Errorf("%s became %s", mode, got)
		}
	}
}

func TestHead(t *testing.T) {
	var h head
	for range 3 {
		if n, err := h.Write([]byte(strings.Repeat("a", 300))); n != 300 || err != nil {
			t.Fatalf("got %d, %v", n, err)
		}
	}
	if len(h.String()) != maxComplaint {
		t.Errorf("kept %d", len(h.String()))
	}
}
