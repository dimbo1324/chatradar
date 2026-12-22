package search

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMergePrefersWhatSeveralListsFound(t *testing.T) {
	a, b, c := key{1, 1}, key{1, 2}, key{1, 3}
	got, scores := merge([][]key{{a, b}, {c, b}})
	if got[0] != b || len(got) != 3 {
		t.Errorf("got %v", got)
	}
	// Equal scores: the newer message first.
	if !slices.Equal(got[1:], []key{c, a}) || scores[a] != scores[c] {
		t.Errorf("got %v", got)
	}
}

func TestWhereNumbersItsArguments(t *testing.T) {
	var q query
	got := q.where(Filter{From: time.Unix(1, 0), Chats: []int64{5}, Types: []string{"voice"}, SkipLocal: true})
	for _, want := range []string{"m.date >= $1", "ANY($2)", "ANY($3)", "NOT local_only"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing in %s", want, got)
		}
	}
	if len(q.args) != 3 {
		t.Errorf("got %d arguments", len(q.args))
	}
}
