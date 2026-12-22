package platform

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// The last line of defence for the privacy of logs (contracts/logging/guard.json). Code logs
// identifiers only; this makes a slip harmless.

const (
	redacted      = "<redacted>"
	maxValueChars = 500
)

var forbiddenFields = []string{
	"api_hash", "authorization", "body", "bot_token", "code", "invite", "invite_hash",
	"login_code", "message_text", "msg_text", "passwd", "password", "phone", "phone_number",
	"secret", "text", "token",
}

var scrubPatterns = []struct {
	// hint spares most strings the regular expression.
	hint  string
	regex *regexp.Regexp
	with  string
}{
	{"bot", regexp.MustCompile(`\bbot\d{6,}:[A-Za-z0-9_-]{20,}`), "bot" + redacted},
	{"earer", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`), "Bearer " + redacted},
	{"t.me/", regexp.MustCompile(`(?i)(t\.me/(?:\+|joinchat/))[A-Za-z0-9_-]+`), "${1}" + redacted},
	{"://", regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s:@]*:[^/\s@]+@`), "${1}" + redacted + "@"},
}

// Scrub cuts credentials out of a string and caps its length.
func Scrub(value string) string {
	out := value
	for _, pattern := range scrubPatterns {
		if strings.Contains(out, pattern.hint) || strings.Contains(out, strings.ToUpper(pattern.hint)) {
			out = pattern.regex.ReplaceAllString(out, pattern.with)
		}
	}
	if utf8.RuneCountInString(out) > maxValueChars {
		out = string([]rune(out)[:maxValueChars]) + "…"
	}

	return out
}

// guardValue is what a field may carry into a log line.
func guardValue(name string, value any) any {
	if slices.Contains(forbiddenFields, strings.ToLower(name)) {
		return redacted
	}
	switch typed := value.(type) {
	case string:
		return Scrub(typed)
	case error:
		return Scrub(typed.Error())
	case nil, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64,
		float32, float64, json.Number, json.RawMessage:
		return value
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return redacted
		}

		return Scrub(string(encoded))
	}
}
