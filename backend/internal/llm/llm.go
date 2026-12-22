// Package llm speaks the chat protocol of OpenAI, which LiteLLM, Ollama and most providers understand.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/dimbo1324/chatradar/backend/internal/config"
)

// Client is one model on one server.
type Client struct {
	baseURL string
	key     string
	Model   string
	http    *http.Client
}

// Models are the two models of the server. Either may be nil.
type Models struct {
	Cloud *Client
	Local *Client
}

// ErrNoModel means that no model may do the job: none is set up, or the chat allows only a local one.
var ErrNoModel = errors.New("нет подходящей модели: задайте CHATRADAR_LLM_* или CHATRADAR_LOCAL_LLM_*")

// FromEnv reads the settings of both models.
func FromEnv(env *config.Env) Models {
	return Models{
		Cloud: newClient(env.String("LLM_BASE_URL", ""), env.String("LLM_API_KEY", ""), env.String("LLM_MODEL", "")),
		Local: newClient(env.String("LOCAL_LLM_BASE_URL", ""), "", env.String("LOCAL_LLM_MODEL", "")),
	}
}

func newClient(baseURL, key, model string) *Client {
	if baseURL == "" || model == "" {
		return nil
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"), key: key, Model: model,
		http: &http.Client{Timeout: 5 * time.Minute},
	}
}

// Pick returns the model for a job. A private job goes to the local model or to none.
func (m Models) Pick(private bool) (*Client, error) {
	switch {
	case !private && m.Cloud != nil:
		return m.Cloud, nil
	case m.Local != nil:
		return m.Local, nil
	}
	return nil, ErrNoModel
}

// Message is one turn of a conversation.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// ToolCall is the wish of the model to use a tool.
type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// Tool describes a tool to the model. Parameters is a JSON Schema.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// Request is one call of the model.
type Request struct {
	Messages []Message
	Tools    []Tool
	JSON     bool // The answer must be one JSON object.
}

// Chat calls the model, once more when the server is busy.
func (c *Client) Chat(ctx context.Context, r Request) (Message, error) {
	type function struct {
		Type     string `json:"type"`
		Function Tool   `json:"function"`
	}
	body := map[string]any{"model": c.Model, "messages": r.Messages, "temperature": 0.2}
	if len(r.Tools) > 0 {
		tools := make([]function, len(r.Tools))
		for i, t := range r.Tools {
			tools[i] = function{Type: "function", Function: t}
		}
		body["tools"] = tools
	}
	if r.JSON {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	data, err := json.Marshal(body)
	if err != nil {
		return Message{}, err
	}
	for attempt := 1; ; attempt++ {
		msg, retry, err := c.send(ctx, data)
		if err == nil || !retry || attempt == 3 {
			return msg, err
		}
		select {
		case <-ctx.Done():
			return Message{}, ctx.Err()
		case <-time.After(time.Duration(attempt*attempt) * 3 * time.Second):
		}
	}
}

func (c *Client) send(ctx context.Context, data []byte) (msg Message, retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(data))
	if err != nil {
		return Message{}, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return Message{}, true, fmt.Errorf("model %s: %w", c.Model, err)
	}
	defer func() { _ = resp.Body.Close() }()
	reply, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return Message{}, true, fmt.Errorf("model %s: %w", c.Model, err)
	}
	if resp.StatusCode != http.StatusOK {
		// The body of an error may quote the request, with the messages in it.
		retry = resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return Message{}, retry, fmt.Errorf("model %s answered %d", c.Model, resp.StatusCode)
	}
	var out struct {
		Choices []struct {
			Message Message `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(reply, &out); err != nil || len(out.Choices) == 0 {
		return Message{}, false, fmt.Errorf("model %s: unreadable answer", c.Model)
	}
	return out.Choices[0].Message, false, nil
}

// ChatJSON asks for a JSON object and reads it into out.
func (c *Client) ChatJSON(ctx context.Context, messages []Message, out any) error {
	msg, err := c.Chat(ctx, Request{Messages: messages, JSON: true})
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(object(msg.Content)), out); err != nil {
		return fmt.Errorf("model %s: the answer is not the JSON it was asked for", c.Model)
	}
	return nil
}

// object cuts out the JSON object: small models like to put it into a code block or to talk before it.
func object(s string) string {
	from, to := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if from < 0 || to < from {
		return s
	}
	return s[from : to+1]
}
