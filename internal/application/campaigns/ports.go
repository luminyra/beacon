// Package campaigns implements Beacon's application layer using CQS:
// writes are typed writ.Command handlers sharing middleware, and reads are
// direct methods on Queries.
package campaigns

import (
	"context"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/writ"
)

// Transactor executes a callback inside a database transaction carried on ctx.
type Transactor = writ.Transactor

// HealthChecker verifies storage availability for readiness probes.
type HealthChecker interface {
	Ping(ctx context.Context) error
}

// ResourceStore persists and reads campaigns, channels, placements and links.
type ResourceStore interface {
	State(ctx context.Context, app campaign.App, env string) (campaign.CatalogState, error)
	Summary(ctx context.Context, appID, env string) (campaign.CatalogSummary, error)
	CatalogPage(ctx context.Context, app campaign.App, filter campaign.CatalogFilter, limit int, cursor campaign.CatalogCursor) (campaign.CatalogPage, error)
	LockResourceForUpdate(ctx context.Context, appID, env string, kind campaign.ResourceKind, id string) (campaign.ExistingResource, error)
	LockResourceForShare(ctx context.Context, appID, env string, kind campaign.ResourceKind, id string) error
	InsertResource(ctx context.Context, appID, env string, kind campaign.ResourceKind, id, actor string, body any) error
	UpdateResource(ctx context.Context, appID, env, id, actor string, body any) error
	ResolveLink(ctx context.Context, env, key string) (appID string, link campaign.Link, camp campaign.Campaign, placement campaign.Placement, inviter string, err error)
}

// EnrollmentStore persists runtime activation records for prepared target apps.
type EnrollmentStore interface {
	Enrollment(ctx context.Context, issuer, env, appID string) (campaign.EnrollmentBinding, bool, error)
	Enrollments(ctx context.Context, issuer, env string) (map[string]campaign.EnrollmentBinding, error)
	CreateEnrollment(ctx context.Context, issuer, env string, enrollment campaign.Enrollment) error
}

// TrafficStore persists touches, shares, bindings, conversions and user erasure.
type TrafficStore interface {
	RecordTouchAndRedirect(ctx context.Context, touch, anon, appID, env string, dims map[string]string, inviter string) error
	// FindTouch returns the app of a touch that is still kept, and its age.
	FindTouch(ctx context.Context, env, touch string) (appID string, age time.Duration, err error)
	RecordEventDelivery(ctx context.Context, env, touch, event, platform string) error
	UpsertShare(ctx context.Context, code, linkID, inviter string) (string, error)
	// BindTouch claims a touch no older than window.
	BindTouch(ctx context.Context, appID, env, touch, subject string, window time.Duration) error
	ForgetUser(ctx context.Context, appID, env, subject string) error
	// DeleteUser does what ForgetUser does, and erases the user's invitations.
	DeleteUser(ctx context.Context, appID, env, subject string) error
	// RecordConversionDelivery credits a touch of app that the outcome followed
	// within the app's window.
	RecordConversionDelivery(ctx context.Context, app campaign.App, env, deliveryID, event, subject string, occurred time.Time) error
}

// DeliveryStore manages the durable analytics delivery queue and touch expiry.
type DeliveryStore interface {
	LeaseDelivery(ctx context.Context, appID, env string) (campaign.Delivery, bool, error)
	CompleteDelivery(ctx context.Context, appID, env, id string) error
	// PurgeExpiredTouches deletes touches past their app's retention, and gives
	// up deliveries older than campaign.RetentionDays.
	PurgeExpiredTouches(ctx context.Context, env string) error
}

// AnalyticsClient communicates with Mast for funnel reports and event delivery.
type AnalyticsClient interface {
	Funnel(ctx context.Context, app campaign.App, q campaign.FunnelQuery) (campaign.FunnelResult, error)
	Deliver(ctx context.Context, app campaign.App, env string, d campaign.Delivery) error
}
