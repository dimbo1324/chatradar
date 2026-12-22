package contract

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"
)

// EnvelopeVersion is the version of the envelope; an incompatible change takes a new one.
const EnvelopeVersion = 1

// MaxEventTextBytes is the longest message text carried in an event; the rest is in Postgres.
const MaxEventTextBytes = 4096

// Envelope wraps every event.
type Envelope[T any] struct {
	V int `json:"v"`
	// ID is the idempotency key of the event, also sent as Nats-Msg-Id.
	ID      string    `json:"id"`
	Type    string    `json:"type"`
	TS      Timestamp `json:"ts"`
	Source  string    `json:"source"`
	Payload T         `json:"payload"`
}

// NewEnvelope wraps a payload under a fresh id.
func NewEnvelope[T any](kind, source string, payload T) Envelope[T] {
	return NewEnvelopeWithID(NewEventID(), kind, source, payload)
}

// NewEnvelopeWithID wraps a payload under an id derived from the event's own key, so that
// re-emitting the same fact is dropped by JetStream's duplicate window.
func NewEnvelopeWithID[T any](id, kind, source string, payload T) Envelope[T] {
	return Envelope[T]{V: EnvelopeVersion, ID: id, Type: kind, TS: Now(), Source: source, Payload: payload}
}

// Encode writes the envelope as it goes on the bus.
func (e Envelope[T]) Encode() ([]byte, error) { return Marshal(e) }

// DecodeEnvelope reads an envelope.
func DecodeEnvelope[T any](data []byte) (Envelope[T], error) {
	var envelope Envelope[T]
	err := Unmarshal(data, &envelope)

	return envelope, err
}

// ClipText cuts a text to at most MaxEventTextBytes on a character boundary.
func ClipText(text string) (string, bool) {
	if len(text) <= MaxEventTextBytes {
		return text, false
	}
	end := MaxEventTextBytes
	for !utf8.RuneStart(text[end]) {
		end--
	}

	return text[:end], true
}

// NewEventID is a fresh ULID, sortable by creation time.
func NewEventID() string { return ulid.Make().String() }

// MsgIngested is `msg.ingested.<chat_id>`: a message reached Postgres for the first time.
type MsgIngested struct {
	ChatID        int64      `json:"chat_id"`
	MsgID         int64      `json:"msg_id"`
	Date          Timestamp  `json:"date"`
	Text          *string    `json:"text"`
	TextTruncated bool       `json:"text_truncated" contract:"default"`
	Lang          *string    `json:"lang"`
	TextHash      *int64     `json:"text_hash"`
	SenderID      *int64     `json:"sender_id"`
	ReplyTo       *int64     `json:"reply_to"`
	TopicID       *int64     `json:"topic_id"`
	GroupedID     *int64     `json:"grouped_id"`
	Forwarded     bool       `json:"forwarded" contract:"default"`
	Service       *string    `json:"service"`
	MediaType     *MediaType `json:"media_type"`
	URLCount      uint32     `json:"url_count" contract:"default"`
}

// MsgEdited is `msg.edited.<chat_id>`.
type MsgEdited struct {
	ChatID        int64     `json:"chat_id"`
	MsgID         int64     `json:"msg_id"`
	Date          Timestamp `json:"date"`
	EditDate      Timestamp `json:"edit_date"`
	Text          *string   `json:"text"`
	TextTruncated bool      `json:"text_truncated" contract:"default"`
	Lang          *string   `json:"lang"`
	TextHash      *int64    `json:"text_hash"`
}

// MsgDeleted is `msg.deleted.<chat_id>`.
type MsgDeleted struct {
	ChatID    int64     `json:"chat_id"`
	MsgIDs    []int64   `json:"msg_ids"`
	DeletedAt Timestamp `json:"deleted_at"`
}

// MediaType is the kind of a message's file.
type MediaType string

// The media types.
const (
	MediaTypeVoice     MediaType = "voice"
	MediaTypeVideoNote MediaType = "video_note"
	MediaTypeAudio     MediaType = "audio"
	MediaTypePhoto     MediaType = "photo"
	MediaTypeDocument  MediaType = "document"
	MediaTypeVideo     MediaType = "video"
	MediaTypeSticker   MediaType = "sticker"
	MediaTypeOther     MediaType = "other"
)

