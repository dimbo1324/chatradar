// Package llm is the one client of the models, through LiteLLM (spec §5.3). It takes only an
// alias the privacy check made, so a local_only chat cannot be sent to a cloud model by mistake.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"homedeck-server/backend/internal/platform"
	"homedeck-server/backend/internal/privacy"
)

const (
	headerFallbacks = "x-litellm-attempted-fallbacks"
	connectTimeout  = 10 * time.Second
	charsPerToken   = 3
)

// Message is one message of a conversation.
type Message struct {
	Role       string     `json:"role"`
	Content    *string    `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// Text is the content, "" without one.
func (m Message) Text() string {
	if m.Content == nil {
		return ""
	}

	return *m.Content
}

// System, User, Assistant and ToolResult make messages.
func System(text string) Message    { return Message{Role: "system", Content: &text} }
func User(text string) Message      { return Message{Role: "user", Content: &text} }
func Assistant(text string) Message { return Message{Role: "assistant", Content: &text} }
func ToolResult(callID, text string) Message {
	return Message{Role: "tool", Content: &text, ToolCallID: callID}
}

// ToolCall is a model's request to run a tool.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolFunction names the tool and carries its arguments as JSON text.
type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Request is one call.
type Request struct {
	Messages    []Message
	Tools       []json.RawMessage
	Temperature *float32
	MaxTokens   *uint32
	// JSON asks for a JSON object.
	JSON bool
	Tags []string
}

// Response is an answer.
type Response struct {
	Message          Message
	Model            string
	FinishReason     string
	PromptTokens     uint32
	CompletionTokens uint32
	// Estimated says the gateway reported no usage and the counts are a guess.
	Estimated bool
	Fallbacks uint32
	Elapsed   time.Duration
}

// ReplyFacts is what the spending guard counts.
type ReplyFacts struct {
	Model               string
	TokensIn, TokensOut uint64
	Estimated           bool
	Fallbacks           uint32
}

// ErrRefused is wrapped by the spending guard when it refuses a paid call.
var ErrRefused = errors.New("the spending guard refused the call")

// Spending is the guard of paid models.
type Spending interface {
	Admit(ctx context.Context, alias privacy.ModelAlias) error
	RecordReply(ctx context.Context, alias privacy.ModelAlias, facts ReplyFacts)
	// RecordFailure takes the HTTP status, 0 when there was none.
	RecordFailure(ctx context.Context, alias privacy.ModelAlias, status int)
}

// Client talks to LiteLLM.
type Client struct {
	http     *http.Client
	baseURL  string
	key      platform.Secret
	spending Spending
}

// New makes a client; spending may be nil.
func New(baseURL string, key platform.Secret, timeout time.Duration, spending Spending) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: connectTimeout}).DialContext

	return &Client{
		http: &http.Client{
			Timeout: timeout, Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		baseURL: strings.TrimRight(baseURL, "/"), key: key, spending: spending,
	}
}

// Chat asks the model of a checked alias.
func (c *Client) Chat(ctx context.Context, checked privacy.CheckedAlias, request Request) (response Response, err error) {
	if !checked.Valid() {
		return Response{}, errors.New("llm: the alias was not checked")
	}
	alias := checked.Alias()
	if c.spending != nil {
		if err := c.spending.Admit(ctx, alias); err != nil {
			return Response{}, err
		}
	}
	err = platform.Process(ctx, platform.LevelInfo, "llm.chat", func(ctx context.Context) error {
		var status int
		response, status, err = c.send(ctx, alias, request)
		if c.spending == nil {
			return err
		}
		if err != nil {
			c.spending.RecordFailure(ctx, alias, status)
		} else {
			c.spending.RecordReply(ctx, alias, ReplyFacts{
				Model: response.Model, TokensIn: uint64(response.PromptTokens),
				TokensOut: uint64(response.CompletionTokens), Estimated: response.Estimated,
				Fallbacks: response.Fallbacks,
			})
		}

		return err
	}, platform.F("alias", string(alias)), platform.F("messages", len(request.Messages)))

	return response, err
}

// ChatDegrading is Chat that steps down to another model when a paid call is refused. It never
// widens who reads a chat. The alias used is returned.
func (c *Client) ChatDegrading(
	ctx context.Context, checked privacy.CheckedAlias, request Request, localModel bool,
) (Response, privacy.CheckedAlias, error) {
	response, err := c.Chat(ctx, checked, request)
	if !errors.Is(err, ErrRefused) {
		return response, checked, err
	}
	below, ok := checked.DegradedFor(localModel)
	if !ok {
		return response, checked, err
	}
	platform.Info(ctx, "llm", "a refused paid call stepped down to another model",
		platform.F("from", string(checked.Alias())), platform.F("to", string(below.Alias())))
	response, err = c.Chat(ctx, below, request)

	return response, below, err
}

// ChatJSON asks for a JSON object and decodes it into target.
func (c *Client) ChatJSON(
	ctx context.Context, checked privacy.CheckedAlias, request Request, target any,
) (Response, error) {
	request.JSON = true
	response, err := c.Chat(ctx, checked, request)
	if err != nil {
		return response, err
	}

	return response, parseJSON(response, target)
}

// ChatJSONDegrading is ChatJSON with the step down of ChatDegrading.
func (c *Client) ChatJSONDegrading(
	ctx context.Context, checked privacy.CheckedAlias, request Request, localModel bool, target any,
) (Response, error) {
	request.JSON = true
	response, _, err := c.ChatDegrading(ctx, checked, request, localModel)
	if err != nil {
		return response, err
	}

	return response, parseJSON(response, target)
}

func parseJSON(response Response, target any) error {
	if err := json.Unmarshal([]byte(stripFence(response.Message.Text())), target); err != nil {
		// The decoder's error may quote the answer, which must not reach a log.
		return errors.New("llm: the model's JSON did not parse")
	}

	return nil
}

type wireRequest struct {
	Model          privacy.ModelAlias `json:"model"`
	Messages       []Message          `json:"messages"`
	Tools          []json.RawMessage  `json:"tools,omitempty"`
	ToolChoice     string             `json:"tool_choice,omitempty"`
	Temperature    *float32           `json:"temperature,omitempty"`
	MaxTokens      *uint32            `json:"max_tokens,omitempty"`
	ResponseFormat map[string]string  `json:"response_format,omitempty"`
	Metadata       map[string]any     `json:"metadata,omitempty"`
}

type wireResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message      Message `json:"message"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     uint32 `json:"prompt_tokens"`
		CompletionTokens uint32 `json:"completion_tokens"`
	} `json:"usage"`
}

