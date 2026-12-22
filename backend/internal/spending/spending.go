// Package spending is the guard of paid models: a daily token limit per alias, the ledger of
// usage and the state of the model chains.
package spending

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"homedeck-server/backend/internal/llm"
	"homedeck-server/backend/internal/platform"
	"homedeck-server/backend/internal/privacy"
	"homedeck-server/backend/internal/store"
)

const target = "spending"

// Ledger is where usage is counted.
type Ledger interface {
	UsedTokens(ctx context.Context, day, alias string) (uint64, error)
	AddUsage(ctx context.Context, record store.UsageRecord) error
	NoteChain(ctx context.Context, record store.ChainRecord) error
}

// LimitError says the day's limit is reached.
type LimitError struct {
	Alias       string
	Used, Limit uint64
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("the daily token limit of alias `%s` is reached: %d of %d", e.Alias, e.Used, e.Limit)
}

// Unwrap makes the refusal an llm.ErrRefused.
func (*LimitError) Unwrap() error { return llm.ErrRefused }

// UnreadableError refuses a paid call whose count cannot be read.
type UnreadableError struct{ Alias string }

func (e *UnreadableError) Error() string {
	return fmt.Sprintf("the day's token count of alias `%s` could not be read, so its paid call is refused", e.Alias)
}

// Unwrap makes the refusal an llm.ErrRefused.
func (*UnreadableError) Unwrap() error { return llm.ErrRefused }

// Guard is an llm.Spending.
type Guard struct {
	config platform.SpendingConfig
	zone   *time.Location
	ledger Ledger
}

// NewGuard counts days in zone.
func NewGuard(config platform.SpendingConfig, zone *time.Location, ledger Ledger) *Guard {
	return &Guard{config, zone, ledger}
}

// Day is the spending day of an instant.
func (g *Guard) Day(at time.Time) string { return at.In(g.zone).Format(time.DateOnly) }

// Admit refuses a paid call over the limit.
func (g *Guard) Admit(ctx context.Context, alias privacy.ModelAlias) error {
	if alias.IsLocal() {
		return nil
	}
	limit, limited := g.config.LimitFor(string(alias))
	if !limited {
		return nil
	}
	day := g.Day(time.Now())
	used, err := g.ledger.UsedTokens(ctx, day, string(alias))
	var refusal error
	reason := "limit_reached"
	switch {
	case err != nil:
		platform.Warn(ctx, target, "the day's token count could not be read",
			platform.F("alias", string(alias)), platform.F("error", err))
		refusal, reason = &UnreadableError{string(alias)}, "count_unreadable"
	case used < limit:
		return nil
	default:
		refusal = &LimitError{string(alias), used, limit}
	}
	platform.Warn(ctx, target, "a paid model call was refused",
		platform.F("alias", string(alias)), platform.F("reason", reason))
	g.note(ctx, day, alias, store.ChainRefused)

	return refusal
}

// RecordReply counts an answered call.
func (g *Guard) RecordReply(ctx context.Context, alias privacy.ModelAlias, facts llm.ReplyFacts) {
	day := g.Day(time.Now())
	err := g.ledger.AddUsage(ctx, store.UsageRecord{
		Day: day, Alias: string(alias), Model: facts.Model,
		TokensIn: facts.TokensIn, TokensOut: facts.TokensOut, Estimated: facts.Estimated,
	})
	if err != nil {
		platform.Warn(ctx, target, "a reply's tokens could not be counted",
			platform.F("alias", string(alias)), platform.F("error", err))
	}
	if alias.IsLocal() {
		return
	}
	outcome := store.ChainClean
	if facts.Fallbacks >= g.config.ExhaustedAfterFallbacks {
		outcome = store.ChainDegraded
	}
	g.note(ctx, day, alias, outcome)
}

// RecordFailure notes a chain that ran out.
func (g *Guard) RecordFailure(ctx context.Context, alias privacy.ModelAlias, status int) {
	ranOut := status == http.StatusTooManyRequests || (status >= 500 && status < 600)
	if alias.IsLocal() || !ranOut {
		return
	}
	g.note(ctx, g.Day(time.Now()), alias, store.ChainExhausted)
}

func (g *Guard) note(ctx context.Context, day string, alias privacy.ModelAlias, outcome store.ChainOutcome) {
	err := g.ledger.NoteChain(ctx, store.ChainRecord{Day: day, Alias: string(alias), Outcome: outcome})
	if err != nil {
		platform.Warn(ctx, target, "the model chain's state could not be noted",
			platform.F("alias", string(alias)), platform.F("error", err))
	}
}
