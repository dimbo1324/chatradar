// Fitting the hot-score weights to the owner's verdicts (spec §6.8, stage 5): logistic
// regression by plain gradient descent with L2 on the features each digest item stored. The
// fit is standardised, mapped back to the features' own scale, clamped to non-negative and
// rescaled to the total of the configured weights so the penalties keep their meaning. A fit
// that does not converge, or has too little to learn from, changes nothing.
//
// The float64() conversions keep the compiler from fusing multiply and add.

package analytics

import (
	"context"
	"encoding/json"
	"math"

	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/knowledge"
	"homedeck-server/backend/internal/platform"
	"homedeck-server/backend/internal/store"
)

const (
	minVerdicts   = 30
	minPerClass   = 5
	dimensions    = 9
	learningRate  = 0.2
	regularise    = 0.01
	maxIterations = 5000
	tolerance     = 1e-9
)

type vector = [dimensions]float64

type sample struct {
	x     vector
	liked bool
}

// refit stores new weights when the verdicts support them; a failure keeps the current ones.
func (h *jobHandler) refit(ctx context.Context) {
	updated := 0
	err := platform.Process(ctx, platform.LevelDebug, "analytics.hot_fit", func(ctx context.Context) error {
		rows, err := h.store.DigestVerdicts(ctx)
		if err != nil {
			return err
		}
		var samples []sample
		for _, row := range rows {
			if found, ok := sampleOf(row); ok {
				samples = append(samples, found)
			}
		}
		if len(samples) < minVerdicts {
			platform.Note(ctx, "verdicts", len(samples))
			platform.Skipped(ctx)

			return nil
		}
		total := configuredWeights(h.hot.Weights)
		weights, ok := fit(samples, total.Msgs+total.Authors+total.Replies+total.Views+total.Forwards+
			total.Reactions+total.Spread+total.Trend+total.Relevance)
		if !ok {
			platform.Note(ctx, "converged", false)
			platform.Info(ctx, target, "the weight fit did not converge; keeping the current weights")

			return nil
		}
		if err := h.store.SetSetting(ctx, store.SettingHotWeightsFitted, weights); err != nil {
			return err
		}
		updated = len(samples)
		platform.Note(ctx, "verdicts", updated)

		return nil
	})
	if err != nil {
		platform.Warn(ctx, target, "fitting the hot weights failed; keeping the current weights",
			platform.F("error", err))
	}
	if updated > 0 {
		platform.Note(ctx, "refit_verdicts", updated)
	}
}

// sampleOf reads the features the digest stored for the judged item.
func sampleOf(row store.Feedback) (sample, bool) {
	var items []map[string]json.RawMessage
	if json.Unmarshal(row.Items, &items) != nil {
		return sample{}, false
	}
	for _, item := range items {
		var number int64
		if json.Unmarshal(item["no"], &number) != nil || number != int64(row.ItemNo) {
			continue
		}
		var features knowledge.Features
		if item["features"] == nil || contract.Unmarshal(item["features"], &features) != nil {
			return sample{}, false
		}

		return sample{knowledge.FeatureVector(features), row.Verdict == "up"}, true
	}

	return sample{}, false
}

// fit scales the weights to sum to targetTotal; false when the data cannot support a fit.
func fit(samples []sample, targetTotal float64) (knowledge.Weights, bool) {
	var none knowledge.Weights
	liked := 0
	for _, s := range samples {
		if s.liked {
			liked++
		}
	}
	if liked < minPerClass || len(samples)-liked < minPerClass || targetTotal <= 0 {
		return none, false
	}
	n := float64(len(samples))

	var mean, deviation vector
	for _, s := range samples {
		for j := range mean {
			mean[j] += s.x[j] / n
		}
	}
	for _, s := range samples {
		for j := range deviation {
			d := s.x[j] - mean[j]
			deviation[j] += float64(d*d) / n
		}
	}
	for j := range deviation {
		deviation[j] = math.Sqrt(deviation[j])
	}
	active := func(j int) bool { return deviation[j] > 1e-9 }
	standardised := make([]vector, len(samples))
	for index, s := range samples {
		for j := range mean {
			if active(j) {
				standardised[index][j] = (s.x[j] - mean[j]) / deviation[j]
			}
		}
	}

	weights, converged := descend(samples, standardised)
	if !converged {
		return none, false
	}
	var raw vector
	total := 0.0
	for j := range raw {
		if active(j) {
			raw[j] = max(weights[j]/deviation[j], 0)
		}
		total += raw[j]
	}
	if math.IsNaN(total) || math.IsInf(total, 0) || total < 1e-9 {
		return none, false
	}
	for j := range raw {
		raw[j] = float64(raw[j]*targetTotal) / total
	}

	return knowledge.Weights{
		Msgs: raw[0], Authors: raw[1], Replies: raw[2], Views: raw[3], Forwards: raw[4],
		Reactions: raw[5], Spread: raw[6], Trend: raw[7], Relevance: raw[8],
	}, true
}

func descend(samples []sample, standardised []vector) (weights vector, converged bool) {
	n := float64(len(samples))
	bias, previous := 0.0, math.Inf(1)
	for range maxIterations {
		var gradient vector
		gradientBias, loss := 0.0, 0.0
		for index, z := range standardised {
			want := 0.0
			if samples[index].liked {
				want = 1
			}
			sum := 0.0
			for j := range weights {
				sum += float64(weights[j] * z[j])
			}
			logit := bias + sum
			p := 1 / (1 + math.Exp(-logit))
			loss -= float64(want*math.Log(max(p, 1e-12))) + float64((1-want)*math.Log(max(1-p, 1e-12)))
			miss := p - want
			gradientBias += miss
			for j := range gradient {
				gradient[j] += float64(miss * z[j])
			}
		}
		squares := 0.0
		for _, w := range weights {
			squares += float64(w * w)
		}
		loss = loss/n + float64(0.5*regularise*squares)
		if math.IsNaN(loss) || math.IsInf(loss, 0) {
			return weights, false
		}
		for j := range weights {
			weights[j] -= float64(learningRate * (gradient[j]/n + float64(regularise*weights[j])))
		}
		bias -= float64(learningRate*gradientBias) / n
		if math.Abs(previous-loss) < tolerance {
			return weights, true
		}
		previous = loss
	}

	return weights, false
}
