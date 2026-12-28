package campaigns

import (
	"context"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

// FlushDeliveryCmd leases and delivers one due analytics event for App to Mast.
type FlushDeliveryCmd struct {
	App campaign.App
}

// Validate ensures an app ID is provided.
func (c FlushDeliveryCmd) Validate() error {
	if c.App.ID == "" {
		return campaign.ErrInvalid
	}
	return nil
}

type flushDeliveryHandler struct {
	env       string
	delivery  DeliveryStore
	analytics AnalyticsClient
}

// Handle leases one record without holding a transaction during the HTTP call.
// A crash releases it on timeout. Mast deduplicates the stable event ID.
func (h flushDeliveryHandler) Handle(ctx context.Context, cmd FlushDeliveryCmd) (bool, error) {
	d, ok, err := h.delivery.LeaseDelivery(ctx, cmd.App.ID, h.env)
	if err != nil || !ok {
		return false, err
	}
	if err := h.analytics.Deliver(ctx, cmd.App, h.env, d); err != nil {
		return true, err
	}
	err = h.delivery.CompleteDelivery(ctx, cmd.App.ID, h.env, d.ID)
	return true, err
}
