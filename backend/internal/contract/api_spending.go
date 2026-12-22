// `GET /v1/spending` (Q73 item 9): today's model use against the limits, and the state of the
// free model chain. Counts and aliases only; nothing here names a chat or holds a text.

package contract

import "slices"

// Codes of the alerts the spending watch raises (`evt.alert.<level>`). `details.subject` is the
// alias; `details` carries the numbers.
const (
	AlertCodeSpendingWarn    = "spending_warn"
	AlertCodeSpendingLimit   = "spending_limit"
	AlertCodeModelsExhausted = "models_exhausted"
	AlertCodeModelsRecovered = "models_recovered"
)

// SpendingStatus is where an alias stands against its limit.
type SpendingStatus string

// The statuses.
const (
	// SpendingFree is not a paid alias: counted, never limited.
	SpendingFree SpendingStatus = "free"
	// SpendingUnlimited is a paid alias without a limit (absent or zero): counted, never refused.
	SpendingUnlimited SpendingStatus = "unlimited"
	SpendingOK        SpendingStatus = "ok"
	// SpendingWarning is at or past the warning percent of the limit.
	SpendingWarning SpendingStatus = "warning"
	// SpendingLimitReached is at or past the limit: paid calls to the alias are refused until
	// the day changes.
	SpendingLimitReached SpendingStatus = "limit_reached"
)

// UnmarshalText refuses an unknown status.
func (s *SpendingStatus) UnmarshalText(text []byte) error {
	return decodeEnum(s, text,
		SpendingFree, SpendingUnlimited, SpendingOK, SpendingWarning, SpendingLimitReached)
}

// ChainState is how the chain of models behind a cloud alias is doing today.
type ChainState string

// The chain states.
const (
	ChainOK ChainState = "ok"
	// ChainDegraded means some replies came from a model far down the chain.
	ChainDegraded ChainState = "degraded"
	// ChainExhausted means the chain gave no answer at least once, and nothing clean has
	// followed.
	ChainExhausted ChainState = "exhausted"
)

// UnmarshalText refuses an unknown state.
func (s *ChainState) UnmarshalText(text []byte) error {
	return decodeEnum(s, text, ChainOK, ChainDegraded, ChainExhausted)
}

// ModelUse is what one model answered.
type ModelUse struct {
	// Model is the model that answered, as LiteLLM reports it; empty when it did not say.
	Model  string `json:"model"`
	Calls  int64  `json:"calls"`
	Tokens int64  `json:"tokens"`
}

// AliasSpending is one alias today.
type AliasSpending struct {
	Alias string `json:"alias"`
	Paid  bool   `json:"paid"`
	// Limit is the day's token limit; absent when the alias has none.
	Limit     *uint64 `json:"limit"`
	TokensIn  int64   `json:"tokens_in"`
	TokensOut int64   `json:"tokens_out"`
	Calls     int64   `json:"calls"`
	// EstimatedCalls are replies counted by an estimate, EstimatedTokens the tokens from them.
	EstimatedCalls  int64 `json:"estimated_calls"`
	EstimatedTokens int64 `json:"estimated_tokens"`
	// Percent is `(tokens_in + tokens_out) / limit` in percent; absent without a limit.
	Percent *float64       `json:"percent"`
	Status  SpendingStatus `json:"status"`
	// Refused are the calls the guard turned away today.
	Refused int64      `json:"refused"`
	Models  []ModelUse `json:"models"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (s AliasSpending) MarshalJSON() ([]byte, error) {
	type wire AliasSpending
	s.Models = list(s.Models)

	return Marshal(wire(s))
}

// ChainFigure is one chain today.
type ChainFigure struct {
	Alias     string     `json:"alias"`
	State     ChainState `json:"state"`
	Clean     int64      `json:"clean"`
	Degraded  int64      `json:"degraded"`
	Exhausted int64      `json:"exhausted"`
}

// SpendingReport answers `GET /v1/spending`.
type SpendingReport struct {
	At Timestamp `json:"at"`
	// Day is the counting day, `YYYY-MM-DD`, in Zone.
	Day string `json:"day"`
	// Zone is `utc`, or the IANA name of the zone whose midnight starts the day.
	Zone        string          `json:"zone"`
	WarnPercent uint8           `json:"warn_percent"`
	Aliases     []AliasSpending `json:"aliases"`
	Chains      []ChainFigure   `json:"chains"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r SpendingReport) MarshalJSON() ([]byte, error) {
	type wire SpendingReport
	r.Aliases, r.Chains = list(r.Aliases), list(r.Chains)

	return Marshal(wire(r))
}

// AnyLimitReached says whether some alias is at its limit.
func (r SpendingReport) AnyLimitReached() bool {
	return slices.ContainsFunc(r.Aliases, func(alias AliasSpending) bool {
		return alias.Status == SpendingLimitReached
	})
}

// SpendingWeek is one alias over the last seven counting days, for the weekly report. The days
// compare each day's tokens with the limit and warning percent in force now.
type SpendingWeek struct {
	Alias       string `json:"alias"`
	Tokens      int64  `json:"tokens"`
	DaysWarned  uint32 `json:"days_warned"`
	DaysAtLimit uint32 `json:"days_at_limit"`
	Refused     int64  `json:"refused"`
	Degraded    int64  `json:"degraded"`
	Exhausted   int64  `json:"exhausted"`
}
