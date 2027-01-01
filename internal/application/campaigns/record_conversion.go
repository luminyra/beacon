package campaigns

import (
	"context"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

// RecordConversionCmd verifies a backend conversion secret and attributes a
// verified business fact to the subject's eligible touch.
type RecordConversionCmd struct {
	AppID      string
	AuthHeader string
	Fact       campaign.ConversionFact
}

type recordConversionHandler struct {
	resolver appResolver
	traffic  TrafficStore
	now      func() time.Time
}

func (h recordConversionHandler) Handle(ctx context.Context, cmd RecordConversionCmd) (struct{}, error) {
	a, err := h.resolver.resolveApp(ctx, cmd.AppID)
	if err != nil && !campaign.IsRefusal(err) {
		return struct{}{}, err
	}
	if err != nil || !a.CheckConversionKey(cmd.AuthHeader) {
		return struct{}{}, campaign.ErrUnauthorized
	}
	if err := cmd.Fact.Validate(a, h.now()); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.traffic.RecordConversionDelivery(
		ctx, a, h.resolver.cfg.Env,
		cmd.Fact.DeliveryID(), cmd.Fact.Event, cmd.Fact.Subject,
		cmd.Fact.Occurred,
	)
}
