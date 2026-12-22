// A trend is a deviation from the candidate's own norm (spec §6.8), z = (count - mean) /
// (std + 1) against the previous equal periods.

package analytics

import (
	"context"
	"math"
	"time"

	"homedeck-server/backend/internal/knowledge"
)

// termZ is the strongest deviation among the terms, counted in term_daily over the chats. The
// grain is whole days, so the window's length is rounded to days.
func (h *jobHandler) termZ(
	ctx context.Context, chatIDs []int64, terms []string, current window, periods int,
) (float64, error) {
	if len(terms) == 0 || len(chatIDs) == 0 {
		return 0, nil
	}
	length := current.days()
	span := int32(min(int64(periods+1)*int64(length), math.MaxInt32))
	rows, err := h.store.TermBuckets(ctx, chatIDs, terms, utcDay(current.to), length, span)
	if err != nil {
		return 0, err
	}
	// Per term, the current period at index 0 and each earlier one after it.
	series := map[string][]float64{}
	for _, row := range rows {
		if row.Bucket < 0 || int(row.Bucket) > periods {
			continue
		}
		if series[row.Term] == nil {
			series[row.Term] = make([]float64, periods+1)
		}
		series[row.Term][row.Bucket] = float64(row.Total)
	}
	strongest := 0.0
	for _, counts := range series {
		strongest = max(strongest, knowledge.ZScore(counts[0], counts[1:]))
	}

	return strongest, nil
}

// clusterZ is a cluster's copies in the window against those in each of the previous periods.
func (h *jobHandler) clusterZ(
	ctx context.Context, clusterID int64, copies float64, current window, periods int,
) (float64, error) {
	length := current.seconds()
	earliest := time.Unix(current.from.Unix()-int64(periods)*length, int64(current.from.Nanosecond()))
	rows, err := h.store.ClusterBuckets(ctx, clusterID, current.from, float64(length), earliest)
	if err != nil {
		return 0, err
	}
	history := make([]float64, periods)
	for _, row := range rows {
		if row.Bucket >= 0 && int(row.Bucket) < periods {
			history[row.Bucket] = float64(row.Total)
		}
	}

	return knowledge.ZScore(copies, history), nil
}
