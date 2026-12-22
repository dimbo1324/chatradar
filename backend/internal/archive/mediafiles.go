// Names of saved media: `media/<YYYY-MM>/<msg_id>[_<n>]<ext>`. The name starts with the message
// id, because a trim deletes the media of the messages it removes. A file keeps its extension
// only when that is harmless for its media type; anything else gets `.bin` appended.

package archive

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// NeutralSuffix makes a file harmless to double click.
const NeutralSuffix = ".bin"

var (
	pictureSuffixes = []string{".jpg", ".jpeg", ".png", ".webp"}
	soundSuffixes   = []string{".ogg", ".oga", ".opus", ".mp3", ".m4a", ".flac", ".wav"}
	movieSuffixes   = []string{".mp4", ".mov", ".webm", ".mkv"}
	stickerSuffixes = []string{".webp", ".webm", ".tgs"}
	paperSuffixes   = []string{".pdf", ".txt", ".csv", ".zip", ".docx", ".xlsx", ".pptx", ".odt", ".ods"}
)

func safeSuffixes(mediaType string) []string {
	switch mediaType {
	case "photo":
		return pictureSuffixes
	case "sticker":
		return stickerSuffixes
	case "voice", "audio":
		return soundSuffixes
	case "video_note", "video":
		return movieSuffixes
	case "document":
		return slices.Concat(pictureSuffixes, soundSuffixes, movieSuffixes, paperSuffixes)
	default:
		return nil
	}
}

// SafeSuffix is suffix (with its dot) when it is harmless for mediaType, else with `.bin`.
func SafeSuffix(suffix, mediaType string) string {
	lowered := strings.ToLower(suffix)
	if suffix == "" || lowered == NeutralSuffix || slices.Contains(safeSuffixes(mediaType), lowered) {
		return suffix
	}

	return suffix + NeutralSuffix
}

// MediaMonthDir is the media folder of one month.
func MediaMonthDir(folder, month string) string { return filepath.Join(folder, MediaDir, month) }

// MediaFileName names the n-th medium of a message.
func MediaFileName(msgID int64, suffix string, number int) string {
	if number == 0 {
		return fmt.Sprintf("%d%s", msgID, suffix)
	}

	return fmt.Sprintf("%d_%d%s", msgID, number, suffix)
}

// MediaMsgID is the message id a media file name starts with; ok is false for a foreign file.
func MediaMsgID(name string) (int64, bool) {
	digits, _, _ := strings.Cut(name, ".")
	digits, _, _ = strings.Cut(digits, "_")
	if !allDigits(digits) {
		return 0, false
	}
	id, err := strconv.ParseInt(digits, 10, 64)

	return id, err == nil
}

// UniqueMediaPath is the first free name for a medium of msgID in monthDir.
func UniqueMediaPath(monthDir string, msgID int64, suffix, mediaType string) string {
	suffix = SafeSuffix(suffix, mediaType)
	for number := 0; ; number++ {
		candidate := filepath.Join(monthDir, MediaFileName(msgID, suffix, number))
		if _, err := os.Lstat(candidate); err != nil {
			return candidate
		}
	}
}

// MarkDownloaded attaches the Internet zone on Windows, so Explorer warns before opening the
// file. An error is a warning for the caller: FAT and network volumes have no such streams.
func MarkDownloaded(path string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	if err := os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), fileMode); err != nil {
		return ioError("mark as downloaded", path, err)
	}

	return nil
}

func isRealDir(path string) bool {
	info, err := os.Lstat(path)

	return err == nil && info.IsDir()
}

// ListMedia are the files of one media month, links left out. A folder that is itself a link is
// not entered (I7).
func ListMedia(folder, month string) ([]string, error) {
	monthDir := MediaMonthDir(folder, month)
	if !isRealDir(filepath.Join(folder, MediaDir)) || !isRealDir(monthDir) {
		return nil, nil
	}

	return readDirSorted(monthDir, func(entry os.DirEntry) bool { return entry.Type().IsRegular() })
}

// DeleteMedia deletes the media of msgIDs in one month, then the month's folder when it is empty.
// It returns the files that could not be deleted: a busy picture must not stop a trim.
func DeleteMedia(folder, month string, msgIDs map[int64]bool) ([]string, error) {
	if len(msgIDs) == 0 {
		return nil, nil
	}
	files, err := ListMedia(folder, month)
	if err != nil {
		return nil, err
	}
	var kept []string
	for _, path := range files {
		id, ok := MediaMsgID(filepath.Base(path))
		if ok && msgIDs[id] && (RealFS{}).RemoveFile(path) != nil {
			kept = append(kept, path)
		}
	}
	// Fails while anything is left inside, which is exactly when the folder has to stay.
	_ = os.Remove(MediaMonthDir(folder, month))

	return kept, nil
}
