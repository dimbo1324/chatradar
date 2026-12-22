// `POST /v1/answers/{id}/rating` (Q73 item 10): the owner's thumb up or down under an answer.
// The id is AskResponse.AnswerID. Neither body holds the question or the answer's text. Also the
// result of `POST /v1/export/markdown` (Q73 item 16): counts only.

package contract

// MarkdownExportResult counts the files of the Markdown copy for Obsidian.
type MarkdownExportResult struct {
	Written   uint32 `json:"written"`
	Unchanged uint32 `json:"unchanged"`
	Failed    uint32 `json:"failed"`
}

// Rating is a thumb under an answer.
type Rating string

// The ratings.
const (
	RatingUp   Rating = "up"
	RatingDown Rating = "down"
)

// ParseRating reads a rating's word; ok is false for any other.
func ParseRating(value string) (rating Rating, ok bool) {
	switch rating = Rating(value); rating {
	case RatingUp, RatingDown:
		return rating, true
	default:
		return "", false
	}
}

// UnmarshalText refuses an unknown rating.
func (r *Rating) UnmarshalText(text []byte) error {
	return decodeEnum(r, text, RatingUp, RatingDown)
}

// Stored is what `answer_ratings.rating` stores.
func (r Rating) Stored() int16 {
	if r == RatingUp {
		return 1
	}

	return -1
}

// RatingFromStored reads a stored value; ok is false for any other.
func RatingFromStored(value int16) (rating Rating, ok bool) {
	switch value {
	case 1:
		return RatingUp, true
	case -1:
		return RatingDown, true
	default:
		return "", false
	}
}

// RateAction is a button the owner pressed. `up` and `down` toggle: pressing the rating an
// answer already has withdraws it; `none` withdraws whatever there is.
type RateAction string

// The actions.
const (
	RateUp       RateAction = "up"
	RateDown     RateAction = "down"
	RateWithdraw RateAction = "none"
)

// ParseRateAction reads an action's word; ok is false for any other.
func ParseRateAction(value string) (action RateAction, ok bool) {
	switch action = RateAction(value); action {
	case RateUp, RateDown, RateWithdraw:
		return action, true
	default:
		return "", false
	}
}

// UnmarshalText refuses an unknown action.
func (a *RateAction) UnmarshalText(text []byte) error {
	return decodeEnum(a, text, RateUp, RateDown, RateWithdraw)
}

// Apply is the rating an answer has after this action, given the one it has now (nil: none).
func (a RateAction) Apply(current *Rating) *Rating {
	var pressed Rating
	switch a {
	case RateUp:
		pressed = RatingUp
	case RateDown:
		pressed = RatingDown
	default:
		return nil
	}
	if current != nil && *current == pressed {
		return nil
	}

	return &pressed
}

// RateRequest is the body of the rating call.
type RateRequest struct {
	Rating RateAction `json:"rating"`
}

// RateResponse is the rating the answer has now; nil after a withdrawal.
type RateResponse struct {
	AnswerID int64   `json:"answer_id"`
	Rating   *Rating `json:"rating"`
}
