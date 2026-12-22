// Recovery on start: the JSONL files are the truth, state.json is a cache. A part whose size still
// matches its entry is trusted without being opened, so a normal start costs one stat per part.

package archive

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

// FloorReasonManualDelete marks a floor raised because parts were deleted by hand.
const FloorReasonManualDelete = "manual_delete"

// Fallback names a chat for a folder whose records and state cannot.
type Fallback struct {
	ChatID *int64
	Title  *string
}

// RecoverChat realigns state.json with the parts and saves it. A StateUnreadableError is returned
// before anything on disk is touched.
func RecoverChat(folder string, now UTCSeconds, fallback Fallback) (ChatState, error) {
	return recoverChat(RealFS{}, folder, now, fallback)
}

func recoverChat(disk FS, folder string, now UTCSeconds, fallback Fallback) (ChatState, error) {
	saved, err := LoadState(folder)
	if err != nil {
		return ChatState{}, err
	}
	if err := removeStaleTemporaries(disk, folder); err != nil {
		return ChatState{}, err
	}
	replayed, err := replayCommits(disk, folder)
	if err != nil {
		return ChatState{}, err
	}
	parts, err := ListParts(folder)
	if err != nil {
		return ChatState{}, err
	}
	scanned, err := scanParts(disk, parts, trustedChunks(saved, replayed))
	if err != nil {
		return ChatState{}, err
	}
	state, err := realign(folder, parts, saved, scanned, now, fallback)
	if err != nil {
		return ChatState{}, err
	}

	return state, saveState(disk, folder, state)
}

// trustedChunks are the saved figures of the months no journal has just rewritten.
func trustedChunks(saved *ChatState, replayed map[string]bool) map[string]ChunkInfo {
	trusted := map[string]ChunkInfo{}
	if saved == nil {
		return trusted
	}
	for key, info := range saved.Chunks {
		month, _, _ := strings.Cut(key, "_")
		if !replayed[month] {
			trusted[key] = info
		}
	}

	return trusted
}

func realign(
	folder string, parts []string, saved *ChatState, scanned map[string]ChunkInfo,
	now UTCSeconds, fallback Fallback,
) (ChatState, error) {
	var minFileID, maxFileID int64
	for _, info := range scanned {
		if info.FirstID != 0 && (minFileID == 0 || info.FirstID < minFileID) {
			minFileID = info.FirstID
		}
		maxFileID = max(maxFileID, info.LastID)
	}
	var state ChatState
	reason := FloorReasonManualDelete
	if saved == nil {
		rebuilt, err := rebuiltState(folder, parts, minFileID, now, fallback)
		if err != nil {
			return ChatState{}, err
		}
		state = rebuilt
	} else {
		state = *saved
		for key := range saved.Chunks {
			if _, ok := scanned[key]; !ok {
				state.FloorID = max(saved.FloorID, minFileID)
				state.FloorReason = &reason
			}
		}
	}
	lastID := max(state.LastID, maxFileID)
	if len(state.Chunks) > 0 && len(scanned) == 0 {
		state.FloorID = max(state.FloorID, lastID)
		state.FloorReason = &reason
	}
	if state.NewestDate == nil || maxFileID > state.LastID {
		state.NewestDate = later(state.NewestDate, NewestMessageDate(parts))
	}
	state.LastID = lastID
	state.Chunks = scanned
	state.UpdatedAt = now

	return state, nil
}

func rebuiltState(folder string, parts []string, minFileID int64, now UTCSeconds, fallback Fallback) (ChatState, error) {
	first, err := FirstMessage(parts, false)
	if err != nil {
		return ChatState{}, err
	}
	var chatID int64
	switch {
	case first != nil:
		chatID = first.ChatID
	case fallback.ChatID != nil:
		chatID = *fallback.ChatID
	default:
		return ChatState{}, &NoChatIDError{folder}
	}
	title := filepath.Base(folder)
	if fallback.Title != nil {
		title = *fallback.Title
	}
	state := NewChatState(chatID, title, nil, now)
	state.Phase = string(PhaseRecover)
	state.FloorID = minFileID

	return state, nil
}

// scanParts repairs the end of every part and accounts for it.
func scanParts(disk FS, parts []string, known map[string]ChunkInfo) (map[string]ChunkInfo, error) {
	scanned := map[string]ChunkInfo{}
	for _, path := range parts {
		repaired, err := repairTail(disk, path)
		if err != nil {
			return nil, err
		}
		key := strings.TrimSuffix(filepath.Base(path), PartExtension)
		info, err := os.Stat(path)
		if err != nil {
			return nil, ioError("inspect", path, err)
		}
		chunk, trusted := known[key]
		if !trusted || repaired || chunk.Bytes != uint64(info.Size()) {
			if chunk, err = ScanPart(path); err != nil {
				return nil, err
			}
		}
		scanned[key] = chunk
	}

	return scanned, nil
}

func isTemporary(name string) bool {
	return strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp")
}

func removeStaleTemporaries(disk FS, folder string) error {
	entries, err := os.ReadDir(folder)
	if err != nil {
		if !isDir(folder) {
			return nil
		}

		return ioError("list", folder, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && len(name) > len(".tmp") && isTemporary(name) {
			// A temporary file that is locked right now goes at the next start.
			_ = unlinkFile(disk, filepath.Join(folder, name), true)
		}
	}

	return nil
}

// readTail gives the start offset and bytes of a window that holds the whole last line.
func readTail(path string, size int64) (int64, []byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, nil, ioError("read", path, err)
	}
	defer func() { _ = file.Close() }()
	for window := int64(tailWindow); ; window *= 2 {
		start := max(size-window, 0)
		data, err := readWindow(file, start, size)
		if err != nil {
			return 0, nil, err
		}
		body := bytes.TrimSuffix(data, []byte("\n"))
		if start == 0 || bytes.IndexByte(body, '\n') >= 0 {
			return start, data, nil
		}
	}
}

// repairTail cuts a broken last line; a valid last line missing its newline gets one. A last line
// that is a JSON object is kept even if this version does not know its kind. Only the end of the
// part is read, and the part is never rewritten as a whole.
func repairTail(disk FS, path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return false, ioError("inspect", path, err)
	}
	if info.Size() == 0 {
		return false, nil
	}
	start, data, err := readTail(path, info.Size())
	if err != nil {
		return false, err
	}
	endsWithNewline := bytes.HasSuffix(data, []byte("\n"))
	body := bytes.TrimSuffix(data, []byte("\n"))
	cut := bytes.LastIndexByte(body, '\n') + 1
	last := strip(body[cut:])
	_, isObject := parseObject(last)
	keep := len(last) == 0 || isObject
	switch {
	case keep && endsWithNewline:
		return false, nil
	case keep:
		err = disk.Append(path, []byte("\n"))
	default:
		err = disk.Truncate(path, start+int64(cut))
	}
	if err != nil {
		return false, ioError("repair", path, err)
	}

	return true, nil
}
