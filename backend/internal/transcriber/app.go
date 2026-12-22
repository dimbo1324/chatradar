package transcriber

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"homedeck-server/backend/internal/bus"
	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/platform"
	"homedeck-server/backend/internal/store"
)

const (
	// Service is the program's name in logs and on the bus.
	Service = "transcriber"
	ackWait = 5 * time.Minute
	keepAliveEvery = time.Minute
)

func toolReady(name, path string) platform.ReadinessCheck {
	return platform.ReadinessCheck{Name: name, Check: func(context.Context) error {
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not there", path)
		}

		return nil
	}}
}

// Run serves until the context ends.
func Run(ctx context.Context) error {
	env, err := platform.ReadServiceEnv(Service)
	if err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	engine, err := EngineConfigFromEnv(env.Paths.Models)
	if err != nil {
		return fmt.Errorf("engine configuration: %w", err)
	}
	machine := platform.CurrentMachine()
	platform.Info(ctx, target, "engine configured", platform.F("threads", engine.Threads),
		platform.F("general_model", engine.GeneralModel), platform.F("cpus", machine.CPUs),
		platform.F("gpu_memory_mb", machine.GPUMemoryMB()))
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
		platform.ReadinessCheck{Name: "nats", Check: connection.Connected},
		platform.ReadinessCheck{Name: "postgres", Check: database.Ready},
		toolReady("crispasr", engine.CrispASR), toolReady("ffmpeg", engine.FFmpeg))

	worker := &Worker{store: database, bus: connection, engine: engine, paths: env.Paths, stop: ctx}
	// A failed part of the service stops the others.
	running, stop := context.WithCancel(ctx)
	defer stop()
	var group sync.WaitGroup
	failures := make(chan error, 2)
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
			Stream: "MEDIA", Durable: contract.ConsumerTranscriber,
			Filters: []string{contract.MediaVoice, contract.MediaVideoNote, contract.MediaAudio},
			Concurrency: 1, AckWait: ackWait,
		}, worker.handle, database)
	})
	group.Go(func() { platform.RunHeartbeat(running, Service, database.Beat) })
	group.Go(func() { every(running, worker.drainNight) })
	group.Go(func() { every(running, worker.resumeParts) })
	platform.Info(ctx, target, "transcriber ready")
	group.Wait()
	select {
	case err := <-failures:
		return err
	default:
		return nil
	}
}

// handle runs a job from the bus, telling the server while it works.
func (w *Worker) handle(ctx context.Context, delivery *bus.Delivery) error {
	envelope, err := bus.Envelope[contract.MediaJob](delivery)
	if err != nil {
		return err
	}
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		ticker := time.NewTicker(keepAliveEvery)
		defer ticker.Stop()
		for {
			select {
			case <-finished:
				return
			case <-ticker.C:
				delivery.InProgress(ctx)
			}
		}
	}()

	return w.RunJob(ctx, envelope.Payload, delivery.Attempt, false)
}
