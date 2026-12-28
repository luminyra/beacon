package campaigns

import "context"

// PurgeTouchesCmd deletes touches older than the 720-hour attribution window.
type PurgeTouchesCmd struct{}

type purgeTouchesHandler struct {
	env      string
	delivery DeliveryStore
}

func (h purgeTouchesHandler) Handle(ctx context.Context, _ PurgeTouchesCmd) (struct{}, error) {
	return struct{}{}, h.delivery.PurgeExpiredTouches(ctx, h.env)
}
