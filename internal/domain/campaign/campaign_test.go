package campaign

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func validApp(id, keyChar string) App {
	return App{
		ID:            id,
		PublicURL:     "https://go.example.org",
		Destinations:  []string{"https://www.example.org/", "https://app.example.org/welcome"},
		MastKey:       "mk_" + keyChar,
		ConversionKey: strings.Repeat(keyChar, 32),
		Events:        []string{"landing", "download"},
		Conversions:   []string{"activated"},
	}
}

func TestConfigValidateAndHelpers(t *testing.T) {
	cfg := Config{
		Env:    "prod",
		Issuer: "https://auth.example.org",
		Mast:   "http://127.0.0.1:18084",
		Apps:   []App{validApp("demo", "a")},
		Enrollment: EnrollmentConfig{
			AdminApp: "ops",
			Role:     "beacon_provision",
			Targets:  []App{validApp("shop", "b")},
		},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
	if cfg.Apps[0].AdminApp != "demo" || cfg.Apps[0].AdminRole != "beacon_admin" || cfg.Apps[0].Attribution != "last" {
		t.Fatalf("defaults not applied: %+v", cfg.Apps[0])
	}
	if got, prepared := cfg.Profile("demo"); got.ID != "demo" || prepared {
		t.Fatalf("Profile(demo) = %+v, %v", got, prepared)
	}
	if got, prepared := cfg.Profile("shop"); got.ID != "shop" || !prepared {
		t.Fatalf("Profile(shop) = %+v, %v", got, prepared)
	}
	if got, prepared := cfg.Profile("missing"); got.ID != "" || prepared {
		t.Fatalf("Profile(missing) = %+v, %v", got, prepared)
	}
	if len(cfg.AllApps()) != 2 {
		t.Fatalf("AllApps len = %d, want 2", len(cfg.AllApps()))
	}
	if len(cfg.Audiences()) != 5 {
		t.Fatalf("Audiences = %v", cfg.Audiences())
	}

	a := cfg.Apps[0]
	if a.ShortURL("abc") != "https://go.example.org/r/abc" {
		t.Fatalf("ShortURL = %q", a.ShortURL("abc"))
	}
	if !a.AllowsEvent("landing") || a.AllowsEvent("activated") {
		t.Fatal("AllowsEvent mismatch")
	}
	if !a.AllowsConversion("activated") || a.AllowsConversion("landing") {
		t.Fatal("AllowsConversion mismatch")
	}
	if !a.AllowsDestination("https://www.example.org/") || a.AllowsDestination("https://evil.test") {
		t.Fatal("AllowsDestination mismatch")
	}
	if !a.CheckConversionKey("Bearer "+a.ConversionKey) || a.CheckConversionKey("Bearer wrong") {
		t.Fatal("CheckConversionKey mismatch")
	}
	if !a.MatchesEnrollment(EnrollmentBinding{AdminApp: "demo", AdminRole: "beacon_admin"}) ||
		a.MatchesEnrollment(EnrollmentBinding{AdminApp: "demo", AdminRole: "other"}) {
		t.Fatal("MatchesEnrollment mismatch")
	}
	vocab := a.EventsVocabulary()
	wantVocab := []string{"redirect", "landing", "download", "login", "ward.user.created", "activated"}
	if strings.Join(vocab, ",") != strings.Join(wantVocab, ",") {
		t.Fatalf("EventsVocabulary = %v, want %v", vocab, wantVocab)
	}
}

func TestConfigValidateRejectsInvalid(t *testing.T) {
	base := func() Config {
		return Config{
			Env:  "prod",
			Mast: "https://mast.example.org",
			Apps: []App{validApp("demo", "a")},
		}
	}
	cases := map[string]func(*Config){
		"invalid env":         func(c *Config) { c.Env = "PROD" },
		"no apps":             func(c *Config) { c.Apps = nil },
		"unsafe mast":         func(c *Config) { c.Mast = "http://remote.example.org" },
		"short conversion":    func(c *Config) { c.Apps[0].ConversionKey = "short" },
		"bad mast key prefix": func(c *Config) { c.Apps[0].MastKey = "bad_key" },
		"bad attribution":     func(c *Config) { c.Apps[0].Attribution = "middle" },
		"reserved event":      func(c *Config) { c.Apps[0].Events = []string{"redirect"} },
		"reserved conversion": func(c *Config) { c.Apps[0].Conversions = []string{"login"} },
		"event overlap": func(c *Config) {
			c.Apps[0].Events = []string{"same"}
			c.Apps[0].Conversions = []string{"same"}
		},
		"unsafe destination": func(c *Config) { c.Apps[0].Destinations = []string{"https://a.test/?x=1"} },
		"unsafe public url":  func(c *Config) { c.Apps[0].PublicURL = "http://localhost:8080" },
		"orphan enrollment":  func(c *Config) { c.Enrollment.AdminApp = "ops" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := base()
			mutate(&c)
			if err := c.Validate(); !errors.Is(err, ErrInvalid) {
				t.Fatalf("got %v, want ErrInvalid", err)
			}
		})
	}
}

func TestIdentityAndErrors(t *testing.T) {
	a := App{ID: "shop", AdminApp: "ops", AdminRole: "shop_admin"}
	enc := EnrollmentConfig{AdminApp: "ops", Role: "beacon_provision", Targets: []App{a}}

	human := Identity{AppID: "ops", UserID: "u1", Roles: []string{"shop_admin", "beacon_provision"}}
	machine := Identity{AppID: "ops", UserID: "m1", Roles: []string{"beacon_provision"}, Machine: true}
	other := Identity{AppID: "shop", UserID: "u2", Roles: []string{"shop_admin"}}

	if !Manages(human, a) || Manages(other, a) {
		t.Fatal("Manages mismatch")
	}
	if !CanProvision(human, enc) || CanProvision(machine, enc) || CanProvision(other, enc) {
		t.Fatal("CanProvision mismatch")
	}
	for _, err := range []error{ErrInvalid, ErrConflict, ErrUnavailable, ErrForbidden, ErrUnauthorized} {
		if !IsRefusal(err) {
			t.Errorf("expected refusal for %v", err)
		}
	}
	if IsRefusal(ErrDownstream) || IsRefusal(errors.New("boom")) {
		t.Fatal("non-4xx error classified as refusal")
	}
}

