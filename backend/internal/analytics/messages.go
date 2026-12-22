// The MSG consumer (analytics-msg): msg.ingested, msg.edited and msg.deleted.
//
// Duplicates and discussions are upserts guarded by their own rows, so a redelivery changes
// nothing. The counters are the one effect that is not: they are added last, after every write
// succeeded, and only for an event id event_dedup has not seen.

package analytics

import (
	"context"
	"strings"
	"sync"

	"homedeck-server/backend/internal/bus"
	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/store"
)

// chatLocks handles one chat's messages one at a time, so that a reply is never attached
// before the message it answers.
type chatLocks struct {
	mutex sync.Mutex
	locks map[int64]*sync.Mutex
}

func newChatLocks() *chatLocks { return &chatLocks{locks: map[int64]*sync.Mutex{}} }

// lock returns the unlock.
func (c *chatLocks) lock(chatID int64) func() {
	c.mutex.Lock()
	lock := c.locks[chatID]
	if lock == nil {
		lock = &sync.Mutex{}
		c.locks[chatID] = lock
	}
	c.mutex.Unlock()
	lock.Lock()

	return lock.Unlock
}

type messageHandler struct {
	store    *store.Store
	counters *counters
	flusher  *flusher
	locks    *chatLocks
	// dups guards clusters, which span chats.
	dups sync.Mutex
}

// handle answers with a retryable error for everything but a payload that does not parse.
func (h *messageHandler) handle(ctx context.Context, delivery *bus.Delivery) error {
	switch {
	case strings.HasPrefix(delivery.Subject, "msg.ingested."):
		envelope, err := bus.Envelope[contract.MsgIngested](delivery)
		if err != nil {
			return err
		}

		return bus.Retry(h.ingested(ctx, envelope.ID, envelope.Payload))
	case strings.HasPrefix(delivery.Subject, "msg.edited."):
		envelope, err := bus.Envelope[contract.MsgEdited](delivery)
		if err != nil {
			return err
		}

		return bus.Retry(h.edited(ctx, envelope.Payload))
	case strings.HasPrefix(delivery.Subject, "msg.deleted."):
		envelope, err := bus.Envelope[contract.MsgDeleted](delivery)
		if err != nil {
			return err
		}

		return bus.Retry(h.deleted(ctx, envelope.Payload))
	default:
		return nil
	}
}

func (h *messageHandler) ingested(ctx context.Context, eventID string, event contract.MsgIngested) error {
	defer h.locks.lock(event.ChatID)()
	row, err := h.store.AnalyticsMessageAt(ctx, event.ChatID, event.MsgID, event.Date.Time)
	if err != nil || row == nil || !row.Countable() {
		return err
	}
	if err := h.syncDups(ctx, *row); err != nil {
		return err
	}
	err = h.store.InAnalyticsTx(ctx, func(tx *store.AnalyticsTx) error { return assignThread(ctx, tx, *row) })
	if err != nil {
		return err
	}
	first, err := h.store.FirstTime(ctx, contract.ConsumerAnalyticsMsg, eventID)
	if err != nil {
		return err
	}
	if first {
		h.counters.observe(*row)
	}
	h.flusher.flushIfCrowded(ctx)

	return nil
}

func (h *messageHandler) edited(ctx context.Context, event contract.MsgEdited) error {
	defer h.locks.lock(event.ChatID)()
	row, err := h.store.AnalyticsMessageAt(ctx, event.ChatID, event.MsgID, event.Date.Time)
	if err != nil || row == nil {
		return err
	}

	return h.syncDups(ctx, *row)
}

func (h *messageHandler) deleted(ctx context.Context, event contract.MsgDeleted) error {
	defer h.locks.lock(event.ChatID)()
	if err := h.removeDups(ctx, event.ChatID, event.MsgIDs); err != nil {
		return err
	}

	return h.store.InAnalyticsTx(ctx, func(tx *store.AnalyticsTx) error {
		return removeFromThreads(ctx, tx, event.ChatID, event.MsgIDs)
	})
}
