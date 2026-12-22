// The little of TOML an edit needs: where each statement of a valid document starts and ends, and
// how a string is written. The document is validated by the TOML library before and after.

package archive

import (
	"fmt"
	"strings"
)

type statementKind int

const (
	statementTrivia statementKind = iota // a blank line or a comment
	statementHeader
	statementKey
)

type tomlStatement struct {
	kind  statementKind
	key   string // the table name or the key, unquoted
	array bool   // a [[header]]
	// start and end are the offsets of the statement's lines, end after the last newline.
	start, end           int
	valueStart, valueEnd int
}

// skipString gives the offset after the string that starts at text[at].
func skipString(text string, at int) int {
	quote := text[at]
	closing := string(quote)
	if strings.HasPrefix(text[at:], strings.Repeat(closing, 3)) {
		closing = strings.Repeat(closing, 3)
	}
	i := at + len(closing)
	for i < len(text) {
		if quote == '"' && text[i] == '\\' {
			i += 2

			continue
		}
		if strings.HasPrefix(text[i:], closing) {
			i += len(closing)
			// Up to two quotes may end the content of a multi-line string.
			for len(closing) == 3 && i < len(text) && text[i] == quote {
				i++
			}

			return i
		}
		i++
	}

	return len(text)
}

func lineEnd(text string, at int) int {
	if next := strings.IndexByte(text[at:], '\n'); next >= 0 {
		return at + next + 1
	}

	return len(text)
}

// scanValue finds where a value ends (before a comment and trailing blanks) and where its
// statement ends.
func scanValue(text string, at int) (valueEnd, end int) {
	depth := 0
	valueEnd = at
	i := at
	for i < len(text) {
		switch c := text[i]; c {
		case '"', '\'':
			i = skipString(text, i)
			valueEnd = i

			continue
		case '#':
			if depth == 0 {
				return valueEnd, lineEnd(text, i)
			}
			i = lineEnd(text, i)

			continue
		case '\n':
			if depth == 0 {
				return valueEnd, i + 1
			}
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		}
		if !strings.ContainsRune(" \t\r\n", rune(text[i])) {
			valueEnd = i + 1
		}
		i++
	}

	return valueEnd, len(text)
}

func unquoteKey(key string) string { return strings.Trim(strings.TrimSpace(key), `"'`) }

func scanStatement(text string, start int) tomlStatement {
	i := start
	for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	statement := tomlStatement{kind: statementTrivia, start: start, end: lineEnd(text, start)}
	if i >= len(text) || text[i] == '\n' || text[i] == '\r' || text[i] == '#' {
		return statement
	}
	if text[i] == '[' {
		statement.kind = statementHeader
		statement.array = strings.HasPrefix(text[i:], "[[")
		name := strings.TrimLeft(text[i:statement.end], "[")
		name, _, _ = strings.Cut(name, "]")
		statement.key = unquoteKey(name)

		return statement
	}
	equals := i
	for equals < len(text) && text[equals] != '=' {
		if text[equals] == '"' || text[equals] == '\'' {
			equals = skipString(text, equals)

			continue
		}
		equals++
	}
	if equals >= len(text) {
		return statement
	}
	statement.kind = statementKey
	statement.key = unquoteKey(text[i:equals])
	statement.valueStart = equals + 1
	for statement.valueStart < len(text) && (text[statement.valueStart] == ' ' || text[statement.valueStart] == '\t') {
		statement.valueStart++
	}
	statement.valueEnd, statement.end = scanValue(text, statement.valueStart)

	return statement
}

func scanTOML(text string) []tomlStatement {
	var statements []tomlStatement
	for at := 0; at < len(text); {
		statement := scanStatement(text, at)
		statements = append(statements, statement)
		at = statement.end
	}

	return statements
}

// tomlString writes a string in the form toml_edit chooses: basic, else literal, else a
// multi-line form, else basic with escapes.
func tomlString(value string) string {
	control := strings.ContainsFunc(value, func(r rune) bool {
		return (r < 0x20 && r != '\t' && r != '\n') || r == 0x7F
	})
	backslash := strings.Contains(value, `\`)
	newline := strings.Contains(value, "\n")
	lineBreak := ""
	if newline {
		lineBreak = "\n"
	}
	switch {
	case !control && !backslash && !newline && !strings.Contains(value, `"`):
		return `"` + escapeBasic(value) + `"`
	case !control && !newline && !strings.Contains(value, "'"):
		return "'" + value + "'"
	case !control && !backslash && !strings.Contains(value, `"""`):
		return `"""` + lineBreak + strings.ReplaceAll(value, "\t", `\t`) + `"""`
	case !control && !strings.Contains(value, "'''"):
		return "'''" + lineBreak + value + "'''"
	default:
		return `"` + escapeBasic(value) + `"`
	}
}

func escapeBasic(value string) string {
	var out strings.Builder
	for _, r := range value {
		switch r {
		case '"', '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case '\b':
			out.WriteString(`\b`)
		case '\t':
			out.WriteString(`\t`)
		case '\n':
			out.WriteString(`\n`)
		case '\f':
			out.WriteString(`\f`)
		case '\r':
			out.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7F {
				fmt.Fprintf(&out, `\u%04X`, r)
			} else {
				out.WriteRune(r)
			}
		}
	}

	return out.String()
}
