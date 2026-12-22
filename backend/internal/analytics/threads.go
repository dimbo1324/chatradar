// Discussions (spec §6.8), assigned one message at a time: a reply joins the message it
// answers, all messages of a forum topic are one discussion, and a message with neither joins
// the one before it in the chat when the same sender wrote that one at most three minutes
// earlier. A discussion's id is the id of its earliest message; service messages stand alone.
// Replies that arrived before the message they answer are pulled in too.

package analytics

import (
	"context"
	"slices"

	"homedeck-server/backend/internal/store"
)

const threadGapSeconds = 3 * 60

func sameConversation(previous store.PreviousMessage, row store.AnalyticsMessage) bool {
	gap := row.Date.Unix() - previous.Date.Unix()

	return previous.SenderID != nil && same(previous.SenderID, row.SenderID) &&
		max(gap, -gap) <= threadGapSeconds
}

// relatedRoots are the discussions the message ties together, itself included.
func relatedRoots(ctx context.Context, tx *store.AnalyticsTx, row store.AnalyticsMessage) ([]int64, error) {
	roots := []int64{row.MsgID}
	add := func(root *int64, err error) error {
		if root != nil {
			roots = append(roots, *root)
		}

		return err
	}
	if err := add(row.ThreadID, nil); err != nil {
		return nil, err
	}
	if row.ReplyTo != nil {
		if err := add(tx.ThreadOfMessage(ctx, row.ChatID, *row.ReplyTo)); err != nil {
			return nil, err
		}
	}
	if row.TopicID != nil {
		if err := add(tx.TopicThread(ctx, row.ChatID, *row.TopicID, row.MsgID)); err != nil {
			return nil, err
		}
	}
	if row.ReplyTo == nil && row.TopicID == nil {
		before, err := tx.MessageBefore(ctx, row.ChatID, row.MsgID)
		if err != nil {
			return nil, err
		}
		if before != nil && sameConversation(*before, row) {
			roots = append(roots, before.Root)
		}
	}
	children, err := tx.ReplyThreads(ctx, row.ChatID, row.MsgID)
	if err != nil {
		return nil, err
	}

	return append(roots, children...), nil
}

func assignThread(ctx context.Context, tx *store.AnalyticsTx, row store.AnalyticsMessage) error {
	if row.DeletedAt != nil {
		return nil
	}
	if row.Service != nil {
		return tx.SetThreadID(ctx, row, row.MsgID)
	}
	roots, err := relatedRoots(ctx, tx, row)
	if err != nil {
		return err
	}
	slices.Sort(roots)
	roots = slices.Compact(roots)
	root := roots[0]
	merged := false
	for _, old := range roots[1:] {
		moved, err := tx.RelabelThread(ctx, row.ChatID, old, root)
		if err != nil {
			return err
		}
		merged = merged || moved
	}
	if err := tx.SetThreadID(ctx, row, root); err != nil {
		return err
	}
	previous, err := tx.MemberThread(ctx, row.ChatID, row.MsgID)
	if err != nil {
		return err
	}
	added, err := tx.PutMember(ctx, row.ChatID, root, row.MsgID)
	if err != nil {
		return err
	}
	rebuild := merged || (added != nil && !*added)
	if !merged && added != nil && *added {
		appended, err := tx.AppendToThread(ctx, row, root)
		if err != nil {
			return err
		}
		rebuild = !appended
	}
	if rebuild {
		if err := tx.RefreshThread(ctx, row.ChatID, root); err != nil {
			return err
		}
	}
	if previous != nil && *previous != root {
		return tx.RefreshThread(ctx, row.ChatID, *previous)
	}

	return nil
}

// removeFromThreads takes deleted messages out of the counts; they keep their thread_id, so
// the replies to them stay in the discussion.
func removeFromThreads(ctx context.Context, tx *store.AnalyticsTx, chatID int64, msgIDs []int64) error {
	for _, msgID := range msgIDs {
		threadID, err := tx.DropMember(ctx, chatID, msgID)
		if err != nil {
			return err
		}
		if threadID == nil {
			continue
		}
		if err := tx.RefreshThread(ctx, chatID, *threadID); err != nil {
			return err
		}
	}

	return nil
}
