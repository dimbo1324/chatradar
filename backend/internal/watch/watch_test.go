package watch

import (
	"slices"
	"testing"
	"time"
)

func TestWakeText(t *testing.T) {
	for _, c := range []struct {
		pause time.Duration
		chats int
		want  string
	}{
		{9*time.Hour + 5*time.Minute + 40*time.Second, 14, "Сервер проснулся после 9 ч 5 мин, догоняю 14 чатов"},
		{3 * time.Minute, 1, "Сервер проснулся после 3 мин, догоняю 1 чат"},
		{2 * time.Hour, 22, "Сервер проснулся после 2 ч, догоняю 22 чата"},
		{51 * time.Hour, 111, "Сервер проснулся после 2 дн. 3 ч, догоняю 111 чатов"},
		{24 * time.Hour, 0, "Сервер проснулся после 1 дн."},
	} {
		if got := wakeText(c.pause, c.chats); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestPulse(t *testing.T) {
	start := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	p := newPulse(start)
	p.seen["indexer"] = at(-600) // From before the start.
	p.beat("collector", at(0))

	if lost := p.check(at(2)); lost != nil {
		t.Errorf("silent too early: %v", lost)
	}
	p.beat("collector", at(3))
	if lost := p.check(at(4)); !slices.Equal(lost, []string{"indexer"}) {
		t.Errorf("got %v", lost)
	}
	if lost := p.check(at(5)); lost != nil {
		t.Errorf("told twice: %v", lost)
	}
	if lost := p.check(at(7)); !slices.Equal(lost, []string{"collector"}) {
		t.Errorf("got %v", lost)
	}
	if !p.beat("indexer", at(8)) || p.beat("indexer", at(9)) {
		t.Error("a service comes back once")
	}

	p.since = at(500) // The computer slept.
	if lost := p.check(at(501)); lost != nil {
		t.Errorf("blamed for the sleep: %v", lost)
	}
}
