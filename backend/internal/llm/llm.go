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
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dimbo1324/chatradar/backend/internal/config"
)

// Client is one model on one server.
type Client struct {
	baseURL string
	key     string
	Model   string
	http    *http.Client

	lock      Lock         // Taken before the model is used, when it is not nil.
	restUntil atomic.Int64 // Unix time in nanoseconds: until then other models are asked first.
}

// Lock waits for the right to use the video card. unlock gives it back.
type Lock func(ctx context.Context) (unlock func(), err error)

// Models are the models of the server. Cloud is in the order of preference and may be empty, Local may be nil.
type Models struct {
	Cloud []*Client
	Local *Client
}

// ErrNoModel means that no model may do the job: none is set up, or the chat allows only a local one.
var ErrNoModel = errors.New("нет подходящей модели: задайте CHATRADAR_LLM_* или CHATRADAR_LOCAL_LLM_*")

// FromEnv reads the settings of the models. card is the lock on the video card, nil when the local model does not
// share it.
func FromEnv(env *config.Env, card Lock) Models {
	var m Models
	for _, name := range []string{"LLM", "LLM2", "LLM3"} {
		c := newClient(env.String(name+"_BASE_URL", ""), env.String(name+"_API_KEY", ""), env.String(name+"_MODEL", ""))
		if c != nil {
			m.Cloud = append(m.Cloud, c)
		}
	}
	if m.Local = newClient(env.String("LOCAL_LLM_BASE_URL", ""), "", env.String("LOCAL_LLM_MODEL", "")); m.Local != nil {
		m.Local.lock = card
	}
	return m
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

// failure is an answer that is not one. It never holds the body: that may quote the request, with the messages in it.
type failure struct {
	model  string
	status int           // 0: no answer at all.
	wait   time.Duration // What the server asked to wait.
	cause  error
}

func (f *failure) Error() string {
	if f.cause != nil {
		return fmt.Sprintf("model %s: %v", f.model, f.cause)
	}
	return fmt.Sprintf("model %s answered %d", f.model, f.status)
}

func (f *failure) Unwrap() error { return f.cause }

// temporary tells whether the same request may succeed a little later.
func (f *failure) temporary() bool {
	return f.status == 0 || f.status == http.StatusTooManyRequests || f.status >= 500
}

func (c *Client) resting() bool { return time.Now().UnixNano() < c.restUntil.Load() }

// rest keeps a model that failed out of the way for a while, so that not every question has to wait for it.
func (c *Client) rest(err error) {
	var f *failure
	if !errors.As(err, &f) {
		return
	}
	pause := time.Duration(0)
	switch {
	case f.status == http.StatusTooManyRequests:
		pause = min(max(f.wait, time.Minute), time.Hour)
	case f.temporary():
		pause = time.Minute
	case f.status == http.StatusUnauthorized, f.status == http.StatusPaymentRequired,
		f.status == http.StatusForbidden, f.status == http.StatusNotFound:
		pause = 10 * time.Minute // The key or the name of the model: nothing that passes by itself.
	}
	if pause > 0 {
		c.restUntil.Store(time.Now().Add(pause).UnixNano())
	}
}

func (c *Client) chat(ctx context.Context, r Request, attempts int) (Message, error) {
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
		msg, failed := c.send(ctx, data)
		if failed == nil {
			return msg, nil
		}
		if attempt >= attempts || !failed.temporary() {
			return Message{}, failed
		}
		select {
		case <-ctx.Done():
			return Message{}, ctx.Err()
		case <-time.After(time.Duration(attempt*attempt) * 3 * time.Second):
		}
	}
}

func (c *Client) send(ctx context.Context, data []byte) (Message, *failure) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(data))
	if err != nil {
		return Message{}, &failure{model: c.Model, cause: err}
	}
	req.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return Message{}, &failure{model: c.Model, cause: err}
	}
	defer func() { _ = resp.Body.Close() }()
	reply, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return Message{}, &failure{model: c.Model, cause: err}
	}
	if resp.StatusCode != http.StatusOK {
		seconds, _ := strconv.Atoi(resp.Header.Get("Retry-After")) // Or a date: then it is 0.
		return Message{}, &failure{
			model: c.Model, status: resp.StatusCode, wait: time.Duration(seconds) * time.Second,
		}
	}
	var out struct {
		Choices []struct {
			Message Message `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(reply, &out); err != nil || len(out.Choices) == 0 {
		return Message{}, &failure{model: c.Model, status: resp.StatusCode, cause: errors.New("unreadable answer")}
	}
	return out.Choices[0].Message, nil
}

// unload frees the video card. Only Ollama knows this request, and a failure means no more than a slower neighbour.
func (c *Client) unload() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	data, err := json.Marshal(map[string]any{"model": c.Model, "keep_alive": 0})
	if err != nil {
		return
	}
	address := strings.TrimSuffix(c.baseURL, "/v1") + "/api/generate"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(data))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
}

// object cuts out the JSON object: small models like to put it into a code block or to talk before it.
func object(s string) string {
	from, to := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if from < 0 || to < from {
		return s
	}
	return s[from : to+1]
}
