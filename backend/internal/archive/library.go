// The library of tracked chats, chats.toml: reading, comparing and watching. A reference may be
// an invite link, which is a join secret, so every message shows it through DisplayRef and never
// quotes a line of the file.

package archive

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// LibraryError says what is wrong with chats.toml or with an edit of it.
type LibraryError struct{ Reason string }

func (e *LibraryError) Error() string { return e.Reason }

func libraryError(format string, args ...any) error {
	return &LibraryError{fmt.Sprintf(format, args...)}
}

// ChatEntry is one chat of the library.
type ChatEntry struct {
	// Reference is as written in the file. It may hold an invite hash: show it with DisplayRef.
	Reference string
	Name      *string
	Enabled   bool
}

// String never shows an invite.
func (e ChatEntry) String() string {
	name := ""
	if e.Name != nil {
		name = *e.Name
	}

	return fmt.Sprintf("%s name=%q enabled=%t", DisplayRef(e.Reference, false), name, e.Enabled)
}

// GoString never shows an invite either.
func (e ChatEntry) GoString() string { return "ChatEntry(" + e.String() + ")" }

func sameName(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}

	return *a == *b
}

func sameEntry(a, b ChatEntry) bool {
	return a.Reference == b.Reference && a.Enabled == b.Enabled && sameName(a.Name, b.Name)
}

// Library is the content of chats.toml.
type Library struct{ Entries []ChatEntry }

// EnabledEntries are the chats to collect.
func (l Library) EnabledEntries() []ChatEntry {
	return slices.DeleteFunc(slices.Clone(l.Entries), func(e ChatEntry) bool { return !e.Enabled })
}

// Find looks an entry up by reference or name.
func (l Library) Find(nameOrRef string) (ChatEntry, bool) {
	index, found := l.position(nameOrRef)
	if !found {
		return ChatEntry{}, false
	}

	return l.Entries[index], true
}

// position is by reference (exact, then the same chat or the same text in any case or Unicode
// form), then by name ignoring case and Unicode form.
func (l Library) position(nameOrRef string) (int, bool) {
	needle := trimSpace(nameOrRef)
	if needle == "" {
		return 0, false
	}
	identity, folded := IdentityOf(needle), Fold(needle)
	tests := []func(ChatEntry) bool{
		func(e ChatEntry) bool { return e.Reference == needle },
		func(e ChatEntry) bool { return IdentityOf(e.Reference) == identity || Fold(e.Reference) == folded },
		func(e ChatEntry) bool { return e.Name != nil && Fold(*e.Name) == folded },
	}
	for _, test := range tests {
		if index := slices.IndexFunc(l.Entries, test); index >= 0 {
			return index, true
		}
	}

	return 0, false
}

// LibraryChange is what a running collector has to do after the file changed.
type LibraryChange struct {
	Added    []ChatEntry
	Removed  []ChatEntry
	Disabled []ChatEntry
	Enabled  []ChatEntry
	Renamed  []ChatEntry
}

// IsEmpty says nothing changed.
func (c LibraryChange) IsEmpty() bool {
	return len(c.Added)+len(c.Removed)+len(c.Disabled)+len(c.Enabled)+len(c.Renamed) == 0
}

func byReference(library Library, reference string) (ChatEntry, bool) {
	index := slices.IndexFunc(library.Entries, func(e ChatEntry) bool { return e.Reference == reference })
	if index < 0 {
		return ChatEntry{}, false
	}

	return library.Entries[index], true
}

// DiffLibraries compares two libraries by reference.
func DiffLibraries(before, after Library) LibraryChange {
	var change LibraryChange
	for _, entry := range after.Entries {
		old, found := byReference(before, entry.Reference)
		if !found {
			if entry.Enabled {
				change.Added = append(change.Added, entry)
			}

			continue
		}
		if old.Enabled && !entry.Enabled {
			change.Disabled = append(change.Disabled, entry)
		} else if entry.Enabled && !old.Enabled {
			change.Enabled = append(change.Enabled, entry)
		}
		if !sameName(old.Name, entry.Name) {
			change.Renamed = append(change.Renamed, entry)
		}
	}
	for _, entry := range before.Entries {
		if _, found := byReference(after, entry.Reference); !found && entry.Enabled {
			change.Removed = append(change.Removed, entry)
		}
	}

	return change
}

func unknownKeys(table map[string]any, known ...string) string {
	var unknown []string
	for key := range table {
		if !slices.Contains(known, key) {
			unknown = append(unknown, key)
		}
	}
	slices.Sort(unknown)

	return strings.Join(unknown, ", ")
}

func textField(table map[string]any, key, label string) (*string, error) {
	value, present := table[key]
	if !present {
		return nil, nil
	}
	if text, ok := value.(string); ok {
		if trimmed := trimSpace(text); trimmed != "" {
			return &trimmed, nil
		}
	}

	return nil, libraryError("%s: '%s' must be a non-empty string", label, key)
}

