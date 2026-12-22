package knowledge

import (
	"hash/fnv"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MinDupChars is the length a normalised text must exceed to have a copy key.
const MinDupChars = 40

// A search key holds no whitespace but the plain space.
var dupLink = regexp.MustCompile(`(?:https?://|www\.|t\.me/)[^ ]*`)

// DupKey is the FNV-1a key of a search key with digits written as 0 and links as <url>,
// so a changed price or tracking address does not make a new text.
func DupKey(searchKey string) (int64, bool) {
	normalized := strings.Map(func(r rune) rune {
		if unicode.IsNumber(r) {
			return '0'
		}
		return r
	}, dupLink.ReplaceAllLiteralString(searchKey, "<url>"))
	if utf8.RuneCountInString(normalized) <= MinDupChars {
		return 0, false
	}
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(normalized))
	return int64(hash.Sum64()), true
}

// TextHash is the exact-copy hash of a text; false for a text too short to be a copy.
func TextHash(text string) (int64, bool) {
	return DupKey(SearchKey(text))
}

// CharLen counts characters, the threshold unit of the enrichment levels.
func CharLen(text string) int {
	return utf8.RuneCountInString(text)
}

// WorthEmbedding wants at least 15 letters or digits outside links.
func WorthEmbedding(text string) bool {
	const minChars = 15
	meaningful := 0
	for _, word := range strings.Fields(text) {
		if LooksLikeURL(word) {
			continue
		}
		for _, r := range word {
			if isAlphanumeric(r) {
				meaningful++
			}
		}
	}
	return meaningful >= minChars
}

// Snippet is a fragment of text around the first occurrence of any of the needles (search
// keys), about maxChars long, the match wrapped in guillemets. Without a match it is the
// start of the text.
func Snippet(text string, needles []string, maxChars int) string {
	chars := []rune(text)
	key := []rune(SearchKey(text))
	start, length := -1, 0
	// Positions are comparable only while the key keeps one character per source character.
	if len(key) == len(chars) {
		for _, needle := range needles {
			wanted := []rune(needle)
			if at := findRunes(key, wanted); at >= 0 && (start < 0 || at < start) {
				start, length = at, len(wanted)
			}
		}
	}
	if start < 0 {
		if len(chars) > maxChars {
			return string(chars[:max(maxChars, 0)]) + "…"
		}
		return string(chars)
	}
	context := max(maxChars-length, 0) / 2
	from := max(start-context, 0)
	to := min(start+length+context, len(chars))
	var out strings.Builder
	if from > 0 {
		out.WriteString("…")
	}
	out.WriteString(string(chars[from:start]))
	out.WriteString("«")
	out.WriteString(string(chars[start : start+length]))
	out.WriteString("»")
	out.WriteString(string(chars[start+length : to]))
	if to < len(chars) {
		out.WriteString("…")
	}
	return out.String()
}

func findRunes(haystack, needle []rune) int {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return -1
	}
	for i := 0; i <= len(haystack)-len(needle); i++ {
		if slices.Equal(haystack[i:i+len(needle)], needle) {
			return i
		}
	}
	return -1
}
