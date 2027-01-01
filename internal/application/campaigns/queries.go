package campaigns

import (
	"context"
	"errors"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

// Queries implements all read-only use cases directly without writ command wrappers.
type Queries struct {
	invitations InvitationStore
	resolver    appResolver
	resources   ResourceStore
	health      HealthChecker
	analytics   AnalyticsClient
}

// QueryDeps wires the read-side ports for Queries.
type QueryDeps struct {
	Invitations InvitationStore
	Config      campaign.Config
	Resources   ResourceStore
	Enrollments EnrollmentStore
	Settings    SettingsStore
	Health      HealthChecker
	Analytics   AnalyticsClient
}

// NewQueries constructs Beacon's read-side query facade.
func NewQueries(deps QueryDeps) *Queries {
	return &Queries{
		invitations: deps.Invitations,
		resolver:    appResolver{cfg: deps.Config, enrollments: deps.Enrollments, settings: deps.Settings},
		resources:   deps.Resources,
		health:      deps.Health,
		analytics:   deps.Analytics,
	}
}

// Ready checks storage connectivity for readiness probes.
func (q *Queries) Ready(ctx context.Context) error {
	return q.health.Ping(ctx)
}

// CanProvision reports whether id holds provisioning authority.
func (q *Queries) CanProvision(id campaign.Identity) bool {
	return campaign.CanProvision(id, q.resolver.cfg.Enrollment)
}

// ActiveApps returns all static apps plus currently activated enrollment
// targets, as the deployment configures them.
func (q *Queries) ActiveApps(ctx context.Context) ([]campaign.App, error) {
	return q.resolver.activeApps(ctx)
}

// ResolveApp resolves an app profile, as configured, and ensures it is
// currently enabled.
func (q *Queries) ResolveApp(ctx context.Context, appID string) (campaign.App, error) {
	return q.resolver.enabledApp(ctx, appID)
}

// AuthorizeAdmin verifies that id may administer appID in env.
func (q *Queries) AuthorizeAdmin(ctx context.Context, id campaign.Identity, appID, env string) (campaign.App, error) {
	return q.resolver.authorizeAdmin(ctx, id, appID, env)
}

// AuthorizeConversion verifies that appID is enabled and authHeader matches its
// conversion key.
func (q *Queries) AuthorizeConversion(ctx context.Context, appID, authHeader string) error {
	a, err := q.resolver.enabledApp(ctx, appID)
	if err != nil && !campaign.IsRefusal(err) {
		return err
	}
	if err != nil || !a.CheckConversionKey(authHeader) {
		return campaign.ErrUnauthorized
	}
	return nil
}

// Operator returns the calling operator's visible apps, environment and selected
// app metadata.
func (q *Queries) Operator(ctx context.Context, id campaign.Identity, selectedApp string) (campaign.OperatorInfo, error) {
	active, err := q.resolver.activeApps(ctx)
	if err != nil {
		return campaign.OperatorInfo{}, err
	}
	apps := []string{}
	var chosen *campaign.App
	for _, a := range active {
		if !campaign.Manages(id, a) {
			continue
		}
		apps = append(apps, a.ID)
		if selectedApp == a.ID || selectedApp == "" && chosen == nil {
			appCopy := a
			chosen = &appCopy
		}
	}
	provision := q.CanProvision(id)
	if chosen == nil && (selectedApp != "" || !provision) {
		return campaign.OperatorInfo{}, campaign.ErrForbidden
	}
	out := campaign.OperatorInfo{
		ID:           id.UserID,
		Apps:         apps,
		Env:          q.resolver.cfg.Env,
		Destinations: []string{},
		Events:       []string{},
		CanEnroll:    provision,
	}
	if chosen != nil {
		a, _, err := q.resolver.withSettings(ctx, *chosen)
		if err != nil {
			return campaign.OperatorInfo{}, err
		}
		out.Events = a.EventsVocabulary()
		out.Attribution = a.Attribution
		out.WindowDays = a.Settings().WindowDays
		out.Destinations = a.Destinations
	}
	return out, nil
}

// EnrollmentStatus returns whether appID is enabled and whether id can activate it.
func (q *Queries) EnrollmentStatus(ctx context.Context, id campaign.Identity, appID string) (campaign.EnrollmentStatus, error) {
	if !campaign.ValidAppID(appID) {
		return campaign.EnrollmentStatus{}, campaign.ErrInvalid
	}
	provision := q.CanProvision(id)
	a, prepared := q.resolver.cfg.Profile(appID)
	if !provision && (a.ID == "" || !campaign.Manages(id, a)) {
		return campaign.EnrollmentStatus{}, campaign.ErrForbidden
	}
	enabled, err := q.resolver.enabled(ctx, a, prepared)
	if err != nil {
		if errors.Is(err, campaign.ErrConflict) && !provision {
			return campaign.EnrollmentStatus{}, campaign.ErrForbidden
		}
		return campaign.EnrollmentStatus{}, err
	}
	if !provision && !enabled {
		return campaign.EnrollmentStatus{}, campaign.ErrForbidden
	}
	return campaign.EnrollmentStatus{
		Enabled:   enabled,
		CanEnroll: provision && prepared && !enabled,
	}, nil
}

// State returns the full catalog state for an authorized app and environment.
func (q *Queries) State(ctx context.Context, id campaign.Identity, appID, env string) (campaign.CatalogState, error) {
	a, err := q.resolver.authorizeAdmin(ctx, id, appID, env)
	if err != nil {
		return campaign.CatalogState{}, err
	}
	return q.resources.State(ctx, a, q.resolver.cfg.Env)
}

// Summary returns aggregate resource counts for an authorized app and environment.
func (q *Queries) Summary(ctx context.Context, id campaign.Identity, appID, env string) (campaign.CatalogSummary, error) {
	a, err := q.resolver.authorizeAdmin(ctx, id, appID, env)
	if err != nil {
		return campaign.CatalogSummary{}, err
	}
	return q.resources.Summary(ctx, a.ID, q.resolver.cfg.Env)
}

// Catalog returns one paginated catalog slice with related entities for an
// authorized app and environment.
func (q *Queries) Catalog(ctx context.Context, id campaign.Identity, appID, env string, params campaign.CatalogQueryParams) (campaign.CatalogPage, error) {
	a, err := q.resolver.authorizeAdmin(ctx, id, appID, env)
	if err != nil {
		return campaign.CatalogPage{}, err
	}
	filter, limit, cursor, err := campaign.ParseCatalogQuery(params, a.ID, q.resolver.cfg.Env)
	if err != nil {
		return campaign.CatalogPage{}, err
	}
	return q.resources.CatalogPage(ctx, a, filter, limit, cursor)
}

// Funnel runs a Mast funnel query scoped to Beacon's environment and source.
func (q *Queries) Funnel(ctx context.Context, id campaign.Identity, appID, env string, query campaign.FunnelQuery) (campaign.FunnelResult, error) {
	a, err := q.resolver.authorizeAdmin(ctx, id, appID, env)
	if err != nil {
		return campaign.FunnelResult{}, err
	}
	query.Env = q.resolver.cfg.Env
	query.Source = "beacon"
	if query.Attribution == "" {
		query.Attribution = a.Attribution
	}
	return q.analytics.Funnel(ctx, a, query)
}
