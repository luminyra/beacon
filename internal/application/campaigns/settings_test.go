package campaigns

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

func TestSavedSettingsHoldEverywhere(t *testing.T) {
	store, cmds, queries, now := testHarness()
	ctx := t.Context()
	manager := campaign.Identity{AppID: "demo", UserID: "dan", Roles: []string{"beacon_admin"}}
	editor := campaign.Identity{AppID: "demo", UserID: "eve", Roles: []string{"beacon_admin", "beacon_settings"}}
	const old, page = "https://www.example.org/start", "https://www.example.org/new"

	read, err := queries.Settings(ctx, manager, "demo", "prod")
	if err != nil || read.Saved || read.Editable || read.Revision != "0" || read.WindowDays != 30 || read.Destinations[0] != old {
		t.Fatalf("configured settings = %+v %v", read, err)
	}
	next := campaign.Settings{Destinations: []string{page}, Attribution: "first", WindowDays: 7, Events: []string{"opened"}, Conversions: []string{"paid"}}
	save := func(id campaign.Identity, revision string, s campaign.Settings) (AppSettings, error) {
		return cmds.SaveSettings.Handle(ctx, SaveSettingsCmd{Identity: id, AppID: "demo", Env: "prod", Settings: s, Revision: revision})
	}
	for name, try := range map[string]struct {
		id       campaign.Identity
		revision string
		settings campaign.Settings
		want     error
	}{
		"manager":     {manager, "0", next, campaign.ErrForbidden},
		"no revision": {editor, "", next, campaign.ErrInvalid},
		"stale":       {editor, "1", next, campaign.ErrChanged},
		"invalid":     {editor, "0", campaign.Settings{}, campaign.ErrInvalid},
	} {
		if _, err := save(try.id, try.revision, try.settings); !errors.Is(err, try.want) {
			t.Errorf("%s: got %v, want %v", name, err, try.want)
		}
	}

	// A running campaign keeps its page; one that was broken before is no reason.
	store.using = []campaign.Campaign{{Resource: campaign.Resource{ID: "c1"}, Destination: old}}
	_, err = save(editor, "0", next)
	if used, ok := errors.AsType[*campaign.DestinationInUseError](err); !ok || used.Campaigns[0].ID != "c1" || !campaign.IsRefusal(err) {
		t.Fatalf("destination in use = %v", err)
	}
	store.using[0].Destination = "https://elsewhere.example/"
	saved, err := save(editor, "0", next)
	if err != nil || saved.Revision != "1" || !saved.Saved || saved.UpdatedBy != "eve" || !saved.UpdatedAt.Equal(now) {
		t.Fatalf("saved = %+v %v", saved, err)
	}
	if info, err := queries.Operator(ctx, manager, "demo"); err != nil || info.WindowDays != 7 || info.Attribution != "first" || info.Destinations[0] != page {
		t.Fatalf("operator = %+v %v", info, err)
	}
	if _, err := queries.Funnel(ctx, manager, "demo", "prod", campaign.FunnelQuery{}); err != nil || store.funnelQuery.Attribution != "first" {
		t.Fatalf("funnel = %+v %v", store.funnelQuery, err)
	}

	link := strings.Repeat("1", 22)
	store.resolveApp = "demo"
	store.resolveLink = campaign.Link{Resource: campaign.Resource{ID: link}, Status: "active"}
	store.resolveCamp = campaign.Campaign{Destination: old, Status: "active"}
	if _, err := cmds.RecordRedirect.Handle(ctx, RecordRedirectCmd{Code: link}); !errors.Is(err, campaign.ErrUnavailable) {
		t.Fatalf("redirect to a removed page: %v", err)
	}
	store.resolveCamp.Destination = page
	if _, err := cmds.RecordRedirect.Handle(ctx, RecordRedirectCmd{Code: link}); err != nil {
		t.Fatal(err)
	}
	store.activeTouchApp = "demo"
	track := func(event string, age time.Duration) error {
		store.activeTouchAge = age
		_, err := cmds.TrackEvent.Handle(ctx, TrackEventCmd{Touch: link, Event: event, Platform: "web"})
		return err
	}
	if err := track("opened", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := track("landing", time.Hour); !errors.Is(err, campaign.ErrInvalid) {
		t.Errorf("a removed event: %v", err)
	}
	if err := track("opened", 7*24*time.Hour); !errors.Is(err, campaign.ErrUnavailable) {
		t.Errorf("an event after the window: %v", err)
	}
	if _, err := cmds.BindTouch.Handle(ctx, BindTouchCmd{Identity: campaign.Identity{AppID: "demo", UserID: "u"}, Touch: link}); err != nil || store.boundWithin != 168*time.Hour {
		t.Errorf("bound within %v, %v", store.boundWithin, err)
	}
	fact := campaign.ConversionFact{ID: "f", Subject: "u", Event: "paid", Occurred: now}
	if _, err := cmds.RecordConversion.Handle(ctx, RecordConversionCmd{AppID: "demo", AuthHeader: "Bearer " + strings.Repeat("b", 32), Fact: fact}); err != nil ||
		!strings.HasSuffix(store.conversions[0], ":first:168h0m0s") {
		t.Errorf("conversion %v, %v", store.conversions, err)
	}

	// Settings that cannot be read never fall back to those of the file.
	store.settings["demo"] = campaign.SavedSettings{Revision: 2}
	store.resolveCamp.Destination = old
	if got, err := cmds.RecordRedirect.Handle(ctx, RecordRedirectCmd{Code: link}); err == nil || campaign.IsRefusal(err) {
		t.Errorf("unreadable settings: %+v %v", got, err)
	}
}

func TestSettingsChangesArePaged(t *testing.T) {
	store, _, queries, _ := testHarness()
	manager := campaign.Identity{AppID: "demo", UserID: "dan", Roles: []string{"beacon_admin"}}
	read := func(cursor string) SettingsChanges {
		t.Helper()
		page, err := queries.SettingsChanges(t.Context(), manager, "demo", "prod", cursor)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	if page := read(""); page.Items == nil || len(page.Items) != 0 || page.Next != "" {
		t.Fatalf("none = %+v", page)
	}
	for i := range int64(21) {
		store.changes = append(store.changes, campaign.SettingsChange{Revision: 21 - i})
	}
	first := read("")
	if len(first.Items) != 20 || first.Next != "2" {
		t.Fatalf("first page = %d, next %q", len(first.Items), first.Next)
	}
	if last := read(first.Next); len(last.Items) != 1 || last.Items[0].Revision != 1 || last.Next != "" {
		t.Fatalf("last page = %+v", last)
	}
	for _, cursor := range []string{"x", "0", "-1"} {
		if _, err := queries.SettingsChanges(t.Context(), manager, "demo", "prod", cursor); !errors.Is(err, campaign.ErrInvalid) {
			t.Error(fmt.Sprintf("cursor %q:", cursor), err)
		}
	}
}
