// Package archive reads the JSONL archive the collector writes. The format is docs/telegram-archive-format.md.
package archive

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Kinds of records.
const (
	KindMessage    = "message"
	KindEdit       = "edit"
	KindDelete     = "delete"
	KindMediaSaved = "media_saved"
)

// Record is one line. Which fields are set depends on Kind.
type Record struct {
	V      int    `json:"v"`
	Kind   string `json:"kind"`
	ChatID int64  `json:"chat_id"`
	MsgID  int64  `json:"msg_id"`

	Date      time.Time  `json:"date"`
	EditDate  *time.Time `json:"edit_date"`
	FetchedAt time.Time  `json:"fetched_at"`

	SenderID  *int64  `json:"sender_id"`
	Text      string  `json:"text"`
	ReplyTo   *int64  `json:"reply_to_msg_id"`
	TopicID   *int64  `json:"topic_id"`
	GroupedID *int64  `json:"grouped_id"`
	Forwarded bool    `json:"forwarded"`
	Service   *string `json:"service"`
	Link      *string `json:"link"`
	Media     *Media  `json:"media"`

	Views     *int       `json:"views"`
	Forwards  *int       `json:"forwards"`
	Reactions *Reactions `json:"reactions"`
	URLs      []string   `json:"urls"`

	// Of a deletion.
	MsgIDs []int64 `json:"msg_ids"`
	// Of a saved medium: relative to the folder of the chat.
	File string `json:"file"`
}

// Media describes the attachment of a message.
type Media struct {
	Type     string   `json:"type"`
	Mime     *string  `json:"mime"`
	Size     *int64   `json:"size"`
	Duration *float64 `json:"duration"`
	FileName *string  `json:"file_name"`
	File     *string  `json:"file"`
}

// Reactions counts the reactions to a message.
type Reactions struct {
	Total int `json:"total"`
}

// ErrUnknown marks a line of a newer version or of an unknown kind. Such a line is kept in the archive and skipped.
var ErrUnknown = errors.New("unknown record")

// Parse reads one line.
func Parse(line []byte) (Record, error) {
	var r Record
	if err := json.Unmarshal(line, &r); err != nil {
		// The error of the decoder may quote the text of a message.
		return Record{}, errors.New("unreadable record")
	}
	if r.V != 1 {
		return Record{}, ErrUnknown
	}
	switch r.Kind {
	case KindMessage, KindEdit, KindMediaSaved:
		if r.MsgID <= 0 {
			return Record{}, errors.New("record without a message id")
		}
	case KindDelete:
	default:
		return Record{}, ErrUnknown
	}
	return r, nil
}

// State is state.json of a chat, as far as a reader needs it.
type State struct {
	V        int              `json:"v"`
	ChatID   int64            `json:"chat_id"`
	Title    string           `json:"title"`
	Username *string          `json:"username"`
	Phase    string           `json:"phase"`
	LastID   int64            `json:"last_id"`
	Chunks   map[string]Chunk `json:"chunks"`
}

// Chunk is what the state says about one part.
type Chunk struct {
	Records int64 `json:"records"`
	FirstID int64 `json:"first_id"`
	LastID  int64 `json:"last_id"`
	Bytes   int64 `json:"bytes"`
}

// Chat is one chat of the archive.
type Chat struct {
	Dir   string // relative to the archive
	State State
}

// Parts returns the keys of the parts in the order of their months.
func (c Chat) Parts() []string {
	return slices.Sorted(maps.Keys(c.State.Chunks))
}

// PartPath returns the path of a part.
func (c Chat) PartPath(root, part string) string {
	return filepath.Join(root, c.Dir, part+".jsonl")
}

// MediaPath turns the file of a record into a path relative to the archive. It refuses a path that leaves the chat.
func (c Chat) MediaPath(file string) (string, bool) {
	local := filepath.FromSlash(file)
	if file == "" || !filepath.IsLocal(local) {
		return "", false
	}
	return filepath.ToSlash(filepath.Join(c.Dir, local)), true
}

var partKey = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])_(\d{3})$`)

// Chats lists the chats of the archive in the order of their folders. A chat whose state cannot be read is
// reported to bad and left out.
func Chats(root string, bad func(dir string, err error)) ([]Chat, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // The collector has not written anything yet.
	}
	if err != nil {
		return nil, fmt.Errorf("read the archive: %w", err)
	}
	var chats []Chat
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
			continue
		}
		state, err := readState(filepath.Join(root, name, "state.json"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			bad(name, err)
			continue
		}
		chats = append(chats, Chat{Dir: name, State: state})
	}
	return chats, nil
}

func readState(path string) (State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return State{}, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, errors.New("state.json is damaged")
	}
	if s.V != 1 || s.ChatID == 0 {
		return State{}, errors.New("state.json is of an unknown version")
	}
	// A key such as ../x must never become a path.
	maps.DeleteFunc(s.Chunks, func(key string, _ Chunk) bool {
		m := partKey.FindStringSubmatch(key)
		return m == nil || m[2] == "000"
	})
	return s, nil
}
