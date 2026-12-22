package bus

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/platform"
)

// The delivery rules, in one place:
//   - a message is acknowledged only after its handler finished writing;
//   - a retryable failure is NAKed with a growing delay;
//   - the fifth failure, or a fatal one, goes to failed_jobs, raises an alert and is terminated;
//   - on shutdown the loop finishes the messages in hand and takes no new ones.

// summaryEvery is how often a busy consumer says what it got through.
const summaryEvery = time.Minute

// retryError is a failure that may succeed later.
type retryError struct{ err error }

func (e retryError) Error() string   { return e.err.Error() }
func (e retryError) Unwrap() error   { return e.err }
func (e retryError) Retryable() bool { return true }

// Retry marks an error as worth trying again (a restarting database, a model that timed out).
// Every other error of a handler is final.
func Retry(err error) error {
	if err == nil {
		return nil
	}

	return retryError{err}
}

// Delivery is one delivered message.
type Delivery struct {
	Subject string
	Payload []byte
	// Attempt is 1 on the first delivery.
	Attempt int
	message jetstream.Msg
}

// Envelope reads the payload as an envelope; a payload that does not parse is a final failure.
func Envelope[T any](delivery *Delivery) (contract.Envelope[T], error) {
	return contract.DecodeEnvelope[T](delivery.Payload)
}

// InProgress restarts the ack-wait clock. Long handlers call it every minute or so.
func (d *Delivery) InProgress(ctx context.Context) {
	if err := d.message.InProgress(); err != nil {
		platform.Warn(ctx, target, "could not extend the ack wait",
			platform.F("subject", d.Subject), platform.F("error", err))
	}
}

// Handler handles a message.
type Handler func(ctx context.Context, delivery *Delivery) error

// FailedJobSink writes a job that failed for good (Postgres failed_jobs).
type FailedJobSink interface {
	RecordFailedJob(ctx context.Context, stream, subject string, payload []byte, reason string, attempts int)
}

// ConsumerSpec describes a durable pull consumer.
type ConsumerSpec struct {
	Stream  string
	Durable string
	Filters []string
	// Concurrency is the messages handled at once: 1 for GPU work, more for cheap CPU work.
	Concurrency int
	AckWait     time.Duration
}

// Consume runs a consumer until ctx ends. It fails only when the consumer cannot be created or
// its message stream breaks; a failing message never ends the loop.
func (b *Bus) Consume(ctx context.Context, spec ConsumerSpec, handle Handler, failed FailedJobSink) error {
	spec.Concurrency = max(spec.Concurrency, 1)
	if spec.AckWait == 0 {
		spec.AckWait = contract.AckWait
	}
	consumer, err := b.consumer(ctx, spec)
	if err != nil {
		return err
	}
	messages, err := consumer.Messages(jetstream.PullMaxMessages(spec.Concurrency))
	if err != nil {
		return fmt.Errorf("consume %s: %w", spec.Durable, err)
	}
	platform.Info(ctx, target, "consumer started",
		platform.F("stream", spec.Stream), platform.F("consumer", spec.Durable))

	stopped := make(chan struct{})
	defer close(stopped)
	var counts tally
	go func() {
		ticker := time.NewTicker(summaryEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				counts.report(ctx, spec.Durable)
			case <-ctx.Done():
				messages.Drain()

				return
			case <-stopped:
				return
			}
		}
	}()

	// The handlers in hand finish after the stop.
	work := context.WithoutCancel(ctx)
	slots := make(chan struct{}, spec.Concurrency)
	var running sync.WaitGroup
	for {
		slots <- struct{}{}
		message, err := messages.Next()
		if err != nil {
			<-slots
			if errors.Is(err, jetstream.ErrMsgIteratorClosed) {
				break
			}
			if errors.Is(err, jetstream.ErrNoHeartbeat) {
				platform.Warn(ctx, target, "consumer stream error",
					platform.F("consumer", spec.Durable), platform.F("error", err))

				continue
			}
			running.Wait()

			return fmt.Errorf("consume %s: %w", spec.Durable, err)
		}
		running.Go(func() {
			defer func() { <-slots }()
			b.deliver(work, spec, message, handle, failed, &counts)
		})
	}
	running.Wait()
	counts.report(ctx, spec.Durable)
	platform.Info(work, target, "consumer stopped", platform.F("consumer", spec.Durable))

	return nil
}

