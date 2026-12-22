package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const (
	cloudTimeout = 2 * time.Minute // Then the next model gets the work.
	lastAttempts = 3               // The last model has nobody behind it.
	maxWait      = 3 * time.Minute // For the video card. The bot gives up after five.
)

// Errors the owner can understand. ErrBusy: the local model did not get the video card.
var (
	ErrBusy = errors.New("видеокарта занята другой работой, попробуйте позже")
	ErrDown = errors.New("модели не отвечают, попробуйте позже")
)

// Talk is one piece of work: a question with all its calls of tools, or one item of a digest. When a model fails, the
// next one goes on with the same messages. It must be closed.
type Talk struct {
	chain  []*Client
	at     int
	local  bool
	unlock func()
}

// Open chooses the models for a job, in the order in which they are tried. A private job is only for the local model.
func (m Models) Open(private bool) (*Talk, error) {
	t := &Talk{local: private || len(m.Cloud) == 0}
	if !private {
		t.chain = append(t.chain, m.Cloud...)
	}
	if m.Local != nil {
		t.chain = append(t.chain, m.Local)
	}
	if len(t.chain) == 0 {
		return nil, ErrNoModel
	}
	return t, nil
}

// OnlyLocal tells that nothing said here can leave this computer.
func (t *Talk) OnlyLocal() bool { return t.local }

// Model is the name of the model that answered last.
func (t *Talk) Model() string { return t.chain[t.at].Model }

// Close gives the video card back.
func (t *Talk) Close() {
	if t.unlock != nil {
		t.unlock()
		t.unlock = nil
	}
}

// Chat sends the messages to the current model and, when it fails, to the ones behind it.
func (t *Talk) Chat(ctx context.Context, r Request) (Message, error) {
	var failed []error
	for {
		model, last := t.chain[t.at], t.at == len(t.chain)-1
		if last || !model.resting() {
			msg, err := t.try(ctx, model, r, last)
			if err == nil {
				return msg, nil
			}
			if ctx.Err() != nil {
				return Message{}, ctx.Err()
			}
			model.rest(err)
			failed = append(failed, err)
			if last {
				return Message{}, fmt.Errorf("%w: %w", ErrDown, errors.Join(failed...))
			}
			slog.Warn("model failed, the next one goes on", "model", model.Model, "error", err)
		}
		t.at++
	}
}

func (t *Talk) try(ctx context.Context, model *Client, r Request, last bool) (Message, error) {
	if model.lock != nil && t.unlock == nil {
		waiting, cancel := context.WithTimeout(ctx, maxWait)
		unlock, err := model.lock(waiting)
		cancel()
		if err != nil {
			return Message{}, fmt.Errorf("%w (%w)", ErrBusy, err)
		}
		t.unlock = func() {
			model.unload()
			unlock()
		}
	}
	if last {
		return model.chat(ctx, r, lastAttempts)
	}
	ctx, cancel := context.WithTimeout(ctx, cloudTimeout)
	defer cancel()
	return model.chat(ctx, r, 1)
}

// ChatJSON asks for a JSON object and reads it into out.
func (t *Talk) ChatJSON(ctx context.Context, messages []Message, out any) error {
	msg, err := t.Chat(ctx, Request{Messages: messages, JSON: true})
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(object(msg.Content)), out); err != nil {
		return fmt.Errorf("model %s: the answer is not the JSON it was asked for", t.Model())
	}
	return nil
}
