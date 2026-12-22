package storage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"

	"homedeck-server/backend/internal/contract"
)

// ArchiveState is how far a part's archive is.
type ArchiveState string

// The states.
const (
	ArchiveEmpty   ArchiveState = "empty"
	ArchiveCopying ArchiveState = "copying"
	ArchiveCopied  ArchiveState = "copied"
	ArchiveLive    ArchiveState = "live"
)

// IsRewritable says the archive may still be written over.
func (s ArchiveState) IsRewritable() bool { return s != ArchiveLive }

// ChatSpan is the range of a chat's messages in a part.
type ChatSpan struct {
	FirstID   int64               `json:"first_id"`
	LastID    int64               `json:"last_id"`
	FirstDate *contract.Timestamp `json:"first_date"`
	LastDate  *contract.Timestamp `json:"last_date"`
}

// PartMeta is part.json.
type PartMeta struct {
	Number       uint32              `json:"number"`
	Installation string              `json:"installation"`
	OpenedAt     contract.Timestamp  `json:"opened_at"`
	SealedAt     *contract.Timestamp `json:"sealed_at"`
	Archive      ArchiveState        `json:"archive"`
	Chats        map[int64]ChatSpan  `json:"chats"`
}

// NewPartMeta is an empty part.
func NewPartMeta(number uint32, installation string, openedAt contract.Timestamp) PartMeta {
	return PartMeta{
		Number: number, Installation: installation, OpenedAt: openedAt,
		Archive: ArchiveEmpty, Chats: map[int64]ChatSpan{},
	}
}

func readMeta(path string) (PartMeta, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return PartMeta{}, fmt.Errorf("read %s: %w", path, err)
	}
	var meta PartMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return PartMeta{}, fmt.Errorf("%s is not valid: %w", path, err)
	}
	switch meta.Archive {
	case ArchiveEmpty, ArchiveCopying, ArchiveCopied, ArchiveLive:
	default:
		return PartMeta{}, fmt.Errorf("%s is not valid: unknown archive state", path)
	}
	if meta.Chats == nil {
		meta.Chats = map[int64]ChatSpan{}
	}

	return meta, nil
}

func writeMeta(path string, meta PartMeta) error {
	if meta.Chats == nil {
		meta.Chats = map[int64]ChatSpan{}
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(meta); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}

	return WriteAtomic(path, buffer.Bytes())
}
