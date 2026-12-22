// Package storage is the storage parts: the data may span several disks, listed in
// storage.toml. Part 1 is the data folder itself; parts 2..99 are mounted under one root. A part
// that is not there never causes a deletion.
package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/platform"
)

// Names and limits of the parts.
const (
	RegistryFile    = "storage.toml"
	PartFile        = "part.json"
	PartOneFile     = "part-1.json"
	FirstPart       = 1
	MaxPart         = 99
	PartsDirEnv     = "HOMEDECK_PARTS_DIR"
	DefaultPartsDir = "/data/parts"
	// OfflineReason marks a job that waits for its part.
	OfflineReason = "part_offline"
)

// Kind is what a folder holds.
type Kind string

// The kinds.
const (
	Archive Kind = "archive"
	Backups Kind = "backups"
	Exports Kind = "exports"
)

// Kinds are all kinds.
func Kinds() []Kind { return []Kind{Archive, Backups, Exports} }

// Errors of the registry.
var (
	ErrBadRegistry = errors.New("the storage registry is not valid")
	ErrUnknownPart = errors.New("the part is not in the registry")
	ErrPartExists  = errors.New("the part is already in the registry")
	ErrPartActive  = errors.New("the part is active and cannot be detached")
	ErrNotAttached = errors.New("the part is not attached")
	ErrForeignPart = errors.New("the part belongs to another installation")
)

// PartDirs are the folders of one part.
type PartDirs struct{ Archive, Backups, Exports string }

// Of is the folder of a kind.
func (d PartDirs) Of(kind Kind) string {
	switch kind {
	case Backups:
		return d.Backups
	case Exports:
		return d.Exports
	default:
		return d.Archive
	}
}

func dirsUnder(root string) PartDirs {
	return PartDirs{
		Archive: filepath.Join(root, string(Archive)),
		Backups: filepath.Join(root, string(Backups)),
		Exports: filepath.Join(root, string(Exports)),
	}
}

// Storage is the registry with the places of the parts on this machine.
type Storage struct {
	Registry     Registry
	RegistryPath string
	PartsRoot    string
	partOne      PartDirs
}

// PartsRootFromEnv is where parts 2.. are mounted.
func PartsRootFromEnv() string {
	if value := os.Getenv(PartsDirEnv); strings.TrimSpace(value) != "" {
		return value
	}

	return DefaultPartsDir
}

// Load reads the registry; without one there is a single part.
func Load(paths platform.DataPaths, partsRoot string) (*Storage, error) {
	path := filepath.Join(paths.Config, RegistryFile)
	registry, found, err := ReadRegistry(path)
	if err != nil {
		return nil, err
	}
	if !found {
		registry = SingleRegistry()
	}

	return &Storage{
		Registry: registry, RegistryPath: path, PartsRoot: partsRoot,
		partOne: PartDirs{paths.Archive, paths.Backups, paths.Exports},
	}, nil
}

// RootOf is the folder that holds a part's kinds.
func (s *Storage) RootOf(number uint32) string {
	if number == FirstPart {
		return filepath.Dir(s.partOne.Archive)
	}

	return filepath.Join(s.PartsRoot, fmt.Sprint(number))
}

// Dirs are a listed part's folders.
func (s *Storage) Dirs(number uint32) (PartDirs, bool) {
	if _, ok := s.Registry.Part(number); !ok {
		return PartDirs{}, false
	}
	if number == FirstPart {
		return s.partOne, true
	}

	return dirsUnder(s.RootOf(number)), true
}

// ActiveDir is where new data of a kind goes.
func (s *Storage) ActiveDir(kind Kind) string {
	if dirs, ok := s.Dirs(s.Registry.Active.Of(kind)); ok {
		return dirs.Of(kind)
	}

	return s.partOne.Of(kind)
}

// IsSealed says the part takes no new data of the kind.
func (s *Storage) IsSealed(number uint32, kind Kind) bool { return s.Registry.Active.Of(kind) != number }

// IsOnline says the part is attached and its disk is there.
func (s *Storage) IsOnline(number uint32) bool {
	entry, ok := s.Registry.Part(number)
	if !ok || !entry.Attached {
		return false
	}
	if number == FirstPart {
		info, err := os.Stat(s.partOne.Archive)

		return err == nil && info.IsDir()
	}
	info, err := os.Lstat(s.MetaPath(number))

	return err == nil && info.Mode().IsRegular()
}

// OnlineParts are the numbers that can be read.
func (s *Storage) OnlineParts() []uint32 { return s.parts(true) }

// OfflineParts are the numbers that cannot be read.
func (s *Storage) OfflineParts() []uint32 { return s.parts(false) }

func (s *Storage) parts(online bool) []uint32 {
	numbers := []uint32{}
	for _, entry := range s.Registry.Parts {
		if s.IsOnline(entry.Number) == online {
			numbers = append(numbers, entry.Number)
		}
	}

	return numbers
}

// MetaPath is the part's description file.
func (s *Storage) MetaPath(number uint32) string {
	if number == FirstPart {
		return filepath.Join(filepath.Dir(s.RegistryPath), PartOneFile)
	}

	return filepath.Join(s.RootOf(number), PartFile)
}

// ReadMeta reads a part's description; part 1 has one even before it is written.
func (s *Storage) ReadMeta(number uint32) (PartMeta, error) {
	meta, err := readMeta(s.MetaPath(number))
	if number == FirstPart && errors.Is(err, os.ErrNotExist) {
		entry, ok := s.Registry.Part(FirstPart)
		if !ok {
			return PartMeta{}, ErrUnknownPart
		}
		openedAt, parseErr := entry.Opened()
		if parseErr != nil {
			return PartMeta{}, parseErr
		}
		meta = NewPartMeta(FirstPart, s.Registry.Installation, contract.At(openedAt))
		meta.Archive = ArchiveLive

		return meta, nil
	}

	return meta, err
}

// WriteMeta writes a part's description.
func (s *Storage) WriteMeta(meta PartMeta) error { return writeMeta(s.MetaPath(meta.Number), meta) }

// VerifyPart checks that the disk in place is the one the registry means.
func (s *Storage) VerifyPart(number uint32) (PartMeta, error) {
	entry, ok := s.Registry.Part(number)
	if !ok {
		return PartMeta{}, fmt.Errorf("part %d: %w", number, ErrUnknownPart)
	}
	if !entry.Attached {
		return PartMeta{}, fmt.Errorf("part %d: %w", number, ErrNotAttached)
	}
	meta, err := s.ReadMeta(number)
	if err != nil {
		return PartMeta{}, err
	}
	own := s.Registry.Installation
	if meta.Number != number || (own != "" && meta.Installation != own) {
		return PartMeta{}, fmt.Errorf("part %d: %w", number, ErrForeignPart)
	}

	return meta, nil
}

// WriteAtomic replaces a file through a synced temporary one.
func WriteAtomic(path string, data []byte) (err error) {
	temporary := filepath.Join(filepath.Dir(path),
		fmt.Sprintf(".%s.%s.tmp", filepath.Base(path), contract.NewEventID()))
	defer func() {
		if err != nil {
			_ = os.Remove(temporary)
			err = fmt.Errorf("write %s: %w", path, err)
		}
	}()
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}

	return os.Rename(temporary, path)
}
