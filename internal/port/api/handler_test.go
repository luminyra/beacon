package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/beacon/internal/application/campaigns"
	"github.com/luminyra/beacon/internal/domain/campaign"
)

type stubAuth struct {
	tokens map[string]campaign.Identity
}

func (a stubAuth) Authenticate(r *http.Request) (campaign.Identity, error) {
	hdr := r.Header.Get("Authorization")
	if hdr == "" {
		return campaign.Identity{}, campaign.ErrUnauthorized
	}
	id, ok := a.tokens[hdr]
	if !ok {
		return campaign.Identity{}, campaign.ErrUnauthorized
	}
	if !id.IsHuman() {
		return campaign.Identity{}, campaign.ErrForbidden
	}
	return id, nil
}

type memStore struct {
	pingErr        error
	settings       map[string]campaign.SavedSettings
	settingsErr    error
	changes        []campaign.SettingsChange
	using          []campaign.Campaign
	enrollments    map[string]campaign.EnrollmentBinding
	resources      map[string]map[campaign.ResourceKind]map[string]any
	existing       map[string]campaign.ExistingResource
	resolveApp     string
	resolveLink    campaign.Link
	resolveCamp    campaign.Campaign
	resolvePlace   campaign.Placement
	activeTouchApp string
	touchRecorded  int
	funnelErr      error
	funnelResult   campaign.FunnelResult
}

func newMemStore() *memStore {
	return &memStore{
		settings:    map[string]campaign.SavedSettings{},
		enrollments: map[string]campaign.EnrollmentBinding{},
		resources:   map[string]map[campaign.ResourceKind]map[string]any{},
		existing:    map[string]campaign.ExistingResource{},
	}
}

func (m *memStore) Ping(context.Context) error                                   { return m.pingErr }
func (m *memStore) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
func (m *memStore) State(context.Context, campaign.App, string) (campaign.CatalogState, error) {
	return campaign.NewCatalogState(), nil
}
func (m *memStore) Summary(context.Context, string, string) (campaign.CatalogSummary, error) {
	return campaign.CatalogSummary{Channels: 1}, nil
}
func (m *memStore) CatalogPage(context.Context, campaign.App, campaign.CatalogFilter, int, campaign.CatalogCursor) (campaign.CatalogPage, error) {
	return campaign.NewCatalogPage(), nil
}
func (m *memStore) LockResourceForUpdate(_ context.Context, _, _ string, kind campaign.ResourceKind, id string) (campaign.ExistingResource, error) {
	ex, ok := m.existing[string(kind)+":"+id]
	if !ok {
		return campaign.ExistingResource{}, campaign.ErrUnavailable
	}
	return ex, nil
}
func (m *memStore) LockResourceForShare(_ context.Context, appID, _ string, kind campaign.ResourceKind, id string) error {
	if m.resources[appID] != nil && m.resources[appID][kind] != nil {
		if _, ok := m.resources[appID][kind][id]; ok {
			return nil
		}
	}
	return campaign.ErrUnavailable
}
func (m *memStore) InsertResource(_ context.Context, appID, _ string, kind campaign.ResourceKind, id, _ string, body any) error {
	if m.resources[appID] == nil {
		m.resources[appID] = map[campaign.ResourceKind]map[string]any{}
	}
	if m.resources[appID][kind] == nil {
		m.resources[appID][kind] = map[string]any{}
	}
	m.resources[appID][kind][id] = body
	m.existing[string(kind)+":"+id] = campaign.ExistingResource{}
	return nil
}
func (m *memStore) UpdateResource(_ context.Context, appID, _, id, _ string, body any) error {
	return nil
}
func (m *memStore) ResolveLink(context.Context, string, string) (string, campaign.Link, campaign.Campaign, campaign.Placement, string, error) {
	if m.resolveApp == "" {
		return "", campaign.Link{}, campaign.Campaign{}, campaign.Placement{}, "", campaign.ErrUnavailable
	}
	return m.resolveApp, m.resolveLink, m.resolveCamp, m.resolvePlace, "", nil
}
func (m *memStore) Enrollment(_ context.Context, _, _, appID string) (campaign.EnrollmentBinding, bool, error) {
	b, ok := m.enrollments[appID]
	return b, ok, nil
}
func (m *memStore) Enrollments(context.Context, string, string) (map[string]campaign.EnrollmentBinding, error) {
	return m.enrollments, nil
}
func (m *memStore) CreateEnrollment(_ context.Context, _, _ string, e campaign.Enrollment) error {
	m.enrollments[e.AppID] = campaign.EnrollmentBinding{AdminApp: e.AdminApp, AdminRole: e.AdminRole}
	return nil
}
func (m *memStore) RecordTouchAndRedirect(context.Context, string, string, string, string, map[string]string, string) error {
	m.touchRecorded++
	return nil
}
func (m *memStore) FindTouch(context.Context, string, string) (string, time.Duration, error) {
	if m.activeTouchApp == "" {
		return "", 0, campaign.ErrUnavailable
	}
	return m.activeTouchApp, 0, nil
}
func (m *memStore) RecordEventDelivery(context.Context, string, string, string, string) error {
	return nil
}
func (m *memStore) UpsertShare(_ context.Context, code, _, _ string) (string, error) {
	return code, nil
}
func (m *memStore) BindTouch(context.Context, string, string, string, string, time.Duration) error {
	return nil
}
func (m *memStore) ForgetUser(context.Context, string, string, string) error { return nil }
func (m *memStore) DeleteUser(context.Context, string, string, string) error { return nil }
func (m *memStore) RecordConversionDelivery(context.Context, campaign.App, string, string, string, string, time.Time) error {
	return nil
}
func (m *memStore) LeaseDelivery(context.Context, string, string) (campaign.Delivery, bool, error) {
	return campaign.Delivery{}, false, nil
}
func (m *memStore) CompleteDelivery(context.Context, string, string, string) error { return nil }
func (m *memStore) PurgeExpiredTouches(context.Context, string) error              { return nil }
func (m *memStore) Funnel(context.Context, campaign.App, campaign.FunnelQuery) (campaign.FunnelResult, error) {
	return m.funnelResult, m.funnelErr
}
func (m *memStore) Deliver(context.Context, campaign.App, string, campaign.Delivery) error {
	return nil
}

