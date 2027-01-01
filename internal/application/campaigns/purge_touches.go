package campaigns

import "context"

// PurgeTouchesCmd deletes touches past the retention of their app.
type PurgeTouchesCmd struct{}

type purgeTouchesHandler struct {
	env      string
	delivery DeliveryStore
}

func (h purgeTouchesHandler) Handle(ctx context.Context, _ PurgeTouchesCmd) (struct{}, error) {
	return struct{}{}, h.delivery.PurgeExpiredTouches(ctx, h.env)
}
