package campaigns

import (
	"context"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

// BindTouchCmd claims an unbound, non-self-invited touch for an authenticated user.
type BindTouchCmd struct {
	Identity campaign.Identity
	Touch    string
	OptedOut bool
}

type bindTouchHandler struct {
	resolver appResolver
	traffic  TrafficStore
}

func (h bindTouchHandler) Handle(ctx context.Context, cmd BindTouchCmd) (struct{}, error) {
	a, err := h.resolver.resolveApp(ctx, cmd.Identity.AppID)
	if err != nil {
		return struct{}{}, err
	}
	if !campaign.ValidCode(cmd.Touch) {
		return struct{}{}, campaign.ErrInvalid
	}
	if cmd.OptedOut {
		return struct{}{}, nil
	}
	// Deliberately return the same response for unknown, self and already
	// claimed touches. A bearer cannot use this API to discover an inviter.
	return struct{}{}, h.traffic.BindTouch(ctx, a.ID, h.resolver.cfg.Env, cmd.Touch, cmd.Identity.UserID, a.Window())
}
