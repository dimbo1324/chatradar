package digest

import (
	"testing"
	"time"
)

func TestTitle(t *testing.T) {
	day := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.UTC) }
	for _, c := range []struct {
		from, to time.Time
		want     string
	}{
		{day(12, 1), day(12, 2), "Главное за 1 декабря"},
		{day(12, 14), day(12, 21), "Главное за 14–20 декабря"},
		{day(11, 28), day(12, 5), "Главное за 28 ноября – 4 декабря"},
	} {
		if got := title(c.from, c.to); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestAnonymous(t *testing.T) {
	got := anonymous("По словам @some_user, пишите на a.b@example.org или +598 99 123 456")
	if want := "По словам участник, пишите на [почта] или [телефон]"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
