package knowledge

// Periods in words, in Russian, English or Spanish, or in ISO 8601, as exact bounds in the
// owner's zone. Rolling readings ("the past week", "7d") end now; calendar ones ("last
// week", "semana pasada") run Monday to Monday. Months and years counted back from now are
// 30 and 365 days long.

import (
	"fmt"
	"strings"
	"time"
)

// Period is a resolved period; To is exclusive.
type Period struct {
	From, To time.Time
	// Label is the period as a person reads it.
	Label string
}

// ResolvePeriod reads text at now in zone; false when the words are not a period.
func ResolvePeriod(text string, now time.Time, zone *time.Location) (Period, bool) {
	// Whole seconds, as the resolver works in them.
	local := time.Unix(now.Unix(), 0).In(zone)
	words, ok := periodWords(SearchKey(text))
	if !ok {
		return Period{}, false
	}
	since, until, ok := periodResolver{local}.read(words)
	if !ok || !since.Before(until) {
		return Period{}, false
	}
	return Period{From: since.UTC(), To: until.UTC(), Label: periodLabel(since, until)}, true
}

// LastDays is the last days up to now: the default period of a digest and of /hot week.
func LastDays(days int64, now time.Time) Period {
	return Period{
		From:  now.Add(-time.Duration(24*days) * time.Hour),
		To:    now,
		Label: fmt.Sprintf("last %d days", days),
	}
}

// ResolveShorthand reads day, week and month as /hot takes them, else words for ResolvePeriod.
func ResolveShorthand(text string, now time.Time, zone *time.Location) (Period, bool) {
	switch word := asciiLower(strings.TrimSpace(text)); word {
	case "", "week", "неделя", "semana":
		return LastDays(7, now), true
	case "day", "день", "dia", "día":
		return LastDays(1, now), true
	case "month", "месяц", "mes":
		return LastDays(30, now), true
	default:
		return ResolvePeriod(word, now, zone)
	}
}

func periodLabel(since, until time.Time) string {
	const clock = "2006-01-02 15:04:05"
	offset := func(t time.Time) string { return "UTC" + t.Format("-07:00") }
	_, sinceOffset := since.Zone()
	_, untilOffset := until.Zone()
	if sinceOffset == untilOffset {
		return fmt.Sprintf("%s – %s (%s)", since.Format(clock), until.Format(clock), offset(until))
	}
	return fmt.Sprintf("%s (%s) – %s (%s)", since.Format(clock), offset(since), until.Format(clock), offset(until))
}

// civilDate is a day without a zone, held as midnight UTC.
func civilDate(year, month, day int64) (time.Time, bool) {
	if year < -9999 || year > 9999 || month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, false
	}
	date := time.Date(int(year), time.Month(month), int(day), 0, 0, 0, 0, time.UTC)
	return date, int64(date.Day()) == day
}

type periodResolver struct{ now time.Time }

// midnight of day in the zone. A skipped midnight moves forward by the gap, a repeated one
// is the earlier: time.Date promises neither.
func (r periodResolver) midnight(day time.Time) time.Time {
	zone := r.now.Location()
	wall := day.Unix()
	offsetAt := func(unix int64) int64 {
		_, offset := time.Unix(unix, 0).In(zone).Zone()
		return int64(offset)
	}
	before, after := offsetAt(wall-86400), offsetAt(wall+86400)
	early, late := wall-before, wall-after
	if offsetAt(early) != before && offsetAt(late) == after {
		return time.Unix(late, 0).In(zone)
	}
	return time.Unix(early, 0).In(zone)
}

// days includes both ends.
func (r periodResolver) days(first, last time.Time) (time.Time, time.Time, bool) {
	next := last.AddDate(0, 0, 1)
	if next.Year() > 9999 {
		return time.Time{}, time.Time{}, false
	}
	return r.midnight(first), r.midnight(next), true
}

func (r periodResolver) untilNow(first time.Time) (time.Time, time.Time, bool) {
	return r.midnight(first), r.now, true
}

func (r periodResolver) today() time.Time {
	year, month, day := r.now.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func (r periodResolver) back(count int64, unit periodUnit) (time.Time, time.Time, bool) {
	hours := [...]int64{unitHour: 1, unitDay: 24, unitWeek: 7 * 24, unitMonth: 30 * 24, unitYear: 365 * 24}[unit]
	// The span limit of the Rust time library, in seconds, and its earliest instant.
	const maxSpan, earliest = 631_107_417_600, -377_705_023_201
	if count < 0 || count > maxSpan/(hours*3600) {
		return time.Time{}, time.Time{}, false
	}
	since := r.now.Unix() - count*hours*3600
	if since < earliest {
		return time.Time{}, time.Time{}, false
	}
	return time.Unix(since, 0).In(r.now.Location()), r.now, true
}

func startOf(unit periodUnit, day time.Time) (time.Time, bool) {
	switch unit {
	case unitDay:
		return day, true
	case unitWeek:
		return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7)), true
	case unitMonth:
		return day.AddDate(0, 0, 1-day.Day()), true
	case unitYear:
		return day.AddDate(0, 0, 1-day.YearDay()), true
	default:
		return time.Time{}, false
	}
}

