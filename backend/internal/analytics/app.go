// The service's wiring: the MSG and JOBS consumers, the flusher, health and heartbeat.

// Package analytics counts terms and authors, finds duplicates and discussions, and scores the
// hot items (spec §6.8).
package analytics

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"homedeck-server/backend/internal/bus"
	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/platform"
	"homedeck-server/backend/internal/store"
)

const (
	// Service is the program's name in logs and on the bus.
	Service = "analytics"

	msgConcurrency = 4
	// A hot run reads a month of messages; it must outlive the default acknowledgement wait.
	jobsAckWait = 15 * time.Minute
	target      = "analytics"
)

// Run serves until the context ends.
func Run(ctx context.Context) error {
	env, err := platform.ReadServiceEnv(Service)
	if err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	config, err := platform.LoadServerConfig(env.Paths.ServerTOML())
	if err != nil {
		return err
	}
	postgres, err := platform.ReadPostgresEnv()
	if err != nil {
		return err
	}
	database, err := store.Connect(ctx, postgres, Service)
	if err != nil {
		return err
	}
	defer database.Close()
	connection, err := bus.Connect(ctx, env)
	if err != nil {
		return err
	}
	defer connection.Close()

	mux := http.NewServeMux()
	platform.HealthHandler(mux,
		platform.ReadinessCheck{Name: "postgres", Check: database.Ready},
		platform.ReadinessCheck{Name: "nats", Check: connection.Connected})

	// A failed part of the service stops the others.
	running, stop := context.WithCancel(ctx)
	defer stop()

	counters := newCounters()
	flush := &flusher{store: database, counters: counters}
	messages := &messageHandler{store: database, counters: counters, flusher: flush, locks: newChatLocks()}
	jobs := &jobHandler{store: database, hot: config.Hot, stop: running}

	var group sync.WaitGroup
	failures := make(chan error, 3)
	part := func(work func() error) {
		group.Go(func() {
			if err := work(); err != nil {
				failures <- err
				stop()
			}
		})
	}
	part(func() error { return platform.Serve(running, env.HTTPAddr, mux) })
	part(func() error {
		return connection.Consume(running, bus.ConsumerSpec{
			Stream: "MSG", Durable: contract.ConsumerAnalyticsMsg,
			Filters: []string{"msg.>"}, Concurrency: msgConcurrency,
		}, messages.handle, database)
	})
	part(func() error {
		return connection.Consume(running, bus.ConsumerSpec{
			Stream: "JOBS", Durable: contract.ConsumerAnalyticsJobs,
			Filters:     []string{contract.JobRollups, contract.JobHot},
			Concurrency: 1, AckWait: jobsAckWait,
		}, jobs.handle, database)
	})
	group.Go(func() { platform.RunHeartbeat(running, Service, database.Beat) })
	group.Go(func() { flush.run(running) })
	platform.Info(ctx, target, "analytics ready")
	group.Wait()

	// The consumers have stopped adding: what is left in memory is written now.
	last, cancel := context.WithTimeout(context.WithoutCancel(ctx), platform.Grace)
	defer cancel()
	if err := flush.flush(last); err != nil {
		err = fmt.Errorf("the final counter flush failed: %w", err)
		platform.Error(last, target, "final flush failed", platform.F("error", err))

		return errors.Join(err, firstFailure(failures))
	}

	return firstFailure(failures)
}

func firstFailure(failures <-chan error) error {
	select {
	case err := <-failures:
		return err
	default:
		return nil
	}
}
