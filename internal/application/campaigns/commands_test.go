package campaigns

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/writ"
)

type fakeStore struct {
	mu sync.Mutex

	pingErr error

	txCalls    int
	txCommits  int
	txRollback int

	settings    map[string]campaign.SavedSettings
	settingsErr error
	changes     []campaign.SettingsChange
	using       []campaign.Campaign

	enrollments map[string]campaign.EnrollmentBinding
	resources   map[string]map[campaign.ResourceKind]map[string]any
	existing    map[string]campaign.ExistingResource
	state       campaign.CatalogState
	summary     campaign.CatalogSummary
	catalogPage campaign.CatalogPage

	resolveApp       string
	resolveLink      campaign.Link
	resolveCamp      campaign.Campaign
	resolvePlacement campaign.Placement
	resolveInviter   string
	resolveErr       error

	touchErr      error
	recordedTouch string
	recordedAnon  string
	recordedDims  map[string]string

	activeTouchApp string
	activeTouchAge time.Duration
	activeTouchErr error
	trackedEvents  []string

	shareCode   string
	boundTouch  string
	boundWithin time.Duration
	forgotten   []string
	deleted     []string
	conversions []string

	leased       []campaign.Delivery
	completed    []string
	purgedEnvs   []string
	leaseErr     error
	completeErr  error
	purgeErr     error
	funnelResult campaign.FunnelResult
	funnelQuery  campaign.FunnelQuery
	funnelErr    error
	delivered    []campaign.Delivery
	deliverErr   error
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		settings:    map[string]campaign.SavedSettings{},
		enrollments: map[string]campaign.EnrollmentBinding{},
		resources:   map[string]map[campaign.ResourceKind]map[string]any{},
		existing:    map[string]campaign.ExistingResource{},
		state:       campaign.NewCatalogState(),
		catalogPage: campaign.NewCatalogPage(),
	}
}

func (f *fakeStore) Ping(context.Context) error { return f.pingErr }

func (f *fakeStore) Tx(ctx context.Context, fn func(context.Context) error) error {
	f.mu.Lock()
	f.txCalls++
	f.mu.Unlock()
	err := fn(ctx)
	f.mu.Lock()
	if err != nil {
		f.txRollback++
	} else {
		f.txCommits++
	}
	f.mu.Unlock()
	return err
}

func (f *fakeStore) State(context.Context, campaign.App, string) (campaign.CatalogState, error) {
	return f.state, nil
}

func (f *fakeStore) Summary(context.Context, string, string) (campaign.CatalogSummary, error) {
	return f.summary, nil
}

func (f *fakeStore) CatalogPage(context.Context, campaign.App, campaign.CatalogFilter, int, campaign.CatalogCursor) (campaign.CatalogPage, error) {
	return f.catalogPage, nil
}

func (f *fakeStore) LockResourceForUpdate(_ context.Context, _, _ string, kind campaign.ResourceKind, id string) (campaign.ExistingResource, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ex, ok := f.existing[string(kind)+":"+id]
	if !ok {
		return campaign.ExistingResource{}, campaign.ErrUnavailable
	}
	return ex, nil
}

func (f *fakeStore) LockResourceForShare(_ context.Context, appID, _ string, kind campaign.ResourceKind, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if byKind, ok := f.resources[appID]; ok {
		if byID, ok := byKind[kind]; ok {
			if _, ok := byID[id]; ok {
				return nil
			}
		}
	}
	return campaign.ErrUnavailable
}

func (f *fakeStore) InsertResource(_ context.Context, appID, _ string, kind campaign.ResourceKind, id, _ string, body any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.putResourceLocked(appID, kind, id, body)
	return nil
}

func (f *fakeStore) UpdateResource(_ context.Context, appID, _, id, _ string, body any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch v := body.(type) {
	case campaign.Campaign:
		f.putResourceLocked(appID, campaign.KindCampaigns, id, v)
	case campaign.Channel:
		f.putResourceLocked(appID, campaign.KindChannels, id, v)
	case campaign.Placement:
		f.putResourceLocked(appID, campaign.KindPlacements, id, v)
	case campaign.Link:
		f.putResourceLocked(appID, campaign.KindLinks, id, v)
	}
	return nil
}

