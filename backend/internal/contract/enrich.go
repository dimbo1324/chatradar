package contract

import (
	"encoding/json"
	"fmt"
)

// EnrichDone is `enrich.done.<kind>`; the subject's last token is the variant's kind.
type EnrichDone interface {
	Subject() string
	json.Marshaler
}

// EnrichTranscript is already written to Postgres by the transcriber.
type EnrichTranscript struct {
	Media MediaRef `json:"media"`
	Model string   `json:"model"`
	Lang  *string  `json:"lang"`
	Chars int      `json:"chars"`
}

// EnrichOCR is already written by vision.
type EnrichOCR struct {
	Media MediaRef `json:"media"`
	Model string   `json:"model"`
	Chars int      `json:"chars"`
}

// EnrichVision is already written by vision.
type EnrichVision struct {
	Media MediaRef `json:"media"`
	Model string   `json:"model"`
	Chars int      `json:"chars"`
}

// EnrichDocument is already written by vision.
type EnrichDocument struct {
	Media MediaRef `json:"media"`
	Model string   `json:"model"`
	Pages uint32   `json:"pages"`
	Chars int      `json:"chars"`
}

// EnrichLink is not written anywhere yet: the indexer stores it (the linker has no database).
type EnrichLink struct {
	Link LinkResult `json:"link"`
	// Internal is set when the URL was a `t.me` link to a message of the archive.
	Internal *InternalLink `json:"internal"`
}

// EnrichEmbedding says a vector exists.
type EnrichEmbedding struct {
	ChatID int64           `json:"chat_id"`
	MsgID  int64           `json:"msg_id"`
	Target EmbeddingTarget `json:"target"`
	Model  string          `json:"model"`
}

// EnrichRelevance says how much a message matters to a topic.
type EnrichRelevance struct {
	ChatID    int64     `json:"chat_id"`
	MsgID     int64     `json:"msg_id"`
	Date      Timestamp `json:"date"`
	Topic     string    `json:"topic"`
	Score     float32   `json:"score"`
	DecidedBy string    `json:"decided_by"`
}

// EnrichFailed says a stage gave up on an item for good.
type EnrichFailed struct {
	Stage   string    `json:"stage"`
	Media   *MediaRef `json:"media"`
	URLHash *string   `json:"url_hash"`
	Error   string    `json:"error"`
}

// Subject implements EnrichDone.
func (EnrichTranscript) Subject() string { return EnrichTranscriptSubject }

// Subject implements EnrichDone.
func (EnrichOCR) Subject() string { return EnrichOCRSubject }

// Subject implements EnrichDone.
func (EnrichVision) Subject() string { return EnrichVisionSubject }

// Subject implements EnrichDone.
func (EnrichDocument) Subject() string { return EnrichDocumentSubject }

// Subject implements EnrichDone.
func (EnrichLink) Subject() string { return EnrichLinkSubject }

// Subject implements EnrichDone.
func (EnrichEmbedding) Subject() string { return EnrichEmbeddingSubject }

// Subject implements EnrichDone.
func (EnrichRelevance) Subject() string { return EnrichRelevanceSubject }

// Subject implements EnrichDone.
func (EnrichFailed) Subject() string { return EnrichFailedSubject }

// MarshalJSON implements json.Marshaler.
func (e EnrichTranscript) MarshalJSON() ([]byte, error) {
	type wire EnrichTranscript

	return marshalTagged("kind", "transcript", wire(e))
}

// MarshalJSON implements json.Marshaler.
func (e EnrichOCR) MarshalJSON() ([]byte, error) {
	type wire EnrichOCR

	return marshalTagged("kind", "ocr", wire(e))
}

// MarshalJSON implements json.Marshaler.
func (e EnrichVision) MarshalJSON() ([]byte, error) {
	type wire EnrichVision

	return marshalTagged("kind", "vision", wire(e))
}

// MarshalJSON implements json.Marshaler.
func (e EnrichDocument) MarshalJSON() ([]byte, error) {
	type wire EnrichDocument

	return marshalTagged("kind", "document", wire(e))
}

// MarshalJSON implements json.Marshaler.
func (e EnrichLink) MarshalJSON() ([]byte, error) {
	type wire EnrichLink

	return marshalTagged("kind", "link", wire(e))
}

// MarshalJSON implements json.Marshaler.
func (e EnrichEmbedding) MarshalJSON() ([]byte, error) {
	type wire EnrichEmbedding

	return marshalTagged("kind", "embedding", wire(e))
}

// MarshalJSON implements json.Marshaler.
func (e EnrichRelevance) MarshalJSON() ([]byte, error) {
	type wire EnrichRelevance

	return marshalTagged("kind", "relevance", wire(e))
}

// MarshalJSON implements json.Marshaler.
func (e EnrichFailed) MarshalJSON() ([]byte, error) {
	type wire EnrichFailed

	return marshalTagged("kind", "failed", wire(e))
}

// DecodeEnrichDone reads the variant the `kind` member names.
func DecodeEnrichDone(data []byte) (EnrichDone, error) {
	var head struct {
		Kind string `json:"kind"`
	}
	if err := Unmarshal(data, &head); err != nil {
		return nil, err
	}
	switch head.Kind {
	case "transcript":
		return decodeAs[EnrichTranscript](data)
	case "ocr":
		return decodeAs[EnrichOCR](data)
	case "vision":
		return decodeAs[EnrichVision](data)
	case "document":
		return decodeAs[EnrichDocument](data)
	case "link":
		return decodeAs[EnrichLink](data)
	case "embedding":
		return decodeAs[EnrichEmbedding](data)
	case "relevance":
		return decodeAs[EnrichRelevance](data)
	case "failed":
		return decodeAs[EnrichFailed](data)
	default:
		return nil, fmt.Errorf("unknown enrichment kind %q", head.Kind)
	}
}

func decodeAs[T EnrichDone](data []byte) (EnrichDone, error) {
	var value T
	if err := Unmarshal(data, &value); err != nil {
		return nil, err
	}

	return value, nil
}
