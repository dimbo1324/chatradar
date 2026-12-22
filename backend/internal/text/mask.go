package text

import "regexp"

var (
	email = regexp.MustCompile(`[\p{L}\d._%+-]+@[\p{L}\d-]+(?:\.[\p{L}\d-]+)+`)
	phone = regexp.MustCompile(`\+\d[\d\s()-]{7,17}\d`)
	token = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|\d{8,10}:[A-Za-z0-9_-]{30,}|gh[pousr]_[A-Za-z0-9]{30,})`)
)

// Mask hides contacts and keys before a text goes to a model.
func Mask(s string) string {
	s = token.ReplaceAllString(s, "[ключ]")
	s = email.ReplaceAllString(s, "[почта]")
	return phone.ReplaceAllString(s, "[телефон]")
}
