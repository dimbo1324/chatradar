// Which archive the application reads: the two keys of telegram.json that belong to the archive,
// and nothing else in that file. The file is shared with other parts of homedeck: saving reads it
// again, changes only `archive_root` and `use_demo`, and writes it back whole and atomically. A
// file that does not parse, or is not an object, is never replaced.

package archive

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	settingsFileName = "telegram.json"
	demoFolder       = "demo-archive"
	rootKey          = "archive_root"
	demoKey          = "use_demo"
)

// ArchiveSettings are the archive's keys of telegram.json.
type ArchiveSettings struct {
	// ArchiveRoot is empty for the default place.
	ArchiveRoot string
	// UseDemo reads the invented demo archive instead of a real one.
	UseDemo bool
}

// SettingsPath is telegram.json in the settings folder.
func SettingsPath(settingsDir string) string { return filepath.Join(settingsDir, settingsFileName) }

// DemoRoot is `<data>/telegram/demo-archive`.
func DemoRoot(dataDir string) string { return filepath.Join(dataDir, "telegram", demoFolder) }

func readSettingsObject(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, ioError("read", path, err)
	}
	if !json.Valid(data) {
		return nil, &SettingsUnreadableError{path, "the file is not valid JSON"}
	}
	value, ok := parseJSON(data)
	if !ok {
		return nil, &SettingsUnreadableError{path, "the file is not valid JSON"}
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, &SettingsUnreadableError{path, "the file is not a JSON object"}
	}

	return object, nil
}

// LoadSettings gives the defaults for a missing file. A file that cannot be read, or holds one of
// the keys with a value of the wrong kind, is an error: guessing could point at another archive.
func LoadSettings(settingsDir string) (ArchiveSettings, error) {
	var settings ArchiveSettings
	path := SettingsPath(settingsDir)
	object, err := readSettingsObject(path)
	if err != nil {
		return settings, err
	}
	switch value := object[rootKey].(type) {
	case nil:
	case string:
		if strings.TrimSpace(value) != "" {
			settings.ArchiveRoot = value
		}
	default:
		return settings, &SettingsUnreadableError{path, "archive_root is neither text nor null"}
	}
	switch value := object[demoKey].(type) {
	case nil:
	case bool:
		settings.UseDemo = value
	default:
		return settings, &SettingsUnreadableError{path, "use_demo is not true or false"}
	}

	return settings, nil
}

// SaveSettings changes the archive's keys and keeps the others.
func SaveSettings(settingsDir string, settings ArchiveSettings) error {
	path := SettingsPath(settingsDir)
	object, err := readSettingsObject(path)
	if err != nil {
		return err
	}
	object[rootKey] = nil
	if settings.ArchiveRoot != "" {
		object[rootKey] = settings.ArchiveRoot
	}
	object[demoKey] = settings.UseDemo
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(object); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if err := createDir(settingsDir); err != nil {
		return err
	}

	return AtomicWrite(path, out.Bytes())
}

// ArchiveKind says which archive is active.
type ArchiveKind string

// The kinds.
const (
	ArchiveDemo     ArchiveKind = "demo"
	ArchiveSetting  ArchiveKind = "setting"
	ArchiveExisting ArchiveKind = "existing_archive"
	ArchiveDefault  ArchiveKind = "default"
)

// CurrentArchive is the archive the settings point at.
type CurrentArchive struct {
	Root string
	Kind ArchiveKind
}

// IsDemo says the archive is the demo.
func (a CurrentArchive) IsDemo() bool { return a.Kind == ArchiveDemo }

// ActiveArchive is the demo, the chosen folder, or `<Desktop>/ChatImport`.
func ActiveArchive(settings ArchiveSettings, desktop, dataDir string) CurrentArchive {
	if settings.UseDemo {
		return CurrentArchive{DemoRoot(dataDir), ArchiveDemo}
	}
	choice := ResolveRoot(settings.ArchiveRoot, desktop)
	kind := ArchiveDefault
	switch choice.Source {
	case RootSetting:
		kind = ArchiveSetting
	case RootExistingArchive:
		kind = ArchiveExisting
	case RootDefault:
	}

	return CurrentArchive{choice.Path, kind}
}
