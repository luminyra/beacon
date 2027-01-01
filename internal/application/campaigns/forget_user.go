package campaigns

import (
	"context"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

// ForgetUserCmd erases a user's touches, pending deliveries, personal shares,
// and inviter references within an app and environment. Their invitations are
// no attribution data and stay, unless the account itself is gone.
type ForgetUserCmd struct {
	AppID   string
	Subject string
	// Deleted says that Ward deleted the account: the invitations it issued
	// are revoked too, and it is taken out of the redemption records.
	Deleted bool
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
	a, err := h.resolver.enabledApp(ctx, cmd.AppID)
	if err != nil {
		return struct{}{}, err
	}
	erase := h.traffic.ForgetUser
	if cmd.Deleted {
		erase = h.traffic.DeleteUser
	}
	return struct{}{}, erase(ctx, a.ID, h.resolver.cfg.Env, cmd.Subject)
}
