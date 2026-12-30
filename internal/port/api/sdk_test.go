package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/beacon/sdk/go"
)

// Exercise the SDK through Beacon's actual router and strict request decoders.
func TestGoSDK(t *testing.T) {
	store, handler := setupAPI(t)
	store.funnelResult.Steps = []campaign.FunnelStep{{Name: "redirect", Count: 2, Unique: 1, Reached: 1}}
	code := campaign.NewCode()
	store.resolveApp = "demo"
	store.activeTouchApp = "demo"
	store.resolveCamp = campaign.Campaign{Resource: campaign.Resource{ID: "c1"}, Destination: "https://www.example.org/start", Status: "active"}
	store.resolvePlace = campaign.Placement{Resource: campaign.Resource{ID: "p1"}, Channel: "ch1"}
	store.resolveLink = campaign.Link{Resource: campaign.Resource{ID: code}, Status: "active", Shareable: true}
	ts := httptest.NewServer(handler)
	defer ts.Close()
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	client := func(app, token string, optedOut bool) *beacon.Client {
		t.Helper()
		c, err := beacon.New(beacon.Config{BaseURL: ts.URL, App: app, Env: "prod", Token: token, OptedOut: optedOut, ConversionKey: strings.Repeat("k", 32)})
		check(err)
		return c
	}
	user := client("demo", "user", false)
	resolved, err := user.Resolve(ctx, code)
	check(err)
	privateVisit, err := client("", "", true).Visit(ctx, code)
	check(err)
	visit, err := user.Visit(ctx, code)
	check(err)
	touch := visit.Query().Get("bc")
	if resolved.String() != "https://www.example.org/start" || privateVisit.String() != resolved.String() || !campaign.ValidCode(touch) {
		t.Fatalf("destinations: %v %v %v", resolved, privateVisit, visit)
	}
	check(user.Track(ctx, beacon.Event{Touch: touch, Event: "landing", Platform: "web"}))
	check(user.Bind(ctx, touch))
	share, err := user.Share(ctx, code)
	check(err)
	if !campaign.ValidCode(share.Code) || share.URL == "" {
		t.Fatalf("share: %+v", share)
	}
	check(user.Convert(ctx, beacon.Conversion{ID: "f1", Subject: "u-1", Event: "adopted", OccurredAt: time.Now()}))
	check(user.Forget(ctx))

	op := client("demo", "op", false)
	info, err := op.Operator(ctx)
	check(err)
	summary, err := op.Summary(ctx)
	check(err)
	state, err := op.State(ctx)
	check(err)
	if info.ID != "u-op" || summary.Channels != 1 || state.Links == nil {
		t.Fatalf("operator=%+v summary=%+v state=%+v", info, summary, state)
	}
	ch, err := op.SaveChannel(ctx, beacon.Channel{Name: "Web"})
	check(err)
	ch.Name = "Web updated"
	updated, err := op.SaveChannel(ctx, ch)
	check(err)
	if updated != ch || updated.ID == "" {
		t.Fatalf("channel update: %+v", updated)
	}
	place, err := op.SavePlacement(ctx, beacon.Placement{Name: "Top", Channel: ch.ID})
	check(err)
	camp, err := op.SaveCampaign(ctx, beacon.Campaign{Name: "Launch", Destination: resolved.String(), Status: "active"})
	check(err)
	link, err := op.SaveLink(ctx, beacon.Link{Name: "Hero", Campaign: camp.ID, Placement: place.ID, Status: "active", Shareable: true})
	check(err)
	if link.Code == "" || link.URL != "https://go.example.org/r/"+link.Code || !link.Shareable {
		t.Fatalf("link: %+v", link)
	}
	_, err = op.Campaigns(ctx, beacon.CatalogFilter{Eligible: true})
	check(err)
	_, err = op.Channels(ctx, beacon.CatalogFilter{Query: "Web"})
	check(err)
	_, err = op.Placements(ctx, beacon.CatalogFilter{Channel: ch.ID})
	check(err)
	_, err = op.Links(ctx, beacon.CatalogFilter{Campaign: camp.ID, Placement: place.ID, Active: true, Limit: 2})
	check(err)
	report, err := op.Funnel(ctx, beacon.FunnelQuery{Steps: []string{"redirect"}, Link: link.ID, Start: time.Now().Add(-time.Hour), End: time.Now()})
	check(err)
	if len(report.Steps) != 1 || report.Steps[0].Count != 2 {
		t.Fatalf("funnel: %+v", report)
	}
	prov := client("shop", "prov", false)
	status, err := prov.Enrollment(ctx)
	check(err)
	enrolled, err := prov.Enroll(ctx)
	check(err)
	if status.Enabled || !status.CanEnroll || !enrolled.Enabled {
		t.Fatalf("enrollment: %+v => %+v", status, enrolled)
	}
}
