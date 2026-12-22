package watch

import (
	"fmt"
	"slices"
	"time"
)

const (
	// SilentAfter is how long a service may be silent. A heartbeat comes every 30 seconds.
	SilentAfter = 3 * time.Minute
	// wakeAfter is the shortest pause that counts as sleep and not as a restart.
	wakeAfter = 2 * time.Minute
)

// pulse remembers who is alive.
type pulse struct {
	since  time.Time // The server itself is awake since then: silence before it is nobody's fault.
	seen   map[string]time.Time
	silent map[string]bool
}

func newPulse(since time.Time) *pulse {
	return &pulse{since: since, seen: map[string]time.Time{}, silent: map[string]bool{}}
}

// beat notes a heartbeat and tells whether the service was silent before it.
func (p *pulse) beat(service string, at time.Time) bool {
	was := p.silent[service]
	delete(p.silent, service)
	p.seen[service] = at
	return was
}

// check returns the services that have become silent since the last check.
func (p *pulse) check(now time.Time) []string {
	if now.Sub(p.since) <= SilentAfter {
		return nil
	}
	var lost []string
	for service, at := range p.seen {
		if !p.silent[service] && now.Sub(at) > SilentAfter {
			p.silent[service] = true
			lost = append(lost, service)
		}
	}
	slices.Sort(lost)
	return lost
}

func wakeText(pause time.Duration, chats int) string {
	s := "Сервер проснулся после " + duration(pause)
	if chats > 0 {
		s += fmt.Sprintf(", догоняю %d %s", chats, plural(chats, "чат", "чата", "чатов"))
	}
	return s
}

func duration(d time.Duration) string {
	minutes := int(d.Minutes())
	days, hours, minutes := minutes/(24*60), minutes/60%24, minutes%60
	switch {
	case days > 0 && hours > 0:
		return fmt.Sprintf("%d дн. %d ч", days, hours)
	case days > 0:
		return fmt.Sprintf("%d дн.", days)
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("%d ч %d мин", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%d ч", hours)
	}
	return fmt.Sprintf("%d мин", minutes)
}

func plural(n int, one, few, many string) string {
	switch {
	case n%100 >= 11 && n%100 <= 14:
		return many
	case n%10 == 1:
		return one
	case n%10 >= 2 && n%10 <= 4:
		return few
	}
	return many
}
