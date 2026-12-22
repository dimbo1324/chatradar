// The three kinds of candidate (spec §6.8), each aggregated over the messages inside the
// window (the store keeps the most active few hundred), and what is too costly to aggregate
// for all of them: relevance, trend, a cluster's replies, a topic's authors and a few members.

package analytics

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"homedeck-server/backend/internal/analytics/sketch"
	"homedeck-server/backend/internal/knowledge"
	"homedeck-server/backend/internal/store"
)

const (
	perKindLimit  = 150
	trendTerms    = 5
	sampleTexts   = 40
	sampleMembers = 8
)

func baseFeatures(msgs, authors, replies, views, forwards, reactions int64, chats int) knowledge.Features {
	return knowledge.Features{
		Msgs: float64(msgs), Authors: float64(authors), Replies: float64(replies), Views: float64(views),
		Forwards: float64(forwards), Reactions: float64(reactions), Chats: float64(chats),
	}
}

func (h *jobHandler) candidates(ctx context.Context, current window) ([]candidate, error) {
	threads, err := h.store.HotThreads(ctx, current.from, current.to, perKindLimit)
	if err != nil {
		return nil, err
	}
	clusters, err := h.store.HotClusters(ctx, current.from, current.to, perKindLimit)
	if err != nil {
		return nil, err
	}
	topics, err := h.store.HotTopics(ctx, current.from, current.to, perKindLimit)
	if err != nil {
		return nil, err
	}
	out := make([]candidate, 0, len(threads)+len(clusters)+len(topics))
	for _, row := range threads {
		features := baseFeatures(row.Msgs, row.Authors, row.Replies, row.Views, row.Forwards, row.Reactions, 1)
		features.Spam = row.Authors <= 1 && row.Repeats >= 3
		features.StickersOnly = row.Msgs > 0 && row.Stickers == row.Msgs
		out = append(out, candidate{
			kind: kindThread, chat: row.ChatID, id: row.ThreadID, chatIDs: []int64{row.ChatID}, features: features,
		})
	}
	for _, row := range clusters {
		features := baseFeatures(row.Msgs, row.Authors, 0, row.Views, row.Forwards, row.Reactions, len(row.ChatIDs))
		features.Spam = row.Authors <= 1 && row.Msgs >= 3
		out = append(out, candidate{kind: kindCluster, id: row.ClusterID, chatIDs: row.ChatIDs, features: features})
	}
	for _, row := range topics {
		features := baseFeatures(row.Msgs, 0, row.Replies, row.Views, row.Forwards, row.Reactions, len(row.ChatIDs))
		features.Service = row.Services*2 > row.Msgs
		features.StickersOnly = row.Stickers == row.Msgs
		var terms []string
		for _, keyword := range row.Keywords[:min(len(row.Keywords), trendTerms)] {
			if key := knowledge.SearchKey(keyword); key != "" {
				terms = append(terms, key)
			}
		}
		out = append(out, candidate{
			kind: kindTopic, id: row.TopicID, chatIDs: row.ChatIDs, features: features,
			terms: terms, label: &row.Label,
		})
	}

	return out, nil
}

func pairs(members []store.HotMember) [][2]int64 {
	out := make([][2]int64, len(members))
	for index, member := range members {
		out[index] = [2]int64{member.ChatID, member.MsgID}
	}

	return out
}

func (h *jobHandler) enrich(ctx context.Context, current window, periods int, item *candidate) error {
	switch item.kind {
	case kindThread:
		return h.enrichThread(ctx, current, periods, item)
	case kindCluster:
		return h.enrichCluster(ctx, current, periods, item)
	default:
		return h.enrichTopic(ctx, current, periods, item)
	}
}

func (h *jobHandler) enrichThread(ctx context.Context, current window, periods int, item *candidate) (err error) {
	if item.features.Relevance, err = h.store.ThreadRelevance(ctx, item.chat, item.id); err != nil {
		return err
	}
	texts, err := h.store.ThreadTexts(ctx, item.chat, item.id, current.from, current.to, sampleTexts)
	if err != nil {
		return err
	}
	item.terms = topTerms(texts)
	if item.features.ZTrend, err = h.termZ(ctx, item.chatIDs, item.terms, current, periods); err != nil {
		return err
	}
	members, err := h.store.ThreadMembersTop(ctx, item.chat, item.id, current.from, current.to, sampleMembers)
	item.members = pairs(members)

	return err
}

func (h *jobHandler) enrichCluster(ctx context.Context, current window, periods int, item *candidate) (err error) {
	if item.features.Relevance, err = h.store.ClusterRelevance(ctx, item.id); err != nil {
		return err
	}
	replies, err := h.store.ClusterReplies(ctx, item.id, current.from, current.to)
	if err != nil {
		return err
	}
	item.features.Replies = float64(replies)
	if item.features.ZTrend, err = h.clusterZ(ctx, item.id, item.features.Msgs, current, periods); err != nil {
		return err
	}
	members, err := h.store.ClusterMembersTop(ctx, item.id, current.from, current.to, sampleMembers)
	item.members = pairs(members)

	return err
}

func (h *jobHandler) enrichTopic(ctx context.Context, current window, periods int, item *candidate) (err error) {
	if item.features.Relevance, err = h.store.TopicRelevance(ctx, item.id); err != nil {
		return err
	}
	// A HyperLogLog over a stream of senders, so a huge topic costs no sort.
	senders, err := h.store.TopicSenders(ctx, item.id, current.from, current.to)
	if err != nil {
		return err
	}
	authors := sketch.NewHyperLogLog()
	for _, sender := range senders {
		authors.AddInt64(sender)
	}
	item.features.Authors = float64(authors.Estimate())
	if item.features.ZTrend, err = h.termZ(ctx, item.chatIDs, item.terms, current, periods); err != nil {
		return err
	}
	members, err := h.store.TopicMembersTop(ctx, item.id, current.from, current.to, sampleMembers)
	item.members = pairs(members)

	return err
}

// topTerms are the most frequent terms of a discussion's texts, longer phrases first among
// equals.
func topTerms(texts []string) []string {
	counts := map[string]int{}
	for _, text := range texts {
		for _, term := range knowledge.Terms(text) {
			counts[term]++
		}
	}
	ranked := make([]string, 0, len(counts))
	for term := range counts {
		ranked = append(ranked, term)
	}
	slices.SortFunc(ranked, func(a, b string) int {
		return cmp.Or(
			cmp.Compare(counts[b], counts[a]),
			cmp.Compare(strings.Count(b, " "), strings.Count(a, " ")),
			strings.Compare(a, b),
		)
	})

	return ranked[:min(len(ranked), trendTerms)]
}
