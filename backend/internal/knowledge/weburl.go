package knowledge

// The WHATWG URL rules for http and https, as the Rust url crate applies them. net/url
// follows RFC 3986 and would give other stored forms and hashes.

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

type webURL struct {
	scheme, username, password, host, port, path, query string
	hasQuery                                            bool
}

func (u webURL) String() string {
	var out strings.Builder
	out.WriteString(u.scheme + "://")
	if u.username != "" || u.password != "" {
		out.WriteString(u.username)
		if u.password != "" {
			out.WriteString(":" + u.password)
		}
		out.WriteByte('@')
	}
	out.WriteString(u.host)
	if u.port != "" {
		out.WriteString(":" + u.port)
	}
	out.WriteString(u.path)
	if u.hasQuery {
		out.WriteString("?" + u.query)
	}
	return out.String()
}

const (
	querySet        = " \"#<>"
	specialQuerySet = querySet + "'"
	pathSet         = querySet + "?^`{}"
	userinfoSet     = pathSet + "/:;=@[\\]|"
	hexDigits       = "0123456789ABCDEF"
)

// percentEncode escapes controls, non-ASCII bytes and the bytes of set.
func percentEncode(s, set string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x7F || strings.IndexByte(set, c) >= 0 {
			out.Write([]byte{'%', hexDigits[c>>4], hexDigits[c&15]})
		} else {
			out.WriteByte(c)
		}
	}
	return out.String()
}

func percentDecode(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if value, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				out = append(out, byte(value))
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return lossyUTF8(string(out))
}

// lossyUTF8 marks each invalid byte; strings.ToValidUTF8 would merge a run into one mark.
func lossyUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var out strings.Builder
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		out.WriteRune(r)
		s = s[size:]
	}
	return out.String()
}

func formPairs(query string) [][2]string {
	var out [][2]string
	for _, part := range strings.Split(query, "&") {
		if part == "" {
			continue
		}
		key, value, _ := strings.Cut(part, "=")
		out = append(out, [2]string{
			percentDecode(strings.ReplaceAll(key, "+", " ")),
			percentDecode(strings.ReplaceAll(value, "+", " ")),
		})
	}
	return out
}

func formEncode(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ' ':
			out.WriteByte('+')
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '*', c == '-', c == '.', c == '_':
			out.WriteByte(c)
		default:
			out.Write([]byte{'%', hexDigits[c>>4], hexDigits[c&15]})
		}
	}
	return out.String()
}

func isSlash(r rune) bool { return r == '/' || r == '\\' }

func parseWebURL(raw string) (webURL, bool) {
	input := strings.TrimFunc(raw, func(r rune) bool { return r <= 0x20 })
	input = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(input)
	scheme, rest, found := strings.Cut(input, ":")
	u := webURL{scheme: asciiLower(scheme)}
	if !found || (u.scheme != "http" && u.scheme != "https") {
		return webURL{}, false
	}
	rest = strings.TrimLeftFunc(rest, isSlash)
	end := strings.IndexAny(rest, "/\\?#")
	if end < 0 {
		end = len(rest)
	}
	authority, rest := rest[:end], rest[end:]
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		user, password, _ := strings.Cut(authority[:at], ":")
		u.username = percentEncode(user, userinfoSet)
		u.password = percentEncode(password, userinfoSet)
		authority = authority[at+1:]
	}
	if !u.setHostPort(authority) {
		return webURL{}, false
	}
	rest, _, _ = strings.Cut(rest, "#")
	path, query, hasQuery := strings.Cut(rest, "?")
	u.path = normalizePath(path)
	u.query, u.hasQuery = percentEncode(query, specialQuerySet), hasQuery
	return u, true
}

func (u *webURL) setHostPort(authority string) bool {
	colon, inBrackets := -1, false
	for i := 0; i < len(authority) && colon < 0; i++ {
		switch authority[i] {
		case '[':
			inBrackets = true
		case ']':
			inBrackets = false
		case ':':
			if !inBrackets {
				colon = i
			}
		}
	}
	host, port := authority, ""
	if colon >= 0 {
		host, port = authority[:colon], authority[colon+1:]
	}
	if port != "" {
		if !isASCIIDigits(port) {
			return false
		}
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return false
		}
		isDefault := (u.scheme == "http" && number == 80) || (u.scheme == "https" && number == 443)
		if !isDefault {
			u.port = strconv.FormatUint(number, 10)
		}
	}
	var ok bool
	u.host, ok = parseHost(host)
	return ok
}

