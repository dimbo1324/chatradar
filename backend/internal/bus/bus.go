// Package bus sends and receives events over NATS JetStream.
package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/dimbo1324/chatradar/backend/internal/event"
)

const maxDeliver = 5

const day = 24 * time.Hour

var streams = []jetstream.StreamConfig{
	{Name: "MSG", Subjects: []string{"msg.>"}, MaxAge: 14 * day},
	{Name: "MEDIA", Subjects: []string{"media.>"}, MaxAge: 30 * day},
	{Name: "LINK", Subjects: []string{"link.>"}, MaxAge: 30 * day},
	{Name: "ENRICH", Subjects: []string{"enrich.>"}, MaxAge: 7 * day},
	{Name: "JOB", Subjects: []string{"job.>"}, MaxAge: 7 * day},
	{Name: "DIGEST", Subjects: []string{"digest.>"}, MaxAge: 90 * day},
	{Name: "ALERT", Subjects: []string{event.Alert}, MaxAge: 7 * day},
}

// Bus is one connection to NATS.
type Bus struct {
	service string
	log     *slog.Logger
	nc      *nats.Conn
	js      jetstream.JetStream
	locks   jetstream.KeyValue

	// OnDead receives the events that failed every delivery.
	OnDead func(ctx context.Context, subject string, data []byte, cause error)
}

