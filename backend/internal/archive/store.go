// One chat folder as an object: find it, read and save its state, write its parts. The caller
// holds the chat's lock for a whole call; the folder is resolved once per method.

package archive

import "path/filepath"

// ChatStore is the folder of one chat.
type ChatStore struct {
	root          string
	chatID        int64
	defaultName   string
	maxChunkBytes uint64
	clock         Clock
	disk          FS
	folder        string
}

// NewChatStore writes to the disk.
func NewChatStore(root string, chatID int64, defaultName string, maxChunkBytes uint64, clock Clock) *ChatStore {
	return NewChatStoreFS(root, chatID, defaultName, maxChunkBytes, clock, RealFS{})
}

// NewChatStoreFS writes through the given FS.
func NewChatStoreFS(root string, chatID int64, defaultName string, maxChunkBytes uint64, clock Clock, disk FS) *ChatStore {
	return &ChatStore{
		root: root, chatID: chatID, defaultName: defaultName,
		maxChunkBytes: maxChunkBytes, clock: clock, disk: disk,
	}
}

// Folder is the folder found by the last ResolveFolder, else the default one; no disk access.
func (s *ChatStore) Folder() string {
	if s.folder != "" {
		return s.folder
	}

	return filepath.Join(s.root, s.defaultName)
}

// ResolveFolder is the cached folder while it exists, else the folder whose state names this chat,
// else the default one, which the first write creates.
func (s *ChatStore) ResolveFolder() (string, error) {
	if s.folder != "" && isDir(s.folder) {
		return s.folder, nil
	}
	folder, found, err := FindChatFolder(s.root, s.chatID)
	if err != nil {
		return "", err
	}
	if !found {
		folder = filepath.Join(s.root, s.defaultName)
	}
	s.folder = folder

	return folder, nil
}

// Writer is a writer for the resolved folder.
func (s *ChatStore) Writer() (*ChunkWriter, error) {
	folder, err := s.ResolveFolder()
	if err != nil {
		return nil, err
	}

	return NewChunkWriterFS(folder, s.maxChunkBytes, s.clock, s.disk), nil
}

// Load reads the state; nil when there is none.
func (s *ChatStore) Load() (*ChatState, error) {
	folder, err := s.ResolveFolder()
	if err != nil {
		return nil, err
	}

	return LoadState(folder)
}

// Require reads a state that has to be there.
func (s *ChatStore) Require() (ChatState, error) {
	state, err := s.Load()
	if err != nil {
		return ChatState{}, err
	}
	if state == nil {
		return ChatState{}, &StateGoneError{s.chatID}
	}

	return *state, nil
}

// OpenOrCreate gives the saved state; or, for a folder that holds parts but no usable state, the
// recovered one; or a fresh one for a chat never seen.
func (s *ChatStore) OpenOrCreate(title string, username *string) (ChatState, error) {
	folder, err := s.ResolveFolder()
	if err != nil {
		return ChatState{}, err
	}
	state, err := LoadState(folder)
	if err != nil {
		return ChatState{}, err
	}
	if state != nil {
		return *state, nil
	}
	parts, err := ListParts(folder)
	if err != nil {
		return ChatState{}, err
	}
	if len(parts) > 0 {
		return s.Recover(&title)
	}

	return s.Save(NewChatState(s.chatID, title, username, s.clock.Now()))
}

// Save stamps and saves the state.
func (s *ChatStore) Save(state ChatState) (ChatState, error) {
	writer, err := s.Writer()
	if err != nil {
		return state, err
	}

	return writer.UpdateState(state)
}

// Append is ChunkWriter.Append on the resolved folder.
func (s *ChatStore) Append(state ChatState, records []Record) (ChatState, error) {
	writer, err := s.Writer()
	if err != nil {
		return state, err
	}

	return writer.Append(state, records)
}

// WriteMonth is ChunkWriter.WriteMonth on the resolved folder.
func (s *ChatStore) WriteMonth(state ChatState, month string, messages []MessageRecord) (ChatState, error) {
	writer, err := s.Writer()
	if err != nil {
		return state, err
	}

	return writer.WriteMonth(state, month, messages)
}

// MergeMonth is ChunkWriter.MergeMonth on the resolved folder.
func (s *ChatStore) MergeMonth(state ChatState, month string, messages []MessageRecord) (ChatState, error) {
	writer, err := s.Writer()
	if err != nil {
		return state, err
	}

	return writer.MergeMonth(state, month, messages)
}

// Recover recovers the folder.
func (s *ChatStore) Recover(title *string) (ChatState, error) {
	folder, err := s.ResolveFolder()
	if err != nil {
		return ChatState{}, err
	}

	return recoverChat(s.disk, folder, s.clock.Now(), Fallback{ChatID: &s.chatID, Title: title})
}

// OldestMessageDate is the date of the first message of the oldest listed part; unreadable parts
// are skipped.
func (s *ChatStore) OldestMessageDate(state ChatState) (*UTCSeconds, error) {
	folder, err := s.ResolveFolder()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, key := range chunkKeys(state.Chunks) {
		paths = append(paths, filepath.Join(folder, key+PartExtension))
	}
	first, err := FirstMessage(paths, true)
	if err != nil || first == nil {
		return nil, err
	}

	return &first.Date, nil
}
