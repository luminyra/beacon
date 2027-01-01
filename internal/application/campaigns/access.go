package campaigns

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

type appResolver struct {
	cfg         campaign.Config
	enrollments EnrollmentStore
	settings    SettingsStore
}

func (r appResolver) enabled(ctx context.Context, a campaign.App, prepared bool) (bool, error) {
	if !prepared {
		return a.ID != "", nil
	}
	binding, found, err := r.enrollments.Enrollment(ctx, r.cfg.Issuer, r.cfg.Env, a.ID)
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	if !a.MatchesEnrollment(binding) {
		return false, campaign.ErrConflict
	}
	return true, nil
}

// resolveApp returns an enabled app with the settings that hold for it.
func (r appResolver) resolveApp(ctx context.Context, appID string) (campaign.App, error) {
	a, err := r.enabledApp(ctx, appID)
	if err != nil {
		return campaign.App{}, err
	}
	a, _, err = r.withSettings(ctx, a)
	if err != nil {
		return campaign.App{}, err
	}
	return a, nil
}

// enabledApp returns an enabled app as configured, without its settings, for
// what does not depend on them.
func (r appResolver) enabledApp(ctx context.Context, appID string) (campaign.App, error) {
	a, prepared := r.cfg.Profile(appID)
	ok, err := r.enabled(ctx, a, prepared)
	if err != nil {
		return campaign.App{}, err
	}
	if !ok {
		return campaign.App{}, campaign.ErrForbidden
	}
	return a, nil
}

// activeApps returns the enabled apps as configured, without their settings.
func (r appResolver) activeApps(ctx context.Context) ([]campaign.App, error) {
	if len(r.cfg.Enrollment.Targets) == 0 {
		return r.cfg.Apps, nil
	}
	enrolled, err := r.enrollments.Enrollments(ctx, r.cfg.Issuer, r.cfg.Env)
	if err != nil {
		return nil, err
	}
	out := append([]campaign.App(nil), r.cfg.Apps...)
	for _, a := range r.cfg.Enrollment.Targets {
		if binding, ok := enrolled[a.ID]; ok && a.MatchesEnrollment(binding) {
			out = append(out, a)
		}
	}
	return out, nil
}

// authorizeAdmin returns the app that id manages with the settings that hold for
// it.
func (r appResolver) authorizeAdmin(ctx context.Context, id campaign.Identity, appID, env string) (campaign.App, error) {
	a, err := r.manage(ctx, id, appID, env)
	if err != nil {
		return campaign.App{}, err
	}
	a, _, err = r.withSettings(ctx, a)
	if err != nil {
		return campaign.App{}, err
	}
	return a, nil
}

// manage returns the app that id manages as configured, without its settings.
func (r appResolver) manage(ctx context.Context, id campaign.Identity, appID, env string) (campaign.App, error) {
	a, prepared := r.cfg.Profile(appID)
	if a.ID == "" || !campaign.Manages(id, a) || env != r.cfg.Env {
		return campaign.App{}, campaign.ErrForbidden
	}
	ok, err := r.enabled(ctx, a, prepared)
	if err != nil && !errors.Is(err, campaign.ErrConflict) {
		return campaign.App{}, err
	}
	if !ok {
		return campaign.App{}, campaign.ErrForbidden
	}
	return a, nil
}

func (r appResolver) resolveTarget(ctx context.Context, resources ResourceStore, now time.Time, key string) (campaign.ResolvedTarget, error) {
	var t campaign.ResolvedTarget
	if !campaign.ValidCode(key) {
		return t, campaign.ErrUnavailable
	}
	appID, link, camp, placement, inviter, err := resources.ResolveLink(ctx, r.cfg.Env, key)
	if err != nil {
		return t, err
	}
	t.Link, t.Campaign, t.Placement, t.Inviter = link, camp, placement, inviter
	t.App, err = r.resolveApp(ctx, appID)
	if err != nil && !campaign.IsRefusal(err) {
		return campaign.ResolvedTarget{}, err
	}
	if err != nil || !t.IsResolvableAt(now) {
		return campaign.ResolvedTarget{}, campaign.ErrUnavailable
	}
	return t, nil
}

// ErrorType classifies an infrastructure error without exposing secret values
// such as DSNs or payloads.
func ErrorType(err error) string {
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		return state.SQLState()
	}
	return "internal"
}

func safeLogError(err error) slog.Value {
	if campaign.IsRefusal(err) || errors.Is(err, campaign.ErrDownstream) {
		return slog.StringValue(err.Error())
	}
	return slog.StringValue(ErrorType(err))
}