func (f *fakeStore) putResourceLocked(appID string, kind campaign.ResourceKind, id string, body any) {
	if f.resources[appID] == nil {
		f.resources[appID] = map[campaign.ResourceKind]map[string]any{}
	}
	if f.resources[appID][kind] == nil {
		f.resources[appID][kind] = map[string]any{}
	}
	f.resources[appID][kind][id] = body
	switch v := body.(type) {
	case campaign.Campaign:
		f.existing[string(kind)+":"+id] = campaign.ExistingResource{Status: v.Status}
	case campaign.Channel:
		f.existing[string(kind)+":"+id] = campaign.ExistingResource{}
	case campaign.Placement:
		f.existing[string(kind)+":"+id] = campaign.ExistingResource{Channel: v.Channel}
	case campaign.Link:
		f.existing[string(kind)+":"+id] = campaign.ExistingResource{Status: v.Status, Campaign: v.Campaign, Placement: v.Placement}
	}
}

func (f *fakeStore) ResolveLink(context.Context, string, string) (string, campaign.Link, campaign.Campaign, campaign.Placement, string, error) {
	if f.resolveErr != nil {
		return "", campaign.Link{}, campaign.Campaign{}, campaign.Placement{}, "", f.resolveErr
	}
	return f.resolveApp, f.resolveLink, f.resolveCamp, f.resolvePlacement, f.resolveInviter, nil
}

func (f *fakeStore) Enrollment(_ context.Context, _, _, appID string) (campaign.EnrollmentBinding, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.enrollments[appID]
	return b, ok, nil
}

func (f *fakeStore) Enrollments(context.Context, string, string) (map[string]campaign.EnrollmentBinding, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]campaign.EnrollmentBinding, len(f.enrollments))
	for k, v := range f.enrollments {
		out[k] = v
	}
	return out, nil
}

func (f *fakeStore) CreateEnrollment(_ context.Context, _, _ string, e campaign.Enrollment) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.enrollments[e.AppID]; !exists {
		f.enrollments[e.AppID] = campaign.EnrollmentBinding{AdminApp: e.AdminApp, AdminRole: e.AdminRole}
	}
	return nil
}

func (f *fakeStore) RecordTouchAndRedirect(_ context.Context, touch, anon, _, _ string, dims map[string]string, _ string) error {
	if f.touchErr != nil {
		return f.touchErr
	}
	f.recordedTouch = touch
	f.recordedAnon = anon
	f.recordedDims = dims
	return nil
}

func (f *fakeStore) FindTouch(context.Context, string, string) (string, time.Duration, error) {
	return f.activeTouchApp, f.activeTouchAge, f.activeTouchErr
}

func (f *fakeStore) RecordEventDelivery(_ context.Context, _, _, event, platform string) error {
	f.trackedEvents = append(f.trackedEvents, event+":"+platform)
	return nil
}

func (f *fakeStore) UpsertShare(_ context.Context, code, _, _ string) (string, error) {
	if f.shareCode != "" {
		return f.shareCode, nil
	}
	f.shareCode = code
	return code, nil
}

func (f *fakeStore) BindTouch(_ context.Context, _, _, touch, subject string, window time.Duration) error {
	f.boundTouch, f.boundWithin = touch+":"+subject, window
	return nil
}

func (f *fakeStore) ForgetUser(_ context.Context, appID, _, subject string) error {
	f.forgotten = append(f.forgotten, appID+":"+subject)
	return nil
}

func (f *fakeStore) DeleteUser(_ context.Context, appID, _, subject string) error {
	f.deleted = append(f.deleted, appID+":"+subject)
	return nil
}

func (f *fakeStore) RecordConversionDelivery(_ context.Context, app campaign.App, _, deliveryID, event, subject string, _ time.Time) error {
	f.conversions = append(f.conversions, app.ID+":"+deliveryID+":"+event+":"+subject+":"+app.Attribution+":"+app.Window().String())
	return nil
}

func (f *fakeStore) LeaseDelivery(context.Context, string, string) (campaign.Delivery, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.leaseErr != nil {
		return campaign.Delivery{}, false, f.leaseErr
	}
	if len(f.leased) == 0 {
		return campaign.Delivery{}, false, nil
	}
	d := f.leased[0]
	f.leased = f.leased[1:]
	return d, true, nil
}

func (f *fakeStore) CompleteDelivery(_ context.Context, _, _, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.completeErr != nil {
		return f.completeErr
	}
	f.completed = append(f.completed, id)
	return nil
}

