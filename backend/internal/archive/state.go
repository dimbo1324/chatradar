// state.json: a cache of one chat folder's parts, always written atomically.

package archive

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
)

// StateVersion is the `v` of a new state.
const StateVersion = 1

// Phase is where a chat worker is; the values are the on-disk words.
type Phase string

// The phases.
const (
	PhaseRecover      Phase = "recover"
	PhaseHeadBackfill Phase = "head_backfill"
	PhaseCatchUp      Phase = "catch_up"
	PhaseLive         Phase = "live"
	PhasePaused       Phase = "paused"
	PhaseNoAccess     Phase = "no_access"
)

// ChunkInfo is what state.json keeps about one part. Records counts every record; the ids are
// those of messages only.
type ChunkInfo struct {
	Records uint64
	FirstID int64
	LastID  int64
	Bytes   uint64
}

// BackfillState is how far the history has been walked.
type BackfillState struct {
	Done         bool
	HeadID       int64
	OldestDoneID int64
	StartedAt    *UTCSeconds
}

// ChatState is the content of state.json.
type ChatState struct {
	V        int64
	ChatID   int64
	Title    string
	Username *string
	// Phase is kept as text: ChatImport stores whatever it read, and so does this package.
	Phase  string
	LastID int64
	// FloorID: nothing at or below it is fetched by the collector on its own.
	FloorID       int64
	FloorReason   *string
	LastRecheckAt *UTCSeconds
	NewestDate    *UTCSeconds
	Backfill      BackfillState
	// Chunks are keyed by part key, which sorts from the oldest part to the newest.
	Chunks    map[string]ChunkInfo
	UpdatedAt UTCSeconds
}

// NewChatState is the state of a chat never seen.
func NewChatState(chatID int64, title string, username *string, now UTCSeconds) ChatState {
	return ChatState{
		V: StateVersion, ChatID: chatID, Title: title, Username: username,
		Phase: string(PhaseHeadBackfill), Chunks: map[string]ChunkInfo{}, UpdatedAt: now,
	}
}

// chunkKeys are the part keys, oldest first.
func chunkKeys(chunks map[string]ChunkInfo) []string { return slices.Sorted(maps.Keys(chunks)) }

// TotalRecords counts the records of all parts.
func (s ChatState) TotalRecords() uint64 {
	var total uint64
	for _, info := range s.Chunks {
		total += info.Records
	}

	return total
}

// OldestStoredID is the id of the oldest message on disk, from the parts the state lists.
func (s ChatState) OldestStoredID() (int64, bool) {
	var oldest int64
	found := false
	for _, info := range s.Chunks {
		if info.FirstID != 0 && (!found || info.FirstID < oldest) {
			oldest, found = info.FirstID, true
		}
	}

	return oldest, found
}

// ReopenBelowFloor is "dig deeper": the tail backfill walks below the floor again. It restarts
// from the floor, or from where it stopped when that is higher, so history a trim removed is
// fetched again. A chat that never walked its tail starts below the oldest message it holds.
func (s *ChatState) ReopenBelowFloor(now UTCSeconds) {
	resume := max(s.Backfill.OldestDoneID, s.FloorID)
	if resume == 0 {
		resume, _ = s.OldestStoredID()
	}
	s.Backfill.OldestDoneID = resume
	s.FloorID = 0
	s.FloorReason = nil
	s.Backfill.Done = false
	s.UpdatedAt = now
}

// later is the later of two optional moments.
func later(first, second *UTCSeconds) *UTCSeconds {
	if first == nil || (second != nil && *second > *first) {
		return second
	}

	return first
}

// ChatFolder is a chat folder with the state it holds.
type ChatFolder struct {
	Folder string
	State  ChatState
}

// ChatFolders are the folders whose state could be read, and those whose state cannot be read
// right now: nothing may be rebuilt over those.
type ChatFolders struct {
	Chats      []ChatFolder
	Unreadable []string
}

// OnePerChat keeps one folder per chat id, the first in name order: two folders can claim one
// chat after a copy or a rename by hand.
func (f ChatFolders) OnePerChat() ChatFolders {
	seen := map[int64]bool{}
	kept := []ChatFolder{}
	for _, chat := range f.Chats {
		if !seen[chat.State.ChatID] {
			seen[chat.State.ChatID] = true
			kept = append(kept, chat)
		}
	}
	f.Chats = kept

	return f
}

