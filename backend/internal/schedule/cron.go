// Package schedule runs the regular jobs: it keeps their plan in Postgres and announces a job when its time comes.
package schedule

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cron is a five-field expression: minute, hour, day of the month, month, day of the week.
type Cron struct {
	loc *time.Location
	// Bit n is set when the value n fits.
	minutes, hours, days, months, weekdays uint64
	// The field begins with a star. Two days that are both restricted fit when either of them does.
	anyDay, anyWeekday bool
}

const everyHour = 1<<24 - 1

// maxDays is how far ahead Next looks: 29 February may be eight years away.
const maxDays = 8 * 366

// Parse reads an expression such as "7 * * * *" or "0 10 * * 0". Its times are in loc.
func Parse(s string, loc *time.Location) (Cron, error) {
	fields := strings.Fields(s)
	if len(fields) != 5 {
		return Cron{}, errors.New("cron: нужно пять полей: минута, час, день, месяц, день недели")
	}
	c := Cron{loc: loc, anyDay: fields[2][0] == '*', anyWeekday: fields[4][0] == '*'}
	for i, f := range []struct {
		name   string
		lo, hi int
		bits   *uint64
	}{
		{"минута", 0, 59, &c.minutes},
		{"час", 0, 23, &c.hours},
		{"день", 1, 31, &c.days},
		{"месяц", 1, 12, &c.months},
		{"день недели", 0, 7, &c.weekdays},
	} {
		bits, ok := parseField(fields[i], f.lo, f.hi)
		if !ok {
			return Cron{}, fmt.Errorf("cron: %s: нужны числа от %d до %d, например 5, 1-5, 1,15 или */10",
				f.name, f.lo, f.hi)
		}
		*f.bits = bits
	}
	c.weekdays |= c.weekdays >> 7 & 1 // Sunday is both 0 and 7.
	return c, nil
}

func parseField(s string, lo, hi int) (uint64, bool) {
	var bits uint64
	for part := range strings.SplitSeq(s, ",") {
		span, stepText, stepped := strings.Cut(part, "/")
		step := 1
		if stepped {
			n, err := strconv.ParseUint(stepText, 10, 8)
			if err != nil || n == 0 {
				return 0, false
			}
			step = int(n)
		}
		from, to := lo, hi
		if span != "*" {
			first, last, ranged := strings.Cut(span, "-")
			n, err := strconv.ParseUint(first, 10, 8)
			if err != nil {
				return 0, false
			}
			from = int(n)
			switch {
			case ranged:
				if n, err = strconv.ParseUint(last, 10, 8); err != nil {
					return 0, false
				}
				to = int(n)
			case !stepped:
				to = from
			}
		}
		if from < lo || to > hi || from > to {
			return 0, false
		}
		for v := from; v <= to; v += step {
			bits |= 1 << v
		}
	}
	return bits, true
}

// Next returns the first moment later than after that fits, or the zero time when there is none in eight years.
func (c Cron) Next(after time.Time) time.Time {
	y, m, d := after.In(c.loc).Date()
	for i := range maxDays {
		day := time.Date(y, m, d+i, 0, 0, 0, 0, time.UTC) // A date of the calendar, not a moment.
		if !c.fits(day) {
			continue
		}
		if next := c.first(day, after); !next.IsZero() {
			return next
		}
	}
	return time.Time{}
}

func (c Cron) fits(day time.Time) bool {
	if !has(c.months, int(day.Month())) {
		return false
	}
	byDay, byWeekday := has(c.days, day.Day()), has(c.weekdays, int(day.Weekday()))
	if c.anyDay || c.anyWeekday {
		return byDay && byWeekday
	}
	return byDay || byWeekday
}

// first returns the earliest fitting moment of a day that is later than after.
func (c Cron) first(day, after time.Time) time.Time {
	var next time.Time
	for h := range 24 {
		if !has(c.hours, h) {
			continue
		}
		for m := range 60 {
			if !has(c.minutes, m) {
				continue
			}
			clock := day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
			for _, t := range c.moments(clock) {
				if t.After(after) && (next.IsZero() || t.Before(next)) {
					next = t
				}
			}
		}
	}
	return next
}

// moments finds when the clocks of the zone show a time, which is written here as if it were UTC. An hour the clocks
// jump over counts by the old clock: a job of 02:30 runs at 03:30. In an hour that comes twice a job runs once,
// unless it runs every hour.
func (c Cron) moments(clock time.Time) []time.Time {
	at := func(offset int) time.Time { return time.Unix(clock.Unix()-int64(offset), 0).In(c.loc) }
	offsetOf := func(t time.Time) int {
		_, offset := t.In(c.loc).Zone()
		return offset
	}
	before, after := offsetOf(clock.Add(-24*time.Hour)), offsetOf(clock.Add(24*time.Hour))
	byOld, byNew := at(before), at(after)
	if before == after {
		return []time.Time{byOld}
	}
	oldFits, newFits := offsetOf(byOld) == before, offsetOf(byNew) == after
	switch {
	case oldFits && newFits && c.hours == everyHour:
		return []time.Time{byOld, byNew}
	case newFits && !oldFits:
		return []time.Time{byNew}
	}
	return []time.Time{byOld}
}

func has(bits uint64, n int) bool { return bits>>n&1 == 1 }
