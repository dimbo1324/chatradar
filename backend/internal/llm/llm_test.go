package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestChatJSONReadsAnObjectOutOfACodeBlock(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	defer server.Close()

	var out struct {
		Title string `json:"title"`
	}
	c := newClient(server.URL+"/v1/", "key", "small")
	if err := c.ChatJSON(context.Background(), []Message{{Role: "user", Content: "hi"}}, &out); err != nil {
		t.Fatal(err)
	}
	if out.Title != "x" {
		t.Errorf("got %+v", out)
	}
}

func TestPickNeverSendsAPrivateJobToTheCloud(t *testing.T) {
	cloud, local := &Client{Model: "cloud"}, &Client{Model: "local"}
	if _, err := (Models{Cloud: cloud}).Pick(true); !errors.Is(err, ErrNoModel) {
		t.Errorf("got %v", err)
	}
	if c, _ := (Models{Cloud: cloud, Local: local}).Pick(true); c != local {
		t.Error("a private job went to the cloud")
	}
	if c, _ := (Models{Cloud: cloud, Local: local}).Pick(false); c != cloud {
		t.Error("a public job did not go to the cloud")
	}
	if c, _ := (Models{Local: local}).Pick(false); c != local {
		t.Error("without a cloud model the local one does everything")
	}
}
