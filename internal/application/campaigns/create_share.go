package campaigns

import (
	"context"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

// CreateShareCmd creates or returns a stable personal referral link for a user.
type CreateShareCmd struct {
	Identity campaign.Identity
	Code     string
}

type createShareHandler struct {
	resolver  appResolver
	resources ResourceStore
	traffic   TrafficStore
	newCode   func() string
	now       func() time.Time
}

func (h createShareHandler) Handle(ctx context.Context, cmd CreateShareCmd) (campaign.ShareLink, error) {
	a, err := h.resolver.resolveApp(ctx, cmd.Identity.AppID)
	if err != nil {
		return campaign.ShareLink{}, err
	}
	target, err := h.resolver.resolveTarget(ctx, h.resources, h.now(), cmd.Code)
	if err != nil {
		return campaign.ShareLink{}, err
	}
	if target.App.ID != a.ID || target.Inviter != "" || !target.Link.Shareable {
		return campaign.ShareLink{}, campaign.ErrUnavailable
	}
	token, err := h.traffic.UpsertShare(ctx, h.newCode(), cmd.Code, cmd.Identity.UserID)
	if err != nil {
		return campaign.ShareLink{}, err
	}
	return campaign.ShareLink{Code: token, URL: a.ShortURL(token)}, nil
}
