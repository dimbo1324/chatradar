// Space-Saving (Metwally et al.) with K = 1000 slots: when the summary is full, a new term
// takes over the slot of the smallest one and inherits its count as its error bound.
// Summaries merge with the mergeable-summaries rule (Agarwal et al.).

package sketch

import (
	"cmp"
	"container/heap"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// Capacity is how many terms a summary tracks.
	Capacity     = 1000
	maxTermBytes = 256
	maxCapacity  = 1_000_000
	topkMagic    = "HDTK"
	topkVersion  = 1
)

// Counted is a tracked term.
type Counted struct {
	Term  string
	Count uint64
	// Error is how much Count may exceed the truth by.
	Error uint64
}

type slot struct {
	Counted
	position int
}

// minHeap keeps the smallest (count, term) first: the one to evict.
type minHeap []*slot

func (h minHeap) Len() int { return len(h) }

func (h minHeap) Less(a, b int) bool {
	if h[a].Count != h[b].Count {
		return h[a].Count < h[b].Count
	}

	return h[a].Term < h[b].Term
}

func (h minHeap) Swap(a, b int) {
	h[a], h[b] = h[b], h[a]
	h[a].position, h[b].position = a, b
}

func (h *minHeap) Push(value any) {
	added := value.(*slot)
	added.position = len(*h)
	*h = append(*h, added)
}

func (h *minHeap) Pop() any {
	last := (*h)[len(*h)-1]
	*h = (*h)[:len(*h)-1]

	return last
}

// TopK is the summary of the most frequent terms.
type TopK struct {
	capacity int
	slots    map[string]*slot
	order    minHeap
}

func newTopK(capacity int) *TopK {
	return &TopK{capacity: max(capacity, 1), slots: map[string]*slot{}}
}

// NewTopK has Capacity slots.
func NewTopK() *TopK { return newTopK(Capacity) }

func (t *TopK) insert(entry Counted) {
	added := &slot{Counted: entry}
	t.slots[entry.Term] = added
	heap.Push(&t.order, added)
}

// Add counts a term.
func (t *TopK) Add(term string, by uint64) {
	if by == 0 || term == "" || len(term) > maxTermBytes {
		return
	}
	if found, ok := t.slots[term]; ok {
		found.Count = addSaturating(found.Count, by)
		heap.Fix(&t.order, found.position)

		return
	}
	entry := Counted{Term: term, Count: by}
	if len(t.slots) >= t.capacity {
		evicted := heap.Pop(&t.order).(*slot)
		delete(t.slots, evicted.Term)
		entry.Count, entry.Error = addSaturating(evicted.Count, by), evicted.Count
	}
	t.insert(entry)
}

// floor is the count a term missing from a full summary may have had without being tracked.
func (t *TopK) floor() uint64 {
	if len(t.slots) >= t.capacity && len(t.order) > 0 {
		return t.order[0].Count
	}

	return 0
}

// Merge adds another summary.
func (t *TopK) Merge(other *TopK) {
	floorSelf, floorOther := t.floor(), other.floor()
	combined := make([]Counted, 0, len(t.slots)+len(other.slots))
	for term, mine := range t.slots {
		theirs := Counted{Count: floorOther, Error: floorOther}
		if found, ok := other.slots[term]; ok {
			theirs = found.Counted
		}
		combined = append(combined, Counted{term,
			addSaturating(mine.Count, theirs.Count), addSaturating(mine.Error, theirs.Error)})
	}
	for term, theirs := range other.slots {
		if _, ok := t.slots[term]; !ok {
			combined = append(combined, Counted{term,
				addSaturating(theirs.Count, floorSelf), addSaturating(theirs.Error, floorSelf)})
		}
	}
	t.capacity = max(t.capacity, other.capacity)
	rank(combined)
	t.slots, t.order = map[string]*slot{}, nil
	for _, entry := range combined[:min(len(combined), t.capacity)] {
		t.insert(entry)
	}
}

func rank(entries []Counted) {
	slices.SortFunc(entries, func(a, b Counted) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Term, b.Term))
	})
}

// Top is every tracked term, the most frequent first.
func (t *TopK) Top() []Counted {
	out := make([]Counted, 0, len(t.slots))
	for _, found := range t.slots {
		out = append(out, found.Counted)
	}
	rank(out)

	return out
}

// Encode writes the terms in Top's order.
func (t *TopK) Encode() []byte {
	top := t.Top()
	out := append([]byte(topkMagic), topkVersion)
	out = putVarint(out, uint64(t.capacity))
	out = putVarint(out, uint64(len(top)))
	for _, entry := range top {
		out = putVarint(out, uint64(len(entry.Term)))
		out = append(out, entry.Term...)
		out = putVarint(out, entry.Count)
		out = putVarint(out, entry.Error)
	}

	return out
}

// DecodeTopK reads Encode's form.
func DecodeTopK(data []byte) (*TopK, error) {
	r := &reader{buf: data}
	if err := r.header(topkMagic, "top-k", topkVersion); err != nil {
		return nil, err
	}
	capacity, err := r.length()
	if err != nil {
		return nil, err
	}
	count, err := r.length()
	if err != nil {
		return nil, err
	}
	if capacity == 0 || capacity > maxCapacity || count > capacity {
		return nil, malformed("a top-k size out of range")
	}
	summary := newTopK(capacity)
	for range count {
		length, err := r.length()
		if err != nil {
			return nil, err
		}
		text, err := r.take(length)
		if err != nil {
			return nil, err
		}
		if !utf8.Valid(text) {
			return nil, malformed("a term that is not UTF-8")
		}
		entry := Counted{Term: string(text)}
		if entry.Count, err = r.varint(); err != nil {
			return nil, err
		}
		if entry.Error, err = r.varint(); err != nil {
			return nil, err
		}
		if _, ok := summary.slots[entry.Term]; ok {
			return nil, malformed("a term twice")
		}
		summary.insert(entry)
	}

	return summary, nil
}