// latestYear is the year of the latest day.month that has begun.
func (r periodResolver) latestYear(month, day int64) (int64, bool) {
	if day < -128 || day > 127 {
		return 0, false
	}
	year, thisMonth, thisDay := r.now.Date()
	passed := month < int64(thisMonth) || (month == int64(thisMonth) && day <= int64(thisDay))
	if passed {
		return int64(year), true
	}
	return int64(year) - 1, true
}

func (r periodResolver) month(year, month int64) (time.Time, time.Time, bool) {
	first, ok := civilDate(year, month, 1)
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	return r.days(first, first.AddDate(0, 1, -1))
}

func (r periodResolver) oneDay(date time.Time, ok bool) (time.Time, time.Time, bool) {
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	return r.days(date, date)
}

func (r periodResolver) latestDate(month, day int64) (time.Time, bool) {
	year, ok := r.latestYear(month, day)
	if !ok {
		return time.Time{}, false
	}
	return civilDate(year, month, day)
}

func validYear(number int64) bool { return number >= 2000 && number <= 2100 }

// span is from day.month to day.month; rest may hold the year, and without one the span is
// the latest that has begun.
func (r periodResolver) span(fromDay, fromMonth, toDay, toMonth int64, rest []periodWord) (since, until time.Time, ok bool) {
	var crosses int64
	if fromMonth > toMonth {
		crosses = 1
	}
	var firstYear, lastYear int64
	switch {
	case len(rest) == 0:
		year, found := r.latestYear(fromMonth, fromDay)
		if !found {
			return since, until, false
		}
		firstYear, lastYear = year, year+crosses
	case len(rest) == 1 && rest[0].kind == wordNumber && validYear(rest[0].number):
		firstYear, lastYear = rest[0].number-crosses, rest[0].number
	default:
		return since, until, false
	}
	first, firstOK := civilDate(firstYear, fromMonth, fromDay)
	last, lastOK := civilDate(lastYear, toMonth, toDay)
	if !firstOK || !lastOK {
		return since, until, false
	}
	return r.days(first, last)
}

func (r periodResolver) read(words []periodWord) (since, until time.Time, ok bool) {
	var shape strings.Builder
	for _, word := range words {
		shape.WriteByte(word.kind)
	}
	s := shape.String()
	// number is the value of the word at i: a count, a day, a year or a month.
	number := func(i int) int64 { return words[i].number }
	unit := func(i int) periodUnit { return periodUnit(words[i].number) }
	switch {
	case s == "T":
		return r.untilNow(r.today())
	case s == "Y":
		return r.oneDay(r.today().AddDate(0, 0, -1), true)
	case s == "U" || s == "LU":
		return r.back(1, unit(len(words)-1))
	case s == "NU" || s == "LNU":
		return r.back(number(len(words)-2), unit(len(words)-1))
	case s == "HU":
		first, found := startOf(unit(1), r.today())
		if !found {
			return since, until, false
		}
		return r.untilNow(first)
	case s == "PU":
		end, found := startOf(unit(1), r.today())
		if !found {
			return since, until, false
		}
		last := end.AddDate(0, 0, -1)
		start, found := startOf(unit(1), last)
		if !found {
			return since, until, false
		}
		return r.days(start, last)
	case s == "M":
		year, found := r.latestYear(number(0), 1)
		if !found {
			return since, until, false
		}
		return r.month(year, number(0))
	case s == "MN" && number(1) > 31:
		if !validYear(number(1)) {
			return since, until, false
		}
		return r.month(number(1), number(0))
	case s == "NM":
		return r.oneDay(r.latestDate(number(1), number(0)))
	case s == "MN":
		return r.oneDay(r.latestDate(number(0), number(1)))
	case strings.HasPrefix(s, "NONM"):
		return r.span(number(0), number(3), number(2), number(3), words[4:])
	case strings.HasPrefix(s, "MNON"):
		return r.span(number(1), number(0), number(3), number(0), words[4:])
	case strings.HasPrefix(s, "NMONM"):
		return r.span(number(0), number(1), number(3), number(4), words[5:])
	case s == "NMN":
		if !validYear(number(2)) {
			return since, until, false
		}
		return r.oneDay(civilDate(number(2), number(1), number(0)))
	case s == "I":
		return r.days(words[0].first, words[0].last)
	case s == "IOI":
		return r.days(words[0].first, words[2].last)
	case s == "N" && validYear(number(0)):
		first, _ := civilDate(number(0), 1, 1)
		last, _ := civilDate(number(0), 12, 31)
		return r.days(first, last)
	}
	return since, until, false
}