// ParseMediaType reads a stored word; an unknown one is MediaTypeOther.
func ParseMediaType(value string) MediaType {
	switch kind := MediaType(value); kind {
	case MediaTypeVoice, MediaTypeVideoNote, MediaTypeAudio, MediaTypePhoto,
		MediaTypeDocument, MediaTypeVideo, MediaTypeSticker:
		return kind
	default:
		return MediaTypeOther
	}
}

// JobSubject is the subject a job for this type goes to; ok is false for a type nobody
// processes (video, stickers, GIFs: spec §6.5 F-VI-5).
func (m MediaType) JobSubject() (subject string, ok bool) {
	switch m {
	case MediaTypeVoice:
		return MediaVoice, true
	case MediaTypeVideoNote:
		return MediaVideoNote, true
	case MediaTypeAudio:
		return MediaAudio, true
	case MediaTypePhoto:
		return MediaPhoto, true
	case MediaTypeDocument:
		return MediaDocument, true
	default:
		return "", false
	}
}

// MediaJob is `media.<type>`: a downloaded file waiting to be understood.
type MediaJob struct {
	ChatID    int64     `json:"chat_id"`
	MsgID     int64     `json:"msg_id"`
	Date      Timestamp `json:"date"`
	MediaType MediaType `json:"media_type"`
	// FilePath is relative to the archive root with `/` separators; `p<n>/` in front for a file
	// in storage part 2 or later.
	FilePath  string   `json:"file_path"`
	SHA256    string   `json:"sha256"`
	Mime      *string  `json:"mime"`
	Size      *uint64  `json:"size"`
	DurationS *float64 `json:"duration_s"`
	GroupedID *int64   `json:"grouped_id"`
	// LangHint lets the transcriber pick its model without a lookup.
	LangHint *string `json:"lang_hint"`
	// Candidate says the message may go into an answer or a digest (VLM rule, level 3).
	Candidate bool `json:"candidate" contract:"default"`
}

// MediaRef names the message a piece of media belongs to.
type MediaRef struct {
	ChatID    int64     `json:"chat_id"`
	MsgID     int64     `json:"msg_id"`
	Date      Timestamp `json:"date"`
	SHA256    string    `json:"sha256"`
	MediaType MediaType `json:"media_type"`
}

// LinkFound is `link.found`.
type LinkFound struct {
	// URL is normalised: no `utm_*`, `fbclid`, fragment.
	URL     string    `json:"url"`
	URLHash string    `json:"url_hash"`
	ChatID  int64     `json:"chat_id"`
	MsgID   int64     `json:"msg_id"`
	Date    Timestamp `json:"date"`
}

// LinkResult is what the linker learned about one URL.
type LinkResult struct {
	URLHash  string  `json:"url_hash"`
	URL      string  `json:"url"`
	FinalURL *string `json:"final_url"`
	Domain   string  `json:"domain"`
	// Status is `ok`, `skipped`, `blocked` (SSRF), `too_large`, `unsupported`, `http_<code>`, `error`.
	Status      string    `json:"status"`
	ContentType *string   `json:"content_type"`
	Title       *string   `json:"title"`
	Text        *string   `json:"text"`
	Lang        *string   `json:"lang"`
	FetchedAt   Timestamp `json:"fetched_at"`
	// Extractor is `trafilatura`, `playwright`, `yt-dlp` or `pypdf`.
	Extractor *string `json:"extractor"`
	Error     *string `json:"error"`
}

// InternalLink is the archived message a `t.me` link points at.
type InternalLink struct {
	ChatID int64 `json:"chat_id"`
	MsgID  int64 `json:"msg_id"`
}

// EmbeddingTarget is what a vector was made of.
type EmbeddingTarget string

// The embedding targets.
const (
	EmbeddingText  EmbeddingTarget = "text"
	EmbeddingMedia EmbeddingTarget = "media"
	EmbeddingLink  EmbeddingTarget = "link"
)

// DigestStatus is the state of a digest.
type DigestStatus string

// The digest states.
const (
	DigestBuilding  DigestStatus = "building"
	DigestDraft     DigestStatus = "draft"
	DigestApproved  DigestStatus = "approved"
	DigestPublished DigestStatus = "published"
	DigestRejected  DigestStatus = "rejected"
	DigestFailed    DigestStatus = "failed"
)