func (b *Bus) consumer(ctx context.Context, spec ConsumerSpec) (jetstream.Consumer, error) {
	stream, err := b.js.Stream(ctx, spec.Stream)
	if err != nil {
		return nil, fmt.Errorf("stream %s: %w", spec.Stream, err)
	}
	consumer, err := stream.Consumer(ctx, spec.Durable)
	if errors.Is(err, jetstream.ErrConsumerNotFound) {
		consumer, err = stream.CreateConsumer(ctx, jetstream.ConsumerConfig{
			Durable: spec.Durable, FilterSubjects: spec.Filters,
			AckPolicy: jetstream.AckExplicitPolicy, AckWait: spec.AckWait,
			MaxDeliver: contract.MaxDeliver,
		})
	}
	if err != nil {
		return nil, fmt.Errorf("consumer %s: %w", spec.Durable, err)
	}

	return consumer, nil
}

// deliver handles one message under the trace its sender gave it.
func (b *Bus) deliver(
	ctx context.Context, spec ConsumerSpec, message jetstream.Msg,
	handle Handler, failed FailedJobSink, counts *tally,
) {
	ctx = platform.WithTrace(ctx, platform.AcceptTrace(message.Headers().Get(platform.TraceEventHeader)))
	delivery := &Delivery{Subject: message.Subject(), Payload: message.Data(), Attempt: 1, message: message}
	if metadata, err := message.Metadata(); err == nil {
		delivery.Attempt = int(metadata.NumDelivered)
	}
	started := time.Now()
	err := platform.Process(ctx, platform.LevelDebug, "bus.handle", func(ctx context.Context) error {
		return handle(ctx, delivery)
	}, platform.F("consumer", spec.Durable), platform.F("subject", delivery.Subject),
		platform.F("attempt", delivery.Attempt))

	var retryable platform.Retryable
	retry := errors.As(err, &retryable) && retryable.Retryable() && delivery.Attempt < contract.MaxDeliver
	counts.count(err, retry, started)

	var ackErr error
	switch {
	case err == nil:
		ackErr = message.Ack()
	case retry:
		delay := backoffFor(delivery.Attempt)
		platform.Warn(ctx, target, "retrying later", platform.F("subject", delivery.Subject),
			platform.F("attempt", delivery.Attempt), platform.F("delay_s", int(delay.Seconds())),
			platform.F("reason", err))
		ackErr = message.NakWithDelay(delay)
	default:
		b.setAside(ctx, spec.Stream, delivery, err.Error(), failed)
		ackErr = message.Term()
	}
	if ackErr != nil {
		platform.Warn(ctx, target, "acknowledgement failed; the message will come again",
			platform.F("subject", delivery.Subject), platform.F("error", ackErr))
	}
}

func (b *Bus) setAside(
	ctx context.Context, stream string, delivery *Delivery, reason string, failed FailedJobSink,
) {
	platform.Error(ctx, target, "job failed for good", platform.F("subject", delivery.Subject),
		platform.F("attempt", delivery.Attempt), platform.F("reason", reason))
	failed.RecordFailedJob(ctx, stream, delivery.Subject, delivery.Payload, reason, delivery.Attempt)
	err := b.Alert(ctx, contract.AlertWarning, "job_failed",
		fmt.Sprintf("A job on %s failed %d times and was set aside.", delivery.Subject, delivery.Attempt),
		map[string]any{"stream": stream, "subject": delivery.Subject, "attempts": delivery.Attempt})
	if err != nil {
		platform.Warn(ctx, target, "could not raise the job_failed alert", platform.F("error", err))
	}
}

func backoffFor(attempt int) time.Duration {
	pauses := contract.Backoff()

	return pauses[min(max(attempt-1, 0), len(pauses)-1)]
}

// tally is what a consumer got through since it last said so.
type tally struct{ ok, retried, failed, busyMS atomic.Int64 }

func (t *tally) count(err error, retry bool, started time.Time) {
	switch {
	case err == nil:
		t.ok.Add(1)
	case retry:
		t.retried.Add(1)
	default:
		t.failed.Add(1)
	}
	t.busyMS.Add(time.Since(started).Milliseconds())
}

func (t *tally) report(ctx context.Context, consumer string) {
	ok, retried, failed, busy := t.ok.Swap(0), t.retried.Swap(0), t.failed.Swap(0), t.busyMS.Swap(0)
	if handled := ok + retried + failed; handled > 0 {
		platform.Info(ctx, target, "messages handled", platform.F("consumer", consumer),
			platform.F("ok", ok), platform.F("retried", retried), platform.F("failed", failed),
			platform.F("avg_ms", busy/handled))
	}
}