func (f *fakeStore) PurgeExpiredTouches(_ context.Context, env string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.purgeErr != nil {
		return f.purgeErr
	}
	f.purgedEnvs = append(f.purgedEnvs, env)
	return nil
}

func (f *fakeStore) Funnel(_ context.Context, _ campaign.App, q campaign.FunnelQuery) (campaign.FunnelResult, error) {
	f.funnelQuery = q
	return f.funnelResult, f.funnelErr
}

func (f *fakeStore) Deliver(_ context.Context, _ campaign.App, _ string, d campaign.Delivery) error {
	if f.deliverErr != nil {
		return f.deliverErr
	}
	f.delivered = append(f.delivered, d)
	return nil
}

func (f *fakeStore) Settings(_ context.Context, appID, _ string) (campaign.SavedSettings, bool, error) {
	s, ok := f.settings[appID]
	return s, ok, f.settingsErr
}

func (f *fakeStore) LockSettings(context.Context, string, string, bool) error { return nil }

func (f *fakeStore) SaveSettings(_ context.Context, appID, _ string, c campaign.SettingsChange) error {
	f.settings[appID] = campaign.SavedSettings{Settings: c.After, Revision: c.Revision, UpdatedBy: c.Actor, UpdatedAt: c.ChangedAt}
	f.changes = append([]campaign.SettingsChange{c}, f.changes...)
	return nil
}

