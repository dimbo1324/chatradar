package contract

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// MessageEventID is the stable id of a fact about a message, so that the same fact emitted again
// is recognised. version tells apart facts that legitimately repeat, such as successive edits.
func MessageEventID(kind string, chatID, msgID, version int64) string {
	return fmt.Sprintf("%s:%d:%d:%d", kind, chatID, msgID, version)
}

// BlobEventID is the stable id of a job on a file.
func BlobEventID(kind, sha256 string) string { return kind + ":" + sha256 }

// PublicMessageLink is the link anyone can open; ok is false for a chat without a username.
func PublicMessageLink(username string, msgID int64) (link string, ok bool) {
	username = strings.TrimLeft(strings.TrimSpace(username), "@")
	if username == "" {
		return "", false
	}

	return fmt.Sprintf("https://t.me/%s/%d", username, msgID), true
}

// MemberMessageLink opens for a member of the chat: public when possible, else `t.me/c/…`, which
// takes the channel id without its `-100` prefix. For the owner's eyes only (spec §6.11.6).
func MemberMessageLink(chatID int64, username string, msgID int64) string {
	if link, ok := PublicMessageLink(username, msgID); ok {
		return link
	}
	magnitude := uint64(chatID)
	if chatID < 0 {
		magnitude = -magnitude
	}
	internal := strconv.FormatUint(magnitude, 10)
	if chatID < 0 && chatID != math.MinInt64 {
		if rest, found := strings.CutPrefix(internal, "100"); found {
			internal = rest
		}
	}

	return fmt.Sprintf("https://t.me/c/%s/%d", internal, msgID)
}

// Valkey keys (spec §5.5), named in one place so that two services never disagree about one
// entry. Values are JSON unless stated otherwise.

// EmbeddingCacheKey is written by the enricher.
func EmbeddingCacheKey(model, textSHA256 string) string { return "emb:" + model + ":" + textSHA256 }

// SearchCacheKey is written by the agent.
func SearchCacheKey(requestSHA256 string) string { return "search:" + requestSHA256 }

// ConfirmationKey is a pending confirmation of a dangerous action, written by the bot (§6.12).
func ConfirmationKey(token string) string { return "confirm:" + token }

// Lifetimes of the Valkey entries.
const (
	EmbeddingCacheTTL = 90 * 24 * time.Hour
	SearchCacheTTL    = 60 * time.Second
	ConfirmationTTL   = 60 * time.Second

	// CollectorStatusKey holds the last status, for `/status` while the collector is silent.
	CollectorStatusKey = "collector:status"
	CollectorStatusTTL = time.Hour
)
