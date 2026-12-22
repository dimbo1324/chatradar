// Text keys that behave the same for Cyrillic, Spanish and English input: matching what a person
// typed (Fold, SearchKey) and safe ASCII folder names (Transliterate, Slugify).

package archive

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	slugMax      = 40
	slugFallback = "chat"
	// The lower-case letters "a" to "ya" of the Russian alphabet are consecutive from here.
	russianFirst  = 0x0430
	cyrillicFirst = 0x0400
	cyrillicLast  = 0x052F
)

// russianAlphabet is the Latin for U+0430 through U+044F; the silent signs are empty.
var russianAlphabet = [32]string{
	"a", "b", "v", "g", "d", "e", "zh", "z", "i", "i", "k", "l", "m", "n", "o", "p", "r", "s", "t",
	"u", "f", "kh", "ts", "ch", "sh", "shch", "", "y", "", "e", "yu", "ya",
}

var extraLetters = map[rune]string{
	'\u0451': "yo", '\u0456': "i", '\u0457': "yi", '\u0454': "ye", '\u0491': "g", '\u045E': "u",
	'\u00DF': "ss", '\u00F8': "o", '\u0142': "l", '\u00E6': "ae", '\u0153': "oe", '\u0111': "d",
	'\u00FE': "th", '\u00F0': "d",
}

// isSpace is whitespace as Python counts it: White_Space plus U+001C to U+001F.
func isSpace(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1C && r <= 0x1F) }

// trimSpace is Python's `str.strip()` with no argument.
func trimSpace(text string) string { return strings.TrimFunc(text, isSpace) }

// Casefold is Python's `str.casefold()`.
func Casefold(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	for _, r := range text {
		if folded, ok := casefoldDifferences[r]; ok {
			out.WriteString(folded)
		} else if r == '\u0130' {
			// The one character whose lower case is two.
			out.WriteString("i\u0307")
		} else {
			out.WriteRune(unicode.ToLower(r))
		}
	}

	return out.String()
}

// Fold is NFC, case-folded, runs of whitespace collapsed to one space and trimmed: the key for
// matching user input.
func Fold(text string) string {
	return strings.Join(strings.FieldsFunc(Casefold(norm.NFC.String(text)), isSpace), " ")
}

func lowercaseLatin(r rune) (string, bool) {
	if r >= russianFirst && r < russianFirst+rune(len(russianAlphabet)) {
		return russianAlphabet[r-russianFirst], true
	}
	latin, ok := extraLetters[r]

	return latin, ok
}

func transliterateRune(r rune) (string, bool) {
	if latin, ok := lowercaseLatin(r); ok {
		return latin, true
	}
	lower := unicode.ToLower(r)
	// The upper case of ß is two letters, so the capital ẞ does not round-trip.
	if lower == r || r == '\u0130' || lower == '\u00DF' || unicode.ToUpper(lower) != r {
		return "", false
	}
	latin, ok := lowercaseLatin(lower)
	if !ok || latin == "" {
		return "", ok
	}

	return strings.ToUpper(latin[:1]) + latin[1:], true
}

// Transliterate turns Cyrillic to Latin, then accents and other European letters to plain ASCII.
func Transliterate(text string) string {
	var latin strings.Builder
	for _, r := range norm.NFC.String(text) {
		if replacement, ok := transliterateRune(r); ok {
			latin.WriteString(replacement)
		} else {
			latin.WriteRune(r)
		}
	}

	return strings.Map(func(r rune) rune {
		if r >= utf8.RuneSelf {
			return -1
		}

		return r
	}, norm.NFKD.String(latin.String()))
}

// Slugify makes a safe ASCII folder component.
func Slugify(name string) string {
	var slug []byte
	for _, r := range Transliterate(name) {
		c := byte(r)
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			c = '_'
		}
		if c == '_' && len(slug) > 0 && slug[len(slug)-1] == '_' {
			continue
		}
		slug = append(slug, c)
	}
	trimmed := strings.Trim(string(slug[:min(len(slug), slugMax)]), "_-")
	if trimmed == "" {
		return slugFallback
	}

	return trimmed
}

func isNonspacingMark(r rune) bool {
	_, found := slices.BinarySearchFunc(nonspacingMarks[:], r, func(span [2]rune, target rune) int {
		switch {
		case target < span[0]:
			return 1
		case target > span[1]:
			return -1
		default:
			return 0
		}
	})

	return found
}

// decimalDigit is the value of a decimal digit of any script, as Python's `int()` reads it.
func decimalDigit(r rune) (int64, bool) {
	position, found := slices.BinarySearch(decimalDigitZeros[:], r)
	if !found {
		position--
	}
	if position < 0 || r-decimalDigitZeros[position] >= 10 {
		return 0, false
	}

	return int64(r - decimalDigitZeros[position]), true
}

// SearchKey is the case-folded, accent-free, yo-as-ye key with collapsed spaces. Combining marks
// are dropped from Latin and other scripts; after a Cyrillic letter they are kept, so the short i
// with a breve stays distinct from plain i.
func SearchKey(text string) string {
	folded := strings.ReplaceAll(Fold(strings.ReplaceAll(text, "\x00", "")), "\u0451", "\u0435")
	var kept strings.Builder
	var base rune
	for _, r := range norm.NFD.String(folded) {
		if isNonspacingMark(r) {
			if base >= cyrillicFirst && base <= cyrillicLast {
				kept.WriteRune(r)
			}

			continue
		}
		base = r
		kept.WriteRune(r)
	}

	return Fold(kept.String())
}
