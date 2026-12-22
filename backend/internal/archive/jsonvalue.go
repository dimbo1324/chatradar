// JSON read the way ChatImport's Python and the Rust reader did: what is refused, and how loose
// values become numbers, texts and truths.

package archive

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// maxDepth is the nesting serde_json accepts.
const maxDepth = 127

// i64SafeFloat is below the largest int64 with room to spare, so that truncating cannot saturate.
const i64SafeFloat = 9.0e18

// parseJSON decodes one value, keeping numbers as written. What serde_json refuses is refused:
// bad UTF-8, a lone surrogate escape, a number out of range, too deep nesting.
func parseJSON(data []byte) (any, bool) {
	if !utf8.Valid(data) || !json.Valid(data) || hasLoneSurrogate(data) {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, false
	}

	return value, acceptable(value, 0)
}

func parseObject(data []byte) (map[string]any, bool) {
	value, ok := parseJSON(data)
	if !ok {
		return nil, false
	}
	object, ok := value.(map[string]any)

	return object, ok
}

// hasLoneSurrogate scans valid JSON, where a backslash occurs only inside strings.
func hasLoneSurrogate(data []byte) bool {
	const escapeLength = 6
	unit := func(at int) (rune, bool) {
		if at+escapeLength > len(data) || data[at] != '\\' || data[at+1] != 'u' {
			return 0, false
		}
		value, err := strconv.ParseUint(string(data[at+2:at+escapeLength]), 16, 16)

		return rune(value), err == nil
	}
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		first, ok := unit(i)
		if !ok {
			i++

			continue
		}
		if utf16.IsSurrogate(first) {
			second, paired := unit(i + escapeLength)
			if !paired || utf16.DecodeRune(first, second) == utf8.RuneError {
				return true
			}
			i += escapeLength
		}
		i += escapeLength - 1
	}

	return false
}

func acceptable(value any, depth int) bool {
	switch typed := value.(type) {
	case json.Number:
		_, err := typed.Float64()

		return err == nil
	case []any:
		for _, item := range typed {
			if depth >= maxDepth || !acceptable(item, depth+1) {
				return false
			}
		}

		return depth < maxDepth
	case map[string]any:
		for _, item := range typed {
			if depth >= maxDepth || !acceptable(item, depth+1) {
				return false
			}
		}

		return depth < maxDepth
	default:
		return true
	}
}

// exactInt is a number written as an integer that fits int64.
func exactInt(value any) (int64, bool) {
	number, ok := value.(json.Number)
	if !ok || number == "-0" {
		return 0, false
	}
	parsed, err := strconv.ParseInt(string(number), 10, 64)

	return parsed, err == nil
}

// lenientInt is Python's `int(value)` for the JSON values it accepts.
func lenientInt(value any) (int64, bool) {
	switch typed := value.(type) {
	case json.Number:
		if exact, ok := exactInt(typed); ok {
			return exact, true
		}
		float, err := typed.Float64()
		if err != nil || math.Abs(float) >= i64SafeFloat {
			return 0, false
		}

		return int64(math.Trunc(float)), true
	case bool:
		if typed {
			return 1, true
		}

		return 0, true
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)

		return parsed, err == nil
	default:
		return 0, false
	}
}

// lenientString is Python's `str(value)` for strings and numbers.
func lenientString(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case json.Number:
		return string(typed), true
	default:
		return "", false
	}
}

// truthy is Python's truthiness of a decoded JSON value.
func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case json.Number:
		float, err := typed.Float64()

		return err != nil || float != 0
	case string:
		return typed != ""
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	default:
		return true
	}
}

func lenientDate(value any) (UTCSeconds, bool) {
	text, ok := value.(string)
	if !ok {
		return 0, false
	}

	return ParseTime(text)
}

func optionalInt(object map[string]any, key string) *int64 {
	if value, ok := exactInt(object[key]); ok {
		return &value
	}

	return nil
}

func optionalString(object map[string]any, key string) *string {
	if value, ok := object[key].(string); ok {
		return &value
	}

	return nil
}
