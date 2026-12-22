// Package knowledge is the pure logic of finding things in the archive: text keys and hashes,
// SimHash, terms, language, periods, URLs and the query language. No I/O and no database;
// every function is deterministic, so that the indexer, analytics and the agent agree on a
// hash, a term or a period.
package knowledge

import (
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// isPythonSpace counts whitespace as Python's str.isspace does: White_Space plus the four
// information separators.
func isPythonSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1C && r <= 0x1F)
}

// isAlphabetic is the Unicode Alphabetic property, which unicode.IsLetter alone is not.
func isAlphabetic(r rune) bool {
	return unicode.IsLetter(r) || unicode.In(r, unicode.Nl, unicode.Other_Alphabetic)
}

func isAlphanumeric(r rune) bool {
	return isAlphabetic(r) || unicode.IsNumber(r)
}

func isNotAlphanumeric(r rune) bool { return !isAlphanumeric(r) }

// asciiLower leaves every non-ASCII character alone, unlike strings.ToLower.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func casefold(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	for _, r := range text {
		if folded, ok := casefoldDifferences[r]; ok {
			out.WriteString(folded)
		} else if r == 0x130 {
			// The only character whose full lower case is two characters.
			out.WriteString("i\u0307")
		} else {
			out.WriteRune(unicode.ToLower(r))
		}
	}
	return out.String()
}

// normalForm removes the joiner that x/text inserts into very long runs of combining marks
// (its stream-safe format), which plain normalisation does not have.
func normalForm(form norm.Form, text string) string {
	out := form.String(text)
	const joiner = "\u034F"
	if strings.Contains(out, joiner) && !strings.Contains(text, joiner) {
		out = strings.ReplaceAll(out, joiner, "")
	}
	return out
}

// fold is NFC, case folding, and runs of whitespace collapsed to one space and trimmed.
func fold(text string) string {
	folded := casefold(normalForm(norm.NFC, text))
	var out strings.Builder
	out.Grow(len(folded))
	pendingSpace := false
	for _, r := range folded {
		if isPythonSpace(r) {
			pendingSpace = out.Len() > 0
			continue
		}
		if pendingSpace {
			out.WriteByte(' ')
			pendingSpace = false
		}
		out.WriteRune(r)
	}
	return out.String()
}

func isNonspacingMark(r rune) bool {
	i := sort.Search(len(nonspacingMarks), func(i int) bool { return nonspacingMarks[i][1] >= r })
	return i < len(nonspacingMarks) && nonspacingMarks[i][0] <= r
}

// SearchKey is the key of a stored text and of a typed query: case-folded, accent-free,
// yo as ye, collapsed spaces. Marks after a Cyrillic letter are kept, so that the short i
// stays distinct from the plain one.
func SearchKey(text string) string {
	folded := strings.ReplaceAll(fold(strings.ReplaceAll(text, "\x00", "")), "\u0451", "\u0435")
	var kept strings.Builder
	kept.Grow(len(folded))
	base := rune(-1)
	for _, r := range normalForm(norm.NFD, folded) {
		if isNonspacingMark(r) {
			if base >= 0x0400 && base <= 0x052F {
				kept.WriteRune(r)
			}
			continue
		}
		base = r
		kept.WriteRune(r)
	}
	return fold(kept.String())
}