func (f *fakeStore) SettingsChanges(_ context.Context, _, _ string, before int64, limit int) ([]campaign.SettingsChange, error) {
	var out []campaign.SettingsChange
	for _, c := range f.changes {
		if c.Revision < before && len(out) < limit {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeStore) CampaignsUsing(_ context.Context, _, _ string, destinations []string) ([]campaign.Campaign, error) {
	var out []campaign.Campaign
	for _, c := range f.using {
		if slices.Contains(destinations, c.Destination) {
			out = append(out, c)
		}
	}
	return out, nil
}

func testConfig() campaign.Config {
	cfg := campaign.Config{
		Env:    "prod",
		Issuer: "https://auth.example.org",
		Mast:   "https://mast.example.org",
		Apps: []campaign.App{{
			ID:            "demo",
			PublicURL:     "https://go.example.org",
			Destinations:  []string{"https://www.example.org/start"},
			MastKey:       "mk_demo",
			ConversionKey: strings.Repeat("b", 32),
			Events:        []string{"landing", "download"},
			Conversions:   []string{"adopted"},
		}},
		Enrollment: campaign.EnrollmentConfig{
			AdminApp: "platform",
			Role:     "beacon_provision",
			Targets: []campaign.App{{
				ID:            "shop",
				AdminApp:      "platform",
				AdminRole:     "shop_admin",
				PublicURL:     "https://go.shop.example.org",
				Destinations:  []string{"https://shop.example.org/"},
				MastKey:       "mk_shop",
				ConversionKey: strings.Repeat("s", 32),
				Conversions:   []string{"sale"},
			}},
		},
	}
	if err := cfg.Validate(); err != nil {
		panic(err)
	}
	return cfg
}

func testHarness() (*fakeStore, *Commands, *Queries, time.Time) {
	store := newFakeStore()
	cfg := testConfig()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	seq := 0
	codes := []string{
		"aaaaaaaaaaaaaaaaaaaaaa",
		"bbbbbbbbbbbbbbbbbbbbbb",
		"cccccccccccccccccccccc",
		"dddddddddddddddddddddd",
		"eeeeeeeeeeeeeeeeeeeeee",
		"ffffffffffffffffffffff",
	}
	newCode := func() string {
		c := codes[seq%len(codes)]
		seq++
		return c
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cmds := NewCommands(CommandDeps{
		Config:      cfg,
		Resources:   store,
		Enrollments: store,
		Settings:    store,
		Traffic:     store,
		Delivery:    store,
		Tx:          store,
		Analytics:   store,
		NewCode:     newCode,
		Now:         func() time.Time { return now },
		Logger:      logger,
	})
	queries := NewQueries(QueryDeps{
		Config:      cfg,
		Resources:   store,
		Enrollments: store,
		Settings:    store,
		Health:      store,
		Analytics:   store,
	})
	return store, cmds, queries, now
}

func TestSaveResourceCommandAndMiddleware(t *testing.T) {
	store, cmds, _, _ := testHarness()
	ctx := t.Context()
	op := campaign.Identity{AppID: "demo", UserID: "op-1", Roles: []string{"beacon_admin"}}

	// Invalid kind is rejected by writ.Validate before opening a transaction.
	if _, err := cmds.SaveResource.Handle(ctx, SaveResourceCmd{Identity: op, AppID: "demo", Env: "prod", Kind: "bogus"}); !errors.Is(err, campaign.ErrUnavailable) {
		t.Fatalf("got %v, want ErrUnavailable", err)
	}
	if store.txCalls != 0 {
		t.Fatalf("expected 0 transactions on validation failure, got %d", store.txCalls)
	}

	// Create channel -> placement -> campaign -> link.
	chRaw, err := cmds.SaveResource.Handle(ctx, SaveResourceCmd{
		Identity: op, AppID: "demo", Env: "prod", Kind: campaign.KindChannels,
		Channel: &campaign.Channel{Name: " Poster "},
	})
	if err != nil {
		t.Fatal(err)
	}
	ch := chRaw.(campaign.Channel)
	if ch.Name != "Poster" || ch.ID == "" {
		t.Fatalf("unexpected channel: %+v", ch)
	}

	pRaw, err := cmds.SaveResource.Handle(ctx, SaveResourceCmd{
		Identity: op, AppID: "demo", Env: "prod", Kind: campaign.KindPlacements,
		Placement: &campaign.Placement{Resource: campaign.Resource{Name: "Lobby"}, Channel: ch.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := pRaw.(campaign.Placement)

	cRaw, err := cmds.SaveResource.Handle(ctx, SaveResourceCmd{
		Identity: op, AppID: "demo", Env: "prod", Kind: campaign.KindCampaigns,
		Campaign: &campaign.Campaign{Resource: campaign.Resource{Name: "Spring"}, Destination: "https://www.example.org/start", Status: "active"},
	})
	if err != nil {
		t.Fatal(err)
	}
	c := cRaw.(campaign.Campaign)

	lRaw, err := cmds.SaveResource.Handle(ctx, SaveResourceCmd{
		Identity: op, AppID: "demo", Env: "prod", Kind: campaign.KindLinks,
		Link: &campaign.Link{Resource: campaign.Resource{Name: "QR"}, Campaign: c.ID, Placement: p.ID, Status: "active", Shareable: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	l := lRaw.(campaign.Link)
	if l.Code != l.ID || l.URL != "https://go.example.org/r/"+l.ID {
		t.Fatalf("link code/url not populated: %+v", l)
	}

	// Revoking is final; re-activating must roll back and fail with ErrInvalid.
	c.Status = "revoked"
	if _, err := cmds.SaveResource.Handle(ctx, SaveResourceCmd{Identity: op, AppID: "demo", Env: "prod", Kind: campaign.KindCampaigns, Campaign: &c}); err != nil {
		t.Fatal(err)
	}
	c.Status = "active"
	if _, err := cmds.SaveResource.Handle(ctx, SaveResourceCmd{Identity: op, AppID: "demo", Env: "prod", Kind: campaign.KindCampaigns, Campaign: &c}); !errors.Is(err, campaign.ErrInvalid) {
		t.Fatalf("reactivating revoked campaign: got %v, want ErrInvalid", err)
	}
	if store.txRollback != 1 {
		t.Fatalf("expected 1 rollback, got %d", store.txRollback)
	}
}

func TestEnrollAppCommand(t *testing.T) {
	store, cmds, _, _ := testHarness()
	ctx := t.Context()
	prov := campaign.Identity{AppID: "platform", UserID: "alice", Roles: []string{"beacon_provision"}}
	nonProv := campaign.Identity{AppID: "platform", UserID: "bob", Roles: []string{"shop_admin"}}

	if _, err := cmds.EnrollApp.Handle(ctx, EnrollAppCmd{Identity: nonProv, AppID: "shop"}); !errors.Is(err, campaign.ErrForbidden) {
		t.Fatalf("non-provisioner: got %v, want ErrForbidden", err)
	}
	if _, err := cmds.EnrollApp.Handle(ctx, EnrollAppCmd{Identity: prov, AppID: "../bad"}); !errors.Is(err, campaign.ErrInvalid) {
		t.Fatalf("bad app id: got %v, want ErrInvalid", err)
	}
	if _, err := cmds.EnrollApp.Handle(ctx, EnrollAppCmd{Identity: prov, AppID: "demo"}); !errors.Is(err, campaign.ErrForbidden) {
		t.Fatalf("static app: got %v, want ErrForbidden", err)
	}
	res, err := cmds.EnrollApp.Handle(ctx, EnrollAppCmd{Identity: prov, AppID: "shop"})
	if err != nil || !res.Enabled {
		t.Fatalf("enroll failed: %+v %v", res, err)
	}
	// Idempotent repeat.
	if res, err = cmds.EnrollApp.Handle(ctx, EnrollAppCmd{Identity: prov, AppID: "shop"}); err != nil || !res.Enabled {
		t.Fatalf("repeat enroll failed: %+v %v", res, err)
	}
	// Conflicting existing delegation returns ErrConflict.
	store.enrollments["shop"] = campaign.EnrollmentBinding{AdminApp: "platform", AdminRole: "other"}
	if _, err := cmds.EnrollApp.Handle(ctx, EnrollAppCmd{Identity: prov, AppID: "shop"}); !errors.Is(err, campaign.ErrConflict) {
		t.Fatalf("conflict enroll: got %v, want ErrConflict", err)
	}
}

func TestTrafficAndPrivacyCommands(t *testing.T) {
	store, cmds, _, now := testHarness()
	ctx := t.Context()
	linkCode := "1111111111111111111111"
	store.resolveApp = "demo"
	store.resolveCamp = campaign.Campaign{Resource: campaign.Resource{ID: "c1"}, Destination: "https://www.example.org/start", Status: "active"}
	store.resolvePlacement = campaign.Placement{Resource: campaign.Resource{ID: "p1"}, Channel: "ch1"}
	store.resolveLink = campaign.Link{Resource: campaign.Resource{ID: linkCode}, Campaign: "c1", Placement: "p1", Status: "active", Shareable: true}

	// Redirect with touch recording.
	redir, err := cmds.RecordRedirect.Handle(ctx, RecordRedirectCmd{Code: linkCode, RecordTouch: true})
	if err != nil || !strings.HasPrefix(redir.Destination, "https://www.example.org/start?bc=") {
		t.Fatalf("redirect = %+v %v", redir, err)
	}
	// Opted-out redirect omits ?bc=.
	redir, err = cmds.RecordRedirect.Handle(ctx, RecordRedirectCmd{Code: linkCode, RecordTouch: false})
	if err != nil || redir.Destination != "https://www.example.org/start" {
		t.Fatalf("opted-out redirect = %+v %v", redir, err)
	}
	// Tracking failure still resolves destination without breaking redirect.
	store.touchErr = errors.New("db down")
	redir, err = cmds.RecordRedirect.Handle(ctx, RecordRedirectCmd{Code: linkCode, RecordTouch: true})
	if err != nil || redir.Destination != "https://www.example.org/start" {
		t.Fatalf("fallback redirect = %+v %v", redir, err)
	}
	store.touchErr = nil

	// TrackEvent.
	store.activeTouchApp = "demo"
	if _, err := cmds.TrackEvent.Handle(ctx, TrackEventCmd{Touch: linkCode, Event: "landing", Platform: "web"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmds.TrackEvent.Handle(ctx, TrackEventCmd{Touch: linkCode, Event: "adopted", Platform: "web"}); !errors.Is(err, campaign.ErrInvalid) {
		t.Fatalf("conversion accepted as public event: %v", err)
	}
	if _, err := cmds.TrackEvent.Handle(ctx, TrackEventCmd{Touch: "bad", Event: "landing", Platform: "web"}); !errors.Is(err, campaign.ErrInvalid) {
		t.Fatalf("bad touch accepted: %v", err)
	}

	// CreateShare.
	user := campaign.Identity{AppID: "demo", UserID: "inviter"}
	share, err := cmds.CreateShare.Handle(ctx, CreateShareCmd{Identity: user, Code: linkCode})
	if err != nil || share.URL != "https://go.example.org/r/"+share.Code {
		t.Fatalf("share = %+v %v", share, err)
	}

	// BindTouch.
	if _, err := cmds.BindTouch.Handle(ctx, BindTouchCmd{Identity: user, Touch: linkCode}); err != nil || store.boundTouch != linkCode+":inviter" {
		t.Fatalf("bind = %q %v", store.boundTouch, err)
	}

	// RecordConversion: unauthorized checked BEFORE fact validation.
	if _, err := cmds.RecordConversion.Handle(ctx, RecordConversionCmd{AppID: "demo", AuthHeader: "Bearer wrong"}); !errors.Is(err, campaign.ErrUnauthorized) {
		t.Fatalf("unauthorized conversion: got %v, want ErrUnauthorized", err)
	}
	fact := campaign.ConversionFact{ID: "f1", Subject: "u1", Event: "adopted", Occurred: now}
	if _, err := cmds.RecordConversion.Handle(ctx, RecordConversionCmd{AppID: "demo", AuthHeader: "Bearer " + strings.Repeat("b", 32), Fact: fact}); err != nil {
		t.Fatal(err)
	}
	if len(store.conversions) != 1 {
		t.Fatalf("conversions = %v", store.conversions)
	}

	// ForgetUser runs inside transaction.
	beforeTx := store.txCommits
	if _, err := cmds.ForgetUser.Handle(ctx, ForgetUserCmd{AppID: "demo", Subject: "u1"}); err != nil {
		t.Fatal(err)
	}
	if store.txCommits != beforeTx+1 || len(store.forgotten) != 1 || len(store.deleted) != 0 {
		t.Fatalf("forget tx=%d forgotten=%v deleted=%v", store.txCommits, store.forgotten, store.deleted)
	}
	if _, err := cmds.ForgetUser.Handle(ctx, ForgetUserCmd{AppID: "demo", Subject: "u1", Deleted: true}); err != nil || len(store.forgotten) != 1 || len(store.deleted) != 1 {
		t.Fatalf("deletion: %v, forgotten=%v deleted=%v", err, store.forgotten, store.deleted)
	}
	if _, err := cmds.ForgetUser.Handle(ctx, ForgetUserCmd{AppID: "shop", Subject: "u1"}); !errors.Is(err, campaign.ErrForbidden) {
		t.Fatalf("unenrolled app forget: got %v, want ErrForbidden", err)
	}
}

func TestDeliveryCommandsAndWorker(t *testing.T) {
	store, cmds, queries, now := testHarness()
	ctx := t.Context()
	app := testConfig().Apps[0]

	// Empty queue returns false.
	ok, err := cmds.FlushDelivery.Handle(ctx, FlushDeliveryCmd{App: app})
	if err != nil || ok {
		t.Fatalf("empty flush = %v %v", ok, err)
	}

	// Queued delivery succeeds and marks completed.
	store.leased = []campaign.Delivery{{ID: "d1", Name: "redirect", Anon: "a1", Occurred: now}}
	ok, err = cmds.FlushDelivery.Handle(ctx, FlushDeliveryCmd{App: app})
	if err != nil || !ok || len(store.completed) != 1 || len(store.delivered) != 1 {
		t.Fatalf("flush = %v %v completed=%v delivered=%v", ok, err, store.completed, store.delivered)
	}

	// Downstream failure returns (true, ErrDownstream) without marking complete.
	store.leased = []campaign.Delivery{{ID: "d2", Name: "redirect", Anon: "a2", Occurred: now}}
	store.deliverErr = campaign.ErrDownstream
	ok, err = cmds.FlushDelivery.Handle(ctx, FlushDeliveryCmd{App: app})
	if !ok || !errors.Is(err, campaign.ErrDownstream) || len(store.completed) != 1 {
		t.Fatalf("deferred flush = %v %v completed=%v", ok, err, store.completed)
	}
	store.deliverErr = nil

	// Custom middleware layer runs around commands.
	var ops []string
	custom := NewCommands(CommandDeps{
		Config:      testConfig(),
		Enrollments: store,
		Delivery:    store,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Layers: []writ.Layer{writ.Middleware(func(ctx context.Context, call writ.Call, next func(context.Context) error) error {
			ops = append(ops, call.Operation)
			return next(ctx)
		})},
	})
	if _, err := custom.PurgeTouches.Handle(ctx, PurgeTouchesCmd{}); err != nil {
		t.Fatal(err)
	}
	if len(ops) != 1 || ops[0] != "beacon.PurgeTouches" || len(store.purgedEnvs) != 1 {
		t.Fatalf("middleware/purge = %v %v", ops, store.purgedEnvs)
	}

	// Worker runs purge + delivery and stops on cancel.
	w := NewDeliveryWorker(queries, cmds, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w.idleInterval = 5 * time.Millisecond
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(runCtx)
	}()
	time.Sleep(15 * time.Millisecond)
	cancel()
	<-done
}
