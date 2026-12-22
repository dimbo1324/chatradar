// On-disk layout of the archive root: chat folders, part names, the service files.

package archive

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// MaxPartNumber is the highest part of one month; a month that needs more is an error.
const MaxPartNumber = 999

// Names of the files and folders of the archive.
const (
	StateFile           = "state.json"
	ServicePrefix       = "_"
	MediaDir            = "media"
	PartExtension       = ".jsonl"
	LockFile            = "_homedeck.lock"
	TrimLogFile         = "_trim_log.jsonl"
	UnroutedDeletesFile = "_unrouted_deletes.jsonl"
	ExportsDir          = "_exports"
	PacksDir            = "_packs"
	JournalSuffix       = ".commit.json"
	StagedSuffix        = ".new"
)

// ChatFolderName is the folder of a chat; slug comes from Slugify.
func ChatFolderName(slug string, chatID int64) string { return fmt.Sprintf("%s_%d", slug, chatID) }

// PartKey is `2026-11_002`.
func PartKey(month string, part int) string { return fmt.Sprintf("%s_%03d", month, part) }

// PartFileName is the file of a part.
func PartFileName(month string, part int) string { return PartKey(month, part) + PartExtension }

// journalFileName is `.2026-11.commit.json`, the journal of a month being rewritten.
func journalFileName(month string) string { return "." + month + JournalSuffix }

// stagedFileName is `.2026-11_001.jsonl.new`, a prepared replacement of a part.
func stagedFileName(partName string) string { return "." + partName + StagedSuffix }

// LockPath is the lock file of a root.
func LockPath(root string) string { return filepath.Join(root, LockFile) }

// TrimLogPath is the trim log of a root.
func TrimLogPath(root string) string { return filepath.Join(root, TrimLogFile) }

// UnroutedDeletesPath is where deletions of an unknown chat go.
func UnroutedDeletesPath(root string) string { return filepath.Join(root, UnroutedDeletesFile) }

// PacksPath is the folder of knowledge packs.
func PacksPath(root string) string { return filepath.Join(root, PacksDir) }

func allDigits(text string) bool {
	return text != "" && strings.Trim(text, "0123456789") == ""
}

// IsMonthKey says the text is `YYYY-MM`.
func IsMonthKey(text string) bool {
	if len(text) != 7 || !allDigits(text[:4]) || text[4] != '-' || !allDigits(text[5:]) {
		return false
	}

	return text[5:] >= "01" && text[5:] <= "12"
}

// ParsePartKey splits `2026-11_002`. Month 01 to 12, part 001 to 999.
func ParsePartKey(key string) (month string, part int, ok bool) {
	month, number, found := strings.Cut(key, "_")
	if !found || !IsMonthKey(month) || len(number) != 3 || !allDigits(number) {
		return "", 0, false
	}
	part, err := strconv.Atoi(number)
	if err != nil || part == 0 {
		return "", 0, false
	}

	return month, part, true
}

// ParsePartName splits `2026-11_002.jsonl`.
func ParsePartName(name string) (month string, part int, ok bool) {
	key, found := strings.CutSuffix(name, PartExtension)
	if !found {
		return "", 0, false
	}

	return ParsePartKey(key)
}

func isDir(path string) bool {
	info, err := os.Stat(path)

	return err == nil && info.IsDir()
}

func isFile(path string) bool {
	info, err := os.Stat(path)

	return err == nil && info.Mode().IsRegular()
}

func exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

// readDirSorted are the paths of the entries to keep, in name order.
func readDirSorted(folder string, keep func(os.DirEntry) bool) ([]string, error) {
	if !isDir(folder) {
		return nil, nil
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, ioError("list", folder, err)
	}
	var found []string
	for _, entry := range entries {
		if keep(entry) {
			found = append(found, filepath.Join(folder, entry.Name()))
		}
	}

	return found, nil
}

// ListParts are the part files of a chat folder, oldest first. A link named like a part is not one.
func ListParts(folder string) ([]string, error) {
	return readDirSorted(folder, func(entry os.DirEntry) bool {
		_, _, ok := ParsePartName(entry.Name())

		return ok && entry.Type().IsRegular()
	})
}

// ListChatFolders are the chat folders of the root in name order. Names beginning with `_` are
// service files, and a link to a folder is not followed (I7).
func ListChatFolders(root string) ([]string, error) {
	return readDirSorted(root, func(entry os.DirEntry) bool {
		return entry.IsDir() && !strings.HasPrefix(entry.Name(), ServicePrefix)
	})
}

// FindChatFolder is the folder whose state.json names chatID; else the first folder ending in
// `_<chatID>` whose state is missing, broken or unreadable right now.
func FindChatFolder(root string, chatID int64) (folder string, found bool, err error) {
	suffix := "_" + strconv.FormatInt(chatID, 10)
	folders, err := ListChatFolders(root)
	if err != nil {
		return "", false, err
	}
	fallback := ""
	for _, candidate := range folders {
		state, err := LoadState(candidate)
		var unreadable *StateUnreadableError
		if err != nil && !errors.As(err, &unreadable) {
			return "", false, err
		}
		switch {
		case state == nil:
			if fallback == "" && strings.HasSuffix(filepath.Base(candidate), suffix) {
				fallback = candidate
			}
		case state.ChatID == chatID:
			return candidate, true, nil
		}
	}

	return fallback, fallback != "", nil
}
