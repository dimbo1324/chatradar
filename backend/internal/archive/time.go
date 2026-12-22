// Dates of the archive: whole UTC seconds in memory, `YYYY-MM-DDTHH:MM:SSZ` on disk, and the
// clock a caller hands in.

package archive

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// UTCSeconds is a moment in whole seconds since the Unix epoch, UTC.
type UTCSeconds int64

// At drops the fraction of a moment.
func At(moment time.Time) UTCSeconds { return UTCSeconds(moment.Unix()) }

// Time is the moment in UTC.
func (s UTCSeconds) Time() time.Time { return time.Unix(int64(s), 0).UTC() }

// String is the on-disk form, `2026-11-30T15:04:05Z`.
func (s UTCSeconds) String() string {
	t := s.Time()

	return fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02dZ",
		t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second())
}

// MonthKey is `YYYY-MM`, the month of a part's name.
func (s UTCSeconds) MonthKey() string {
	t := s.Time()

	return fmt.Sprintf("%04d-%02d", t.Year(), t.Month())
}

// MonthStart is the first second of the month `YYYY-MM`.
func MonthStart(month string) (UTCSeconds, bool) { return ParseTime(month + "-01T00:00:00Z") }

const monthsInYear = 12

// NextMonthKey is the month after `YYYY-MM`, in the same form.
func NextMonthKey(month string) (string, bool) {
	yearText, numberText, found := strings.Cut(month, "-")
	year, yearErr := strconv.ParseUint(yearText, 10, 16)
	number, numberErr := strconv.ParseUint(numberText, 10, 8)
	if !found || yearErr != nil || numberErr != nil {
		return "", false
	}
	if number == monthsInYear {
		return fmt.Sprintf("%04d-01", year+1), true
	}

	return fmt.Sprintf("%04d-%02d", year, number+1), true
}

// Length of `YYYY-MM-DDTHH:MM:SSZ`, the shortest moment that names its offset.
const (
	shortestMoment = 20
	zoneAt         = 19
)

func digits(text string) (int, bool) {
	value := 0
	for i := range len(text) {
		if text[i] < '0' || text[i] > '9' {
			return 0, false
		}
		value = value*10 + int(text[i]-'0')
	}

	return value, true
}

// ParseTime reads an ISO 8601 moment that names its offset (`Z`, `+00:00`, `-0300`, `-03`). A
// fraction is dropped, an offset is applied. A moment without an offset is refused.
func ParseTime(text string) (UTCSeconds, bool) {
	if len(text) < shortestMoment || text[4] != '-' || text[7] != '-' || text[13] != ':' || text[16] != ':' ||
		(text[10] != 'T' && text[10] != 't' && text[10] != ' ') {
		return 0, false
	}
	var values [6]int
	for i, span := range [6][2]int{{0, 4}, {5, 7}, {8, 10}, {11, 13}, {14, 16}, {17, 19}} {
		value, ok := digits(text[span[0]:span[1]])
		if !ok {
			return 0, false
		}
		values[i] = value
	}
	year, month, day, hour, minute, second := values[0], values[1], values[2], values[3], values[4], values[5]
	if hour >= 24 || minute >= 60 || second >= 60 || month == 0 || month > monthsInYear || day == 0 {
		return 0, false
	}
	moment := time.Date(year, time.Month(month), day, hour, minute, second, 0, time.UTC)
	if moment.Day() != day {
		return 0, false
	}
	rest := text[zoneAt:]
	if rest[0] == '.' || rest[0] == ',' {
		fraction := 1
		for fraction < len(rest) && rest[fraction] >= '0' && rest[fraction] <= '9' {
			fraction++
		}
		if fraction == 1 {
			return 0, false
		}
		rest = rest[fraction:]
	}
	offset, ok := parseOffset(rest)

	return UTCSeconds(moment.Unix() - offset), ok
}

func parseOffset(text string) (int64, bool) {
	if text == "Z" || text == "z" {
		return 0, true
	}
	if text == "" || (text[0] != '+' && text[0] != '-') {
		return 0, false
	}
	rest := text[1:]
	if len(rest) == 5 && rest[2] == ':' {
		rest = rest[:2] + rest[3:]
	} else if len(rest) != 2 && len(rest) != 4 {
		return 0, false
	}
	hours, ok := digits(rest[:2])
	minutes := 0
	if len(rest) == 4 {
		var minutesOK bool
		minutes, minutesOK = digits(rest[2:])
		ok = ok && minutesOK
	}
	if !ok || hours >= 24 || minutes >= 60 {
		return 0, false
	}
	offset := int64(hours*3600 + minutes*60)
	if text[0] == '-' {
		offset = -offset
	}

	return offset, true
}

// Clock is where a time stamp comes from. Nothing in this package reads the system clock.
type Clock interface{ Now() UTCSeconds }

// FixedClock always says the same moment.
type FixedClock UTCSeconds

// Now implements Clock.
func (c FixedClock) Now() UTCSeconds { return UTCSeconds(c) }

// ClockFunc makes a Clock of a function.
type ClockFunc func() UTCSeconds

// Now implements Clock.
func (f ClockFunc) Now() UTCSeconds { return f() }
