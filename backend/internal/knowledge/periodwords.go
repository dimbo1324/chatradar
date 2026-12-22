package knowledge

// The vocabulary of periods. Everything arrives as a search key: lower case, without
// accents, one space between words.

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

type periodUnit int

const (
	unitHour periodUnit = iota
	unitDay
	unitWeek
	unitMonth
	unitYear
)

// The kinds of a word; each letter is a place in the shape that the resolver matches.
const (
	wordToday     = 'T'
	wordYesterday = 'Y'
	// The rolling one: "the past 7 days".
	wordLast = 'L'
	// The calendar one before this: "last week" from Monday to Monday.
	wordPast   = 'P'
	wordThis   = 'H'
	wordTo     = 'O'
	wordNumber = 'N'
	wordUnit   = 'U'
	wordMonth  = 'M'
	// An ISO day or month, as its first and last day.
	wordISO = 'I'
)

type periodWord struct {
	kind byte
	// number is the value of wordNumber, the unit of wordUnit, the month of wordMonth.
	number      int64
	first, last time.Time
}

var periodFillers = strings.Fields("за в во на с со от the in on for over during from of el la los las en de del desde durante por г года году")

var periodVocabulary = []struct {
	kind  byte
	words []string
}{
	{wordTo, strings.Fields("по до to until till al a hasta - – — ..")},
	{wordToday, strings.Fields("сегодня today hoy")},
	{wordYesterday, strings.Fields("вчера yesterday ayer")},
	{wordThis, strings.Fields("этой эта эту этом этот текущей текущем this current esta este")},
	{wordLast, strings.Fields("последние последних последний последнюю последняя последнее past ultimos ultimas ultimo ultima last")},
	{wordPast, strings.Fields("прошлой прошлая прошлую прошлом прошлый previous pasada pasado")},
}

var periodUnits = [...][]string{
	unitHour:  strings.Fields("h ч час часа часов hour hours hora horas"),
	unitDay:   strings.Fields("d д день дня дней сутки суток day days dia dias"),
	unitWeek:  strings.Fields("w неделя недели недель неделю неделе week weeks semana semanas"),
	unitMonth: strings.Fields("m месяц месяца месяцев месяце month months mes meses"),
	unitYear:  strings.Fields("y год лет year years ano anos"),
}

var periodMonths = [12][]string{
	strings.Fields("январь января январе january jan enero"),
	strings.Fields("февраль февраля феврале february feb febrero"),
	strings.Fields("март марта марте march mar marzo"),
	strings.Fields("апрель апреля апреле april apr abril"),
	strings.Fields("май мая мае may mayo"),
	strings.Fields("июнь июня июне june jun junio"),
	strings.Fields("июль июля июле july jul julio"),
	strings.Fields("август августа августе august aug agosto"),
	strings.Fields("сентябрь сентября сентябре september sep septiembre setiembre"),
	strings.Fields("октябрь октября октябре october oct octubre"),
	strings.Fields("ноябрь ноября ноябре november nov noviembre"),
	strings.Fields("декабрь декабря декабре december dec diciembre"),
}

// periodWords is the meaning of every word; false as soon as one is unknown.
func periodWords(key string) ([]periodWord, bool) {
	tokens := strings.Fields(strings.ReplaceAll(strings.ReplaceAll(key, "..", " .. "), ",", " "))
	var found []periodWord
	anchored := false
	for _, token := range tokens {
		if slices.Contains(periodFillers, token) {
			// "current year" ends in the word that also closes "2026 года".
			if (token == "года" || token == "году") && asksForUnit(found) {
				found = append(found, periodWord{kind: wordUnit, number: int64(unitYear)})
			}
			anchored = true
			continue
		}
		words, ok := oneWord(token)
		if !ok {
			return nil, false
		}
		found = append(found, words...)
	}
	// "last week" is the calendar one and "last 2 weeks" is not.
	if slices.Contains(tokens, "last") &&
		!slices.ContainsFunc(found, func(w periodWord) bool { return w.kind == wordNumber }) {
		for i := range found {
			if found[i].kind == wordLast {
				found[i].kind = wordPast
			}
		}
	}
	// Spanish puts it after the unit: "semana pasada".
	if len(found) == 2 && found[0].kind == wordUnit && found[1].kind == wordPast {
		found[0], found[1] = found[1], found[0]
	}
	// A bare "week" says too little; "за неделю" says the last seven days.
	if len(found) == 1 && found[0].kind == wordUnit && !anchored {
		return nil, false
	}
	return found, true
}

func asksForUnit(found []periodWord) bool {
	if len(found) == 0 {
		return false
	}
	switch last := found[len(found)-1]; last.kind {
	case wordThis, wordPast, wordLast:
		return true
	case wordNumber:
		// "3 года", but not "2026 года".
		return last.number < 1000
	default:
		return false
	}
}

func oneWord(token string) ([]periodWord, bool) {
	for _, entry := range periodVocabulary {
		if slices.Contains(entry.words, token) {
			return []periodWord{{kind: entry.kind}}, true
		}
	}
	if unit, ok := unitOf(token); ok {
		return []periodWord{unit}, true
	}
	for i, names := range periodMonths {
		if slices.Contains(names, token) {
			return []periodWord{{kind: wordMonth, number: int64(i + 1)}}, true
		}
	}
	if word, ok := isoWord(token); ok {
		return []periodWord{word}, true
	}
	digits := 0
	for digits < len(token) && token[digits] >= '0' && token[digits] <= '9' {
		digits++
	}
	value, err := strconv.ParseInt(token[:digits], 10, 64)
	if err != nil {
		return nil, false
	}
	number := periodWord{kind: wordNumber, number: value}
	rest := token[digits:]
	if rest == "" {
		return []periodWord{number}, true
	}
	for _, dash := range []string{"-", "–"} {
		if end, ok := strings.CutPrefix(rest, dash); ok {
			last, err := strconv.ParseInt(end, 10, 64)
			if err != nil {
				return nil, false
			}
			return []periodWord{number, {kind: wordTo}, {kind: wordNumber, number: last}}, true
		}
	}
	unit, ok := unitOf(rest)
	return []periodWord{number, unit}, ok
}

func unitOf(token string) (periodWord, bool) {
	for unit, names := range periodUnits {
		if slices.Contains(names, token) {
			return periodWord{kind: wordUnit, number: int64(unit)}, true
		}
	}
	return periodWord{}, false
}

// isoWord reads 2026-11-30 or 2026-11.
func isoWord(token string) (periodWord, bool) {
	parts := strings.Split(token, "-")
	if len(parts) < 2 || len(parts) > 3 || len(parts[0]) != 4 {
		return periodWord{}, false
	}
	numbers := [3]int64{0, 0, 1}
	for i, part := range parts {
		if part == "" || !isASCIIDigits(part) || (i > 0 && len(part) != 2) {
			return periodWord{}, false
		}
		numbers[i], _ = strconv.ParseInt(part, 10, 64)
	}
	first, ok := civilDate(numbers[0], numbers[1], numbers[2])
	if !ok {
		return periodWord{}, false
	}
	last := first
	if len(parts) == 2 {
		last = first.AddDate(0, 1, -1)
	}
	return periodWord{kind: wordISO, first: first, last: last}, true
}
