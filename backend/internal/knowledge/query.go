package knowledge

// The query language: words, "phrases", -exclusions, OR, brackets and name:value filters.
//
//	query   = and { ("OR" | "|") and }
//	and     = unary { unary }
//	unary   = ["-"] primary
//	primary = phrase | filter | word | "(" query ")"
//
// A name: that is not a filter is an ordinary word, so 10:30 and an address can be searched.

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// MaxQueryChars bounds the text of a query.
const MaxQueryChars = 2000

const (
	maxQueryTerms = 100
	maxQueryDepth = 32
)

// QueryError is what is wrong with a query, and at which character (from 1); Position is 0
// when that is not known.
type QueryError struct {
	Message  string
	Position int
}

func (e *QueryError) Error() string {
	if e.Position == 0 {
		return e.Message
	}
	return fmt.Sprintf("%s (character %d)", e.Message, e.Position)
}

// FilterName is the name of a filter.
type FilterName int

// The filters.
const (
	FilterChat FilterName = iota
	FilterFrom
	FilterSince
	FilterUntil
	FilterOn
	FilterPeriod
	FilterHas
	FilterIs
	FilterTopic
	FilterLang
	FilterLen
)

var filterNames = [...]string{"chat", "from", "since", "until", "on", "period", "has", "is", "topic", "lang", "len"}

func (n FilterName) String() string { return filterNames[n] }

// ExprKind says which fields of an Expr are set.
type ExprKind int

// The kinds: And and Or have Items, Not has one item, Text has Text, Filter has the rest.
const (
	ExprAnd ExprKind = iota
	ExprOr
	ExprNot
	ExprText
	ExprFilter
)

// Expr is a node of a parsed query.
type Expr struct {
	Kind  ExprKind
	Items []Expr
	// Text is the search key of a word or phrase.
	Text  string
	Name  FilterName
	Value string
	// Position is 0 for a filter that came from outside the text.
	Position int
}

// Query is a parsed query: all of the terms must hold.
type Query struct {
	Terms []Expr
}

// IsEmpty reports a query without terms.
func (q Query) IsEmpty() bool { return len(q.Terms) == 0 }

type tokenKind int

const (
	tokenOpen tokenKind = iota
	tokenClose
	tokenOr
	tokenMinus
	tokenText
	tokenFilter
)

type queryToken struct {
	kind     tokenKind
	name     FilterName
	value    string
	position int
}

// ParseQuery reads a query; the error is a *QueryError.
func ParseQuery(text string) (Query, error) {
	chars := []rune(text)
	tokens, err := tokenize(chars)
	if err != nil {
		return Query{}, err
	}
	if len(tokens) == 0 {
		return Query{}, nil
	}
	leaves := 0
	for _, token := range tokens {
		if token.kind == tokenText || token.kind == tokenFilter {
			leaves++
		}
	}
	if leaves > maxQueryTerms {
		return Query{}, &QueryError{Message: fmt.Sprintf("the query has more than %d words", maxQueryTerms)}
	}
	parser := queryParser{tokens: tokens, end: len(chars) + 1}
	expr, err := parser.anyOf(0)
	if err != nil {
		return Query{}, err
	}
	if parser.next < len(tokens) {
		return Query{}, &QueryError{"a closing bracket without an opening one", tokens[parser.next].position}
	}
	if expr.Kind == ExprAnd {
		return Query{Terms: expr.Items}, nil
	}
	return Query{Terms: []Expr{expr}}, nil
}

func tokenize(chars []rune) ([]queryToken, error) {
	if len(chars) > MaxQueryChars {
		return nil, &QueryError{Message: fmt.Sprintf("the query is longer than %d characters", MaxQueryChars)}
	}
	var found []queryToken
	pushText := func(text string, position int) error {
		key := SearchKey(text)
		if key == "" {
			return &QueryError{"there is nothing to look for", position}
		}
		found = append(found, queryToken{kind: tokenText, value: key, position: position})
		return nil
	}
	for at := 0; at < len(chars); {
		position := at + 1
		nextIsSpace := at+1 >= len(chars) || unicode.IsSpace(chars[at+1])
		c := chars[at]
		switch {
		case unicode.IsSpace(c):
			at++
		case c == '(':
			found = append(found, queryToken{kind: tokenOpen, position: position})
			at++
		case c == ')':
			found = append(found, queryToken{kind: tokenClose, position: position})
			at++
		case c == '|':
			found = append(found, queryToken{kind: tokenOr, position: position})
			at++
		case c == '"':
			phrase, err := quoted(chars, &at)
			if err != nil {
				return nil, err
			}
			if err := pushText(phrase, position); err != nil {
				return nil, err
			}
		case c == '-' && !nextIsSpace && !strings.ContainsRune("-|)", chars[at+1]):
			found = append(found, queryToken{kind: tokenMinus, position: position})
			at++
		default:
			word := queryWord(chars, &at)
			if word == "OR" {
				found = append(found, queryToken{kind: tokenOr, position: position})
				continue
			}
			name, value, hasColon := strings.Cut(word, ":")
			filter := slices.Index(filterNames[:], asciiLower(name))
			if !hasColon || filter < 0 {
				if err := pushText(word, position); err != nil {
					return nil, err
				}
				continue
			}
			if value == "" && at < len(chars) && chars[at] == '"' {
				phrase, err := quoted(chars, &at)
				if err != nil {
					return nil, err
				}
				value = phrase
			}
			if strings.TrimSpace(value) == "" {
				return nil, &QueryError{fmt.Sprintf("'%s' needs a value", word), position}
			}
			found = append(found, queryToken{kind: tokenFilter, name: FilterName(filter), value: value, position: position})
		}
	}
	return found, nil
}

