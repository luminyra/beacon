package campaigns

import (
	"context"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

// ForgetUserCmd erases a user's touches, pending deliveries, personal shares,
// and inviter references within an app and environment.
type ForgetUserCmd struct {
	AppID   string
	Subject string
}

// Validate checks that app and subject identifiers are present.
func (c ForgetUserCmd) Validate() error {
	if c.AppID == "" || c.Subject == "" {
		return campaign.ErrInvalid
	}
	return nil
}

type forgetUserHandler struct {
	resolver appResolver
	traffic  TrafficStore
}

func (h forgetUserHandler) Handle(ctx context.Context, cmd ForgetUserCmd) (struct{}, error) {
	a, err := h.resolver.resolveApp(ctx, cmd.AppID)
	if err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.traffic.ForgetUser(ctx, a.ID, h.resolver.cfg.Env, cmd.Subject)
}
