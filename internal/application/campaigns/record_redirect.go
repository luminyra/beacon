package campaigns

import (
	"context"
	"log/slog"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

// RecordRedirectCmd resolves a short link or personal referral code and
// optionally records a consented visit touch and redirect delivery.
type RecordRedirectCmd struct {
	Code        string
	RecordTouch bool
}

// Validate rejects malformed codes before touching storage.
func (c RecordRedirectCmd) Validate() error {
	if !campaign.ValidCode(c.Code) {
		return campaign.ErrUnavailable
	}
	return nil
}

// RecordRedirectResult carries the resolved destination URL for HTTP 302.
type RecordRedirectResult struct {
	Destination string
}

type recordRedirectHandler struct {
	resolver  appResolver
	resources ResourceStore
	traffic   TrafficStore
	newCode   func() string
	now       func() time.Time
	logger    *slog.Logger
}

func (h recordRedirectHandler) Handle(ctx context.Context, cmd RecordRedirectCmd) (RecordRedirectResult, error) {
	target, err := h.resolver.resolveTarget(ctx, h.resources, h.now(), cmd.Code)
	if err != nil {
		return RecordRedirectResult{}, err
	}
	touch := ""
	if cmd.RecordTouch {
		candidate := h.newCode()
		anon := "beacon_" + h.newCode()
		// A tracking failure must not break an already resolved link.
		if err := h.traffic.RecordTouchAndRedirect(ctx, candidate, anon, target.App.ID, h.resolver.cfg.Env, target.VisitDimensions(), target.Inviter); err == nil {
			touch = candidate
		} else {
			h.logger.Warn("touch recording failed", "kind", ErrorType(err))
		}
	}
	return RecordRedirectResult{Destination: target.RedirectURL(touch)}, nil
}
