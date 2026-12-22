// The records of an archive part, one JSON line each.

package archive

import "slices"

// SchemaVersion is the `v` of every line written.
const SchemaVersion = 1

// How an edit or a deletion came to be known.
const (
	DetectedEvent   = "event"
	DetectedRecheck = "recheck"
)

// Record is one line of a part: MessageRecord, EditRecord, DeleteRecord or MediaSavedRecord.
//
//sumtype:decl
type Record interface {
	// Chat is the chat's id.
	Chat() int64
	// EventDate is the moment that decides which month's file a record belongs to.
	EventDate() UTCSeconds
	// SortID orders a record inside a part; a deletion sorts by its highest id.
	SortID() int64
	appendJSON(buffer []byte) []byte
}

// MessageRecord is a message. Service and MediaInfo.Kind stay strings: a newer writer may add a
// value, and an archive must not become unreadable because of it.
type MessageRecord struct {
	ChatID         int64
	MsgID          int64
	Date           UTCSeconds
	FetchedAt      UTCSeconds
	Text           string
	EditDate       *UTCSeconds
	SenderID       *int64
	SenderName     *string
	SenderUsername *string
	ReplyToMsgID   *int64
	TopicID        *int64
	GroupedID      *int64
	Forwarded      bool
	Service        *string
	Link           *string
	Media          *MediaInfo
}

// EditRecord is a later text of a message.
type EditRecord struct {
	ChatID     int64
	MsgID      int64
	EditDate   UTCSeconds
	FetchedAt  UTCSeconds
	Text       string
	Media      *MediaInfo
	DetectedBy string
}

// DeleteRecord names messages that were deleted.
type DeleteRecord struct {
	ChatID     int64
	MsgIDs     []int64
	FetchedAt  UTCSeconds
	DetectedBy string
}

// MediaSavedRecord names the saved file of a message.
type MediaSavedRecord struct {
	ChatID int64
	MsgID  int64
	// File is relative to the chat folder, with forward slashes.
	File      string
	FetchedAt UTCSeconds
}

// MediaInfo describes the medium of a message.
type MediaInfo struct {
	// Kind is `type` on disk: photo, sticker, voice, video_note, video, audio, document.
	Kind     string
	Mime     *string
	Size     *int64
	Duration *int64
	Width    *int64
	Height   *int64
	FileName *string
	File     *string
}

// Chat implements Record.
func (r MessageRecord) Chat() int64 { return r.ChatID }

// Chat implements Record.
func (r EditRecord) Chat() int64 { return r.ChatID }

// Chat implements Record.
func (r DeleteRecord) Chat() int64 { return r.ChatID }

// Chat implements Record.
func (r MediaSavedRecord) Chat() int64 { return r.ChatID }

// EventDate implements Record.
func (r MessageRecord) EventDate() UTCSeconds { return r.Date }

// EventDate implements Record.
func (r EditRecord) EventDate() UTCSeconds { return r.EditDate }

// EventDate implements Record.
func (r DeleteRecord) EventDate() UTCSeconds { return r.FetchedAt }

// EventDate implements Record.
func (r MediaSavedRecord) EventDate() UTCSeconds { return r.FetchedAt }

// SortID implements Record.
func (r MessageRecord) SortID() int64 { return r.MsgID }

// SortID implements Record.
func (r EditRecord) SortID() int64 { return r.MsgID }

// SortID implements Record.
func (r DeleteRecord) SortID() int64 {
	if len(r.MsgIDs) == 0 {
		return 0
	}

	return slices.Max(r.MsgIDs)
}

// SortID implements Record.
func (r MediaSavedRecord) SortID() int64 { return r.MsgID }
