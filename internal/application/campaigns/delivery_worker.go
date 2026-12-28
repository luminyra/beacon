package campaigns

import (
	"context"
	"log/slog"
	"time"
)

// DeliveryWorker periodically purges expired touches and flushes due analytics
// deliveries for all active applications.
type DeliveryWorker struct {
	queries       *Queries
	commands      *Commands
	logger        *slog.Logger
	purgeInterval time.Duration
	idleInterval  time.Duration
}

// NewDeliveryWorker constructs a DeliveryWorker with Beacon's default intervals.
func NewDeliveryWorker(queries *Queries, commands *Commands, logger *slog.Logger) *DeliveryWorker {
	if logger == nil {
		logger = slog.Default()
	}
	return &DeliveryWorker{
		queries:       queries,
		commands:      commands,
		logger:        logger,
		purgeInterval: time.Hour,
		idleInterval:  time.Second,
	}
}

// Run executes the expiry and delivery loop until ctx is canceled.
func (w *DeliveryWorker) Run(ctx context.Context) {
	purge := time.NewTimer(0)
	defer purge.Stop()
	for ctx.Err() == nil {
		select {
		case <-purge.C:
			if _, err := w.commands.PurgeTouches.Handle(ctx, PurgeTouchesCmd{}); err != nil {
				w.logger.Warn("touch expiry failed")
			}
			purge.Reset(w.purgeInterval)
		default:
		}
		active := false
		apps, err := w.queries.ActiveApps(ctx)
		if err != nil {
			w.logger.Warn("enrollments unavailable", "kind", ErrorType(err))
		}
		for _, a := range apps {
			ok, err := w.commands.FlushDelivery.Handle(ctx, FlushDeliveryCmd{App: a})
			if err != nil {
				w.logger.Warn("analytics delivery deferred", "app", a.ID, "kind", ErrorType(err))
				continue
			}
			active = active || ok
		}
		if !active {
			select {
			case <-ctx.Done():
				return
			case <-time.After(w.idleInterval):
			}
		}
	}
}
