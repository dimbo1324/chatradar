// Package period turns words such as "last week", "с октября" or "desde octubre" into exact bounds.
package period

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Period is a half-open interval: From is inside, To is not.
type Period struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// Last returns the days before now.
func Last(days int, now time.Time) Period {
	return Period{From: now.AddDate(0, 0, -days), To: now}
}

type unit int

const (
	none unit = iota
	hour
	day
	week
	month
	year
)

var (
	date      = regexp.MustCompile(`^(\d{4})-(\d{2})(?:-(\d{2}))?$`)
	yearOnly  = regexp.MustCompile(`^(19|20)\d{2}$`)
	wordSplit = regexp.MustCompile(`[^\p{L}\d.-]+`)
	accents   = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ñ", "n", "ё", "е")
)

// Parse understands Russian, English and Spanish. now must be in the owner's zone: days begin there.
func Parse(s string, now time.Time) (Period, error) {
	s = accents.Replace(strings.ToLower(strings.TrimSpace(s)))
	unknown := fmt.Errorf("период %q не распознан: напишите, например, «неделя», «прошлый месяц», «с октября» "+
		"или 2026-10-01..2026-10-15", s)
	if s == "" {
		return Period{}, unknown
	}

	if from, to, ok := strings.Cut(s, ".."); ok {
		a, okA := parseDate(from, now)
		b, okB := parseDate(to, now)
		if !okA || !okB || !a.From.Before(b.To) {
			return Period{}, unknown
		}
		return Period{From: a.From, To: b.To}, nil
	}

	words := strings.Fields(wordSplit.ReplaceAllString(s, " "))
	switch strings.Join(words, " ") {
	case "all", "all time", "все", "все время", "за все время", "todo", "siempre":
		return Period{From: time.Unix(0, 0).In(now.Location()), To: now}, nil
	}

	var (
		since, previous, current bool
		count                    int
		found                    unit
		exact                    *Period
	)
	for i, w := range words {
		if p, ok := parseDate(w, now); ok {
			if exact == nil { // Not the year of a month that was named before it.
				exact = &p
			}
			continue
		}
		if m := monthOf(w); m != 0 {
			p := monthPeriod(m, words[i+1:], now)
			exact = &p
			continue
		}
		if n, err := strconv.Atoi(w); err == nil {
			count = n
			continue
		}
		if u := unitOf(w); u != none {
			found = u
			continue
		}
		switch {
		case isOneOf(w, "since", "from", "desde", "с", "со", "начиная"):
			since = true
		case w == "last", w == "previous", strings.HasPrefix(w, "прошл"), strings.HasPrefix(w, "предыдущ"),
			strings.HasPrefix(w, "pasad"), w == "anterior":
			previous = true
		case w == "this", w == "current", isOneOf(w, "эта", "эту", "этот", "этом", "этой", "это", "esta", "este"),
			strings.HasPrefix(w, "текущ"), w == "actual":
			current = true
		case w == "today", w == "сегодня", w == "hoy":
			found, current = day, true
		case w == "yesterday", w == "вчера", w == "ayer":
			found, previous = day, true
		}
	}

	switch {
	case exact != nil && since:
		return Period{From: exact.From, To: now}, nil
	case exact != nil:
		return *exact, nil
	case found == none, count < 0, count > 10000:
		return Period{}, unknown
	case count > 0: // "last 10 days", "за последние 3 месяца"
		return Period{From: add(now, found, -count), To: now}, nil
	case current:
		return Period{From: begin(now, found), To: now}, nil
	case since && previous:
		return Period{From: add(begin(now, found), found, -1), To: now}, nil
	case previous:
		to := begin(now, found)
		return Period{From: add(to, found, -1), To: to}, nil
	}
	return Period{From: add(now, found, -1), To: now}, nil
}