func (m *memStore) Settings(_ context.Context, appID, _ string) (campaign.SavedSettings, bool, error) {
	s, ok := m.settings[appID]
	return s, ok, m.settingsErr
}

func (m *memStore) LockSettings(context.Context, string, string, bool) error { return nil }

func (m *memStore) SaveSettings(_ context.Context, appID, _ string, c campaign.SettingsChange) error {
	m.settings[appID] = campaign.SavedSettings{Settings: c.After, Revision: c.Revision, UpdatedBy: c.Actor, UpdatedAt: c.ChangedAt}
	m.changes = append([]campaign.SettingsChange{c}, m.changes...)
	return nil
}

func (m *memStore) SettingsChanges(_ context.Context, _, _ string, before int64, limit int) ([]campaign.SettingsChange, error) {
	var out []campaign.SettingsChange
	for _, c := range m.changes {
		if c.Revision < before && len(out) < limit {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *memStore) CampaignsUsing(_ context.Context, _, _ string, destinations []string) ([]campaign.Campaign, error) {
	var out []campaign.Campaign
	for _, c := range m.using {
		if slices.Contains(destinations, c.Destination) {
			out = append(out, c)
		}
	}
	return out, nil
}

func setupAPI(t *testing.T) (*memStore, http.Handler) {
	t.Helper()
	store := newMemStore()
	cfg := campaign.Config{
		Env:    "prod",
		Issuer: "https://auth.example.org",
		Mast:   "https://mast.example.org",
		Apps: []campaign.App{{
			ID:            "demo",
			PublicURL:     "https://go.example.org",
			Destinations:  []string{"https://www.example.org/start"},
			MastKey:       "mk_demo",
			ConversionKey: strings.Repeat("k", 32),
			Events:        []string{"landing"},
			Conversions:   []string{"adopted"},
		}},
		Enrollment: campaign.EnrollmentConfig{
			AdminApp: "ops",
			Role:     "provision",
			Targets: []campaign.App{{
				ID:            "shop",
				AdminApp:      "ops",
				AdminRole:     "shop_admin",
				PublicURL:     "https://go.shop.example.org",
				Destinations:  []string{"https://shop.example.org/"},
				MastKey:       "mk_shop",
				ConversionKey: strings.Repeat("s", 32),
			}},
		},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cmds := campaigns.NewCommands(campaigns.CommandDeps{
		Config:      cfg,
		Resources:   store,
		Enrollments: store,
		Settings:    store,
		Traffic:     store,
		Delivery:    store,
		Tx:          store,
		Analytics:   store,
		Logger:      logger,
	})
	queries := campaigns.NewQueries(campaigns.QueryDeps{
		Config:      cfg,
		Resources:   store,
		Enrollments: store,
		Settings:    store,
		Health:      store,
		Analytics:   store,
	})
	auth := stubAuth{tokens: map[string]campaign.Identity{
		"Bearer op":   {AppID: "demo", UserID: "u-op", Roles: []string{"beacon_admin"}},
		"Bearer set":  {AppID: "demo", UserID: "u-set", Roles: []string{"beacon_admin", "beacon_settings"}},
		"Bearer prov": {AppID: "ops", UserID: "u-prov", Roles: []string{"provision"}},
		"Bearer user": {AppID: "demo", UserID: "u-1"},
	}}
	wardHook := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h, err := NewHandler(cmds, queries, auth, wardHook, "test")
	if err != nil {
		t.Fatal(err)
	}
	return store, h
}

func doReq(h http.Handler, method, path, auth string, body string, extraHeaders map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if auth != "" {
		r.Header.Set("Authorization", auth)
	}
	for k, v := range extraHeaders {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHTTPPortRoutesAndContracts(t *testing.T) {
	store, h := setupAPI(t)

	// Readiness + security headers + secret-free 503.
	w := doReq(h, http.MethodGet, "/readyz", "", "", nil)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("/readyz = %d headers=%v", w.Code, w.Header())
	}
	store.pingErr = errors.New("postgres://secret:password@host/db")
	w = doReq(h, http.MethodGet, "/readyz", "", "", nil)
	if w.Code != 503 || strings.Contains(w.Body.String(), "password") {
		t.Fatalf("unhealthy /readyz = %d %s", w.Code, w.Body.String())
	}
	store.pingErr = nil

	// Ward deletion hook mounted.
	if w := doReq(h, http.MethodPost, "/internal/v1/ward", "", "", nil); w.Code != 204 {
		t.Fatalf("/internal/v1/ward = %d, want 204", w.Code)
	}

	// Redirect GET vs HEAD vs Sec-GPC opt-out.
	code := campaign.NewCode()
	store.resolveApp = "demo"
	store.resolveCamp = campaign.Campaign{Resource: campaign.Resource{ID: "c1"}, Destination: "https://www.example.org/start", Status: "active"}
	store.resolvePlace = campaign.Placement{Resource: campaign.Resource{ID: "p1"}, Channel: "ch1"}
	store.resolveLink = campaign.Link{Resource: campaign.Resource{ID: code}, Status: "active", Shareable: true}

	w = doReq(h, http.MethodGet, "/r/"+code, "", "", nil)
	if w.Code != 302 || !strings.HasPrefix(w.Header().Get("Location"), "https://www.example.org/start?bc=") || store.touchRecorded != 1 {
		t.Fatalf("GET redirect = %d %q touches=%d", w.Code, w.Header().Get("Location"), store.touchRecorded)
	}
	w = doReq(h, http.MethodHead, "/r/"+code, "", "", nil)
	if w.Code != 302 || w.Header().Get("Location") != "https://www.example.org/start" || store.touchRecorded != 1 {
		t.Fatalf("HEAD redirect = %d %q touches=%d", w.Code, w.Header().Get("Location"), store.touchRecorded)
	}
	w = doReq(h, http.MethodGet, "/r/"+code, "", "", map[string]string{"Sec-GPC": "1"})
	if w.Code != 302 || w.Header().Get("Location") != "https://www.example.org/start" || store.touchRecorded != 1 {
		t.Fatalf("GPC redirect = %d %q touches=%d", w.Code, w.Header().Get("Location"), store.touchRecorded)
	}

	// Public event tracking rejects unknown JSON fields and trailing tokens.
	store.activeTouchApp = "demo"
	if w := doReq(h, http.MethodPost, "/beacon/v1/events", "", `{"touch":"`+code+`","event":"landing","platform":"web","extra":1}`, nil); w.Code != 400 {
		t.Fatalf("unknown field = %d, want 400", w.Code)
	}
	if w := doReq(h, http.MethodPost, "/beacon/v1/events", "", `{"touch":"`+code+`","event":"landing","platform":"web"}`, nil); w.Code != 204 {
		t.Fatalf("valid track = %d, want 204", w.Code)
	}

	// User endpoints: share, bind, forget.
	if w := doReq(h, http.MethodPost, "/beacon/v1/share", "Bearer user", `{"code":"`+code+`"}`, nil); w.Code != 200 {
		t.Fatalf("share = %d %s", w.Code, w.Body.String())
	}
	if w := doReq(h, http.MethodPost, "/beacon/v1/bind", "Bearer user", `{"touch":"`+code+`"}`, nil); w.Code != 204 {
		t.Fatalf("bind = %d %s", w.Code, w.Body.String())
	}
	if w := doReq(h, http.MethodPost, "/beacon/v1/forget", "Bearer user", `{}`, nil); w.Code != 204 {
		t.Fatalf("forget = %d %s", w.Code, w.Body.String())
	}

	// Conversions: unauthorized even on bad JSON; valid returns 204.
	if w := doReq(h, http.MethodPost, "/internal/v1/apps/demo/conversions", "Bearer wrong", `{bad`, nil); w.Code != 401 {
		t.Fatalf("unauth conversion = %d, want 401", w.Code)
	}
	convBody, _ := json.Marshal(campaign.ConversionFact{ID: "f1", Subject: "u-1", Event: "adopted", Occurred: time.Now().UTC()})
	if w := doReq(h, http.MethodPost, "/internal/v1/apps/demo/conversions", "Bearer "+strings.Repeat("k", 32), string(convBody), nil); w.Code != 204 {
		t.Fatalf("valid conversion = %d %s", w.Code, w.Body.String())
	}

	// Admin routes: operator, summary, state, catalog, save, funnel, method guards.
	if w := doReq(h, http.MethodGet, "/v1/admin/operator", "Bearer op", "", nil); w.Code != 200 {
		t.Fatalf("operator = %d %s", w.Code, w.Body.String())
	}
	if w := doReq(h, http.MethodGet, "/v1/admin/summary?app_id=demo&env=prod", "Bearer op", "", nil); w.Code != 200 {
		t.Fatalf("summary = %d %s", w.Code, w.Body.String())
	}
	if w := doReq(h, http.MethodGet, "/v1/admin/state?app_id=demo&env=prod", "Bearer op", "", nil); w.Code != 200 {
		t.Fatalf("state = %d %s", w.Code, w.Body.String())
	}
	if w := doReq(h, http.MethodGet, "/v1/admin/catalog?app_id=demo&env=prod&kind=channels", "Bearer op", "", nil); w.Code != 200 {
		t.Fatalf("catalog = %d %s", w.Code, w.Body.String())
	}
	if w := doReq(h, http.MethodPost, "/v1/admin/channels?app_id=demo&env=prod", "Bearer op", `{"name":"Web"}`, nil); w.Code != 200 {
		t.Fatalf("create channel = %d %s", w.Code, w.Body.String())
	}
	if w := doReq(h, http.MethodPost, "/v1/admin/catalog?app_id=demo&env=prod", "Bearer op", `{}`, nil); w.Code != 400 {
		t.Fatalf("POST /v1/admin/catalog = %d, want 400", w.Code)
	}
	if w := doReq(h, http.MethodPost, "/v1/admin/unknown?app_id=demo&env=prod", "Bearer op", `{}`, nil); w.Code != 404 {
		t.Fatalf("POST /v1/admin/unknown = %d, want 404", w.Code)
	}
	store.funnelErr = campaign.ErrDownstream
	if w := doReq(h, http.MethodPost, "/v1/admin/funnel?app_id=demo&env=prod", "Bearer op", `{"steps":["redirect"]}`, nil); w.Code != 502 {
		t.Fatalf("funnel downstream error = %d, want 502", w.Code)
	}

	// Enrollments GET & POST.
	if w := doReq(h, http.MethodGet, "/v1/admin/enrollments?app_id=shop", "Bearer prov", "", nil); w.Code != 200 {
		t.Fatalf("GET enrollments = %d %s", w.Code, w.Body.String())
	}
	if w := doReq(h, http.MethodPost, "/v1/admin/enrollments?app_id=shop", "Bearer op", `{bad`, nil); w.Code != 403 {
		t.Fatalf("non-provisioner POST enrollments = %d, want 403", w.Code)
	}
	if w := doReq(h, http.MethodPost, "/v1/admin/enrollments?app_id=shop", "Bearer prov", `{"app_id":"shop"}`, nil); w.Code != 200 {
		t.Fatalf("POST enrollments = %d %s", w.Code, w.Body.String())
	}
}

func TestSettingsOverHTTP(t *testing.T) {
	store, h := setupAPI(t)
	const path = "/v1/admin/settings?app_id=demo&env=prod"
	const page = "https://www.example.org/start"
	body := func(revision string) string {
		return `{"destinations":["https://www.example.org/new"],"attribution":"first","window_days":7,"events":["landing"],"conversions":[],"revision":"` + revision + `"}`
	}
	expect := func(method, path, auth, body string, code int, contains string) {
		t.Helper()
		w := doReq(h, method, path, auth, body, nil)
		if w.Code != code || !strings.Contains(w.Body.String(), contains) {
			t.Fatalf("%s %s as %s = %d %s, want %d with %s", method, path, auth, w.Code, w.Body, code, contains)
		}
	}
	expect("GET", path, "Bearer user", "", 403, "forbidden")
	expect("GET", path, "Bearer op", "", 200, `"revision":"0","saved":false,"editable":false`)
	expect("GET", path, "Bearer set", "", 200, `"window_days":30`)
	expect("POST", path, "Bearer op", body("0"), 403, "forbidden")
	expect("POST", "/v1/admin/settings?app_id=demo&env=dev", "Bearer set", body("0"), 403, "forbidden")
	expect("POST", path, "Bearer set", body(""), 400, "invalid request")
	expect("POST", path, "Bearer set", `{"surprise":1}`, 400, "invalid request")

	store.using = []campaign.Campaign{{Resource: campaign.Resource{ID: "c1", Name: "Spring"}, Destination: page}}
	expect("POST", path, "Bearer set", body("0"), 409, `"campaigns":[{"id":"c1","name":"Spring","destination":"`+page+`"}]`)
	store.using = nil
	expect("POST", path, "Bearer set", body("0"), 200, `"revision":"1","saved":true,"editable":true,"updated_by":"u-set"`)
	expect("POST", path, "Bearer set", body("0"), 409, "changed by someone else")
	expect("GET", "/v1/admin/settings/changes?app_id=demo&env=prod", "Bearer op", "", 200, `"actor":"u-set"`)
	expect("GET", "/v1/admin/settings/changes?app_id=demo&env=prod&cursor=x", "Bearer op", "", 400, "invalid request")
	expect("GET", "/v1/admin/operator", "Bearer op", "", 200, `"window_days":7`)

	// A database that is down is no refusal, which a backend would not retry.
	store.settingsErr = errors.New("down")
	expect("POST", "/internal/v1/apps/demo/conversions", "Bearer "+strings.Repeat("k", 32), `{}`, 503, "service unavailable")
}
