// The bodies of the agent's HTTP API: questions, tools and search results.

package contract

import "encoding/json"

// AskRequest is `POST /v1/ask` (spec S3, `/ask`).
type AskRequest struct {
	Question string `json:"question"`
	// Period is words for a period, fixed for the whole answer.
	Period *string  `json:"period"`
	Chats  []string `json:"chats" contract:"default"`
	Tags   []string `json:"tags" contract:"default"`
	// ConversationID continues an earlier conversation.
	ConversationID *string `json:"conversation_id"`
	// Fresh skips the semantic answer cache.
	Fresh bool `json:"fresh" contract:"default"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r AskRequest) MarshalJSON() ([]byte, error) {
	type wire AskRequest
	r.Chats, r.Tags = list(r.Chats), list(r.Tags)

	return Marshal(wire(r))
}

// AskResponse is the agent's answer.
type AskResponse struct {
	ConversationID string `json:"conversation_id"`
	// AnswerID is the stored answer, which `POST /v1/answers/{id}/rating` rates.
	AnswerID int64 `json:"answer_id"`
	// AnswerMD is Markdown with `[n]` markers that refer to Citations.
	AnswerMD  string     `json:"answer_md"`
	Citations []Citation `json:"citations"`
	// UnverifiedCitations are markers the model wrote that no tool returned: shown as a
	// warning, never as a link.
	UnverifiedCitations []string `json:"unverified_citations"`
	Model               string   `json:"model"`
	Cached              bool     `json:"cached"`
	ToolCalls           int      `json:"tool_calls"`
	TookMS              uint64   `json:"took_ms"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r AskResponse) MarshalJSON() ([]byte, error) {
	type wire AskResponse
	r.Citations, r.UnverifiedCitations = list(r.Citations), list(r.UnverifiedCitations)

	return Marshal(wire(r))
}

// Citation is one message an answer rests on.
type Citation struct {
	N         uint32    `json:"n"`
	ChatID    int64     `json:"chat_id"`
	MsgID     int64     `json:"msg_id"`
	ChatTitle string    `json:"chat_title"`
	Date      Timestamp `json:"date"`
	Link      *string   `json:"link"`
	Snippet   string    `json:"snippet"`
}

// ToolCallRequest is `POST /v1/tools/{name}`: the same tools the agent and MCP use, for the bot
// and `hdctl`.
type ToolCallRequest struct {
	Args json.RawMessage `json:"args" contract:"default"`
}

// ToolCallResponse is what a tool returned.
type ToolCallResponse struct {
	Tool      string          `json:"tool"`
	Result    json.RawMessage `json:"result"`
	Truncated bool            `json:"truncated"`
	TookMS    uint64          `json:"took_ms"`
}

// SearchHit is one hit as `search_messages` returns it (spec F-SR-4).
type SearchHit struct {
	ChatID    int64     `json:"chat_id"`
	ChatTitle string    `json:"chat_title"`
	MsgID     int64     `json:"msg_id"`
	Date      Timestamp `json:"date"`
	// Snippet is the matching fragment, with matches wrapped in `«…»`.
	Snippet string  `json:"snippet"`
	Link    *string `json:"link"`
	// LinkPublic says the link opens for anyone; otherwise only for a member of the chat.
	LinkPublic bool `json:"link_public" contract:"default"`
	// Kind is `text`, `voice`, `photo`, `link` or `document`.
	Kind      string  `json:"kind"`
	Copies    int64   `json:"copies"`
	CopyChats int64   `json:"copy_chats"`
	Score     float64 `json:"score"`
}

// SearchPage is one page of hits.
type SearchPage struct {
	Hits          []SearchHit         `json:"hits"`
	TotalEstimate *int64              `json:"total_estimate"`
	Period        *ResolvedPeriodView `json:"period"`
	TookMS        uint64              `json:"took_ms"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (p SearchPage) MarshalJSON() ([]byte, error) {
	type wire SearchPage
	p.Hits = list(p.Hits)

	return Marshal(wire(p))
}

// ResolvedPeriodView is the period a query was narrowed to.
type ResolvedPeriodView struct {
	From  Timestamp `json:"from"`
	To    Timestamp `json:"to"`
	Label string    `json:"label"`
}

// HotItem is one item of `hot_topics` (spec §6.8).
type HotItem struct {
	// ItemType is `thread`, `topic` or `dup_cluster`.
	ItemType    string   `json:"item_type"`
	ItemID      string   `json:"item_id"`
	Title       string   `json:"title"`
	Score       float64  `json:"score"`
	Messages    int64    `json:"messages"`
	Authors     int64    `json:"authors"`
	Chats       []string `json:"chats"`
	ZTrend      *float64 `json:"z_trend"`
	SampleLinks []string `json:"sample_links"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (h HotItem) MarshalJSON() ([]byte, error) {
	type wire HotItem
	h.Chats, h.SampleLinks = list(h.Chats), list(h.SampleLinks)

	return Marshal(wire(h))
}