func TestResourceValidationAndLifecycle(t *testing.T) {
	a := validApp("demo", "a")
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	if !IsLive("active", now.Add(-time.Hour).Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339), now) {
		t.Fatal("expected active campaign to be live")
	}
	if IsLive("active", now.Add(time.Minute).Format(time.RFC3339), "", now) {
		t.Fatal("future campaign should not be live")
	}
	if IsLive("active", "", now.Format(time.RFC3339), now) {
		t.Fatal("end boundary must be exclusive")
	}
	if ValidStatusTransition("active", "revoked") || ValidStatusTransition("bogus", "active") || !ValidStatusTransition("paused", "active") {
		t.Fatal("status transition policy mismatch")
	}

	ch := Channel{Name: "  Poster  "}
	if err := ch.ValidateForSave(); err != nil || ch.Name != "Poster" {
		t.Fatalf("channel save: %v %q", err, ch.Name)
	}
	badCh := Channel{Name: "   "}
	if err := badCh.ValidateForSave(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty channel accepted: %v", err)
	}

	p := Placement{Resource: Resource{Name: "Door"}, Channel: "ch1"}
	if err := p.ValidateForSave(false, ExistingResource{Channel: "ch2"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mutable placement channel accepted: %v", err)
	}

	c := Campaign{Resource: Resource{Name: "Launch"}, Goal: strings.Repeat("x", 501), Destination: a.Destinations[0], Status: "active"}
	if err := c.ValidateForSave(a, ExistingResource{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized goal accepted: %v", err)
	}

	l := Link{Resource: Resource{ID: "code123", Name: "QR"}, Campaign: "c1", Placement: "p1", Status: "active"}
	if err := l.ValidateForSave(false, ExistingResource{Status: "active", Campaign: "c2", Placement: "p1"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mutable link campaign accepted: %v", err)
	}

	raw, _ := json.Marshal(l)
	hydrated, err := a.HydrateBody(KindLinks, raw)
	if err != nil {
		t.Fatal(err)
	}
	var out Link
	if err := json.Unmarshal(hydrated, &out); err != nil || out.URL != "https://go.example.org/r/code123" {
		t.Fatalf("HydrateBody link = %+v, %v", out, err)
	}

	target := ResolvedTarget{
		App:       a,
		Campaign:  Campaign{Resource: Resource{ID: "c1"}, Destination: a.Destinations[0], Status: "active"},
		Placement: Placement{Resource: Resource{ID: "p1"}, Channel: "ch1"},
		Link:      Link{Resource: Resource{ID: "l1"}, Status: "active", Shareable: true},
		Inviter:   "u1",
	}
	if !target.IsResolvableAt(now) {
		t.Fatal("expected target resolvable")
	}
	if dims := target.VisitDimensions(); dims["referral"] != "true" || dims["channel"] != "ch1" {
		t.Fatalf("unexpected dims: %v", dims)
	}
	if target.RedirectURL("tok") != a.Destinations[0]+"?bc=tok" || target.RedirectURL("") != a.Destinations[0] {
		t.Fatal("RedirectURL mismatch")
	}
	target.Link.Shareable = false
	if target.IsResolvableAt(now) {
		t.Fatal("non-shareable referral link should not resolve")
	}
}

func TestCatalogQueryAndConversionFact(t *testing.T) {
	f, limit, cur, err := ParseCatalogQuery(CatalogQueryParams{
		Kind:   "links",
		Active: "true",
		Limit:  "10",
	}, "demo", "prod")
	if err != nil || limit != 10 || !f.Active || cur.ID != "" {
		t.Fatalf("ParseCatalogQuery = %+v %d %+v %v", f, limit, cur, err)
	}
	c := CatalogCursor{Created: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), ID: NewCode(), Scope: f.ScopeHash()}
	token, err := c.Encode()
	if err != nil {
		t.Fatal(err)
	}
	_, _, decoded, err := ParseCatalogQuery(CatalogQueryParams{
		Kind:   "links",
		Active: "true",
		Cursor: token,
	}, "demo", "prod")
	if err != nil || decoded.ID != c.ID {
		t.Fatalf("cursor round-trip failed: %+v %v", decoded, err)
	}
	if _, _, _, err := ParseCatalogQuery(CatalogQueryParams{
		Kind:   "links",
		Active: "false",
		Cursor: token,
	}, "demo", "prod"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cross-filter cursor accepted: %v", err)
	}

	a := validApp("demo", "a")
	now := time.Now().UTC()
	fact := ConversionFact{ID: "order-1", Subject: "user-1", Event: "activated", Occurred: now}
	if err := fact.Validate(a, now); err != nil {
		t.Fatalf("valid fact rejected: %v", err)
	}
	if !strings.HasPrefix(fact.DeliveryID(), "fact:") || fact.DeliveryID() != fact.DeliveryID() {
		t.Fatalf("unexpected DeliveryID: %q", fact.DeliveryID())
	}
	futureFact := fact
	futureFact.Occurred = now.Add(2 * time.Minute)
	if err := futureFact.Validate(a, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("future fact accepted: %v", err)
	}
}
