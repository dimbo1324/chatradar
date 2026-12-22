package knowledge

import (
	"strings"
	"unicode/utf8"
)

// MaxTermWords is the longest n-gram counted as a term.
const MaxTermWords = 3

const minWordChars = 2

var stopWords = func() map[string]bool {
	set := map[string]bool{}
	for _, list := range []string{stopRu, stopEs, stopEn} {
		for _, word := range strings.Fields(list) {
			set[word] = true
		}
	}
	return set
}()

// IsStopWord reports whether a search key is a stop word of any of the three languages.
func IsStopWord(word string) bool {
	return stopWords[word]
}

// Words are the words of a text that may start or end a term.
func Words(text string) []string {
	var out []string
	for _, token := range strings.Fields(SearchKey(text)) {
		if LooksLikeURL(token) {
			continue
		}
		word := strings.TrimFunc(token, isNotAlphanumeric)
		if utf8.RuneCountInString(word) >= minWordChars && !isASCIIDigits(word) {
			out = append(out, word)
		}
	}
	return out
}

// Terms are the n-grams of 1 to MaxTermWords words that neither start nor end with a stop
// word, each once per text.
func Terms(text string) []string {
	words := Words(text)
	seen := map[string]bool{}
	var out []string
	for n := 1; n <= MaxTermWords; n++ {
		for i := 0; i+n <= len(words); i++ {
			if IsStopWord(words[i]) || IsStopWord(words[i+n-1]) {
				continue
			}
			term := strings.Join(words[i:i+n], " ")
			if !seen[term] {
				seen[term] = true
				out = append(out, term)
			}
		}
	}
	return out
}
