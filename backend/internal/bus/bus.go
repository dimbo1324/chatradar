// Package bus is NATS JetStream: publishing with idempotency keys, request-reply and the durable
// consumer loop every worker runs (spec §4.2.3, §5.4).
package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/platform"
)

const (
	connectTimeout    = 10 * time.Second
	publishAckTimeout = 10 * time.Second
	target            = "bus"
)

// Bus is a connection that publishes as one service.
type Bus struct {
	conn   *nats.Conn
	js     jetstream.JetStream
	source string
}

// Connect retries the first connection: at boot NATS may come up after the service.
func Connect(ctx context.Context, env platform.ServiceEnv) (*Bus, error) {
	options := []nats.Option{
		nats.Name(env.Service), nats.Timeout(connectTimeout),
		nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1),
	}
	if env.NATSUser != "" && !env.NATSPassword.IsEmpty() {
		options = append(options, nats.UserInfo(env.NATSUser, env.NATSPassword.Expose()))
	}
	conn, err := nats.Connect(env.NATSURL, options...)
	if err != nil {
		return nil, fmt.Errorf("connect to NATS: %w", err)
	}
	js, err := jetstream.New(conn)
	if err != nil {
		conn.Close()

		return nil, fmt.Errorf("open JetStream: %w", err)
	}
	platform.Info(ctx, target, "connected to NATS", platform.F("url", env.NATSURL))

	return &Bus{conn: conn, js: js, source: env.Service}, nil
}

// Close drains and closes the connection.
func (b *Bus) Close() {
	if err := b.conn.Drain(); err != nil {
		b.conn.Close()
	}
}

// Source is the service's name.
func (b *Bus) Source() string { return b.source }

// Connected is the readiness check.
func (b *Bus) Connected(context.Context) error {
	if status := b.conn.Status(); status != nats.CONNECTED {
		return fmt.Errorf("NATS is %s", status)
	}

	return nil
}

// EnsureStreams creates every missing stream and the locks bucket. The control API runs it at
// start; other services only use what exists.
func (b *Bus) EnsureStreams(ctx context.Context) error {
	for _, spec := range contract.Streams() {
		if _, err := b.js.Stream(ctx, spec.Name); err == nil {
			continue
		} else if !errors.Is(err, jetstream.ErrStreamNotFound) {
			return fmt.Errorf("stream %s: %w", spec.Name, err)
		}
		_, err := b.js.CreateStream(ctx, jetstream.StreamConfig{
			Name: spec.Name, Subjects: spec.Subjects, MaxAge: spec.MaxAge,
			Duplicates: contract.DuplicateWindow, Storage: jetstream.FileStorage,
		})
		if err != nil {
			return fmt.Errorf("create stream %s: %w", spec.Name, err)
		}
	}
	_, err := b.js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{
		Bucket: contract.LocksBucket, History: 1, TTL: contract.LockTTL,
	})
	if err != nil {
		return fmt.Errorf("create the locks bucket: %w", err)
	}

	return nil
}

// Publish sends an envelope to a stream and waits for the acknowledgement. The id goes in
// Nats-Msg-Id, so a second publish inside the duplicate window is dropped by the server.
func Publish[T any](ctx context.Context, b *Bus, subject string, envelope contract.Envelope[T]) error {
	return platform.Process(ctx, platform.LevelDebug, "bus.publish", func(ctx context.Context) error {
		payload, err := envelope.Encode()
		if err != nil {
			return fmt.Errorf("encode %s: %w", subject, err)
		}
		message := &nats.Msg{Subject: subject, Data: payload, Header: nats.Header{}}
		message.Header.Set(jetstream.MsgIDHeader, envelope.ID)
		message.Header.Set(platform.TraceEventHeader, platform.TraceOrNew(ctx))
		ctx, cancel := context.WithTimeout(ctx, publishAckTimeout)
		defer cancel()
		if _, err := b.js.PublishMsg(ctx, message); err != nil {
			return fmt.Errorf("publish %s: %w", subject, err)
		}

		return nil
	}, platform.F("subject", subject), platform.F("event_id", envelope.ID))
}

// Emit wraps a payload in a fresh envelope and publishes it.
func Emit[T any](ctx context.Context, b *Bus, subject, kind string, payload T) error {
	return Publish(ctx, b, subject, contract.NewEnvelope(kind, b.source, payload))
}

// PublishCore sends without a stream: status and heartbeats nobody replays.
func (b *Bus) PublishCore(subject string, payload any) error {
	data, err := contract.Marshal(payload)
	if err != nil {
		return err
	}

	return b.conn.Publish(subject, data)
}

// Request is request-reply over core NATS; it returns the raw reply.
func (b *Bus) Request(ctx context.Context, subject string, request any, timeout time.Duration) ([]byte, error) {
	data, err := contract.Marshal(request)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	reply, err := b.conn.RequestWithContext(ctx, subject, data)
	if err != nil {
		return nil, fmt.Errorf("request %s: %w", subject, err)
	}

	return reply.Data, nil
}

// Heartbeat publishes this service's beat.
func (b *Bus) Heartbeat(_ context.Context, service string) error {
	return b.PublishCore(contract.HeartbeatSubject(service), contract.Heartbeat{
		Service: service, At: contract.Now(), Version: platform.Version,
	})
}

// Alert raises an alert for the bot. details may be nil.
func (b *Bus) Alert(
	ctx context.Context, level contract.AlertLevel, code, message string, details any,
) error {
	raw, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("encode the alert's details: %w", err)
	}
	subject := contract.AlertSubject(level)

	return Emit(ctx, b, subject, subject, contract.Alert{
		Level: level, Code: code, Service: b.source, Message: message, Details: raw,
	})
}
