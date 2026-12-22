package tools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/dimbo1324/chatradar/backend/internal/chats"
)

func TestSchemasAreValid(t *testing.T) {
	r := New(nil, nil, nil, time.UTC)
	for _, spec := range r.Specs() {
		var schema struct {
			Type       string                     `json:"type"`
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		}
		if err := json.Unmarshal(spec.Parameters, &schema); err != nil || schema.Type != "object" {
			t.Errorf("%s: %v", spec.Name, err)
		}
		for _, name := range schema.Required {
			if _, ok := schema.Properties[name]; !ok {
				t.Errorf("%s requires %s, which it does not describe", spec.Name, name)
			}
		}
	}
}

func TestMistakesOfTheModelAreReturnedToIt(t *testing.T) {
	r := New(nil, nil, nil, time.UTC)
	_, err := r.Call(context.Background(), Caller{}, "resolve_period", json.RawMessage(`{"text":"bank fees"}`))
	var mistake *UserError
	if !errors.As(err, &mistake) {
		t.Errorf("got %v", err)
	}
	out, _, err := r.Text(context.Background(), Caller{}, "delete_chat", nil)
	if err != nil || out != `{"error":"there is no tool delete_chat"}` {
		t.Errorf("got %s, %v", out, err)
	}
}

func TestCallerDoesNotSeePrivateChats(t *testing.T) {
	id := int64(-1001)
	private := chats.Chat{ChatID: &id, LocalOnly: true}
	if (Caller{SkipLocal: true}).sees(private) {
		t.Error("a cloud model sees a private chat")
	}
	if !(Caller{}).sees(private) {
		t.Error("the local model does not see a private chat")
	}
	if (Caller{Chats: []int64{-1002}}).sees(private) {
		t.Error("a chat outside the scope is seen")
	}
}
