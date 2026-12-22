// The JOBS consumer (analytics-jobs): job.rollups and job.hot. Both recompute a period from
// scratch, so a redelivered job writes the same rows again.

package analytics

import (
	"context"

	"homedeck-server/backend/internal/bus"
	"homedeck-server/backend/internal/contract"
	"homedeck-server/backend/internal/platform"
	"homedeck-server/backend/internal/store"
)

type jobHandler struct {
	store *store.Store
	hot   platform.HotConfig
	// stop ends when the service stops; a hot run gives up then and is delivered again.
	stop context.Context
}

func (h *jobHandler) handle(ctx context.Context, delivery *bus.Delivery) error {
	if delivery.Subject != contract.JobRollups && delivery.Subject != contract.JobHot {
		return nil
	}
	envelope, err := bus.Envelope[contract.PeriodJob](delivery)
	if err != nil {
		return err
	}
	job := envelope.Payload
	name, work := "analytics.hot", func(ctx context.Context) error { return h.runHot(ctx, job, delivery) }
	if delivery.Subject == contract.JobRollups {
		name, work = "analytics.rollups", func(ctx context.Context) error { return h.rollUp(ctx, job) }
	}

	return platform.Process(ctx, platform.LevelInfo, name, func(ctx context.Context) error {
		return bus.Retry(work(ctx))
	}, platform.F("requested_by", job.RequestedBy))
}
