// Package event holds the messages the services exchange over NATS. The contract is contracts/services.md.
package event

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"time"
)

// Subjects stored in JetStream.
const (
	MsgIngested = "msg.ingested"
	MsgEdited   = "msg.edited"
	MsgDeleted  = "msg.deleted"
	MsgEnriched = "msg.enriched"

	MediaPrefix = "media."
	LinkFound   = "link.found"

	EnrichMedia = "enrich.media"
	EnrichLink  = "enrich.link"

	JobIndexRebuild = "job.index.rebuild"
	JobAnalyticsRun = "job.analytics.run"
	JobTopicsBuild  = "job.topics.build"
	JobDigestBuild  = "job.digest.build"
	JobBackupRun    = "job.backup.run"

	DigestDraft     = "digest.draft"
	DigestPublish   = "digest.publish"
	DigestRejected  = "digest.rejected"
	DigestPublished = "digest.published"

	Alert = "evt.alert"
)

// Subjects of plain NATS: nobody stores them.
const (
	Heartbeat       = "evt.heartbeat"
	CollectorStatus = "evt.collector.status"
	CollectorPrefix = "ctl.collector."
	RPCEmbed        = "rpc.embed"
)

// Statuses of enrichment.
const (
	StatusAbsent  = "absent" // The file was not downloaded.
	StatusPending = "pending"
	StatusDone    = "done"
	StatusFailed  = "failed"
	StatusSkipped = "skipped"
)

// Envelope wraps every event.
type Envelope struct {
	V       int             `json:"v"`
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	TS      time.Time       `json:"ts"`
	Source  string          `json:"source"`
	Payload json.RawMessage `json:"payload"`
}

// New wraps a payload.
func New(source, subject string, payload any) (Envelope, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return Envelope{}, fmt.Errorf("encode %s: %w", subject, err)
	}
	return Envelope{
		V:       1,
		ID:      rand.Text(),
		Type:    subject,
		TS:      time.Now().UTC().Truncate(time.Millisecond),
		Source:  source,
		Payload: data,
	}, nil
}

// Decode reads the payload of an event into a value of its type.
func Decode[T any](e Envelope) (T, error) {
	var v T
	if e.V != 1 {
		return v, fmt.Errorf("event %s has version %d", e.Type, e.V)
	}
	if err := json.Unmarshal(e.Payload, &v); err != nil {
		return v, fmt.Errorf("decode %s: %w", e.Type, err)
	}
	return v, nil
}

// Messages is the payload of every msg.* event.
type Messages struct {
	ChatID int64   `json:"chat_id"`
	MsgIDs []int64 `json:"msg_ids"`
}

// Media asks a worker to turn a file into text.
type Media struct {
	ChatID    int64  `json:"chat_id"`
	MsgID     int64  `json:"msg_id"`
	Type      string `json:"type"`
	Mime      string `json:"mime"`
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	Duration  int    `json:"duration"`
	FileName  string `json:"file_name"`
	LangHint  string `json:"lang_hint"`
	LocalOnly bool   `json:"local_only"`
}

// Link asks the linker for the text of a page.
type Link struct {
	URLHash string `json:"url_hash"`
	URL     string `json:"url"`
}

// MediaResult is what a worker made of a file.
type MediaResult struct {
	SHA256      string `json:"sha256"`
	Status      string `json:"status"`
	Text        string `json:"text"`
	Description string `json:"description"`
	Model       string `json:"model"`
	Error       string `json:"error"`
}

// LinkResult is what the linker found behind a link.
type LinkResult struct {
	URLHash  string `json:"url_hash"`
	Status   string `json:"status"`
	FinalURL string `json:"final_url"`
	Title    string `json:"title"`
	Text     string `json:"text"`
	Lang     string `json:"lang"`
	Error    string `json:"error"`
}

// IndexRebuild reads a chat, or every chat, from the archive again.
type IndexRebuild struct {
	ChatID *int64 `json:"chat_id"`
}

// PeriodJob is the payload of job.topics.build and job.digest.build. Target is for the digest only.
type PeriodJob struct {
	From   time.Time `json:"period_from"`
	To     time.Time `json:"period_to"`
	Target string    `json:"target,omitempty"`
}

// DigestRef is the payload of every digest.* event.
type DigestRef struct {
	DigestID int64 `json:"digest_id"`
}

// AlertBody is a notification for the owner. The text is in Russian and names nobody.
type AlertBody struct {
	Level   string         `json:"level"`
	Code    string         `json:"code"`
	Text    string         `json:"text"`
	Details map[string]any `json:"details"`
}

// Beat says that a service is alive.
type Beat struct {
	Service   string         `json:"service"`
	StartedAt time.Time      `json:"started_at"`
	Details   map[string]any `json:"details"`
}

// CollectorState is what the collector does now.
type CollectorState struct {
	Account string               `json:"account"`
	Paused  bool                 `json:"paused"`
	Chats   []CollectorChatState `json:"chats"`
}

// CollectorChatState is one chat of CollectorState.
type CollectorChatState struct {
	Ref       string `json:"ref"`
	ChatID    *int64 `json:"chat_id"`
	Title     string `json:"title"`
	Username  string `json:"username"`
	Kind      string `json:"kind"`
	Phase     string `json:"phase"`
	LastMsgID int64  `json:"last_msg_id"`
	Problem   string `json:"problem"`
}

// CommandReply is the collector's answer to a command.
type CommandReply struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error"`
	Data  json.RawMessage `json:"data"`
}

// EmbedRequest asks the enricher for vectors.
type EmbedRequest struct {
	Texts []string `json:"texts"`
}

// EmbedReply holds one vector per text.
type EmbedReply struct {
	Model   string      `json:"model"`
	Vectors [][]float32 `json:"vectors"`
	Error   string      `json:"error"`
}