// ScanChatFolders reads the state of every chat folder of the root. A folder without a
// state.json, or with a broken one, is not a chat yet and is left out.
func ScanChatFolders(root string) (ChatFolders, error) {
	var found ChatFolders
	folders, err := ListChatFolders(root)
	if err != nil {
		return found, err
	}
	for _, folder := range folders {
		state, err := LoadState(folder)
		var unreadable *StateUnreadableError
		switch {
		case errors.As(err, &unreadable):
			found.Unreadable = append(found.Unreadable, folder)
		case err != nil:
			return found, err
		case state != nil:
			found.Chats = append(found.Chats, ChatFolder{folder, *state})
		}
	}

	return found, nil
}

// LoweredFloors says which chats LowerFloor reopened, and the folders it could not read.
type LoweredFloors struct {
	Chats      []int64
	Unreadable []string
}

// LowerFloor reopens every chat of the archive, or one, with no collector running: the next run
// fetches the older history.
func LowerFloor(lock *ArchiveLock, chatID *int64, now UTCSeconds) (LoweredFloors, error) {
	scanned, err := ScanChatFolders(lock.Root())
	if err != nil {
		return LoweredFloors{}, err
	}
	lowered := LoweredFloors{Unreadable: scanned.Unreadable}
	for _, chat := range scanned.Chats {
		if chatID != nil && *chatID != chat.State.ChatID {
			continue
		}
		chat.State.ReopenBelowFloor(now)
		if err := SaveState(chat.Folder, chat.State); err != nil {
			return lowered, err
		}
		lowered.Chats = append(lowered.Chats, chat.State.ChatID)
	}

	return lowered, nil
}

// LoadState gives nil when state.json is missing or broken (rebuild it from the parts), and a
// StateUnreadableError when it exists but cannot be read at the moment.
func LoadState(folder string) (*ChatState, error) {
	path := filepath.Join(folder, StateFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || isDir(path) {
			return nil, nil
		}

		return nil, &StateUnreadableError{folder, err}
	}
	state, ok := ParseState(raw)
	if !ok {
		return nil, nil
	}

	return &state, nil
}

// ParseState reads the way ChatImport's `ChatState.from_dict` does; anything it would raise on is
// refused.
func ParseState(raw []byte) (ChatState, bool) {
	object, ok := parseObject(bytes.TrimPrefix(raw, []byte("\ufeff")))
	if !ok {
		return ChatState{}, false
	}

	return stateFrom(object)
}

// reader reads members and remembers the first one ChatImport would have raised on.
type reader struct {
	data   map[string]any
	broken bool
}

func (r *reader) number(key string, fallback int64) int64 {
	value, present := r.data[key]
	if !present {
		return fallback
	}
	number, ok := lenientInt(value)
	r.broken = r.broken || !ok

	return number
}

func (r *reader) moment(key string) *UTCSeconds {
	value := r.data[key]
	if !truthy(value) {
		return nil
	}
	moment, ok := lenientDate(value)
	r.broken = r.broken || !ok

	return &moment
}

func (r *reader) object(key string) map[string]any {
	value := r.data[key]
	if !truthy(value) {
		return nil
	}
	object, ok := value.(map[string]any)
	r.broken = r.broken || !ok

	return object
}

func stateFrom(data map[string]any) (ChatState, bool) {
	read := reader{data: data}
	chatID, chatOK := lenientInt(data["chat_id"])
	phase, phaseOK := lenientString(data["phase"])
	updatedAt, updatedOK := lenientDate(data["updated_at"])
	title, titleOK := "", true
	if truthy(data["title"]) {
		title, titleOK = lenientString(data["title"])
	}
	state := ChatState{
		V: read.number("v", StateVersion), ChatID: chatID, Title: title,
		Username: optionalString(data, "username"), Phase: phase,
		LastID: read.number("last_id", 0), FloorID: read.number("floor_id", 0),
		FloorReason:   optionalString(data, "floor_reason"),
		LastRecheckAt: read.moment("last_recheck_at"), NewestDate: read.moment("newest_date"),
		UpdatedAt: updatedAt,
	}
	backfill, backfillOK := backfillFrom(read.object("backfill"))
	chunks, chunksOK := chunksFrom(read.object("chunks"))
	state.Backfill, state.Chunks = backfill, chunks

	return state, chatOK && phaseOK && updatedOK && titleOK && backfillOK && chunksOK && !read.broken
}

func backfillFrom(data map[string]any) (BackfillState, bool) {
	if data == nil {
		return BackfillState{}, true
	}
	read := reader{data: data}
	backfill := BackfillState{
		Done: truthy(data["done"]), HeadID: read.number("head_id", 0),
		OldestDoneID: read.number("oldest_done_id", 0), StartedAt: read.moment("started_at"),
	}

	return backfill, !read.broken
}

