package knowledge

// How hot a candidate is, and how the items of a digest are kept diverse. A trend is a
// deviation from the chat's own norm: "bank" in a banking chat is not hot every week.

import (
	"math"
	"slices"
)

// Features of a candidate.
type Features struct {
	Msgs      float64 `json:"msgs"`
	Authors   float64 `json:"authors"`
	Replies   float64 `json:"replies"`
	Views     float64 `json:"views"`
	Forwards  float64 `json:"forwards"`
	Reactions float64 `json:"reactions"`
	// Chats counts the distinct chats the candidate appears in.
	Chats  float64 `json:"chats"`
	ZTrend float64 `json:"z_trend"`
	// Relevance is the best one to the interests profile, 0..1.
	Relevance    float64 `json:"relevance"`
	Spam         bool    `json:"spam"`
	Service      bool    `json:"service"`
	StickersOnly bool    `json:"stickers_only"`
}

// Weights of the score.
type Weights struct {
	Msgs      float64 `json:"msgs" toml:"msgs"`
	Authors   float64 `json:"authors" toml:"authors"`
	Replies   float64 `json:"replies" toml:"replies"`
	Views     float64 `json:"views" toml:"views"`
	Forwards  float64 `json:"forwards" toml:"forwards"`
	Reactions float64 `json:"reactions" toml:"reactions"`
	Spread    float64 `json:"spread" toml:"spread"`
	Trend     float64 `json:"trend" toml:"trend"`
	Relevance float64 `json:"relevance" toml:"relevance"`
}

// Penalties are subtracted from the score.
type Penalties struct {
	Spam         float64 `json:"spam" toml:"spam"`
	Service      float64 `json:"service" toml:"service"`
	StickersOnly float64 `json:"stickers_only" toml:"stickers_only"`
}

// Spread counts more chats with diminishing returns; one chat is no spread.
func Spread(chats float64) float64 {
	if chats <= 1 {
		return 0
	}
	return math.Log(chats)
}

// atLeastZero turns NaN into 0, which math.Max would not.
func atLeastZero(x float64) float64 {
	if x > 0 {
		return x
	}
	return 0
}

func clampUnit(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}

func ln1p(x float64) float64 { return math.Log1p(atLeastZero(x)) }

// FeatureVector is the features in the order of the weights, for fitting them from feedback.
func FeatureVector(f Features) [9]float64 {
	return [9]float64{
		ln1p(f.Msgs),
		ln1p(f.Authors),
		ln1p(f.Replies),
		ln1p(f.Views) / 10,
		ln1p(f.Forwards),
		ln1p(f.Reactions),
		Spread(f.Chats),
		atLeastZero(f.ZTrend),
		clampUnit(f.Relevance),
	}
}

// Score of a candidate.
func Score(f Features, w Weights, p Penalties) float64 {
	v := FeatureVector(f)
	// float64() keeps the compiler from fusing multiply and add, which changes the last bit.
	total := float64(w.Msgs*v[0]) +
		float64(w.Authors*v[1]) +
		float64(w.Replies*v[2]) +
		float64(w.Views*ln1p(f.Views))/10 +
		float64(w.Forwards*v[4]) +
		float64(w.Reactions*v[5]) +
		float64(w.Spread*v[6]) +
		float64(w.Trend*v[7]) +
		float64(w.Relevance*v[8])
	if f.Spam {
		total -= p.Spam
	}
	if f.Service {
		total -= p.Service
	}
	if f.StickersOnly {
		total -= p.StickersOnly
	}
	return total
}

// ZScore is (current - mean) / (std + 1) over the previous periods; 0 without history.
func ZScore(current float64, history []float64) float64 {
	if len(history) == 0 {
		return 0
	}
	n := float64(len(history))
	sum := 0.0
	for _, x := range history {
		sum += x
	}
	mean := sum / n
	squares := 0.0
	for _, x := range history {
		squares += float64((x - mean) * (x - mean))
	}
	return (current - mean) / (math.Sqrt(squares/n) + 1)
}

// MMRCandidate is a candidate for selection. A nil Embedding is never "similar".
type MMRCandidate struct {
	Score     float64
	Embedding []float32
	ChatIDs   []int64
}

// MMR picks up to topN candidates by Maximal Marginal Relevance, at most maxPerChat from one
// chat. Scores are min-max normalised first, so lambda means the same on every scale. It
// returns indices into candidates, in pick order.
func MMR(candidates []MMRCandidate, lambda float64, topN, maxPerChat int) []int {
	low, high := math.Inf(1), math.Inf(-1)
	for _, c := range candidates {
		if c.Score < low {
			low = c.Score
		}
		if c.Score > high {
			high = c.Score
		}
	}
	span := 1.0
	if high > low {
		span = high - low
	}
	var picked []int
	perChat := map[int64]int{}
	overQuota := func(chat int64) bool { return perChat[chat] >= maxPerChat }
	for len(picked) < topN {
		best, bestValue := -1, 0.0
		for index, candidate := range candidates {
			if slices.Contains(picked, index) || slices.ContainsFunc(candidate.ChatIDs, overQuota) {
				continue
			}
			similarity := 0.0
			for _, other := range picked {
				if candidate.Embedding == nil || candidates[other].Embedding == nil {
					continue
				}
				if s := cosine(candidate.Embedding, candidates[other].Embedding); s > similarity {
					similarity = s
				}
			}
			relevance := (candidate.Score - low) / span
			value := float64(lambda*relevance) - float64((1-lambda)*similarity)
			if best < 0 || value > bestValue {
				best, bestValue = index, value
			}
		}
		if best < 0 {
			break
		}
		for _, chat := range candidates[best].ChatIDs {
			perChat[chat]++
		}
		picked = append(picked, best)
	}
	return picked
}

func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range min(len(a), len(b)) {
		x, y := float64(a[i]), float64(b[i])
		dot += float64(x * y)
		na += float64(x * x)
		nb += float64(y * y)
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
