package knowledge

import (
	"strings"
	"sync"

	"github.com/pemistahl/lingua-go"
)

const (
	minLangChars = 12
	// Below this confidence the text is mixed or ambiguous.
	minLangConfidence = 0.5
)

// Lang is the language of a message; anything but Russian, Spanish and English, and any text
// too short to judge, is LangOther.
type Lang int

// The told languages.
const (
	LangRu Lang = iota
	LangEs
	LangEn
	LangOther
)

// Code is the stored code of the language.
func (l Lang) Code() string {
	switch l {
	case LangRu:
		return "ru"
	case LangEs:
		return "es"
	case LangEn:
		return "en"
	default:
		return "other"
	}
}

// LangFromCode reads a stored code.
func LangFromCode(code string) Lang {
	switch code {
	case "ru":
		return LangRu
	case "es":
		return LangEs
	case "en":
		return LangEn
	default:
		return LangOther
	}
}

// TSConfig is the Postgres text search configuration (migration 0001).
func (l Lang) TSConfig() string {
	switch l {
	case LangRu:
		return "hd_russian"
	case LangEs:
		return "hd_spanish"
	case LangEn:
		return "hd_english"
	default:
		return "hd_simple"
	}
}

var detector = sync.OnceValue(func() lingua.LanguageDetector {
	return lingua.NewLanguageDetectorBuilder().
		FromLanguages(lingua.Russian, lingua.Spanish, lingua.English).
		WithLowAccuracyMode().
		Build()
})

// DetectLang tells the language of a text, links left out.
func DetectLang(text string) Lang {
	var words []string
	for _, word := range strings.Fields(text) {
		if !LooksLikeURL(word) {
			words = append(words, word)
		}
	}
	letters := strings.Join(words, " ")
	count := 0
	for _, r := range letters {
		if isAlphabetic(r) {
			count++
		}
	}
	if count < minLangChars {
		return LangOther
	}
	confidences := detector().ComputeLanguageConfidenceValues(letters)
	if len(confidences) == 0 || confidences[0].Value() < minLangConfidence {
		return LangOther
	}
	switch confidences[0].Language() {
	case lingua.Russian:
		return LangRu
	case lingua.Spanish:
		return LangEs
	case lingua.English:
		return LangEn
	default:
		return LangOther
	}
}
