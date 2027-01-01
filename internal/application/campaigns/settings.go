package campaigns

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

// SettingsStore persists the rules that operators change at run time.
type SettingsStore interface {
	// Settings reports false for an app whose operators saved nothing.
	Settings(ctx context.Context, appID, env string) (campaign.SavedSettings, bool, error)
	// LockSettings holds the settings until the transaction ends, for a change
	// or else shared with others who need them to stay.
	LockSettings(ctx context.Context, appID, env string, change bool) error
	SaveSettings(ctx context.Context, appID, env string, change campaign.SettingsChange) error
	// SettingsChanges lists the changes before a revision, newest first.
	SettingsChanges(ctx context.Context, appID, env string, before int64, limit int) ([]campaign.SettingsChange, error)
	// CampaignsUsing returns some of the campaigns that lead to any of the
	// destinations now or will once they start.
	CampaignsUsing(ctx context.Context, appID, env string, destinations []string) ([]campaign.Campaign, error)
}

// AppSettings are the settings of an app as operators read them.
type AppSettings struct {
	campaign.Settings
	// Revision goes back with a save. It is "0" while those of the deployment
	// configuration hold.
	Revision string `json:"revision"`
	// Saved is whether operators saved settings.
	Saved bool `json:"saved"`
	// Editable is whether the caller may save some.
	Editable  bool       `json:"editable"`
	UpdatedBy string     `json:"updated_by,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// SettingsChanges is a page of changes, newest first.
type SettingsChanges struct {
	Items []campaign.SettingsChange `json:"items"`
	Next  string                    `json:"next_cursor,omitempty"`
}

// withSettings puts what operators saved in place of a's configured rules.
// Settings that cannot be read stop the app: those of the configuration could
// open a destination again that an operator removed.
func (r appResolver) withSettings(ctx context.Context, a campaign.App) (campaign.App, campaign.SavedSettings, error) {
	saved, found, err := r.settings.Settings(ctx, a.ID, r.cfg.Env)
	if err != nil || !found {
		return a, campaign.SavedSettings{}, err
	}
	if saved.Validate() != nil {
		return a, campaign.SavedSettings{}, errors.New("unreadable settings of app " + a.ID)
	}
	return a.WithSettings(saved.Settings), saved, nil
}

// SaveSettingsCmd replaces the settings of an app.
type SaveSettingsCmd struct {
	Identity campaign.Identity
	AppID    string
	Env      string
	Settings campaign.Settings
	// Revision is that of the settings the caller read, which it must name: a
	// save never undoes another unseen.
	Revision string
}

type saveSettingsHandler struct {
	resolver appResolver
	now      func() time.Time
}

func (h saveSettingsHandler) Handle(ctx context.Context, cmd SaveSettingsCmd) (AppSettings, error) {
	env, store := h.resolver.cfg.Env, h.resolver.settings
	a, err := h.resolver.manage(ctx, cmd.Identity, cmd.AppID, cmd.Env)
	if err != nil {
		return AppSettings{}, err
	}
	if !campaign.Configures(cmd.Identity, a) {
		return AppSettings{}, campaign.ErrForbidden
	}
	next := cmd.Settings.Normalized()
	if cmd.Revision == "" || next.Validate() != nil {
		return AppSettings{}, campaign.ErrInvalid
	}
	if err := store.LockSettings(ctx, a.ID, env, true); err != nil {
		return AppSettings{}, err
	}
	a, saved, err := h.resolver.withSettings(ctx, a)
	if err != nil {
		return AppSettings{}, err
	}
	if cmd.Revision != strconv.FormatInt(saved.Revision, 10) {
		return AppSettings{}, campaign.ErrChanged
	}
	before := a.Settings()
	if gone := before.Removed(next); len(gone) > 0 {
		using, err := store.CampaignsUsing(ctx, a.ID, env, gone)
		if err != nil {
			return AppSettings{}, err
		}
		if len(using) > 0 {
			return AppSettings{}, &campaign.DestinationInUseError{Campaigns: using}
		}
	}
	change := campaign.SettingsChange{Revision: saved.Revision + 1, Actor: cmd.Identity.UserID, ChangedAt: h.now(), Before: before, After: next}
	if err := store.SaveSettings(ctx, a.ID, env, change); err != nil {
		return AppSettings{}, err
	}
	return appSettings(next, campaign.SavedSettings{Revision: change.Revision, UpdatedBy: change.Actor, UpdatedAt: change.ChangedAt}, true), nil
}

func appSettings(s campaign.Settings, saved campaign.SavedSettings, editable bool) AppSettings {
	out := AppSettings{Settings: s, Revision: strconv.FormatInt(saved.Revision, 10), Saved: saved.Revision > 0, Editable: editable}
	if out.Saved {
		out.UpdatedBy, out.UpdatedAt = saved.UpdatedBy, &saved.UpdatedAt
	}
	return out
}

// Settings returns the rules that hold for an authorized app.
func (q *Queries) Settings(ctx context.Context, id campaign.Identity, appID, env string) (AppSettings, error) {
	a, err := q.resolver.manage(ctx, id, appID, env)
	if err != nil {
		return AppSettings{}, err
	}
	a, saved, err := q.resolver.withSettings(ctx, a)
	if err != nil {
		return AppSettings{}, err
	}
	return appSettings(a.Settings(), saved, campaign.Configures(id, a)), nil
}

const settingsChangesPage = 20

// SettingsChanges returns who changed the settings of an authorized app, and
// how, before the revision that cursor names.
func (q *Queries) SettingsChanges(ctx context.Context, id campaign.Identity, appID, env, cursor string) (SettingsChanges, error) {
	a, err := q.resolver.manage(ctx, id, appID, env)
	if err != nil {
		return SettingsChanges{}, err
	}
	before := int64(math.MaxInt64)
	if cursor != "" {
		if before, err = strconv.ParseInt(cursor, 10, 64); err != nil || before < 1 {
			return SettingsChanges{}, campaign.ErrInvalid
		}
	}
	items, err := q.resolver.settings.SettingsChanges(ctx, a.ID, q.resolver.cfg.Env, before, settingsChangesPage+1)
	if err != nil {
		return SettingsChanges{}, err
	}
	out := SettingsChanges{Items: items}
	if len(items) > settingsChangesPage {
		out.Items = items[:settingsChangesPage]
		out.Next = strconv.FormatInt(out.Items[settingsChangesPage-1].Revision, 10)
	}
	if out.Items == nil {
		out.Items = []campaign.SettingsChange{}
	}
	return out, nil
}
