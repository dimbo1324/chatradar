// Package contract holds what the services say to each other: events, subjects, control commands
// and links. The schemas in contracts/ are the source of truth.
package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// Timestamp is a point in time, always written in UTC with a `Z` suffix, as the Rust services
// write it.
type Timestamp struct{ time.Time }

// Now is the current time as a Timestamp.
func Now() Timestamp { return At(time.Now()) }

// At converts a time.
func At(moment time.Time) Timestamp { return Timestamp{moment.UTC()} }

// MarshalJSON implements json.Marshaler.
func (t Timestamp) MarshalJSON() ([]byte, error) {
	return []byte(`"` + t.UTC().Format(time.RFC3339Nano) + `"`), nil
}

// UnmarshalJSON implements json.Unmarshaler.
func (t *Timestamp) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	parsed, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return fmt.Errorf("timestamp: %w", err)
	}
	t.Time = parsed.UTC()

	return nil
}

// Marshal writes JSON without HTML escaping, which would change the bytes of `<`, `>` and `&`.
func Marshal(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}

	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}

// marshalTagged writes the value as an object whose first member names its variant.
func marshalTagged(key, tag string, value any) ([]byte, error) {
	body, err := Marshal(value)
	if err != nil {
		return nil, err
	}
	head, err := Marshal(map[string]string{key: tag})
	if err != nil {
		return nil, err
	}
	if len(body) == 2 { // "{}"
		return head, nil
	}

	return append(append(head[:len(head)-1], ','), body[1:]...), nil
}

// Unmarshal reads JSON and, unlike encoding/json alone, refuses an object that lacks a required
// member. Required is every field that is not a pointer, a slice, a map or an interface and is
// not tagged `contract:"default"`. Keys must match in case; unknown ones are ignored.
func Unmarshal(data []byte, target any) error {
	if err := requireMembers(data, reflect.TypeOf(target)); err != nil {
		return err
	}

	return json.Unmarshal(data, target)
}

var (
	unmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()
	rawMessageType  = reflect.TypeOf(json.RawMessage(nil))
)

func requireMembers(data []byte, kind reflect.Type) error {
	if string(bytes.TrimSpace(data)) == "null" {
		return nil
	}
	for kind.Kind() == reflect.Pointer {
		kind = kind.Elem()
	}
	if kind == rawMessageType || reflect.PointerTo(kind).Implements(unmarshalerType) {
		return nil
	}
	switch kind.Kind() {
	case reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return err
		}
		for _, item := range items {
			if err := requireMembers(item, kind.Elem()); err != nil {
				return err
			}
		}
	case reflect.Struct:
		var members map[string]json.RawMessage
		if err := json.Unmarshal(data, &members); err != nil {
			return err
		}
		if members == nil {
			return errors.New("expected an object")
		}

		return requireFields(members, kind)
	}

	return nil
}

func requireFields(members map[string]json.RawMessage, kind reflect.Type) error {
	for index := range kind.NumField() {
		field := kind.Field(index)
		if field.Anonymous && field.Type.Kind() == reflect.Struct {
			if err := requireFields(members, field.Type); err != nil {
				return err
			}

			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !field.IsExported() || name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		raw, present := members[name]
		optional := field.Tag.Get("contract") == "default"
		switch field.Type.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
			optional = true
		}
		if !present {
			if optional {
				continue
			}

			return fmt.Errorf("missing member %q", name)
		}
		if err := requireMembers(raw, field.Type); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}

	return nil
}
