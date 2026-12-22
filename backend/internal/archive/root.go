// Where the archive lives: choosing the root, checking a new one, moving the data. Every path and
// variable comes in as an argument; nothing here reads the environment.

package archive

import (
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

// DefaultFolder is the archive's folder on the desktop.
const DefaultFolder = "ChatImport"

const cloudFolderMarker = "onedrive"

// RootSource says how the root was chosen.
type RootSource int

// The sources. RootExistingArchive is `<Desktop>/ChatImport` with chats already in it.
const (
	RootSetting RootSource = iota
	RootExistingArchive
	RootDefault
)

// ArchiveRootChoice is a root and how it was chosen.
type ArchiveRootChoice struct {
	Path   string
	Source RootSource
}

// ResolveRoot takes the setting, else the folder on the desktop.
func ResolveRoot(setting, desktop string) ArchiveRootChoice {
	if setting != "" {
		return ArchiveRootChoice{setting, RootSetting}
	}
	path := filepath.Join(desktop, DefaultFolder)
	if HoldsChats(path) {
		return ArchiveRootChoice{path, RootExistingArchive}
	}

	return ArchiveRootChoice{path, RootDefault}
}

// HoldsChats says the folder has a chat folder with a state.
func HoldsChats(folder string) bool {
	chats, err := ListChatFolders(folder)

	return err == nil && slices.ContainsFunc(chats, func(chat string) bool {
		return isFile(filepath.Join(chat, StateFile))
	})
}

// cloudVariables are the environment variables OneDrive sets to its folders.
var cloudVariables = []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"}

// CloudDirs are the folders those variables name, for IsCloudSynced.
func CloudDirs(lookup func(string) (string, bool)) []string {
	var dirs []string
	for _, name := range cloudVariables {
		if value, ok := lookup(name); ok {
			dirs = append(dirs, value)
		}
	}

	return dirs
}

// IsCloudSynced is true under OneDrive, whose sync locks and duplicates data files.
func IsCloudSynced(path string, cloudDirs []string) bool {
	target := resolvedPath(path)
	if slices.ContainsFunc(pathParts(target), func(part string) bool {
		return strings.Contains(part, cloudFolderMarker)
	}) {
		return true
	}

	return slices.ContainsFunc(cloudDirs, func(cloud string) bool {
		return cloud != "" && isInside(target, resolvedPath(cloud))
	})
}

// resolvedPath is the real path: links and `..` resolved as far as the path exists.
func resolvedPath(path string) string {
	absolute := path
	if runtime.GOOS == "windows" {
		if full, err := filepath.Abs(path); err == nil {
			absolute = full
		}
	} else if !filepath.IsAbs(path) {
		if working, err := os.Getwd(); err == nil {
			absolute = working + string(filepath.Separator) + path
		}
	}
	volume := filepath.VolumeName(absolute)
	current := volume
	rest := filepath.ToSlash(absolute[len(volume):])
	if strings.HasPrefix(rest, "/") {
		current += string(filepath.Separator)
	}
	for _, part := range strings.Split(rest, "/") {
		switch part {
		case "", ".":
		case "..":
			current = filepath.Dir(current)
		default:
			current = filepath.Join(current, part)
			if real, err := filepath.EvalSymlinks(current); err == nil {
				current = real
			}
		}
	}

	return current
}

// pathParts ignores letter case, as Windows and macOS do, and for a refusal that is the safe
// reading everywhere.
func pathParts(path string) []string {
	text := strings.TrimPrefix(strings.ToLower(path), `\\?\`)

	return strings.FieldsFunc(filepath.ToSlash(text), func(r rune) bool { return r == '/' })
}

func isInside(path, folder string) bool {
	inner, outer := pathParts(path), pathParts(folder)

	return len(inner) >= len(outer) && slices.Equal(inner[:len(outer)], outer)
}

func refuse(format string, args ...any) error { return &InvalidRootError{fmt.Sprintf(format, args...)} }

func checkPlace(target, source string, privateDirs []string) error {
	switch inSource, holdsSource := isInside(target, source), isInside(source, target); {
	case inSource && holdsSource:
		return refuse("the new folder is the current folder")
	case inSource:
		return refuse("the new folder must not be inside the current folder")
	case holdsSource:
		return refuse("the current folder must not be inside the new folder")
	}
	for _, private := range privateDirs {
		private = resolvedPath(private)
		if isInside(target, private) || isInside(private, target) {
			return refuse("the archive must be apart from homedeck's own folders, which hold the Telegram session")
		}
	}

	return nil
}

// ValidateNewRoot refuses a root that cannot be used. privateDirs are homedeck's settings and data
// folders: the Telegram session is there, so the archive must be apart from them both ways.
// Without moveData, a folder with something in it is accepted only when it holds chats.
func ValidateNewRoot(newRoot, oldRoot string, privateDirs []string, moveData bool) error {
	target := resolvedPath(newRoot)
	if err := checkPlace(target, resolvedPath(oldRoot), privateDirs); err != nil {
		return err
	}
	entries, err := os.ReadDir(target)
	if err == nil && len(entries) > 0 && (moveData || !HoldsChats(target)) {
		suffix := " and holds no chats"
		if moveData {
			suffix = ""
		}

		return refuse("%s is not empty%s", target, suffix)
	}
	if err := createDir(target); err != nil {
		return err
	}
	probe := filepath.Join(target, fmt.Sprintf(".homedeck-probe-%d", os.Getpid()))
	if err := os.WriteFile(probe, nil, fileMode); err != nil {
		return ioError("write to", target, err)
	}
	if err := os.Remove(probe); err != nil {
		return ioError("clean", target, err)
	}

	return nil
}

// MoveReport lists old entries that could not be deleted after a verified copy to another volume.
type MoveReport struct{ LeftBehind []string }

// windowsNotSameDevice is what a rename to another volume gives on Windows.
const windowsNotSameDevice = syscall.Errno(17)

func crossesDevices(err error) bool {
	if runtime.GOOS == "windows" {
		return errors.Is(err, windowsNotSameDevice)
	}

	return errors.Is(err, syscall.EXDEV)
}

// MoveRoot moves everything but the lock file into the empty folder newRoot. On one volume entries
// are renamed, and a failure half-way renames them back; between volumes they are copied and
// compared first, and the source is deleted only when all of it arrived.
func MoveRoot(lock *ArchiveLock, newRoot string, privateDirs []string) (MoveReport, error) {
	return moveRoot(lock, newRoot, privateDirs, os.Rename)
}

func moveRoot(lock *ArchiveLock, newRoot string, privateDirs []string, rename func(string, string) error) (MoveReport, error) {
	oldRoot := lock.Root()
	if err := ValidateNewRoot(newRoot, oldRoot, privateDirs, true); err != nil {
		return MoveReport{}, err
	}
	names, err := entryNames(oldRoot)
	if err != nil {
		return MoveReport{}, err
	}
	for done, name := range names {
		err := rename(filepath.Join(oldRoot, name), filepath.Join(newRoot, name))
		if err == nil {
			continue
		}
		if done == 0 && crossesDevices(err) {
			return copyRoot(oldRoot, newRoot, names)
		}
		for _, moved := range slices.Backward(names[:done]) {
			if back := rename(filepath.Join(newRoot, moved), filepath.Join(oldRoot, moved)); back != nil {
				return MoveReport{}, ioError("move back", filepath.Join(newRoot, moved), back)
			}
		}

		return MoveReport{}, ioError("move", filepath.Join(oldRoot, name), err)
	}

	return MoveReport{}, nil
}

func entryNames(folder string) ([]string, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, ioError("list", folder, err)
	}
	var names []string
	for _, entry := range entries {
		if entry.Name() != LockFile {
			names = append(names, entry.Name())
		}
	}

	return names, nil
}

func copyRoot(oldRoot, newRoot string, names []string) (MoveReport, error) {
	for _, name := range names {
		if err := copyVerified(filepath.Join(oldRoot, name), filepath.Join(newRoot, name)); err != nil {
			for _, copied := range names {
				_ = os.RemoveAll(filepath.Join(newRoot, copied))
			}

			return MoveReport{}, err
		}
	}
	var report MoveReport
	for _, name := range names {
		path := filepath.Join(oldRoot, name)
		if os.RemoveAll(path) != nil {
			report.LeftBehind = append(report.LeftBehind, path)
		}
	}

	return report, nil
}

func copyVerified(from, to string) error {
	info, err := os.Lstat(from)
	if err != nil {
		return ioError("inspect", from, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return refuse("%s is a link; remove it before moving the archive", from)
	}
	if info.IsDir() {
		return copyFolder(from, to)
	}
	if err := copyFile(from, to, info.Mode().Perm()); err != nil {
		return ioError("copy", from, err)
	}
	sourceSize, sourceSum, err := checksum(from)
	if err != nil {
		return err
	}
	size, sum, err := checksum(to)
	if err != nil {
		return err
	}
	if size != sourceSize || sum != sourceSum {
		return refuse("the copy of %s does not match; the old folder is kept", from)
	}

	return nil
}

func copyFolder(from, to string) error {
	if err := createDir(to); err != nil {
		return err
	}
	names, err := entryNames(from)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := copyVerified(filepath.Join(from, name), filepath.Join(to, name)); err != nil {
			return err
		}
	}

	return nil
}

func copyFile(from, to string, mode fs.FileMode) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	target, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(target, source)
	if copyErr == nil {
		copyErr = target.Sync()
	}

	return errors.Join(copyErr, target.Close())
}

func checksum(path string) (int64, uint32, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, 0, ioError("read", path, err)
	}
	defer func() { _ = file.Close() }()
	hasher := crc32.NewIEEE()
	size, err := io.CopyBuffer(hasher, file, make([]byte, IOBlockBytes))
	if err != nil {
		return 0, 0, ioError("read", path, err)
	}

	return size, hasher.Sum32(), nil
}