// DigestEvent is `digest.draft | approved | published | rejected`.
type DigestEvent struct {
	DigestID   int64        `json:"digest_id"`
	Status     DigestStatus `json:"status"`
	Target     string       `json:"target"`
	PeriodFrom Timestamp    `json:"period_from"`
	PeriodTo   Timestamp    `json:"period_to"`
	// PublishAt is set for `approved` in auto mode: when it is published unless rejected.
	PublishAt *Timestamp `json:"publish_at"`
}

// AlertLevel is how loud an alert is.
type AlertLevel string

// The alert levels.
const (
	AlertInfo     AlertLevel = "info"
	AlertWarning  AlertLevel = "warning"
	AlertCritical AlertLevel = "critical"
)

// Alert is `evt.alert.<level>`. Message is written for the owner and holds no message text,
// name, phone number, invitation hash or token.
type Alert struct {
	Level AlertLevel `json:"level"`
	// Code is a stable machine code: `wake`, `flood_wait`, `disk_high`, `disk_freed`,
	// `service_down`, `service_up`, `job_failed`, `no_access`, `login`, `digest_failed`,
	// `backup_failed`, `backup_check_ok`, `backup_check_failed`, `quality_drop`, `disk_low`,
	// `report_morning`, `report_weekly`, `spending_warn`, `spending_limit`, `models_exhausted`,
	// `models_recovered`.
	Code    string          `json:"code"`
	Service string          `json:"service"`
	Message string          `json:"message"`
	Details json.RawMessage `json:"details"`
}

// DigestBuildJob asks for a digest.
type DigestBuildJob struct {
	PeriodFrom Timestamp `json:"period_from"`
	PeriodTo   Timestamp `json:"period_to"`
	Target     string    `json:"target"`
	ChatTags   []string  `json:"chat_tags"`
	ChatIDs    []int64   `json:"chat_ids"`
	Style      *string   `json:"style"`
	// RequestedBy is `scheduler`, `tg:<id>`, `cli` or `mcp`.
	RequestedBy string  `json:"requested_by"`
	Schedule    *string `json:"schedule"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (j DigestBuildJob) MarshalJSON() ([]byte, error) {
	type wire DigestBuildJob
	j.ChatTags, j.ChatIDs = list(j.ChatTags), list(j.ChatIDs)

	return Marshal(wire(j))
}

// DigestRewriteJob asks to rewrite a digest or one of its items.
type DigestRewriteJob struct {
	DigestID int64 `json:"digest_id"`
	// ItemNo is nil for the whole digest, else the item, counted from 1.
	ItemNo       *uint32 `json:"item_no"`
	Instructions *string `json:"instructions"`
	RequestedBy  string  `json:"requested_by"`
}

// ReindexJob asks to read the archive again.
type ReindexJob struct {
	ChatID      *int64     `json:"chat_id"`
	From        *Timestamp `json:"from"`
	RequestedBy string     `json:"requested_by"`
}

// PeriodJob is `job.rollups`, `job.hot`, `job.topics`, `job.reconcile`, `job.golden`: work over
// a period, "since the last run" when From is empty.
type PeriodJob struct {
	From        *Timestamp `json:"from"`
	To          *Timestamp `json:"to"`
	RequestedBy string     `json:"requested_by"`
}

// Heartbeat says a service is alive.
type Heartbeat struct {
	Service string    `json:"service"`
	At      Timestamp `json:"at"`
	Version string    `json:"version"`
}

// EmbedKind picks the instruction prefix where a model has one.
type EmbedKind string

// The embedding kinds.
const (
	EmbedQuery   EmbedKind = "query"
	EmbedPassage EmbedKind = "passage"
)

// EmbedRequest is the `rpc.embed` request. An empty Kind means EmbedQuery.
type EmbedRequest struct {
	Texts []string  `json:"texts"`
	Kind  EmbedKind `json:"kind" contract:"default"`
}

// MarshalJSON writes the default kind out.
func (r EmbedRequest) MarshalJSON() ([]byte, error) {
	type wire EmbedRequest
	r.Texts = list(r.Texts)
	if r.Kind == "" {
		r.Kind = EmbedQuery
	}

	return Marshal(wire(r))
}

// EmbedReply is the answer to EmbedRequest.
type EmbedReply struct {
	Model   string      `json:"model"`
	Dim     int         `json:"dim"`
	Vectors [][]float32 `json:"vectors"`
	Error   *string     `json:"error"`
}

func list[T any](values []T) []T {
	if values == nil {
		return []T{}
	}

	return values
}
