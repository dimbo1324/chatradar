package bus

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/platform"
)

// The GPU lock (spec F-TR-6): one heavy model on the card at a time. It is the key `gpu` of the
// bucket `locks`: taking it is a create, holding it is renewing the entry before the bucket's age
// limit, releasing it is a delete. A holder that dies stops renewing and the entry ages out.

const (
	renewEvery = time.Minute
	pollEvery  = 5 * time.Second
)

// GPUBusyError names who holds the lock.
type GPUBusyError struct{ Holder string }

func (e *GPUBusyError) Error() string { return "the GPU is held by " + e.Holder }

// GPUGuard is a held lock.
type GPUGuard struct {
	store  jetstream.KeyValue
	holder string
	taken  time.Time
	stop   context.CancelFunc
	// done yields the revision written last, or 0 once the lock was lost.
	done chan uint64
}

// TryAcquireGPU takes the lock once, or reports who holds it.
func (b *Bus) TryAcquireGPU(ctx context.Context, holder string) (*GPUGuard, error) {
	store, err := b.js.KeyValue(ctx, contract.LocksBucket)
	if err != nil {
		return nil, fmt.Errorf("open the locks bucket: %w", err)
	}
	revision, err := store.Create(ctx, contract.GPULockKey, []byte(holder))
	if errors.Is(err, jetstream.ErrKeyExists) {
		current := "unknown"
		if entry, getErr := store.Get(ctx, contract.GPULockKey); getErr == nil {
			current = string(entry.Value())
		}

		return nil, &GPUBusyError{Holder: current}
	}
	if err != nil {
		return nil, fmt.Errorf("take the GPU lock: %w", err)
	}
	renewing, stop := context.WithCancel(context.WithoutCancel(ctx))
	guard := &GPUGuard{store: store, holder: holder, taken: time.Now(), stop: stop, done: make(chan uint64, 1)}
	go guard.renew(renewing, revision)
	platform.Debug(ctx, target, "GPU lock taken", platform.F("holder", holder))

	return guard, nil
}

// AcquireGPU waits for the lock until ctx ends.
func (b *Bus) AcquireGPU(ctx context.Context, holder string) (guard *GPUGuard, err error) {
	err = platform.Process(ctx, platform.LevelInfo, "gpu.wait", func(ctx context.Context) error {
		for {
			var busy *GPUBusyError
			guard, err = b.TryAcquireGPU(ctx, holder)
			if !errors.As(err, &busy) {
				return err
			}
			platform.Note(ctx, "waited_for", busy.Holder)
			select {
			case <-ctx.Done():
				return fmt.Errorf("cancelled while waiting for the GPU: %w", ctx.Err())
			case <-time.After(pollEvery):
			}
		}
	}, platform.F("holder", holder))

	return guard, err
}

func (g *GPUGuard) renew(ctx context.Context, revision uint64) {
	ticker := time.NewTicker(renewEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			g.done <- revision

			return
		case <-ticker.C:
		}
		next, err := g.store.Update(ctx, contract.GPULockKey, []byte(g.holder), revision)
		if err != nil && ctx.Err() == nil {
			platform.Error(ctx, target, "lost the GPU lock while holding it",
				platform.F("holder", g.holder), platform.F("error", err))
			g.done <- 0

			return
		}
		if err == nil {
			revision = next
		}
	}
}

// Release gives the lock back. Only the revision this holder wrote is deleted: a holder that
// slept past the age limit no longer owns the entry.
func (g *GPUGuard) Release(ctx context.Context) {
	g.stop()
	revision := <-g.done
	held := platform.F("held_ms", time.Since(g.taken).Milliseconds())
	holder := platform.F("holder", g.holder)
	if revision == 0 {
		platform.Warn(ctx, target, "the GPU lock was lost before its release", holder, held)

		return
	}
	err := g.store.Delete(context.WithoutCancel(ctx), contract.GPULockKey, jetstream.LastRevision(revision))
	if err != nil {
		platform.Warn(ctx, target, "could not release the GPU lock; it will age out",
			holder, held, platform.F("error", err))

		return
	}
	platform.Debug(ctx, target, "GPU lock released", holder, held)
}