func chunkFrom(value any) (ChunkInfo, bool) {
	data, ok := value.(map[string]any)
	if !ok {
		return ChunkInfo{}, false
	}
	records, recordsOK := lenientInt(data["records"])
	first, firstOK := lenientInt(data["first_id"])
	last, lastOK := lenientInt(data["last_id"])
	size, sizeOK := lenientInt(data["bytes"])
	if !recordsOK || !firstOK || !lastOK || !sizeOK || records < 0 || size < 0 {
		return ChunkInfo{}, false
	}

	return ChunkInfo{uint64(records), first, last, uint64(size)}, true
}

// chunksFrom drops keys that are not part names (`../x`): a trim could otherwise reach a file
// outside the chat folder. A malformed value anywhere still makes the whole state broken.
func chunksFrom(data map[string]any) (map[string]ChunkInfo, bool) {
	chunks := map[string]ChunkInfo{}
	for key, value := range data {
		info, ok := chunkFrom(value)
		if !ok {
			return nil, false
		}
		if _, _, named := ParsePartKey(key); named {
			chunks[key] = info
		}
	}

	return chunks, true
}

// pretty writes an object with a two-space indent, as serde_json does.
type pretty struct {
	buffer []byte
	depth  int
	empty  bool
}

func (p *pretty) open() {
	p.buffer = append(p.buffer, '{')
	p.depth++
	p.empty = true
}

func (p *pretty) newline() {
	p.buffer = append(p.buffer, '\n')
	for range p.depth {
		p.buffer = append(p.buffer, "  "...)
	}
}

func (p *pretty) key(name string) {
	if !p.empty {
		p.buffer = append(p.buffer, ',')
	}
	p.empty = false
	p.newline()
	p.buffer = append(appendString(p.buffer, name), ':', ' ')
}

func (p *pretty) close() {
	p.depth--
	if !p.empty {
		p.newline()
	}
	p.buffer = append(p.buffer, '}')
	p.empty = false
}

func (p *pretty) raw(name, value string) {
	p.key(name)
	p.buffer = append(p.buffer, value...)
}

func (p *pretty) number(name string, value int64) { p.raw(name, strconv.FormatInt(value, 10)) }

func (p *pretty) count(name string, value uint64) { p.raw(name, strconv.FormatUint(value, 10)) }

func (p *pretty) text(name, value string) {
	p.key(name)
	p.buffer = appendString(p.buffer, value)
}

func (p *pretty) optionalText(name string, value *string) {
	if value == nil {
		p.raw(name, "null")

		return
	}
	p.text(name, *value)
}

func (p *pretty) moment(name string, value *UTCSeconds) {
	if value == nil {
		p.raw(name, "null")

		return
	}
	p.text(name, value.String())
}

// StateBytes are the bytes of state.json: two-space indent, keys in the documented order, chunks
// sorted, a newline at the end.
func StateBytes(state ChatState) []byte {
	var out pretty
	out.open()
	out.number("v", state.V)
	out.number("chat_id", state.ChatID)
	out.text("title", state.Title)
	out.optionalText("username", state.Username)
	out.text("phase", state.Phase)
	out.number("last_id", state.LastID)
	out.number("floor_id", state.FloorID)
	out.optionalText("floor_reason", state.FloorReason)
	out.moment("last_recheck_at", state.LastRecheckAt)
	out.moment("newest_date", state.NewestDate)
	out.key("backfill")
	out.open()
	out.raw("done", strconv.FormatBool(state.Backfill.Done))
	out.number("head_id", state.Backfill.HeadID)
	out.number("oldest_done_id", state.Backfill.OldestDoneID)
	out.moment("started_at", state.Backfill.StartedAt)
	out.close()
	out.key("chunks")
	out.open()
	for _, key := range chunkKeys(state.Chunks) {
		info := state.Chunks[key]
		out.key(key)
		out.open()
		out.count("records", info.Records)
		out.number("first_id", info.FirstID)
		out.number("last_id", info.LastID)
		out.count("bytes", info.Bytes)
		out.close()
	}
	out.close()
	out.text("updated_at", state.UpdatedAt.String())
	out.close()

	return append(out.buffer, '\n')
}

func saveState(disk FS, folder string, state ChatState) error {
	if err := createDir(folder); err != nil {
		return err
	}

	return atomicWrite(disk, filepath.Join(folder, StateFile), StateBytes(state))
}

// SaveState writes state.json of a folder.
func SaveState(folder string, state ChatState) error { return saveState(RealFS{}, folder, state) }
