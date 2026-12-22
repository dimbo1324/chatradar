package knowledge

// The Python linker applies the same rules (python/common/homedeck_common/urls.py);
// a change here is a change there.

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var trackingKeys = map[string]bool{
	"fbclid": true, "gclid": true, "yclid": true, "mc_cid": true, "mc_eid": true,
	"igshid": true, "si": true, "ref_src": true, "_hsenc": true,
}

// The excluded set spells out Unicode White_Space, because \s in Go is ASCII only.
var urlPattern = regexp.MustCompile(`(?i)(?:https?://|www\.|t\.me/)` +
	`[^\t\n\v\f\r \x{85}\x{A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}<>"'«»]+`)

// LooksLikeURL tells a URL token by its start.
func LooksLikeURL(token string) bool {
	lowered := asciiLower(token)
	return strings.HasPrefix(lowered, "http://") || strings.HasPrefix(lowered, "https://") ||
		strings.HasPrefix(lowered, "www.") || strings.HasPrefix(lowered, "t.me/")
}

// isWordRune is the Unicode \w, on which the word boundary before a URL rests.
func isWordRune(r rune) bool {
	return isAlphabetic(r) || unicode.In(r, unicode.M, unicode.Nd, unicode.Pc, unicode.Join_Control)
}

// ExtractURLs finds every URL of a text in order, trailing punctuation removed.
func ExtractURLs(text string) []string {
	var out []string
	for at := 0; at < len(text); {
		found := urlPattern.FindStringIndex(text[at:])
		if found == nil {
			break
		}
		start, end := at+found[0], at+found[1]
		// The boundary is checked by hand: \b in Go is ASCII only.
		if previous, size := utf8.DecodeLastRuneInString(text[:start]); size > 0 && isWordRune(previous) {
			_, width := utf8.DecodeRuneInString(text[start:])
			at = start + width
			continue
		}
		out = append(out, strings.TrimRight(text[start:end], ".,;:!?)]}"))
		at = end
	}
	return out
}

// NormalizeURL is the stored form of a URL: no tracking parameters, fragment or default
// port, a lower-case host. False for what is not an http(s) URL.
func NormalizeURL(raw string) (string, bool) {
	if !strings.HasPrefix(asciiLower(raw), "http") {
		raw = "https://" + raw
	}
	u, ok := parseWebURL(raw)
	if !ok {
		return "", false
	}
	if u.hasQuery {
		var kept []string
		for _, pair := range formPairs(u.query) {
			key := asciiLower(pair[0])
			if !strings.HasPrefix(key, "utm_") && !trackingKeys[key] {
				kept = append(kept, formEncode(pair[0])+"="+formEncode(pair[1]))
			}
		}
		u.query, u.hasQuery = strings.Join(kept, "&"), len(kept) > 0
	}
	out := u.String()
	if u.path == "/" && !u.hasQuery {
		out = strings.TrimRight(out, "/")
	}
	return out, true
}

// URLHash is the key of a normalised URL in links and on the bus.
func URLHash(normalized string) string {
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

// Domain is the lower-case host of a URL without "www.".
func Domain(normalized string) (string, bool) {
	u, ok := parseWebURL(normalized)
	if !ok {
		return "", false
	}
	host := u.host
	for strings.HasPrefix(host, "www.") {
		host = host[len("www."):]
	}
	return asciiLower(host), true
}

// TmeMessage is a t.me link to a message. A public link has a Username; a private one has
// Channel, the marked chat id without its -100 prefix.
type TmeMessage struct {
	Private  bool
	Username string
	Channel  int64
	MsgID    int64
}

// PrivateChatID is the marked chat id of a private link, as the archive stores chat ids.
func PrivateChatID(channel int64) (int64, bool) {
	id, err := strconv.ParseInt("-100"+strconv.FormatInt(channel, 10), 10, 64)
	return id, err == nil
}

// ParseTmeMessage recognises a message link; a chat, an invitation or a sticker set is false.
func ParseTmeMessage(normalized string) (TmeMessage, bool) {
	u, ok := parseWebURL(normalized)
	if !ok || (u.host != "t.me" && u.host != "telegram.me") {
		return TmeMessage{}, false
	}
	var segments []string
	for _, segment := range strings.Split(u.path, "/") {
		if segment != "" {
			segments = append(segments, segment)
		}
	}
	n := len(segments)
	switch {
	case (n == 3 || n == 4) && segments[0] == "c":
		channel, err := strconv.ParseInt(segments[1], 10, 64)
		msg, msgErr := strconv.ParseInt(segments[n-1], 10, 64)
		if err != nil || msgErr != nil {
			return TmeMessage{}, false
		}
		return TmeMessage{Private: true, Channel: channel, MsgID: msg}, true
	case n == 3 && segments[0] == "s":
		return publicMessage(segments[1], segments[2])
	case (n == 2 || n == 3) && !strings.HasPrefix(segments[0], "+"):
		return publicMessage(segments[0], segments[n-1])
	}
	return TmeMessage{}, false
}

func publicMessage(username, msg string) (TmeMessage, bool) {
	id, err := strconv.ParseInt(msg, 10, 64)
	if err != nil {
		return TmeMessage{}, false
	}
	return TmeMessage{Username: asciiLower(username), MsgID: id}, true
}

// IsTelegram reports whether a URL points at Telegram.
func IsTelegram(normalized string) bool {
	host, ok := Domain(normalized)
	return ok && (host == "t.me" || host == "telegram.me")
}