var idnaProfile = idna.New(
	idna.MapForLookup(),
	idna.BidiRule(),
	idna.Transitional(false),
	idna.CheckHyphens(false),
	idna.CheckJoiners(true),
	idna.StrictDomainName(false),
	idna.VerifyDNSLength(false),
)

func parseHost(host string) (string, bool) {
	if strings.HasPrefix(host, "[") {
		if !strings.HasSuffix(host, "]") {
			return "", false
		}
		address, err := netip.ParseAddr(host[1 : len(host)-1])
		if err != nil || !address.Is6() || address.Zone() != "" {
			return "", false
		}
		return "[" + formatIPv6(address.As16()) + "]", true
	}
	domain := percentDecode(host)
	lowered := asciiLower(domain)
	isASCII := !strings.ContainsFunc(domain, func(r rune) bool { return r >= utf8.RuneSelf })
	if isASCII && !strings.Contains(lowered, "xn--") {
		domain = lowered
	} else {
		ascii, err := idnaProfile.ToASCII(domain)
		if err != nil {
			return "", false
		}
		domain = ascii
	}
	forbidden := func(r rune) bool {
		return r <= 0x20 || r == 0x7F || strings.ContainsRune("#%/:<>?@[\\]^|", r)
	}
	if domain == "" || strings.ContainsFunc(domain, forbidden) {
		return "", false
	}
	if endsInNumber(domain) {
		return parseIPv4(domain)
	}
	return domain, true
}

func ipv4Parts(domain string) []string {
	parts := strings.Split(domain, ".")
	if len(parts) > 1 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func endsInNumber(domain string) bool {
	parts := ipv4Parts(domain)
	last := parts[len(parts)-1]
	if last != "" && isASCIIDigits(last) {
		return true
	}
	digits, isHex := strings.CutPrefix(last, "0x")
	return isHex && strings.Trim(digits, "0123456789abcdef") == ""
}

func parseIPv4(domain string) (string, bool) {
	parts := ipv4Parts(domain)
	if len(parts) > 4 {
		return "", false
	}
	var address uint64
	for i, part := range parts {
		if part == "" {
			return "", false
		}
		base := 10
		if digits, isHex := strings.CutPrefix(part, "0x"); isHex {
			part, base = digits, 16
		} else if len(part) > 1 && part[0] == '0' {
			part, base = part[1:], 8
		}
		var number uint64
		if part != "" {
			var err error
			if number, err = strconv.ParseUint(part, base, 64); err != nil {
				return "", false
			}
		}
		if i < len(parts)-1 {
			if number > 255 {
				return "", false
			}
			address |= number << (8 * (3 - i))
			continue
		}
		if number >= uint64(1)<<(8*(5-len(parts))) {
			return "", false
		}
		address += number
	}
	ip := netip.AddrFrom4([4]byte{byte(address >> 24), byte(address >> 16), byte(address >> 8), byte(address)})
	return ip.String(), true
}

// formatIPv6 writes hex pieces only; netip would write a mapped address with dots.
func formatIPv6(address [16]byte) string {
	var pieces [8]uint16
	for i := range pieces {
		pieces[i] = uint16(address[2*i])<<8 | uint16(address[2*i+1])
	}
	start, length := -1, 1
	for i := 0; i < 8; {
		j := i
		for j < 8 && pieces[j] == 0 {
			j++
		}
		if j-i > length {
			start, length = i, j-i
		}
		i = j + 1
	}
	var out strings.Builder
	for i := 0; i < 8; i++ {
		if i == start {
			if i == 0 {
				out.WriteString("::")
			} else {
				out.WriteByte(':')
			}
			i += length - 1
			continue
		}
		out.WriteString(strconv.FormatUint(uint64(pieces[i]), 16))
		if i < 7 {
			out.WriteByte(':')
		}
	}
	return out.String()
}

// normalizePath resolves dot segments and encodes; the result always starts with a slash.
func normalizePath(path string) string {
	if path != "" && isSlash(rune(path[0])) {
		path = path[1:]
	}
	raw := strings.Split(strings.ReplaceAll(path, "\\", "/"), "/")
	var segments []string
	for i, segment := range raw {
		last := i == len(raw)-1
		switch asciiLower(segment) {
		case "..", ".%2e", "%2e.", "%2e%2e":
			if len(segments) > 0 {
				segments = slices.Delete(segments, len(segments)-1, len(segments))
			}
			if last {
				segments = append(segments, "")
			}
		case ".", "%2e":
			if last {
				segments = append(segments, "")
			}
		default:
			segments = append(segments, percentEncode(segment, pathSet))
		}
	}
	return "/" + strings.Join(segments, "/")
}
