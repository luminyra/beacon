package campaigns

import (
	"context"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

// EnrollAppCmd activates a prepared enrollment target.
type EnrollAppCmd struct {
	Identity campaign.Identity
	AppID    string
}

// EnrollAppResult reports the activated enrollment state.
type EnrollAppResult struct {
	Enabled bool `json:"enabled"`
}

type enrollAppHandler struct {
	resolver    appResolver
	enrollments EnrollmentStore
}

func (h enrollAppHandler) Handle(ctx context.Context, cmd EnrollAppCmd) (EnrollAppResult, error) {
	if !campaign.CanProvision(cmd.Identity, h.resolver.cfg.Enrollment) {
		return EnrollAppResult{}, campaign.ErrForbidden
	}
	if !campaign.ValidAppID(cmd.AppID) {
		return EnrollAppResult{}, campaign.ErrInvalid
	}
	a, prepared := h.resolver.cfg.Profile(cmd.AppID)
	enabled, err := h.resolver.enabled(ctx, a, prepared)
	if err != nil {
		return EnrollAppResult{}, err
	}
	if !prepared {
		return EnrollAppResult{}, campaign.ErrForbidden
	}
	if !enabled {
		err = h.enrollments.CreateEnrollment(ctx, h.resolver.cfg.Issuer, h.resolver.cfg.Env, campaign.Enrollment{
			AppID:      a.ID,
			AdminApp:   a.AdminApp,
			AdminRole:  a.AdminRole,
			EnrolledBy: cmd.Identity.UserID,
		})
		if err != nil {
			return EnrollAppResult{}, err
		}
		ok, err := h.resolver.enabled(ctx, a, true)
		if err != nil {
			return EnrollAppResult{}, err
		}
		if !ok {
			return EnrollAppResult{}, campaign.ErrConflict
		}
	}
	return EnrollAppResult{Enabled: true}, nil
}