func parseEntry(number int, table map[string]any) (ChatEntry, error) {
	label := fmt.Sprintf("chat entry #%d", number)
	if reference, ok := table["ref"].(string); ok && trimSpace(reference) != "" {
		label = fmt.Sprintf("%s (%s)", label, DisplayRef(reference, false))
	}
	if names := unknownKeys(table, "ref", "name", "enabled"); names != "" {
		return ChatEntry{}, libraryError("%s: unknown key(s) %s", label, names)
	}
	reference, err := textField(table, "ref", label)
	if err != nil || reference == nil {
		return ChatEntry{}, libraryError("%s: 'ref' must be a non-empty string", label)
	}
	name, err := textField(table, "name", label)
	if err != nil {
		return ChatEntry{}, err
	}
	enabled := true
	if value, present := table["enabled"]; present {
		flag, ok := value.(bool)
		if !ok {
			return ChatEntry{}, libraryError("%s: 'enabled' must be true or false", label)
		}
		enabled = flag
	}

	return ChatEntry{Reference: *reference, Name: name, Enabled: enabled}, nil
}

func chatTables(value any) ([]map[string]any, error) {
	switch typed := value.(type) {
	case nil:
		return nil, nil
	case []map[string]any:
		return typed, nil
	case []any:
		tables := make([]map[string]any, 0, len(typed))
		for i, item := range typed {
			table, ok := item.(map[string]any)
			if !ok {
				return nil, libraryError("chat entry #%d: expected a table", i+1)
			}
			tables = append(tables, table)
		}

		return tables, nil
	default:
		return nil, libraryError("'chat' must be an array of tables ([[chat]])")
	}
}

// ParseLibrary reads the text of chats.toml.
func ParseLibrary(text string) (Library, error) {
	root := map[string]any{}
	if _, err := toml.Decode(text, &root); err != nil {
		// The library's own message quotes the broken line, which may hold an invite link.
		line := 1
		var parse toml.ParseError
		if errors.As(err, &parse) {
			line = parse.Position.Line
		}

		return Library{}, libraryError("invalid TOML at line %d", line)
	}
	if names := unknownKeys(root, "chat"); names != "" {
		return Library{}, libraryError("unknown top-level key(s) %s", names)
	}
	tables, err := chatTables(root["chat"])
	if err != nil {
		return Library{}, err
	}
	var library Library
	seen := map[string]bool{}
	for i, table := range tables {
		entry, err := parseEntry(i+1, table)
		if err != nil {
			return Library{}, err
		}
		identity := IdentityOf(entry.Reference)
		if seen[identity] {
			return Library{}, libraryError("chat entry #%d: duplicate ref '%s'", i+1, DisplayRef(entry.Reference, false))
		}
		seen[identity] = true
		library.Entries = append(library.Entries, entry)
	}

	return library, nil
}

// readLibraryText is the text of the file without a BOM; empty when there is no file.
func readLibraryText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", libraryError("cannot read %s: %v", path, err)
	}
	if !utf8.Valid(data) {
		return "", libraryError("%s is not valid UTF-8", path)
	}
	for bytes.HasPrefix(data, []byte("\ufeff")) {
		data = data[len("\ufeff"):]
	}

	return string(data), nil
}

// LoadLibrary reads chats.toml; no file is an empty library.
func LoadLibrary(path string) (Library, error) {
	text, err := readLibraryText(path)
	if err != nil {
		return Library{}, err
	}

	return ParseLibrary(text)
}

type signature struct {
	present  bool
	modified time.Time
	size     int64
}

func signatureOf(path string) (signature, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return signature{}, nil
	}
	if err != nil {
		return signature{}, libraryError("cannot inspect %s: %v", path, err)
	}

	return signature{true, info.ModTime(), info.Size()}, nil
}

// LibraryWatcher notices edits by time and size. A file that became broken or vanished keeps the
// last good entries, so a half-saved edit never stops the collection.
type LibraryWatcher struct {
	path      string
	current   Library
	lastError string
	signature signature
}

// WatchLibrary reads the file and starts watching it.
func WatchLibrary(path string) (*LibraryWatcher, error) {
	found, err := signatureOf(path)
	if err != nil {
		return nil, err
	}
	library, err := LoadLibrary(path)
	if err != nil {
		return nil, err
	}

	return &LibraryWatcher{path: path, current: library, signature: found}, nil
}

// Current is the last good library.
func (w *LibraryWatcher) Current() Library { return w.current }

// LastError is what kept the last edit out; empty when it was taken.
func (w *LibraryWatcher) LastError() string { return w.lastError }

// Check reloads a changed file; ok says there is something to do.
func (w *LibraryWatcher) Check() (change LibraryChange, ok bool) {
	change, err := w.reload()
	if err != nil {
		w.lastError = err.Error()

		return LibraryChange{}, false
	}

	return change, !change.IsEmpty()
}

func (w *LibraryWatcher) reload() (LibraryChange, error) {
	found, err := signatureOf(w.path)
	if err != nil {
		return LibraryChange{}, err
	}
	if found.present == w.signature.present && found.size == w.signature.size &&
		found.modified.Equal(w.signature.modified) {
		return LibraryChange{}, nil
	}
	w.signature = found
	if !found.present {
		return LibraryChange{}, libraryError("%s disappeared; keeping the last known entries", w.path)
	}
	next, err := LoadLibrary(w.path)
	if err != nil {
		return LibraryChange{}, err
	}
	w.lastError = ""
	change := DiffLibraries(w.current, next)
	w.current = next

	return change, nil
}
