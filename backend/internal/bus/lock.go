package bus

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// The Python services use the same bucket in the same way: see "The video card" in contracts/services.md.
const (
	lockBucket = "locks"
	lockTTL    = time.Minute
	lockRenew  = 20 * time.Second
	lockRetry  = 2 * time.Second
	lockCall   = 5 * time.Second // One request to NATS.
)

// GPU is the lock on the video card.
const GPU = "gpu"

var lockConfig = jetstream.KeyValueConfig{
	Bucket: lockBucket, History: 1, TTL: lockTTL, Storage: jetstream.FileStorage,
}

// Lock takes a lock the services share. It waits until ctx is done. unlock gives the lock back; a holder that died
// loses it after a minute.
func (b *Bus) Lock(ctx context.Context, key string) (unlock func(), err error) {
	value, err := json.Marshal(map[string]string{"owner": b.service, "token": rand.Text()})
	if err != nil {
		return nil, err
	}
	for {
		revision, err := b.createKey(ctx, key, value)
		if err == nil {
			return b.hold(key, value, revision), nil
		}
		if !errors.Is(err, jetstream.ErrKeyExists) && ctx.Err() == nil {
			b.log.Warn("lock was not taken", "lock", key, "error", err)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("lock %s: %w", key, ctx.Err())
		case <-time.After(lockRetry):
		}
	}
}

func (b *Bus) createKey(ctx context.Context, key string, value []byte) (uint64, error) {
	ctx, cancel := context.WithTimeout(ctx, lockCall)
	defer cancel()
	return b.locks.Create(ctx, key, value)
}

// hold renews the lock until it is given back.
func (b *Bus) hold(key string, value []byte, revision uint64) (unlock func()) {
	stop, stopped := make(chan struct{}), make(chan struct{})
	lost := false
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(lockRenew)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
			ctx, cancel := context.WithTimeout(context.Background(), lockCall)
			next, err := b.locks.Update(ctx, key, value, revision)
			cancel()
			switch {
			case err == nil:
				revision = next
			case errors.Is(err, jetstream.ErrKeyRevisionMismatch):
				// The work in hand goes on: stopping it now would not help anybody.
				b.log.Warn("lock was lost", "lock", key)
				lost = true
				return
			default:
				b.log.Warn("lock was not renewed", "lock", key, "error", err)
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(stop)
		<-stopped
		if lost {
			return // It may be somebody else's by now.
		}
		ctx, cancel := context.WithTimeout(context.Background(), lockCall)
		defer cancel()
		if err := b.locks.Delete(ctx, key, jetstream.LastRevision(revision)); err != nil {
			b.log.Warn("lock was not given back", "lock", key, "error", err)
		}
	})
}