// send returns the HTTP status of a refused call, 0 otherwise.
func (c *Client) send(ctx context.Context, alias privacy.ModelAlias, request Request) (Response, int, error) {
	body := wireRequest{
		Model: alias, Messages: request.Messages, Tools: request.Tools,
		Temperature: request.Temperature, MaxTokens: request.MaxTokens,
	}
	if len(request.Tools) > 0 {
		body.ToolChoice = "auto"
	}
	if request.JSON {
		body.ResponseFormat = map[string]string{"type": "json_object"}
	}
	if len(request.Tags) > 0 {
		body.Metadata = map[string]any{"tags": request.Tags}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return Response{}, 0, fmt.Errorf("llm: encode the request: %w", err)
	}
	started := time.Now()
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/v1/chat/completions", bytes.NewReader(encoded))
	if err != nil {
		return Response{}, 0, fmt.Errorf("llm: %w", err)
	}
	httpRequest.Header.Set("Authorization", "Bearer "+c.key.Expose())
	httpRequest.Header.Set("Content-Type", "application/json")
	if trace := platform.TraceFrom(ctx); trace != "" {
		httpRequest.Header.Set(platform.TraceHTTPHeader, trace)
	}
	reply, err := c.http.Do(httpRequest)
	if err != nil {
		return Response{}, 0, transportError(err)
	}
	defer reply.Body.Close()
	if reply.StatusCode < 200 || reply.StatusCode > 299 {
		return Response{}, reply.StatusCode,
			fmt.Errorf("llm: LiteLLM answered %d for alias %s", reply.StatusCode, alias)
	}
	var wire wireResponse
	data, err := io.ReadAll(reply.Body)
	if err != nil {
		return Response{}, 0, transportError(err)
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return Response{}, 0, errors.New("llm: unreadable answer")
	}
	if len(wire.Choices) == 0 {
		return Response{}, 0, errors.New("llm: an answer without choices")
	}
	choice := wire.Choices[0]
	response := Response{Message: choice.Message, Model: wire.Model, Elapsed: time.Since(started)}
	if choice.FinishReason != nil {
		response.FinishReason = *choice.FinishReason
	}
	if count, err := strconv.ParseUint(strings.TrimSpace(reply.Header.Get(headerFallbacks)), 10, 32); err == nil {
		response.Fallbacks = uint32(count)
	}
	if wire.Usage != nil {
		response.PromptTokens, response.CompletionTokens = wire.Usage.PromptTokens, wire.Usage.CompletionTokens
	} else {
		response.PromptTokens = estimatePromptTokens(request)
		response.CompletionTokens = tokensOf(messageChars(choice.Message))
		response.Estimated = true
	}
	platform.Note(ctx, "model", response.Model)
	platform.Note(ctx, "prompt_tokens", response.PromptTokens)
	platform.Note(ctx, "completion_tokens", response.CompletionTokens)
	platform.Note(ctx, "estimated", response.Estimated)
	platform.Note(ctx, "fallbacks", response.Fallbacks)
	platform.Note(ctx, "finish_reason", response.FinishReason)

	return response, 0, nil
}

func tokensOf(chars int) uint32 { return uint32((chars + charsPerToken - 1) / charsPerToken) }

func messageChars(message Message) int {
	chars := utf8.RuneCountInString(message.Text())
	for _, call := range message.ToolCalls {
		chars += utf8.RuneCountInString(call.Function.Name) + utf8.RuneCountInString(call.Function.Arguments)
	}

	return chars
}

func estimatePromptTokens(request Request) uint32 {
	chars := 0
	for _, message := range request.Messages {
		chars += messageChars(message)
	}
	for _, tool := range request.Tools {
		chars += len(tool)
	}

	return tokensOf(chars)
}

func stripFence(text string) string {
	trimmed := strings.TrimSpace(text)
	inner, fenced := strings.CutPrefix(trimmed, "```")
	if !fenced {
		return trimmed
	}
	inner = strings.TrimPrefix(inner, "json")

	return strings.TrimSpace(strings.TrimSuffix(inner, "```"))
}

func transportError(err error) error {
	var network net.Error
	var operation *net.OpError
	switch {
	case errors.As(err, &network) && network.Timeout():
		return fmt.Errorf("llm: LiteLLM did not answer in time: %w", context.DeadlineExceeded)
	case errors.As(err, &operation) && operation.Op == "dial":
		return errors.New("llm: LiteLLM is not reachable")
	default:
		return errors.New("llm: transport error talking to LiteLLM")
	}
}
