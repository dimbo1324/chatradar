package analytics

import (
	"slices"
	"testing"
	"time"
)

func TestGroupFollowsReplies(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 12, 1, 10, minute, 0, 0, time.UTC) }
	got := group([]message{
		{id: 1, sender: 10, date: at(1)},
		{id: 2, sender: 11, replyTo: 1, date: at(2)},
		{id: 3, sender: 12, date: at(3)},
		{id: 4, sender: 10, replyTo: 2, date: at(4)},
		{id: 5, sender: 13, replyTo: 3, date: at(5)},
		{id: 6, sender: 14, replyTo: 999, date: at(6)}, // Its question is not in the archive.
	})
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	first := got[0]
	if first.root != 1 || !slices.Equal(first.members, []int64{1, 2, 4}) || first.authors != 2 ||
		first.first != at(1) || first.last != at(4) {
		t.Errorf("got %+v", first)
	}
	if got[1].root != 3 || len(got[1].members) != 2 {
		t.Errorf("got %+v", got[1])
	}
}
