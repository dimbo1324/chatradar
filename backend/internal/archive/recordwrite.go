// Records to JSONL bytes: the key order, the escapes and the line end of ChatImport.

package archive

import (
	"strconv"
	"unicode/utf8"
)

const hexDigits = "0123456789abcdef"

// appendString writes a JSON string as serde_json does, with U+2028, U+2029 and U+0085 escaped:
// they are line breaks to `str.splitlines` and to JavaScript, and a line must stay one line.
func appendString(buffer []byte, text string) []byte {
	buffer = append(buffer, '"')
	for _, r := range text {
		switch r {
		case '"', '\\':
			buffer = append(buffer, '\\', byte(r))
		case '\b':
			buffer = append(buffer, '\\', 'b')
		case '\f':
			buffer = append(buffer, '\\', 'f')
		case '\n':
			buffer = append(buffer, '\\', 'n')
		case '\r':
			buffer = append(buffer, '\\', 'r')
		case '\t':
			buffer = append(buffer, '\\', 't')
		case '\u2028':
			buffer = append(buffer, `\u2028`...)
		case '\u2029':
			buffer = append(buffer, `\u2029`...)
		case '\u0085':
			buffer = append(buffer, `\u0085`...)
		default:
			if r < 0x20 {
				buffer = append(buffer, '\\', 'u', '0', '0', hexDigits[r>>4], hexDigits[r&0xf])
			} else {
				buffer = utf8.AppendRune(buffer, r)
			}
		}
	}

	return append(buffer, '"')
}

// appendKey opens the next member of a compact object that already has its `{`.
func appendKey(buffer []byte, key string) []byte {
	if buffer[len(buffer)-1] != '{' {
		buffer = append(buffer, ',')
	}

	return append(appendString(buffer, key), ':')
}

func addString(buffer []byte, key, value string) []byte {
	return appendString(appendKey(buffer, key), value)
}

func addInt(buffer []byte, key string, value int64) []byte {
	return strconv.AppendInt(appendKey(buffer, key), value, 10)
}

func addOptionalString(buffer []byte, key string, value *string) []byte {
	if value == nil {
		return append(appendKey(buffer, key), "null"...)
	}

	return addString(buffer, key, *value)
}

func addOptionalInt(buffer []byte, key string, value *int64) []byte {
	if value == nil {
		return append(appendKey(buffer, key), "null"...)
	}

	return addInt(buffer, key, *value)
}

func addMedia(buffer []byte, media *MediaInfo) []byte {
	buffer = appendKey(buffer, "media")
	if media == nil {
		return append(buffer, "null"...)
	}
	buffer = append(buffer, '{')
	buffer = addString(buffer, "type", media.Kind)
	buffer = addOptionalString(buffer, "mime", media.Mime)
	buffer = addOptionalInt(buffer, "size", media.Size)
	buffer = addOptionalInt(buffer, "duration", media.Duration)
	buffer = addOptionalInt(buffer, "width", media.Width)
	buffer = addOptionalInt(buffer, "height", media.Height)
	buffer = addOptionalString(buffer, "file_name", media.FileName)
	buffer = addOptionalString(buffer, "file", media.File)

	return append(buffer, '}')
}

func openLine(buffer []byte, kind string) []byte {
	buffer = append(buffer, '{')
	buffer = addInt(buffer, "v", SchemaVersion)

	return addString(buffer, "kind", kind)
}

func (r MessageRecord) appendJSON(buffer []byte) []byte {
	buffer = openLine(buffer, "message")
	buffer = addString(buffer, "source", "telegram")
	buffer = addInt(buffer, "chat_id", r.ChatID)
	buffer = addInt(buffer, "msg_id", r.MsgID)
	buffer = addString(buffer, "date", r.Date.String())
	if r.EditDate == nil {
		buffer = addOptionalString(buffer, "edit_date", nil)
	} else {
		buffer = addString(buffer, "edit_date", r.EditDate.String())
	}
	buffer = addString(buffer, "fetched_at", r.FetchedAt.String())
	buffer = addOptionalInt(buffer, "sender_id", r.SenderID)
	buffer = addOptionalString(buffer, "sender_name", r.SenderName)
	buffer = addOptionalString(buffer, "sender_username", r.SenderUsername)
	buffer = addString(buffer, "text", r.Text)
	buffer = addOptionalInt(buffer, "reply_to_msg_id", r.ReplyToMsgID)
	buffer = addOptionalInt(buffer, "topic_id", r.TopicID)
	buffer = addOptionalInt(buffer, "grouped_id", r.GroupedID)
	buffer = strconv.AppendBool(appendKey(buffer, "forwarded"), r.Forwarded)
	buffer = addOptionalString(buffer, "service", r.Service)
	buffer = addOptionalString(buffer, "link", r.Link)

	return append(addMedia(buffer, r.Media), '}')
}

func (r EditRecord) appendJSON(buffer []byte) []byte {
	buffer = openLine(buffer, "edit")
	buffer = addInt(buffer, "chat_id", r.ChatID)
	buffer = addInt(buffer, "msg_id", r.MsgID)
	buffer = addString(buffer, "edit_date", r.EditDate.String())
	buffer = addString(buffer, "text", r.Text)
	buffer = addMedia(buffer, r.Media)
	buffer = addString(buffer, "detected_by", r.DetectedBy)

	return append(addString(buffer, "fetched_at", r.FetchedAt.String()), '}')
}

func (r DeleteRecord) appendJSON(buffer []byte) []byte {
	buffer = openLine(buffer, "delete")
	buffer = addInt(buffer, "chat_id", r.ChatID)
	buffer = append(appendKey(buffer, "msg_ids"), '[')
	for i, id := range r.MsgIDs {
		if i > 0 {
			buffer = append(buffer, ',')
		}
		buffer = strconv.AppendInt(buffer, id, 10)
	}
	buffer = append(buffer, ']')
	buffer = addString(buffer, "detected_by", r.DetectedBy)

	return append(addString(buffer, "fetched_at", r.FetchedAt.String()), '}')
}

func (r MediaSavedRecord) appendJSON(buffer []byte) []byte {
	buffer = openLine(buffer, "media_saved")
	buffer = addInt(buffer, "chat_id", r.ChatID)
	buffer = addInt(buffer, "msg_id", r.MsgID)
	buffer = addString(buffer, "file", r.File)

	return append(addString(buffer, "fetched_at", r.FetchedAt.String()), '}')
}

// LineBytes is the record as it is written to a part, with its newline.
func LineBytes(record Record) []byte { return append(record.appendJSON(nil), '\n') }
