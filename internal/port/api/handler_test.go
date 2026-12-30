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
func (m *memStore) FindActiveTouchApp(context.Context, string, string) (string, error) {
	if m.activeTouchApp == "" {
		return "", campaign.ErrUnavailable
	}
	return m.activeTouchApp, nil
}
func (m *memStore) RecordEventDelivery(context.Context, string, string, string, string) error {
	return nil
}
func (m *memStore) UpsertShare(_ context.Context, code, _, _ string) (string, error) {
	return code, nil
}
func (m *memStore) BindTouch(context.Context, string, string, string, string) error { return nil }
func (m *memStore) ForgetUser(context.Context, string, string, string) error        { return nil }
func (m *memStore) DeleteUser(context.Context, string, string, string) error        { return nil }
func (m *memStore) RecordConversionDelivery(context.Context, string, string, string, string, string, time.Time, string) error {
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
		Health:      store,
		Analytics:   store,
	})
	auth := stubAuth{tokens: map[string]campaign.Identity{
		"Bearer op":   {AppID: "demo", UserID: "u-op", Roles: []string{"beacon_admin"}},
		"Bearer prov": {AppID: "ops", UserID: "u-prov", Roles: []string{"provision"}},
		"Bearer user": {AppID: "demo", UserID: "u-1"},
	}}
	wardHook := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	return store, NewHandler(cmds, queries, auth, wardHook)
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
