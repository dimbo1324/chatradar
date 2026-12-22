// The bodies of the control API for digests.

package contract

import "encoding/json"

// DigestMode says who publishes a digest.
type DigestMode string

// The digest modes.
const (
	DigestModeManual DigestMode = "manual"
	DigestModeAuto   DigestMode = "auto"
)

// UnmarshalText refuses an unknown mode.
func (m *DigestMode) UnmarshalText(text []byte) error {
	return decodeEnum(m, text, DigestModeManual, DigestModeAuto)
}

// DigestView is one digest.
type DigestView struct {
	ID           int64            `json:"id"`
	Status       DigestStatus     `json:"status"`
	Target       string           `json:"target"`
	PeriodFrom   Timestamp        `json:"period_from"`
	PeriodTo     Timestamp        `json:"period_to"`
	ContentMD    *string          `json:"content_md"`
	Items        []DigestItemView `json:"items"`
	Model        *string          `json:"model"`
	CreatedAt    Timestamp        `json:"created_at"`
	DecidedAt    *Timestamp       `json:"decided_at"`
	PublishAt    *Timestamp       `json:"publish_at"`
	PublishedIDs []int64          `json:"published_ids"`
	TelegraphURL *string          `json:"telegraph_url"`
	// Title is the heading of ContentMD; absent while the digest is being built.
	Title *string `json:"title"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (v DigestView) MarshalJSON() ([]byte, error) {
	type wire DigestView
	v.Items, v.PublishedIDs = list(v.Items), list(v.PublishedIDs)

	return Marshal(wire(v))
}

// DigestItemView is one item of a digest.
type DigestItemView struct {
	No      uint32   `json:"no"`
	Rubric  string   `json:"rubric"`
	Title   string   `json:"title"`
	Body    string   `json:"body"`
	Links   []string `json:"links"`
	Score   float64  `json:"score"`
	Removed bool     `json:"removed"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (v DigestItemView) MarshalJSON() ([]byte, error) {
	type wire DigestItemView
	v.Links = list(v.Links)

	return Marshal(wire(v))
}

// BuildDigest is `POST /v1/digests`: build a draft now (spec `/digest [period] [channel]`).
type BuildDigest struct {
	// Period is words such as `week`, `last 3 days`, `прошлая неделя`; default: the last 7 days.
	Period   *string  `json:"period"`
	Target   *string  `json:"target"`
	ChatTags []string `json:"chat_tags" contract:"default"`
	Chats    []string `json:"chats" contract:"default"`
	Style    *string  `json:"style"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (b BuildDigest) MarshalJSON() ([]byte, error) {
	type wire BuildDigest
	b.ChatTags, b.Chats = list(b.ChatTags), list(b.Chats)

	return Marshal(wire(b))
}

// RewriteDigest asks to write a digest, or one item of it, again.
type RewriteDigest struct {
	ItemNo       *uint32 `json:"item_no"`
	Instructions *string `json:"instructions"`
}

// EditDigest replaces the text of a draft.
type EditDigest struct {
	ContentMD string `json:"content_md"`
}

// DigestFeedback is the owner's opinion of an item.
type DigestFeedback struct {
	ItemNo uint32 `json:"item_no"`
	// Verdict is `up` or `down`.
	Verdict string `json:"verdict"`
}

// DigestPublished is what the bot reports after it posted an approved digest.
type DigestPublished struct {
	MessageIDs   []int64 `json:"message_ids"`
	TelegraphURL *string `json:"telegraph_url"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (p DigestPublished) MarshalJSON() ([]byte, error) {
	type wire DigestPublished
	p.MessageIDs = list(p.MessageIDs)

	return Marshal(wire(p))
}

// DigestModeView is the publication mode in force.
type DigestModeView struct {
	Mode                  DigestMode `json:"mode"`
	AutoPublishAfterHours uint32     `json:"auto_publish_after_hours"`
}

// DigestModeUpdate is `PUT /v1/digests/mode`. Without hours the present value stays.
type DigestModeUpdate struct {
	Mode                  DigestMode `json:"mode"`
	AutoPublishAfterHours *uint32    `json:"auto_publish_after_hours"`
	// Confirm is needed to switch to automatic publication.
	Confirm bool `json:"confirm" contract:"default"`
}

// DigestRendering is the digest as Telegram HTML parts, ready for the Bot API (at most 4096
// characters each).
type DigestRendering struct {
	PartsHTML []string `json:"parts_html"`
	// TelegraphTitle and TelegraphNodes are the Telegraph page a long digest also gets.
	TelegraphTitle *string         `json:"telegraph_title"`
	TelegraphNodes json.RawMessage `json:"telegraph_nodes"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r DigestRendering) MarshalJSON() ([]byte, error) {
	type wire DigestRendering
	r.PartsHTML = list(r.PartsHTML)

	return Marshal(wire(r))
}
