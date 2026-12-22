package store

import (
	"context"
	"fmt"
	"math"
)

// The ledger of model spending. Days are written as YYYY-MM-DD.

// UsageRecord is one answered call.
type UsageRecord struct {
	Day, Alias, Model   string
	TokensIn, TokensOut uint64
	Estimated           bool
}

// ChainOutcome is what happened to a chain of models.
type ChainOutcome int

// The outcomes.
const (
	ChainRefused ChainOutcome = iota
	ChainDegraded
	ChainExhausted
	ChainClean
)

// ChainRecord is one event of a chain.
type ChainRecord struct {
	Day, Alias string
	Outcome    ChainOutcome
}

func clampTokens(tokens uint64) int64 { return int64(min(tokens, math.MaxInt64)) }

// UsedTokens is what an alias used on a day.
func (s *Store) UsedTokens(ctx context.Context, day, alias string) (uint64, error) {
	var used int64
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(tokens_in + tokens_out), 0)::bigint FROM model_spending
		WHERE day = $1::text::date AND alias = $2`, day, alias).Scan(&used)
	if err != nil {
		return 0, fmt.Errorf("database: %w", err)
	}

	return uint64(max(used, 0)), nil
}

// AddUsage counts a call.
func (s *Store) AddUsage(ctx context.Context, record UsageRecord) error {
	estimatedCalls, estimatedTokens := 0, int64(0)
	if record.Estimated {
		estimatedCalls = 1
		estimatedTokens = clampTokens(min(record.TokensIn, math.MaxInt64) + min(record.TokensOut, math.MaxInt64))
	}
	_, err := s.exec(ctx, `INSERT INTO model_spending
			(day, alias, model, calls, tokens_in, tokens_out, estimated_calls, estimated_tokens)
		VALUES ($1::text::date, $2, $3, 1, $4, $5, $6, $7)
		ON CONFLICT (day, alias, model) DO UPDATE SET
			calls = model_spending.calls + 1,
			tokens_in = model_spending.tokens_in + EXCLUDED.tokens_in,
			tokens_out = model_spending.tokens_out + EXCLUDED.tokens_out,
			estimated_calls = model_spending.estimated_calls + EXCLUDED.estimated_calls,
			estimated_tokens = model_spending.estimated_tokens + EXCLUDED.estimated_tokens,
			updated_at = now()`,
		record.Day, record.Alias, record.Model,
		clampTokens(record.TokensIn), clampTokens(record.TokensOut), estimatedCalls, estimatedTokens)

	return err
}

// NoteChain counts an event of a chain.
func (s *Store) NoteChain(ctx context.Context, record ChainRecord) error {
	one := func(wanted ChainOutcome) int {
		if record.Outcome == wanted {
			return 1
		}

		return 0
	}
	_, err := s.exec(ctx, `INSERT INTO model_chain_days
			(day, alias, refused, degraded, exhausted, clean,
			last_refused_at, last_degraded_at, last_exhausted_at, last_clean_at)
		VALUES ($1::text::date, $2, $3::bigint, $4::bigint, $5::bigint, $6::bigint,
			CASE WHEN $3::bigint > 0 THEN now() END, CASE WHEN $4::bigint > 0 THEN now() END,
			CASE WHEN $5::bigint > 0 THEN now() END, CASE WHEN $6::bigint > 0 THEN now() END)
		ON CONFLICT (day, alias) DO UPDATE SET
			refused = model_chain_days.refused + EXCLUDED.refused,
			degraded = model_chain_days.degraded + EXCLUDED.degraded,
			exhausted = model_chain_days.exhausted + EXCLUDED.exhausted,
			clean = model_chain_days.clean + EXCLUDED.clean,
			last_refused_at = COALESCE(EXCLUDED.last_refused_at, model_chain_days.last_refused_at),
			last_degraded_at = COALESCE(EXCLUDED.last_degraded_at, model_chain_days.last_degraded_at),
			last_exhausted_at = COALESCE(EXCLUDED.last_exhausted_at, model_chain_days.last_exhausted_at),
			last_clean_at = COALESCE(EXCLUDED.last_clean_at, model_chain_days.last_clean_at)`,
		record.Day, record.Alias,
		one(ChainRefused), one(ChainDegraded), one(ChainExhausted), one(ChainClean))

	return err
}
