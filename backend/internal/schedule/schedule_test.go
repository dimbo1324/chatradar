package schedule

import (
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/dimbo1324/chatradar/backend/internal/event"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestNext(t *testing.T) {
	const layout = "2006-01-02 15:04"
	loc := zone(t, "America/Montevideo")
	// 2026-12-20 is a Sunday.
	for _, c := range []struct{ spec, after, want string }{
		{"7 * * * *", "2026-12-20 10:06", "2026-12-20 10:07"},
		{"7 * * * *", "2026-12-20 10:07", "2026-12-20 11:07"},
		{"7 * * * *", "2026-12-31 23:30", "2027-01-01 00:07"},
		{"0 2 * * *", "2026-12-20 02:00", "2026-12-21 02:00"},
		{"0 10 * * 0", "2026-12-20 10:00", "2026-12-27 10:00"},
		{"0 10 * * 7", "2026-12-21 00:00", "2026-12-27 10:00"},
		{"0 10 * * 5-7", "2026-12-19 10:00", "2026-12-20 10:00"},
		{"*/20 9-10 * * *", "2026-12-20 09:40", "2026-12-20 10:00"},
		{"5/25 * * * *", "2026-12-20 09:31", "2026-12-20 09:55"},
		{"1,15,30 0 * * *", "2026-12-20 00:01", "2026-12-20 00:15"},
		{"0 0 29 2 *", "2026-12-20 00:00", "2028-02-29 00:00"},
		{"0 0 31 * *", "2027-01-31 00:00", "2027-03-31 00:00"},
		{"0 0 25 * 1", "2026-12-21 00:00", "2026-12-25 00:00"}, // Either of the two days.
		{"0 0 */10 * 1", "2026-12-21 00:00", "2027-01-11 00:00"},
	} {
		cron, err := Parse(c.spec, loc)
		if err != nil {
			t.Errorf("%q: %v", c.spec, err)
			continue
		}
		after, err := time.ParseInLocation(layout, c.after, loc)
		if err != nil {
			t.Fatal(err)
		}
		if got := cron.Next(after).Format(layout); got != c.want {
			t.Errorf("%q after %s: got %s, want %s", c.spec, c.after, got, c.want)
		}
	}
}

func TestNextWhenTheClocksChange(t *testing.T) {
	loc := zone(t, "America/New_York")
	for _, c := range []struct{ spec, after, want string }{
		// On 8 March the clocks jump from 02:00 to 03:00.
		{"30 2 * * *", "2026-03-08T00:00:00-05:00", "2026-03-08T03:30:00-04:00"},
		{"30 2 * * *", "2026-03-08T03:30:00-04:00", "2026-03-09T02:30:00-04:00"},
		{"7 * * * *", "2026-03-08T01:07:00-05:00", "2026-03-08T03:07:00-04:00"},
		{"7 * * * *", "2026-03-08T03:07:00-04:00", "2026-03-08T04:07:00-04:00"},
		// On 1 November the hour from 01:00 to 02:00 comes twice.
		{"30 1 * * *", "2026-11-01T00:00:00-04:00", "2026-11-01T01:30:00-04:00"},
		{"30 1 * * *", "2026-11-01T01:30:00-04:00", "2026-11-02T01:30:00-05:00"},
		{"7 * * * *", "2026-11-01T01:07:00-04:00", "2026-11-01T01:07:00-05:00"},
		{"7 * * * *", "2026-11-01T01:07:00-05:00", "2026-11-01T02:07:00-05:00"},
	} {
		cron, err := Parse(c.spec, loc)
		if err != nil {
			t.Fatal(err)
		}
		after, err := time.Parse(time.RFC3339, c.after)
		if err != nil {
			t.Fatal(err)
		}
		if got := cron.Next(after).Format(time.RFC3339); got != c.want {
			t.Errorf("%q after %s: got %s, want %s", c.spec, c.after, got, c.want)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	for _, spec := range []string{
		"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 8",
		"5-1 * * * *", "*/0 * * * *", "a * * * *", "-5 * * * *", "+5 * * * *", "1, * * * *", "1- * * * *",
	} {
		if _, err := Parse(spec, time.UTC); err == nil {
			t.Errorf("%q was accepted", spec)
		}
	}
}

func TestNever(t *testing.T) {
	r := &Runner{Loc: time.UTC}
	if r.Check("0 0 30 2 *") == nil {
		t.Error("30 February was accepted")
	}
	if err := r.Check("0 0 29 2 *"); err != nil {
		t.Error(err)
	}
}

func TestRuns(t *testing.T) {
	const day = 24 * time.Hour
	for _, c := range []struct {
		misfire string
		late    time.Duration
		want    bool
	}{
		{Skip, 20 * time.Second, true},
		{Skip, time.Hour, false},
		{RunOnce, 20 * time.Second, true},
		{RunOnce, 2 * day, true},
		{RunOnce, 3*day + time.Minute, false},
	} {
		if got := runs(c.misfire, c.late); got != c.want {
			t.Errorf("%s, late by %s: got %v", c.misfire, c.late, got)
		}
	}
}

func TestDefaultTasks(t *testing.T) {
	for _, job := range tasks {
		if _, err := Parse(job.cron, time.UTC); err != nil {
			t.Errorf("%s: %v", job.name, err)
		}
	}
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	got, ok := lastWeek(at).(event.PeriodJob)
	if !ok || !got.To.Equal(at) || at.Sub(got.From) != 7*24*time.Hour {
		t.Errorf("got %+v", got)
	}
}