func parseDate(s string, now time.Time) (Period, bool) {
	s = strings.TrimSpace(s)
	if yearOnly.MatchString(s) {
		y, _ := strconv.Atoi(s)
		from := time.Date(y, 1, 1, 0, 0, 0, 0, now.Location())
		return Period{From: from, To: from.AddDate(1, 0, 0)}, true
	}
	m := date.FindStringSubmatch(s)
	if m == nil {
		return Period{}, false
	}
	if m[3] == "" {
		from, err := time.ParseInLocation("2006-01", s, now.Location())
		return Period{From: from, To: from.AddDate(0, 1, 0)}, err == nil
	}
	from, err := time.ParseInLocation("2006-01-02", s, now.Location())
	return Period{From: from, To: from.AddDate(0, 0, 1)}, err == nil
}

// monthPeriod is a month by its name: of the year that follows it, or the latest one that has begun.
func monthPeriod(m time.Month, rest []string, now time.Time) Period {
	y := now.Year()
	if m > now.Month() {
		y--
	}
	for _, w := range rest {
		if yearOnly.MatchString(w) {
			y, _ = strconv.Atoi(w)
			break
		}
	}
	from := time.Date(y, m, 1, 0, 0, 0, 0, now.Location())
	return Period{From: from, To: from.AddDate(0, 1, 0)}
}

var monthNames = [12][]string{
	{"январ", "january", "jan", "enero"},
	{"феврал", "february", "feb", "febrero"},
	{"март", "march", "mar", "marzo"},
	{"апрел", "april", "apr", "abril"},
	{"май", "мая", "мае", "may", "mayo"},
	{"июн", "june", "jun", "junio"},
	{"июл", "july", "jul", "julio"},
	{"август", "august", "aug", "agosto"},
	{"сентябр", "september", "sep", "sept", "septiembre", "setiembre"},
	{"октябр", "october", "oct", "octubre"},
	{"ноябр", "november", "nov", "noviembre"},
	{"декабр", "december", "dec", "diciembre"},
}

func monthOf(w string) time.Month {
	for i, names := range monthNames {
		for _, name := range names {
			russian := name[0] >= 0x80
			if w == name || russian && strings.HasPrefix(w, name) && len(w)-len(name) <= 4 {
				return time.Month(i + 1)
			}
		}
	}
	return 0
}

func unitOf(w string) unit {
	switch w {
	case "hour", "hours", "час", "часа", "часов", "hora", "horas":
		return hour
	case "day", "days", "сутки", "день", "дня", "дней", "дни", "dia", "dias":
		return day
	case "week", "weeks", "неделя", "неделю", "недели", "недель", "неделе", "semana", "semanas":
		return week
	case "month", "months", "месяц", "месяца", "месяцев", "месяце", "mes", "meses":
		return month
	case "year", "years", "год", "года", "лет", "году", "ano", "anos":
		return year
	}
	return none
}

func isOneOf(w string, options ...string) bool {
	for _, o := range options {
		if w == o {
			return true
		}
	}
	return false
}

func add(t time.Time, u unit, n int) time.Time {
	switch u {
	case hour:
		return t.Add(time.Duration(n) * time.Hour)
	case day:
		return t.AddDate(0, 0, n)
	case week:
		return t.AddDate(0, 0, 7*n)
	case month:
		return t.AddDate(0, n, 0)
	default:
		return t.AddDate(n, 0, 0)
	}
}

// begin returns the start of the hour, day, week, month or year t is in. A week begins on Monday.
func begin(t time.Time, u unit) time.Time {
	y, m, d := t.Date()
	switch u {
	case hour:
		return time.Date(y, m, d, t.Hour(), 0, 0, 0, t.Location())
	case day:
		return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
	case week:
		return time.Date(y, m, d-(int(t.Weekday())+6)%7, 0, 0, 0, 0, t.Location())
	case month:
		return time.Date(y, m, 1, 0, 0, 0, 0, t.Location())
	default:
		return time.Date(y, 1, 1, 0, 0, 0, 0, t.Location())
	}
}