// Connect opens the connection, waits for the server and creates the streams.
func Connect(ctx context.Context, url, service string, log *slog.Logger) (*Bus, error) {
	nc, err := nats.Connect(url,
		nats.Name(service),
		nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2*time.Second),
	)
	if err != nil {
		return nil, fmt.Errorf("connect to nats: %w", err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("open jetstream: %w", err)
	}
	b := &Bus{service: service, log: log, nc: nc, js: js}
	for {
		err := b.ensureStreams(ctx)
		if err == nil {
			return b, nil
		}
		log.Warn("waiting for nats", "error", err)
		select {
		case <-ctx.Done():
			nc.Close()
			return nil, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func (b *Bus) ensureStreams(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for _, cfg := range streams {
		if _, err := b.js.CreateOrUpdateStream(ctx, cfg); err != nil {
			return fmt.Errorf("stream %s: %w", cfg.Name, err)
		}
	}
	locks, err := b.js.CreateOrUpdateKeyValue(ctx, lockConfig)
	if err != nil {
		return fmt.Errorf("bucket %s: %w", lockBucket, err)
	}
	b.locks = locks
	return nil
}

// Close sends what is buffered and closes the connection.
func (b *Bus) Close() {
	if err := b.nc.Drain(); err != nil {
		b.nc.Close()
	}
}

// Connected tells whether NATS is reachable right now.
func (b *Bus) Connected() bool {
	return b.nc.IsConnected()
}

// Send stores an event in its stream. The same event sent twice is stored once.
func (b *Bus) Send(ctx context.Context, e event.Envelope) error {
	data, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode %s: %w", e.Type, err)
	}
	if _, err := b.js.Publish(ctx, e.Type, data, jetstream.WithMsgID(e.ID)); err != nil {
		return fmt.Errorf("publish %s: %w", e.Type, err)
	}
	return nil
}

// Publish wraps a payload and stores it.
func (b *Bus) Publish(ctx context.Context, subject string, payload any) error {
	e, err := event.New(b.service, subject, payload)
	if err != nil {
		return err
	}
	return b.Send(ctx, e)
}

// Alert notifies the owner. A lost alert is logged, never an error of the caller.
func (b *Bus) Alert(ctx context.Context, body event.AlertBody) {
	if body.Details == nil {
		body.Details = map[string]any{}
	}
	if err := b.Publish(ctx, event.Alert, body); err != nil {
		b.log.Error("alert was not sent", "code", body.Code, "error", err)
	}
}

// Announce publishes to plain NATS: whoever listens now hears it.
func (b *Bus) Announce(subject string, payload any) error {
	e, err := event.New(b.service, subject, payload)
	if err != nil {
		return err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return b.nc.Publish(subject, data)
}

// Listen calls fn for every event announced on a subject of plain NATS.
func (b *Bus) Listen(subject string, fn func(event.Envelope)) error {
	_, err := b.nc.Subscribe(subject, func(m *nats.Msg) {
		var e event.Envelope
		if err := json.Unmarshal(m.Data, &e); err != nil {
			b.log.Warn("unreadable event", "subject", m.Subject)
			return
		}
		fn(e)
	})
	return err
}

// ErrNoReply means that the service which answers a request is not running or is too slow.
var ErrNoReply = errors.New("no reply")

// Request asks another service and decodes its reply.
func (b *Bus) Request(ctx context.Context, subject string, req, reply any, timeout time.Duration) error {
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	msg, err := b.nc.RequestWithContext(ctx, subject, data)
	if err != nil {
		return fmt.Errorf("%w from %s: %w", ErrNoReply, subject, err)
	}
	if err := json.Unmarshal(msg.Data, reply); err != nil {
		return fmt.Errorf("reply of %s: %w", subject, err)
	}
	return nil
}

// Subscription describes a durable consumer.
type Subscription struct {
	Stream   string
	Subjects []string
	Handle   func(ctx context.Context, e event.Envelope) error
}

// Consume handles events one by one until ctx is done. An event is acknowledged after Handle succeeded, so Handle
// may see it again and must stand that.
func (b *Bus) Consume(ctx context.Context, sub Subscription) error {
	const ackWait = time.Minute
	consumer, err := b.js.CreateOrUpdateConsumer(ctx, sub.Stream, jetstream.ConsumerConfig{
		Durable:        b.service,
		FilterSubjects: sub.Subjects,
		AckPolicy:      jetstream.AckExplicitPolicy,
		AckWait:        ackWait,
		MaxDeliver:     maxDeliver,
	})
	if err != nil {
		return fmt.Errorf("consumer of %s: %w", sub.Stream, err)
	}
	messages, err := consumer.Messages(jetstream.PullMaxMessages(1))
	if err != nil {
		return fmt.Errorf("read %s: %w", sub.Stream, err)
	}
	stop := context.AfterFunc(ctx, messages.Stop)
	defer stop()

	for {
		msg, err := messages.Next()
		if errors.Is(err, jetstream.ErrMsgIteratorClosed) {
			return ctx.Err()
		}
		if err != nil {
			// A missed heartbeat of the server: the iterator goes on by itself.
			b.log.Warn("reading events", "stream", sub.Stream, "error", err)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
			continue
		}
		b.handle(ctx, msg, sub.Handle, ackWait)
	}
}

func (b *Bus) handle(
	ctx context.Context,
	msg jetstream.Msg,
	fn func(context.Context, event.Envelope) error,
	ackWait time.Duration,
) {
	// A shutdown lets the work in hand finish.
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	go func() {
		ticker := time.NewTicker(ackWait / 3)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = msg.InProgress()
			}
		}
	}()

	var e event.Envelope
	started := time.Now()
	err := json.Unmarshal(msg.Data(), &e)
	if err == nil {
		err = fn(ctx, e)
	}
	log := b.log.With("subject", msg.Subject(), "event", e.ID, "took_ms", time.Since(started).Milliseconds())
	if err == nil {
		if err := msg.Ack(); err != nil {
			log.Warn("event was not acknowledged", "error", err)
			return
		}
		log.Debug("event handled")
		return
	}

	attempt := uint64(1)
	if meta, metaErr := msg.Metadata(); metaErr == nil {
		attempt = meta.NumDelivered
	}
	if attempt < maxDeliver {
		log.Warn("event failed, will be tried again", "attempt", attempt, "error", err)
		_ = msg.NakWithDelay(time.Duration(attempt*attempt) * 10 * time.Second)
		return
	}
	log.Error("event failed for good", "error", err)
	if b.OnDead != nil {
		b.OnDead(ctx, msg.Subject(), msg.Data(), err)
	}
	b.Alert(ctx, event.AlertBody{
		Level:   "warning",
		Code:    "event_failed",
		Text:    fmt.Sprintf("Сервис %s не смог обработать событие %s за %d попыток.", b.service, msg.Subject(), maxDeliver),
		Details: map[string]any{"service": b.service, "subject": msg.Subject(), "event": e.ID},
	})
	_ = msg.Term()
}
