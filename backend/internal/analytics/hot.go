// Hot items (spec §6.8): for the last day, week and month ending now, every discussion,
// duplicate cluster and topic active in the window gets a score from knowledge.Score, and the
// scored list is stored in hot_items for the digest builder and /hot. Weights come from
// server.toml, or from the fit over the owner's feedback once there is enough of it.

package analytics

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"homedeck-server/backend/internal/bus"
	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/knowledge"
	"homedeck-server/backend/internal/platform"
	"homedeck-server/backend/internal/store"
)

const (
	defaultTrendPeriods = 8
	keepHotDays         = 3
	daySpan             = 24 * time.Hour
)

var errStopping = errors.New("the service is stopping")

// window is a period the hot items are computed for: from inclusive, to exclusive.
type window struct{ from, to time.Time }

func (w window) seconds() int64 { return max(w.to.Unix()-w.from.Unix(), 1) }

// days is the whole days, at least one: the grain of term_daily.
func (w window) days() int32 {
	return int32(max(min((w.seconds()+43_200)/86_400, math.MaxInt32), 1))
}

// candidate is something that may be hot.
type candidate struct {
	kind string // thread, dup_cluster or topic
	// id is the discussion, cluster or topic; chat is set for a discussion.
	chat, id int64
	chatIDs  []int64
	features knowledge.Features
	// terms are those whose deviation stands for the candidate's trend.
	terms []string
	label *string
	// members are a few messages that show what it is about, as [chat_id, msg_id].
	members [][2]int64
}

const (
	kindThread  = "thread"
	kindCluster = "dup_cluster"
	kindTopic   = "topic"
)

func (c candidate) itemID() string {
	if c.kind == kindThread {
		return fmt.Sprintf("%d:%d", c.chat, c.id)
	}

	return strconv.FormatInt(c.id, 10)
}

type scored struct {
	candidate candidate
	score     float64
}

func windowsFor(job contract.PeriodJob, now time.Time) []window {
	if job.From == nil && job.To == nil {
		var windows []window
		for _, days := range []time.Duration{1, 7, 30} {
			windows = append(windows, window{now.Add(-days * daySpan), now})
		}

		return windows
	}
	to := now
	if job.To != nil {
		to = job.To.Time
	}
	from := to.Add(-7 * daySpan)
	if job.From != nil {
		from = job.From.Time
	}
	if !from.Before(to) {
		return nil
	}

	return []window{{from, to}}
}

// weights are the fitted ones when feedback produced some, else those of server.toml.
func (h *jobHandler) weights(ctx context.Context) (knowledge.Weights, knowledge.Penalties, error) {
	penalties := knowledge.Penalties{
		Spam: h.hot.Penalties.Spam, Service: h.hot.Penalties.Service, StickersOnly: h.hot.Penalties.StickersOnly,
	}
	var stored json.RawMessage
	found, err := h.store.Setting(ctx, store.SettingHotWeightsFitted, &stored)
	if err != nil {
		return knowledge.Weights{}, penalties, err
	}
	var fitted knowledge.Weights
	if found && contract.Unmarshal(stored, &fitted) == nil {
		return fitted, penalties, nil
	}

	return configuredWeights(h.hot.Weights), penalties, nil
}

func configuredWeights(w platform.HotWeights) knowledge.Weights {
	return knowledge.Weights{
		Msgs: w.Msgs, Authors: w.Authors, Replies: w.Replies, Views: w.Views, Forwards: w.Forwards,
		Reactions: w.Reactions, Spread: w.Spread, Trend: w.Trend, Relevance: w.Relevance,
	}
}

func (h *jobHandler) runHot(ctx context.Context, job contract.PeriodJob, delivery *bus.Delivery) error {
	windows := windowsFor(job, time.Now().UTC().Truncate(time.Second))
	h.refit(ctx)
	weights, penalties, err := h.weights(ctx)
	if err != nil {
		return err
	}
	periods := int(h.hot.TrendWeeks)
	if periods == 0 {
		periods = defaultTrendPeriods
	}
	items := 0
	for _, current := range windows {
		err := platform.Process(ctx, platform.LevelDebug, "analytics.hot_window", func(ctx context.Context) error {
			list, err := h.scoreWindow(ctx, current, periods, weights, penalties)
			if err != nil {
				return err
			}
			if err := h.replace(ctx, current, list); err != nil {
				return err
			}
			platform.Note(ctx, "items", len(list))
			items += len(list)

			return nil
		}, platform.F("days", current.days()))
		if err != nil {
			return err
		}
		delivery.InProgress(ctx)
	}
	pruned, err := h.store.PruneHotItems(ctx, keepHotDays)
	if err != nil {
		return err
	}
	platform.Note(ctx, "items", items)
	platform.Note(ctx, "pruned", pruned)

	return nil
}

func (h *jobHandler) scoreWindow(
	ctx context.Context, current window, periods int, weights knowledge.Weights, penalties knowledge.Penalties,
) ([]scored, error) {
	candidates, err := h.candidates(ctx, current)
	if err != nil {
		return nil, err
	}
	list := make([]scored, 0, len(candidates))
	for _, item := range candidates {
		if h.stop.Err() != nil {
			return nil, errStopping
		}
		if err := h.enrich(ctx, current, periods, &item); err != nil {
			return nil, err
		}
		score := knowledge.Score(item.features, weights, penalties)
		if !math.IsNaN(score) && !math.IsInf(score, 0) {
			list = append(list, scored{item, score})
		}
	}
	slices.SortStableFunc(list, func(a, b scored) int { return cmp.Compare(b.score, a.score) })

	return list, nil
}

// orEmpty keeps an empty list from being written as null.
func orEmpty[T any](values []T) []T {
	if values == nil {
		return []T{}
	}

	return values
}

func (h *jobHandler) replace(ctx context.Context, current window, list []scored) error {
	items := make([]store.HotItem, 0, len(list))
	for _, entry := range list {
		item := entry.candidate
		features, err := contract.Marshal(map[string]any{
			"features": item.features,
			"chat_ids": orEmpty(item.chatIDs),
			"members":  orEmpty(item.members),
			"label":    item.label,
			"terms":    orEmpty(item.terms),
		})
		if err != nil {
			return fmt.Errorf("encode a hot item: %w", err)
		}
		items = append(items, store.HotItem{
			Type: item.kind, ID: item.itemID(), Score: entry.score, Features: features,
		})
	}

	return h.store.ReplaceHotItems(ctx, current.from, current.to, items)
}
