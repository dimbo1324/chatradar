package agent

import (
	"testing"

	"github.com/dimbo1324/chatradar/backend/internal/search"
)

func TestCite(t *testing.T) {
	known := map[string]search.Hit{
		"[-1001:5]": {ChatID: -1001, MsgID: 5},
		"[-1001:7]": {ChatID: -1001, MsgID: 7},
	}
	got, citations := cite(
		"It takes a week [-1001:7]. Bring a passport [-1001:5, -1001:7]. It is free [-1001:999]. See [the list].", known)
	want := "It takes a week [1]. Bring a passport [2][1]. It is free. See [the list]."
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if len(citations) != 2 || citations[0].MsgID != 7 || citations[1].MsgID != 5 {
		t.Errorf("got %+v", citations)
	}
}
