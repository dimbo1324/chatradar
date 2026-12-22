// Package text holds the cheap processing every message goes through: language, fingerprints, links, terms.
package text

import (
	"crypto/sha256"
	"encoding/hex"
	"hash/fnv"
	"math/bits"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var urlPattern = regexp.MustCompile(`(?i)\bhttps?://[^\s<>"'«»]+`)

// Words splits a text into lower-case words. Links and numbers are left out: they differ between copies.
func Words(s string) []string {
	s = urlPattern.ReplaceAllString(s, " ")
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.Is(unicode.Mn, r)
	})
}

// Fingerprint returns the hash of the words of a text, for exact copies, and its SimHash, for nearly equal ones.
// Both are 0 when the text is too short to tell a copy from a common phrase.
func Fingerprint(s string) (hash, simhash int64) {
	const minWords = 6
	words := Words(s)
	if len(words) < minWords {
		return 0, 0
	}
	var votes [64]int
	for i := range len(words) - 1 {
		h := hash64(words[i] + " " + words[i+1])
		for bit := range votes {
			if h>>bit&1 == 1 {
				votes[bit]++
			} else {
				votes[bit]--
			}
		}
	}
	var sim uint64
	for bit, v := range votes {
		if v > 0 {
			sim |= 1 << bit
		}
	}
	return int64(hash64(strings.Join(words, " "))), int64(sim)
}

func hash64(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	// FNV mixes the high bits of short strings badly, and SimHash needs all of them.
	x := h.Sum64()
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	x *= 0xc4ceb9fe1a85ec53
	x ^= x >> 33
	return x
}

// Distance counts the bits in which two SimHashes differ.
func Distance(a, b int64) int {
	return bits.OnesCount64(uint64(a) ^ uint64(b))
}

// Lang guesses between the languages of the owner's chats: ru, es, en, or "" when nothing tells.
func Lang(s string) string {
	var cyrillic, latin, spanish int
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.Is(unicode.Cyrillic, r):
			cyrillic++
		case unicode.Is(unicode.Latin, r):
			latin++
		}
		if strings.ContainsRune("ñ¿¡áéíóú", r) {
			spanish++
		}
	}
	if cyrillic == 0 && latin == 0 {
		return ""
	}
	if cyrillic >= latin {
		return "ru"
	}
	var es, en int
	for _, w := range Words(s) {
		if stopSpanish[w] {
			es++
		}
		if stopEnglish[w] {
			en++
		}
	}
	es += spanish
	switch {
	case es > en:
		return "es"
	case en > es:
		return "en"
	case cyrillic > 0:
		return "ru" // Names of products in a Russian text.
	}
	return ""
}

// Link is a normalised address with the key it is stored under.
type Link struct {
	URL    string
	Hash   string
	Domain string
}

// Links finds the addresses worth opening in a text and in the hidden links of a message.
func Links(s string, hidden []string) []Link {
	found := slices.Concat(urlPattern.FindAllString(s, -1), hidden)
	var links []Link
	for _, raw := range found {
		link, ok := normalize(raw)
		if ok && !slices.ContainsFunc(links, func(l Link) bool { return l.Hash == link.Hash }) {
			links = append(links, link)
		}
	}
	return links
}

func normalize(raw string) (Link, bool) {
	raw = strings.TrimRight(raw, ".,;:!?…*_")
	if !strings.Contains(raw, "(") {
		raw = strings.TrimRight(raw, ")]}")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return Link{}, false
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return Link{}, false
	}
	u.Host = strings.ToLower(u.Host)
	host := strings.TrimPrefix(u.Hostname(), "www.")
	switch host {
	case "t.me", "telegram.me", "telegram.dog", "telegra.ph":
		return Link{}, false // Telegram is the collector's business; an invite must not leave the archive.
	}
	if !strings.Contains(host, ".") {
		return Link{}, false
	}
	u.Fragment, u.RawFragment = "", ""
	query := u.Query()
	for key := range query {
		if strings.HasPrefix(key, "utm_") || slices.Contains(trackers, key) {
			query.Del(key)
		}
	}
	u.RawQuery = query.Encode()
	if u.Path == "/" {
		u.Path = ""
	}
	clean := u.String()
	if len(clean) > 2000 {
		return Link{}, false
	}
	sum := sha256.Sum256([]byte(clean))
	return Link{URL: clean, Hash: hex.EncodeToString(sum[:16]), Domain: host}, true
}

var trackers = []string{"fbclid", "gclid", "yclid", "igshid", "mc_cid", "mc_eid", "_openstat"}

// Terms returns the words and pairs of words that carry a meaning, for the statistics of topics.
func Terms(s string) []string {
	var terms []string
	previous := ""
	for _, w := range Words(s) {
		if len([]rune(w)) < 3 || stopRussian[w] || stopEnglish[w] || stopSpanish[w] {
			previous = ""
			continue
		}
		terms = append(terms, w)
		if previous != "" {
			terms = append(terms, previous+" "+w)
		}
		previous = w
	}
	return terms
}

// Cut shortens a text to at most n runes, at a space when there is one near.
func Cut(s string, n int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= n {
		return string(runes)
	}
	end := n - 1
	for i := end; i > n*3/4; i-- {
		if unicode.IsSpace(runes[i]) {
			end = i
			break
		}
	}
	return strings.TrimRight(string(runes[:end]), " \n\t,.;:-") + "…"
}

// Line puts a text into one line.
func Line(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
