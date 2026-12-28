package campaigns

import (
	"errors"
	"strings"
	"testing"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

func TestQueriesOperatorAndEnrollments(t *testing.T) {
	store, _, queries, _ := testHarness()
	ctx := t.Context()

	opDemo := campaign.Identity{AppID: "demo", UserID: "dan", Roles: []string{"beacon_admin"}}
	prov := campaign.Identity{AppID: "platform", UserID: "alice", Roles: []string{"beacon_provision"}}
	shopMgr := campaign.Identity{AppID: "platform", UserID: "bob", Roles: []string{"shop_admin"}}
	ordinary := campaign.Identity{AppID: "demo", UserID: "carol"}

	if err := queries.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	store.pingErr = errors.New("down")
	if err := queries.Ready(ctx); err == nil {
		t.Fatal("expected ping error")
	}
	store.pingErr = nil

	info, err := queries.Operator(ctx, opDemo, "")
	if err != nil || len(info.Apps) != 1 || info.Apps[0] != "demo" || info.Attribution != "last" || info.CanEnroll {
		t.Fatalf("demo operator = %+v %v", info, err)
	}
	if _, err := queries.Operator(ctx, ordinary, ""); !errors.Is(err, campaign.ErrForbidden) {
		t.Fatalf("ordinary operator = %v", err)
	}
	// Provisioner with no active apps still succeeds with can_enroll=true.
	provInfo, err := queries.Operator(ctx, prov, "")
	if err != nil || !provInfo.CanEnroll || len(provInfo.Apps) != 0 || len(provInfo.Destinations) != 0 {
		t.Fatalf("provisioner operator = %+v %v", provInfo, err)
	}
	if _, err := queries.Operator(ctx, prov, "shop"); !errors.Is(err, campaign.ErrForbidden) {
		t.Fatalf("provisioner selecting inactive target = %v", err)
	}

	// EnrollmentStatus before activation.
	st, err := queries.EnrollmentStatus(ctx, prov, "shop")
	if err != nil || st.Enabled || !st.CanEnroll {
		t.Fatalf("prov status = %+v %v", st, err)
	}
	if _, err := queries.EnrollmentStatus(ctx, shopMgr, "shop"); !errors.Is(err, campaign.ErrForbidden) {
		t.Fatalf("manager before activation = %v", err)
	}
	if _, err := queries.EnrollmentStatus(ctx, prov, "../bad"); !errors.Is(err, campaign.ErrInvalid) {
		t.Fatalf("invalid app id = %v", err)
	}

	// Activate shop and re-check.
	store.enrollments["shop"] = campaign.EnrollmentBinding{AdminApp: "platform", AdminRole: "shop_admin"}
	st, err = queries.EnrollmentStatus(ctx, shopMgr, "shop")
	if err != nil || !st.Enabled || st.CanEnroll {
		t.Fatalf("manager after activation = %+v %v", st, err)
	}
	apps, err := queries.ActiveApps(ctx)
	if err != nil || len(apps) != 2 {
		t.Fatalf("ActiveApps = %v %v", apps, err)
	}

	// Conflict is 409 for provisioner and 403 for non-provisioner.
	store.enrollments["shop"] = campaign.EnrollmentBinding{AdminApp: "platform", AdminRole: "stale"}
	if _, err := queries.EnrollmentStatus(ctx, prov, "shop"); !errors.Is(err, campaign.ErrConflict) {
		t.Fatalf("conflict for provisioner = %v", err)
	}
	if _, err := queries.EnrollmentStatus(ctx, shopMgr, "shop"); !errors.Is(err, campaign.ErrForbidden) {
		t.Fatalf("conflict for non-provisioner = %v", err)
	}
}

func TestQueriesCatalogSummaryStateAndFunnel(t *testing.T) {
	store, _, queries, _ := testHarness()
	ctx := t.Context()
	op := campaign.Identity{AppID: "demo", UserID: "dan", Roles: []string{"beacon_admin"}}

	store.summary = campaign.CatalogSummary{Campaigns: 2, Channels: 1, Placements: 1, Links: 3, EligibleCampaigns: 1}
	sum, err := queries.Summary(ctx, op, "demo", "prod")
	if err != nil || sum != store.summary {
		t.Fatalf("Summary = %+v %v", sum, err)
	}
	if _, err := queries.Summary(ctx, op, "demo", "dev"); !errors.Is(err, campaign.ErrForbidden) {
		t.Fatalf("wrong env summary = %v", err)
	}
	if _, err := queries.State(ctx, op, "demo", "prod"); err != nil {
		t.Fatal(err)
	}
	if _, err := queries.Catalog(ctx, op, "demo", "prod", campaign.CatalogQueryParams{Kind: "bogus"}); !errors.Is(err, campaign.ErrInvalid) {
		t.Fatalf("invalid catalog kind = %v", err)
	}
	if _, err := queries.Catalog(ctx, op, "demo", "prod", campaign.CatalogQueryParams{Kind: "links"}); err != nil {
		t.Fatal(err)
	}

	store.funnelResult = campaign.FunnelResult{Steps: []campaign.FunnelStep{{Name: "redirect", Count: 5, Unique: 4, Reached: 4}}}
	res, err := queries.Funnel(ctx, op, "demo", "prod", campaign.FunnelQuery{Steps: []string{"redirect"}})
	if err != nil || len(res.Steps) != 1 || store.funnelQuery.Env != "prod" || store.funnelQuery.Source != "beacon" || store.funnelQuery.Attribution != "last" {
		t.Fatalf("Funnel = %+v query=%+v err=%v", res, store.funnelQuery, err)
	}
	if err := queries.AuthorizeConversion(ctx, "demo", "Bearer "+strings.Repeat("b", 32)); err != nil {
		t.Fatal(err)
	}
	if err := queries.AuthorizeConversion(ctx, "demo", "Bearer wrong"); !errors.Is(err, campaign.ErrUnauthorized) {
		t.Fatalf("wrong conversion auth = %v", err)
	}
}
