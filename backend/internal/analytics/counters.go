// The streaming counters of the days in progress (spec §6.8). Messages are counted into
// per-(day, chat) deltas held in memory; the flusher merges a delta into the stored sketches
// and empties it, so memory is bounded by what arrives between two flushes.

package analytics

import (
	"sync"
	"time"

	"homedeck-server/backend/internal/analytics/sketch"
	"homedeck-server/backend/internal/knowledge"
	"homedeck-server/backend/internal/store"
)

// More live deltas than this makes the next handler flush at once: a backfill across many
// years must not hold a delta per day until the timer fires.
const maxLiveDeltas = 512

type dayKey struct {
	day    time.Time // midnight UTC
	chatID int64
}

type dayDelta struct {
	cms                        *sketch.CountMin
	top                        *sketch.TopK
	authors                    *sketch.HyperLogLog
	messages, replies          uint64
	views, forwards, reactions int64
}

func newDayDelta() *dayDelta {
	return &dayDelta{cms: sketch.NewCountMin(), top: sketch.NewTopK(), authors: sketch.NewHyperLogLog()}
}

func (d *dayDelta) merge(other *dayDelta) error {
	if err := d.cms.Merge(other.cms); err != nil {
		return err
	}
	d.top.Merge(other.top)
	d.authors.Merge(other.authors)
	d.messages += other.messages
	d.replies += other.replies
	d.views += other.views
	d.forwards += other.forwards
	d.reactions += other.reactions

	return nil
}

type counters struct {
	mutex sync.Mutex
	days  map[dayKey]*dayDelta
}

func newCounters() *counters { return &counters{days: map[dayKey]*dayDelta{}} }

func number(value *int32) int64 {
	if value == nil {
		return 0
	}

	return int64(*value)
}

func (c *counters) observe(row store.AnalyticsMessage) {
	var terms []string
	if row.Text != nil {
		terms = knowledge.Terms(*row.Text)
	}
	key := dayKey{utcDay(row.Date), row.ChatID}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	delta := c.days[key]
	if delta == nil {
		delta = newDayDelta()
		c.days[key] = delta
	}
	delta.messages++
	if row.ReplyTo != nil {
		delta.replies++
	}
	delta.views += number(row.Views)
	delta.forwards += number(row.Forwards)
	delta.reactions += number(row.ReactionsTotal)
	if row.SenderID != nil {
		delta.authors.AddInt64(*row.SenderID)
	}
	for _, term := range terms {
		delta.cms.Add([]byte(term), 1)
		delta.top.Add(term, 1)
	}
}

func (c *counters) live() int {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	return len(c.days)
}

// takeAll hands every delta over and leaves the counters empty.
func (c *counters) takeAll() map[dayKey]*dayDelta {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	taken := c.days
	c.days = map[dayKey]*dayDelta{}

	return taken
}

// restore puts back a delta whose write failed, merged with whatever arrived meanwhile.
func (c *counters) restore(key dayKey, delta *dayDelta) error {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if newer := c.days[key]; newer != nil {
		return newer.merge(delta)
	}
	c.days[key] = delta

	return nil
}
