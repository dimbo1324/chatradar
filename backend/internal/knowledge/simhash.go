package knowledge

import (
	"math/bits"
	"strings"

	"github.com/cespare/xxhash/v2"
)

// Near copies differ in few bits of their SimHash. Within distance 3 two fingerprints agree
// exactly on at least one of four 16-bit bands, so candidates are found by equality on a band.
const (
	MaxDistance = 3
	BandCount   = 4

	shingleWords = 3
	minWords     = 8
	// Stored fingerprints depend on the seed and on the byte layout of a shingle.
	simhashSeed = 0x5eed_0f51_7a5e
)

// SimHash64 is the fingerprint of a text; false for a text too short to tell a copy from a
// coincidence.
func SimHash64(text string) (int64, bool) {
	var words []string
	for _, token := range strings.Fields(SearchKey(text)) {
		if LooksLikeURL(token) {
			continue
		}
		for _, word := range strings.FieldsFunc(token, isNotAlphanumeric) {
			if isASCIIDigits(word) {
				word = "0"
			}
			words = append(words, word)
		}
	}
	if len(words) < minWords {
		return 0, false
	}
	var weights [64]int32
	for i := 0; i+shingleWords <= len(words); i++ {
		hasher := xxhash.NewWithSeed(simhashSeed)
		for _, word := range words[i : i+shingleWords] {
			_, _ = hasher.WriteString(word)
			_, _ = hasher.Write([]byte{0x1f})
		}
		hash := hasher.Sum64()
		for bit := range weights {
			if hash>>bit&1 == 1 {
				weights[bit]++
			} else {
				weights[bit]--
			}
		}
	}
	var fingerprint uint64
	for bit, weight := range weights {
		if weight > 0 {
			fingerprint |= 1 << bit
		}
	}
	return int64(fingerprint), true
}

// isASCIIDigits is true for the empty string, as the callers never pass one that matters.
func isASCIIDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Bands are the four 16-bit slices of a fingerprint, low first, as in simhash_bands.value.
func Bands(fingerprint int64) [BandCount]int32 {
	var out [BandCount]int32
	for i := range out {
		out[i] = int32(uint16(uint64(fingerprint) >> (i * 16)))
	}
	return out
}

// Hamming counts the differing bits.
func Hamming(a, b int64) int {
	return bits.OnesCount64(uint64(a ^ b))
}

// IsNearCopy reports whether two fingerprints are within MaxDistance.
func IsNearCopy(a, b int64) bool {
	return Hamming(a, b) <= MaxDistance
}
