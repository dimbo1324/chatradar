// JSONL bytes to records, as tolerant as ChatImport's `from_dict`: missing optional fields are
// absent, optional fields of the wrong type are absent, and a line that is not a record is
// refused rather than an error.

package archive

// DecodeLine reads one line of a part; ok is false for anything that is not a record.
func DecodeLine(raw []byte) (Record, bool) {
	object, ok := parseObject(raw)
	if !ok {
		return nil, false
	}

	return recordFrom(object)
}

func recordFrom(data map[string]any) (Record, bool) {
	kind, _ := data["kind"].(string)
	switch kind {
	case "message":
		return messageFrom(data)
	case "edit":
		return editFrom(data)
	case "delete":
		return deleteFrom(data)
	case "media_saved":
		return mediaSavedFrom(data)
	default:
		return nil, false
	}
}

// requiredIDs reads the members every record about one message has.
func requiredIDs(data map[string]any) (chatID, msgID int64, fetchedAt UTCSeconds, ok bool) {
	chatID, chatOK := lenientInt(data["chat_id"])
	msgID, msgOK := lenientInt(data["msg_id"])
	fetchedAt, dateOK := lenientDate(data["fetched_at"])

	return chatID, msgID, fetchedAt, chatOK && msgOK && dateOK
}

// optionalMedia is absent for a falsy value and refused when it is set but is no medium.
func optionalMedia(data map[string]any) (*MediaInfo, bool) {
	value := data["media"]
	if !truthy(value) {
		return nil, true
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	kind, ok := lenientString(object["type"])
	if !ok {
		return nil, false
	}

	return &MediaInfo{
		Kind:     kind,
		Mime:     optionalString(object, "mime"),
		Size:     optionalInt(object, "size"),
		Duration: optionalInt(object, "duration"),
		Width:    optionalInt(object, "width"),
		Height:   optionalInt(object, "height"),
		FileName: optionalString(object, "file_name"),
		File:     optionalString(object, "file"),
	}, true
}

func textOf(data map[string]any) string {
	text, _ := data["text"].(string)

	return text
}

func detectedBy(data map[string]any) string {
	if value, ok := data["detected_by"].(string); ok {
		return value
	}

	return DetectedEvent
}

func messageFrom(data map[string]any) (Record, bool) {
	chatID, msgID, fetchedAt, ok := requiredIDs(data)
	date, dateOK := lenientDate(data["date"])
	media, mediaOK := optionalMedia(data)
	var editDate *UTCSeconds
	if value := data["edit_date"]; truthy(value) {
		moment, parsed := lenientDate(value)
		if !parsed {
			return nil, false
		}
		editDate = &moment
	}
	if !ok || !dateOK || !mediaOK {
		return nil, false
	}

	return MessageRecord{
		ChatID: chatID, MsgID: msgID, Date: date, FetchedAt: fetchedAt,
		Text:           textOf(data),
		EditDate:       editDate,
		SenderID:       optionalInt(data, "sender_id"),
		SenderName:     optionalString(data, "sender_name"),
		SenderUsername: optionalString(data, "sender_username"),
		ReplyToMsgID:   optionalInt(data, "reply_to_msg_id"),
		TopicID:        optionalInt(data, "topic_id"),
		GroupedID:      optionalInt(data, "grouped_id"),
		Forwarded:      truthy(data["forwarded"]),
		Service:        optionalString(data, "service"),
		Link:           optionalString(data, "link"),
		Media:          media,
	}, true
}

func editFrom(data map[string]any) (Record, bool) {
	chatID, msgID, fetchedAt, ok := requiredIDs(data)
	editDate, dateOK := lenientDate(data["edit_date"])
	media, mediaOK := optionalMedia(data)
	if !ok || !dateOK || !mediaOK {
		return nil, false
	}

	return EditRecord{
		ChatID: chatID, MsgID: msgID, EditDate: editDate, FetchedAt: fetchedAt,
		Text: textOf(data), Media: media, DetectedBy: detectedBy(data),
	}, true
}

func deleteFrom(data map[string]any) (Record, bool) {
	items, ok := data["msg_ids"].([]any)
	if !ok {
		return nil, false
	}
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		id, valid := lenientInt(item)
		if !valid {
			return nil, false
		}
		ids = append(ids, id)
	}
	chatID, chatOK := lenientInt(data["chat_id"])
	fetchedAt, dateOK := lenientDate(data["fetched_at"])
	if !chatOK || !dateOK {
		return nil, false
	}

	return DeleteRecord{ChatID: chatID, MsgIDs: ids, FetchedAt: fetchedAt, DetectedBy: detectedBy(data)}, true
}

func mediaSavedFrom(data map[string]any) (Record, bool) {
	chatID, msgID, fetchedAt, ok := requiredIDs(data)
	file, fileOK := lenientString(data["file"])
	if !ok || !fileOK {
		return nil, false
	}

	return MediaSavedRecord{ChatID: chatID, MsgID: msgID, File: file, FetchedAt: fetchedAt}, true
}
