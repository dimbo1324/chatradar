// The bodies of the control API for chats, collector actions and the Telegram sign-in.

package contract

// ChatView is one source as the bot lists it: the library entry merged with what the archive,
// the database and the collector know.
type ChatView struct {
	// Reference is the `chats.toml` reference, with an invitation hash replaced by `+…`.
	Reference string  `json:"reference"`
	Name      *string `json:"name"`
	ChatID    *int64  `json:"chat_id"`
	Title     *string `json:"title"`
	Username  *string `json:"username"`
	// Kind is `channel`, `supergroup` or `group`.
	Kind      *string    `json:"kind"`
	Enabled   bool       `json:"enabled"`
	LocalOnly bool       `json:"local_only"`
	Tags      []string   `json:"tags"`
	LangHint  *string    `json:"lang_hint"`
	Messages  int64      `json:"messages"`
	FirstAt   *Timestamp `json:"first_at"`
	LastAt    *Timestamp `json:"last_at"`
	Phase     *string    `json:"phase"`
	Paused    bool       `json:"paused"`
	// LagS is the seconds between the newest archived message and now, when the chat is live.
	LagS       *int64  `json:"lag_s"`
	Resolution *string `json:"resolution"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (v ChatView) MarshalJSON() ([]byte, error) {
	type wire ChatView
	v.Tags = list(v.Tags)

	return Marshal(wire(v))
}

// AddChat is `POST /v1/chats` (spec S1: `/add @uy_bancos`).
type AddChat struct {
	// Reference is `@username`, `https://t.me/name`, `https://t.me/+hash` or a numeric id.
	Reference string   `json:"reference"`
	Name      *string  `json:"name"`
	Tags      []string `json:"tags" contract:"default"`
	// LocalOnly nil means true for an invitation link (a private chat), false otherwise.
	LocalOnly *bool   `json:"local_only"`
	LangHint  *string `json:"lang_hint"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (a AddChat) MarshalJSON() ([]byte, error) {
	type wire AddChat
	a.Tags = list(a.Tags)

	return Marshal(wire(a))
}

// UpdateChat is `PATCH /v1/chats/{key}`; the key is a chat id, a reference or a library name.
type UpdateChat struct {
	Enabled   *bool     `json:"enabled"`
	LocalOnly *bool     `json:"local_only"`
	Tags      *[]string `json:"tags"`
	LangHint  *string   `json:"lang_hint"`
	Name      *string   `json:"name"`
}

// TrimRequest is `POST /v1/collector/trim`.
type TrimRequest struct {
	Percent uint8   `json:"percent"`
	Chat    *string `json:"chat"`
	Confirm bool    `json:"confirm" contract:"default"`
}

// CheckRequest is `POST /v1/collector/check`.
type CheckRequest struct {
	Repair bool `json:"repair" contract:"default"`
}

// RecheckRequest is `POST /v1/chats/{key}/recheck`.
type RecheckRequest struct {
	Days *uint32 `json:"days"`
}

// LoginStart begins a sign-in. Never logged.
type LoginStart struct {
	Phone string `json:"phone"`
}

// LoginCode carries the code. The bot sends it with separators (`1 2 3 4 5`), since Telegram
// voids a code that is itself sent as a message; the control API removes them.
type LoginCode struct {
	Code string `json:"code"`
}

// LoginPassword is sent by `hdctl` only; the bot never asks for the second password (F-COL-5).
type LoginPassword struct {
	Password string `json:"password"`
}

// LoginState is where a sign-in stands.
type LoginState struct {
	// Step is `code_sent`, `password_needed`, `signed_in` or `failed`. With a problem the first
	// two mean that the same input is asked for again.
	Step string `json:"step"`
	// Problem is the collector's word for what went wrong: `wrong_code`, `flood_wait`, …
	Problem *string `json:"problem"`
	// WaitSeconds is how long Telegram asks to wait, with the problem `flood_wait`.
	WaitSeconds *uint32 `json:"wait_seconds"`
}
