// The one parser of library references (`@name`, t.me links, invites, ids, exact titles). The
// library, the offline selector and the Telegram resolver all read a reference through ParseRef,
// so they agree on which references name the same chat.
//
// An invite hash is a join secret. It is reachable only through Value; printing shows the first
// three characters and nothing more.

package archive

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// ChannelIDBase is what a marked channel id is counted from.
const ChannelIDBase = 1_000_000_000_000

const (
	inviteVisibleChars = 3
	digestHexChars     = 6
	// Telegram's own limits for a public username.
	usernameMin = 3
	usernameMax = 32
	linkBase    = "https://t.me"
)

// RefKind is what a reference is.
type RefKind string

// The kinds.
const (
	RefPublic  RefKind = "public"
	RefInvite  RefKind = "invite"
	RefNumeric RefKind = "numeric"
	RefTitle   RefKind = "title"
)

// ParsedRef is a reference that was read.
type ParsedRef struct {
	kind   RefKind
	value  string
	number *int64
}

// Kind is what the reference is.
func (r ParsedRef) Kind() RefKind { return r.kind }

// Value is the username, the invite hash (a secret: never show or log it), the digits as typed,
// or the title.
func (r ParsedRef) Value() string { return r.value }

// Number is the marked chat id of a numeric reference.
func (r ParsedRef) Number() (int64, bool) {
	if r.number == nil {
		return 0, false
	}

	return *r.number, true
}

// Identity is equal for references that name the same chat: usernames ignore case, ids are
// numbers, titles are compared in NFC.
func (r ParsedRef) Identity() string {
	switch r.kind {
	case RefPublic:
		return "@" + Casefold(r.value)
	case RefInvite:
		return "invite:" + r.value
	case RefNumeric:
		if number, ok := r.Number(); ok {
			return strconv.FormatInt(number, 10)
		}

		return ""
	case RefTitle:
		return norm.NFC.String(r.value)
	}

	return ""
}

// Username is the case-folded username of a public reference.
func (r ParsedRef) Username() (string, bool) {
	if r.kind != RefPublic {
		return "", false
	}

	return Casefold(r.value), true
}

// String never shows an invite.
func (r ParsedRef) String() string {
	value := r.value
	if r.kind == RefInvite {
		value = visiblePrefix(value) + "..."
	}

	return fmt.Sprintf("%s %s", r.kind, value)
}

// GoString never shows an invite either.
func (r ParsedRef) GoString() string { return "ParsedRef(" + r.String() + ")" }

func visiblePrefix(hash string) string {
	runes := []rune(hash)

	return string(runes[:min(len(runes), inviteVisibleChars)])
}

// cutPrefixFold ignores ASCII case, and takes the long s for s.
func cutPrefixFold(text, prefix string) (string, bool) {
	rest := text
	for _, expected := range prefix {
		found, size := utf8.DecodeRuneInString(rest)
		if size == 0 {
			return "", false
		}
		if found >= 'A' && found <= 'Z' {
			found += 'a' - 'A'
		}
		if found != expected && (expected != 's' || found != '\u017F') {
			return "", false
		}
		rest = rest[size:]
	}

	return rest, true
}

func linkPath(text string) (string, bool) {
	rest := text
	if after, ok := cutPrefixFold(rest, "https://"); ok {
		rest = after
	} else if after, ok := cutPrefixFold(rest, "http://"); ok {
		rest = after
	}
	if after, ok := cutPrefixFold(rest, "www."); ok {
		rest = after
	}
	path, ok := cutPrefixFold(rest, "t.me/")
	if !ok {
		path, ok = cutPrefixFold(rest, "telegram.me/")
	}

	return path, ok && path != "" && !strings.Contains(path, "\n")
}

func isASCIILetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func isUsername(text string) bool {
	if len(text) < usernameMin || len(text) > usernameMax || !isASCIILetter(text[0]) {
		return false
	}
	for i := range len(text) {
		c := text[i]
		if !isASCIILetter(c) && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}

	return true
}

// decimalValue reads decimal digits of any script; ok is false for anything else or too large.
func decimalValue(text string) (int64, bool) {
	var value int64
	for _, r := range text {
		digit, ok := decimalDigit(r)
		if !ok || value > (math.MaxInt64-digit)/10 {
			return 0, false
		}
		value = value*10 + digit
	}

	return value, text != ""
}

func allDecimalDigits(text string) bool {
	for _, r := range text {
		if _, ok := decimalDigit(r); !ok {
			return false
		}
	}

	return text != ""
}

func parsePath(path, original string) ParsedRef {
	path, _, _ = strings.Cut(path, "?")
	path, _, _ = strings.Cut(path, "#")
	segments := strings.Split(strings.Trim(path, "/"), "/")
	first, second := segments[0], ""
	if len(segments) > 1 {
		second = segments[1]
	}
	title := ParsedRef{kind: RefTitle, value: original}
	switch {
	case len(first) > 1 && first[0] == '+':
		return ParsedRef{kind: RefInvite, value: first[1:]}
	case strings.ToLower(first) == "joinchat":
		if second == "" {
			return title
		}

		return ParsedRef{kind: RefInvite, value: second}
	case first == "c" && allDecimalDigits(second):
		id, ok := decimalValue(second)
		if !ok || id > math.MaxInt64-ChannelIDBase {
			return title
		}
		number := -(ChannelIDBase + id)

		return ParsedRef{kind: RefNumeric, value: second, number: &number}
	case isUsername(first):
		return ParsedRef{kind: RefPublic, value: first}
	}

	return title
}

func parseNumber(text string) (int64, bool) {
	digits, negative := strings.CutPrefix(text, "-")
	value, ok := decimalValue(digits)
	if negative {
		value = -value
	}

	return value, ok
}

// ParseRef reads a library reference. Total: anything that is not a link, a username or a number
// is a title.
func ParseRef(reference string) ParsedRef {
	text := trimSpace(reference)
	if path, ok := linkPath(text); ok {
		return parsePath(path, text)
	}
	if name, ok := strings.CutPrefix(text, "@"); ok && isUsername(name) {
		return ParsedRef{kind: RefPublic, value: name}
	}
	if number, ok := parseNumber(text); ok {
		return ParsedRef{kind: RefNumeric, value: text, number: &number}
	}

	return ParsedRef{kind: RefTitle, value: text}
}

// DisplayRef is the reference as it may be shown or stored outside chats.toml: an invite link
// keeps only its first characters; digest adds a short hash that tells two invites apart.
func DisplayRef(reference string, digest bool) string {
	parsed := ParseRef(reference)
	if parsed.kind != RefInvite {
		return trimSpace(reference)
	}
	shown := "t.me/+" + visiblePrefix(parsed.value) + "..."
	if digest {
		hash := sha256.Sum256([]byte(parsed.value))
		shown += "#" + hex.EncodeToString(hash[:])[:digestHexChars]
	}

	return shown
}

// IdentityOf is shared by references naming the same chat.
func IdentityOf(reference string) string { return ParseRef(reference).Identity() }

// PublicLink is the address of a public chat on t.me.
func PublicLink(username string) string { return linkBase + "/" + username }

// MessageLink is the address of a message on t.me: by username for a public chat, by channel id
// for a private supergroup, none for a basic group.
func MessageLink(chatID int64, username string, msgID int64) (string, bool) {
	if username != "" {
		return fmt.Sprintf("%s/%d", PublicLink(username), msgID), true
	}
	if chatID > -ChannelIDBase {
		return "", false
	}

	return fmt.Sprintf("%s/c/%d/%d", linkBase, -(chatID + ChannelIDBase), msgID), true
}
