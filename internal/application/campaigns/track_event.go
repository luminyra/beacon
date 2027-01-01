package campaigns

import (
	"context"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

// TrackEventCmd records an anonymous allowlisted app event for an active touch.
type TrackEventCmd struct {
	Touch    string
	Event    string
	Platform string
	OptedOut bool
}

// Validate checks touch and platform format before reading storage.
func (c TrackEventCmd) Validate() error {
	if !campaign.ValidCode(c.Touch) || !campaign.ValidTag(c.Platform) {
		return campaign.ErrInvalid
	}
	return nil
}

type trackEventHandler struct {
	resolver appResolver
	traffic  TrafficStore
}

func (h trackEventHandler) Handle(ctx context.Context, cmd TrackEventCmd) (struct{}, error) {
	if cmd.OptedOut {
		return struct{}{}, nil
	}
	appID, age, err := h.traffic.FindTouch(ctx, h.resolver.cfg.Env, cmd.Touch)
	if err != nil {
		return struct{}{}, err
	}
	a, err := h.resolver.resolveApp(ctx, appID)
	if err != nil {
		if campaign.IsRefusal(err) {
			err = campaign.ErrInvalid
		}
		return struct{}{}, err
	}
	if age >= a.Window() {
		return struct{}{}, campaign.ErrUnavailable
	}
	if !a.AllowsEvent(cmd.Event) {
		return struct{}{}, campaign.ErrInvalid
	}
	return struct{}{}, h.traffic.RecordEventDelivery(ctx, h.resolver.cfg.Env, cmd.Touch, cmd.Event, cmd.Platform)
}
