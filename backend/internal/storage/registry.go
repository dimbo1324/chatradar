package storage

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

const (
	maxInstallationChars = 64
	maxHostPathChars     = 4096
	unixEpoch            = "1970-01-01T00:00:00Z"
)

// Active is the part that takes new data of each kind.
type Active struct {
	Archive uint32 `toml:"archive"`
	Backups uint32 `toml:"backups"`
	Exports uint32 `toml:"exports"`
}

// Of is the active part of a kind.
func (a Active) Of(kind Kind) uint32 {
	switch kind {
	case Backups:
		return a.Backups
	case Exports:
		return a.Exports
	default:
		return a.Archive
	}
}

func (a *Active) set(kind Kind, number uint32) {
	switch kind {
	case Backups:
		a.Backups = number
	case Exports:
		a.Exports = number
	default:
		a.Archive = number
	}
}

// PartEntry is one [[part]].
type PartEntry struct {
	Number   uint32 `toml:"number"`
	HostPath string `toml:"host_path"`
	// OpenedAt is RFC 3339 text.
	OpenedAt string `toml:"opened_at"`
	Attached bool   `toml:"attached"`
}

// Opened is when the part was opened.
func (e PartEntry) Opened() (time.Time, error) { return time.Parse(time.RFC3339Nano, e.OpenedAt) }

// Registry is storage.toml.
type Registry struct {
	Installation string      `toml:"installation"`
	Active       Active      `toml:"active"`
	Parts        []PartEntry `toml:"part"`
}

// SingleRegistry is what an absent file means.
func SingleRegistry() Registry {
	return Registry{
		Active: Active{FirstPart, FirstPart, FirstPart},
		Parts:  []PartEntry{{Number: FirstPart, OpenedAt: unixEpoch, Attached: true}},
	}
}

// Part finds an entry.
func (r Registry) Part(number uint32) (PartEntry, bool) {
	for _, entry := range r.Parts {
		if entry.Number == number {
			return entry, true
		}
	}

	return PartEntry{}, false
}

// NextNumber is the number of the next part.
func (r Registry) NextNumber() uint32 {
	highest := uint32(0)
	for _, entry := range r.Parts {
		highest = max(highest, entry.Number)
	}

	return max(highest+1, FirstPart)
}

func (r *Registry) sort() {
	slices.SortFunc(r.Parts, func(a, b PartEntry) int { return cmp.Compare(a.Number, b.Number) })
}

func (r Registry) clone() Registry {
	r.Parts = slices.Clone(r.Parts)

	return r
}

// ParseRegistry reads and checks the text of storage.toml.
func ParseRegistry(text string) (Registry, error) {
	var registry Registry
	if _, err := toml.Decode(text, &registry); err != nil {
		return Registry{}, fmt.Errorf("%w: %v", ErrBadRegistry, err)
	}
	registry.sort()

	return registry, registry.Validate()
}

// ReadRegistry reads the file; found is false when there is none.
func ReadRegistry(path string) (registry Registry, found bool, err error) {
	text, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Registry{}, false, nil
	}
	if err != nil {
		return Registry{}, false, fmt.Errorf("read %s: %w", path, err)
	}
	registry, err = ParseRegistry(strings.TrimLeft(string(text), "\ufeff"))

	return registry, err == nil, err
}

// Encode writes the registry as TOML.
func (r Registry) Encode() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	sorted := r.clone()
	sorted.sort()
	var buffer bytes.Buffer
	encoder := toml.NewEncoder(&buffer)
	encoder.Indent = ""
	if err := encoder.Encode(sorted); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadRegistry, err)
	}

	return buffer.Bytes(), nil
}

// Write saves the registry.
func (r Registry) Write(path string) error {
	data, err := r.Encode()
	if err != nil {
		return err
	}

	return WriteAtomic(path, data)
}

// Validate checks the rules of the registry.
func (r Registry) Validate() error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrBadRegistry}, args...)...)
	}
	plain := func(char rune) bool {
		return char == '-' || char == '_' || (char < utf8.RuneSelf && (unicode.IsLetter(char) || unicode.IsDigit(char)))
	}
	if utf8.RuneCountInString(r.Installation) > maxInstallationChars ||
		strings.IndexFunc(r.Installation, func(char rune) bool { return !plain(char) }) >= 0 {
		return bad("installation holds letters, digits, - and _ only, at most %d", maxInstallationChars)
	}
	seen := map[uint32]bool{}
	for _, entry := range r.Parts {
		if entry.Number < FirstPart || entry.Number > MaxPart {
			return bad("part number %d is outside 1..=%d", entry.Number, MaxPart)
		}
		if seen[entry.Number] {
			return bad("part %d is listed twice", entry.Number)
		}
		seen[entry.Number] = true
		if utf8.RuneCountInString(entry.HostPath) > maxHostPathChars ||
			strings.IndexFunc(entry.HostPath, unicode.IsControl) >= 0 {
			return bad("part %d has an unusable host_path", entry.Number)
		}
		if entry.Number != FirstPart && entry.HostPath == "" {
			return bad("part %d has no host_path", entry.Number)
		}
		if _, err := entry.Opened(); err != nil {
			return bad("part %d has an unreadable opened_at", entry.Number)
		}
	}
	if !seen[FirstPart] {
		return bad("part 1 is missing")
	}
	for _, kind := range Kinds() {
		number := r.Active.Of(kind)
		entry, ok := r.Part(number)
		if !ok {
			return bad("%s is active in part %d, which is not listed", kind, number)
		}
		if !entry.Attached {
			return bad("%s is active in part %d, which is not attached", kind, number)
		}
	}

	return nil
}

// WithActive makes a part take new data of a kind.
func (r Registry) WithActive(kind Kind, number uint32) (Registry, error) {
	entry, ok := r.Part(number)
	if !ok {
		return r, fmt.Errorf("part %d: %w", number, ErrUnknownPart)
	}
	if !entry.Attached {
		return r, fmt.Errorf("part %d: %w", number, ErrNotAttached)
	}
	next := r.clone()
	next.Active.set(kind, number)

	return next, nil
}

// WithPart adds a part.
func (r Registry) WithPart(entry PartEntry) (Registry, error) {
	if _, ok := r.Part(entry.Number); ok {
		return r, fmt.Errorf("part %d: %w", entry.Number, ErrPartExists)
	}
	next := r.clone()
	next.Parts = append(next.Parts, entry)
	next.sort()

	return next, next.Validate()
}

// WithAttached attaches or detaches a part; hostPath nil keeps the path.
func (r Registry) WithAttached(number uint32, attached bool, hostPath *string) (Registry, error) {
	if _, ok := r.Part(number); !ok {
		return r, fmt.Errorf("part %d: %w", number, ErrUnknownPart)
	}
	if !attached {
		for _, kind := range Kinds() {
			if r.Active.Of(kind) == number {
				return r, fmt.Errorf("part %d is active for %s: %w", number, kind, ErrPartActive)
			}
		}
	}
	next := r.clone()
	for index := range next.Parts {
		if next.Parts[index].Number == number {
			next.Parts[index].Attached = attached
			if hostPath != nil {
				next.Parts[index].HostPath = *hostPath
			}
		}
	}

	return next, next.Validate()
}
