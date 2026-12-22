package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

const hello = `{"choices":[{"message":{"role":"assistant","content":"hello"}}]}`

// server answers every request with one status and body, and counts the requests for each path.
func server(t *testing.T, status int, body string) (base string, seen map[string]int) {
	t.Helper()
	seen = map[string]int{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen[r.URL.Path]++
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return s.URL + "/v1", seen
}

func open(t *testing.T, m Models, private bool) *Talk {
	t.Helper()
	talk, err := m.Open(private)
	if err != nil {
		t.Fatal(err)
	}
	return talk
}

func TestChatJSONReadsAnObjectOutOfACodeBlock(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "small" ||
			r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer key" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"Sure:\n`+
			"```json\\n{\\\"title\\\":\\\"x\\\"}\\n```"+`"}}]}`)
	}))
	defer s.Close()

	var out struct {
		Title string `json:"title"`
	}
	talk := open(t, Models{Cloud: []*Client{newClient(s.URL+"/v1/", "key", "small")}}, false)
	defer talk.Close()
	if err := talk.ChatJSON(context.Background(), []Message{{Role: "user", Content: "hi"}}, &out); err != nil {
		t.Fatal(err)
	}
	if out.Title != "x" {
		t.Errorf("got %+v", out)
	}
}

func TestOpenNeverSendsAPrivateJobToTheCloud(t *testing.T) {
	first, second, local := &Client{Model: "first"}, &Client{Model: "second"}, &Client{Model: "local"}
	cloud := []*Client{first, second}
	if _, err := (Models{Cloud: cloud}).Open(true); !errors.Is(err, ErrNoModel) {
		t.Errorf("got %v", err)
	}
	private := open(t, Models{Cloud: cloud, Local: local}, true)
	if !slices.Equal(private.chain, []*Client{local}) || !private.OnlyLocal() {
		t.Error("a private job may go to the cloud")
	}
	public := open(t, Models{Cloud: cloud, Local: local}, false)
	if !slices.Equal(public.chain, []*Client{first, second, local}) || public.OnlyLocal() {
		t.Error("a public job does not go to the cloud first and to the local model last")
	}
	if alone := open(t, Models{Local: local}, false); !alone.OnlyLocal() {
		t.Error("without a cloud model nothing leaves the computer")
	}
}

func TestTheNextModelGoesOnAndTheFirstOneRests(t *testing.T) {
	limited, asked := server(t, http.StatusTooManyRequests, `{}`)
	working, _ := server(t, http.StatusOK, hello)
	models := Models{Cloud: []*Client{newClient(limited, "", "limited"), newClient(working, "", "working")}}
	for range 2 {
		talk := open(t, models, false)
		msg, err := talk.Chat(context.Background(), Request{Messages: []Message{{Role: "user", Content: "hi"}}})
		if err != nil || msg.Content != "hello" || talk.Model() != "working" {
			t.Fatalf("got %+v from %s, %v", msg, talk.Model(), err)
		}
		talk.Close()
	}
	if n := asked["/v1/chat/completions"]; n != 1 {
		t.Errorf("the model without a limit left was asked %d times", n)
	}
}

func TestAFailureOfAllModelsNamesEachOfThem(t *testing.T) {
	refused, _ := server(t, http.StatusUnauthorized, `secret`)
	models := Models{Cloud: []*Client{newClient(refused, "", "one"), newClient(refused, "", "two")}}
	_, err := open(t, models, false).Chat(context.Background(), Request{})
	want := ErrDown.Error() + ": model one answered 401\nmodel two answered 401"
	if !errors.Is(err, ErrDown) || err.Error() != want {
		t.Errorf("got %v", err)
	}
}

func TestTheLocalModelHoldsTheCardForTheWholeTalk(t *testing.T) {
	base, asked := server(t, http.StatusOK, hello)
	local := newClient(base, "", "local")
	taken, given := 0, 0
	local.lock = func(context.Context) (func(), error) {
		taken++
		return func() {
			if asked["/api/generate"] != 1 {
				t.Error("the card is given back with the model still in its memory")
			}
			given++
		}, nil
	}
	talk := open(t, Models{Local: local}, true)
	for range 2 {
		if _, err := talk.Chat(context.Background(), Request{}); err != nil {
			t.Fatal(err)
		}
	}
	if taken != 1 || given != 0 {
		t.Errorf("during the talk: taken %d, given back %d", taken, given)
	}
	talk.Close()
	talk.Close()
	if given != 1 {
		t.Errorf("given back %d times", given)
	}
}

func TestABusyCardIsAnErrorTheOwnerUnderstands(t *testing.T) {
	local := newClient("http://127.0.0.1:0/v1", "", "local")
	local.lock = func(context.Context) (func(), error) { return nil, context.DeadlineExceeded }
	_, err := open(t, Models{Local: local}, true).Chat(context.Background(), Request{})
	if !errors.Is(err, ErrBusy) {
		t.Errorf("got %v", err)
	}
}