// quoted is the text between the quote at *at and the next one.
func quoted(chars []rune, at *int) (string, error) {
	start := *at + 1
	length := slices.Index(chars[start:], '"')
	if length < 0 {
		return "", &QueryError{"the closing quote is missing", start}
	}
	*at = start + length + 1
	return string(chars[start : start+length]), nil
}

func queryWord(chars []rune, at *int) string {
	start := *at
	for *at < len(chars) && !unicode.IsSpace(chars[*at]) && !strings.ContainsRune("\"()|", chars[*at]) {
		*at++
	}
	return string(chars[start:*at])
}

type queryParser struct {
	tokens []queryToken
	next   int
	end    int
}

func (p *queryParser) position() int {
	if p.next < len(p.tokens) {
		return p.tokens[p.next].position
	}
	return p.end
}

func (p *queryParser) take(kind tokenKind) bool {
	if p.next < len(p.tokens) && p.tokens[p.next].kind == kind {
		p.next++
		return true
	}
	return false
}

func group(items []Expr, kind ExprKind) Expr {
	if len(items) == 1 {
		return items[0]
	}
	return Expr{Kind: kind, Items: items}
}

func (p *queryParser) anyOf(depth int) (Expr, error) {
	if depth > maxQueryDepth {
		return Expr{}, &QueryError{"too many brackets inside brackets", p.position()}
	}
	var options []Expr
	for {
		option, err := p.allOf(depth)
		if err != nil {
			return Expr{}, err
		}
		options = append(options, option)
		if !p.take(tokenOr) {
			return group(options, ExprOr), nil
		}
	}
}

func (p *queryParser) allOf(depth int) (Expr, error) {
	var terms []Expr
	for p.next < len(p.tokens) && p.tokens[p.next].kind != tokenOr && p.tokens[p.next].kind != tokenClose {
		term, err := p.unary(depth)
		if err != nil {
			return Expr{}, err
		}
		terms = append(terms, term)
	}
	if len(terms) == 0 {
		return Expr{}, &QueryError{"a word is missing here", p.position()}
	}
	return group(terms, ExprAnd), nil
}

func (p *queryParser) unary(depth int) (Expr, error) {
	if !p.take(tokenMinus) {
		return p.primary(depth)
	}
	inner, err := p.primary(depth)
	if err != nil {
		return Expr{}, err
	}
	return Expr{Kind: ExprNot, Items: []Expr{inner}}, nil
}

func (p *queryParser) primary(depth int) (Expr, error) {
	position := p.position()
	missing := &QueryError{"a word is missing here", position}
	if p.next >= len(p.tokens) {
		return Expr{}, missing
	}
	token := p.tokens[p.next]
	p.next++
	switch token.kind {
	case tokenText:
		return Expr{Kind: ExprText, Text: token.value}, nil
	case tokenFilter:
		return Expr{Kind: ExprFilter, Name: token.name, Value: token.value, Position: position}, nil
	case tokenOpen:
		inner, err := p.anyOf(depth + 1)
		if err != nil {
			return Expr{}, err
		}
		if !p.take(tokenClose) {
			return Expr{}, &QueryError{"the closing bracket is missing", position}
		}
		return inner, nil
	default:
		return Expr{}, missing
	}
}

// PositiveText is the words and phrases without filters and exclusions: what a snippet
// highlights and what the semantic half of a hybrid search embeds.
func PositiveText(query Query) []string {
	var out []string
	var collect func([]Expr)
	collect = func(items []Expr) {
		for _, item := range items {
			switch item.Kind {
			case ExprText:
				out = append(out, item.Text)
			case ExprAnd, ExprOr:
				collect(item.Items)
			}
		}
	}
	collect(query.Terms)
	return out
}

// Filter is a filter of a query with its raw value.
type Filter struct {
	Name  FilterName
	Value string
}

// Filters lists the filters in order, negated ones included.
func Filters(query Query) []Filter {
	var out []Filter
	var collect func([]Expr)
	collect = func(items []Expr) {
		for _, item := range items {
			if item.Kind == ExprFilter {
				out = append(out, Filter{item.Name, item.Value})
			}
			collect(item.Items)
		}
	}
	collect(query.Terms)
	return out
}
