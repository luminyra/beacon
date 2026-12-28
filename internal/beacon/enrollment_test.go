package beacon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/luminyra/seal"
)

func TestEnrollments(t *testing.T) {
	fixture := newTestServer(t)
	ctx := t.Context()
	cfg := fixture.service.cfg
	target := App{ID: "new-shop", AdminApp: "platform", AdminRole: "shop_admin", PublicURL: "https://go.example.net", Destinations: []string{"https://shop.example.net/"}, MastKey: "mk_target", ConversionKey: strings.Repeat("s", 32), Conversions: []string{"sale"}}
	cfg.Enrollment = EnrollmentConfig{AdminApp: "platform", Role: "beacon_provision", Targets: []App{target}}
	instance := func(c Config) *Service {
		t.Helper()
		s, err := New(ctx, fixture.service.db, c)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first, second := instance(cfg), instance(cfg)
	token := func(subject, app, role string) string {
		t.Helper()
		value, err := fixture.signer.Sign(ctx, seal.Token{Subject: subject, Audience: []string{app}, Extra: map[string]any{"roles": []string{role}}})
		if err != nil {
			t.Fatal(err)
		}
		return "Bearer " + value
	}
	provision, manager := token("alice", "platform", "beacon_provision"), token("bob", "platform", "shop_admin")
	user, static := token("carol", "new-shop", ""), token("dan", "demo", "beacon_admin")
	type obj = map[string]any
	call := func(s *Service, method, path, auth string, body obj) (int, obj) {
		t.Helper()
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		var out obj
		if w.Code != http.StatusNoContent {
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Error(err)
			}
		}
		return w.Code, out
	}
	check := func(s *Service, method, path, auth string, body obj, status int) obj {
		t.Helper()
		code, o := call(s, method, path, auth, body)
		if code != status {
			t.Fatalf("%s %s: got %d %v, want %d", method, path, code, o, status)
		}
		return o
	}
	const endpoint = "/v1/admin/enrollments"
	detail := endpoint + "?app_id=new-shop"
	scope := "?app_id=new-shop&env=prod"
	body := obj{"app_id": "new-shop"}
	check(fixture.service, "POST", detail, static, body, 403)
	check(first, "GET", detail, "", nil, 401)
	check(first, "GET", detail, manager, nil, 403)
	for _, bad := range []string{token("alice", "demo", "beacon_provision"), token("alice", "platform", "beacon_admin"), token("machine_worker", "platform", "beacon_provision"), user, static} {
		check(first, "POST", detail, bad, body, 403)
	}
	other := check(first, "GET", endpoint+"?app_id=else", provision, nil, 200)
	if other["enabled"] != false || other["can_enroll"] != false {
		t.Fatal(other)
	}
	check(first, "POST", endpoint, provision, obj{"app_id": "else"}, 403)
	check(first, "POST", endpoint, provision, obj{"app_id": "demo"}, 403)
	for _, x := range []obj{{"app_id": "different"}, {"app_id": "../new-shop"}, {"app_id": "new-shop", "admin_role": "beacon_admin"}, {"app_id": "new-shop", "mast_key": "mk_other"}, {"app_id": "new-shop", "issuer": "https://other.example"}} {
		check(first, "POST", detail, provision, x, 400)
	}
	for _, q := range []string{"?env=prod", "?app_id=new-shop&app_id=else", "?app_id=new-shop&env=prod"} {
		check(first, "GET", endpoint+q, provision, nil, 400)
	}
	status := check(first, "GET", detail, provision, nil, 200)
	if status["enabled"] != false || status["can_enroll"] != true {
		t.Fatal(status)
	}
	op := check(first, "GET", "/v1/admin/operator", provision, nil, 200)
	if op["can_enroll"] != true || len(op["apps"].([]any)) != 0 || len(op["destinations"].([]any)) != 0 {
		t.Fatal(op)
	}
	check(first, "GET", "/v1/admin/operator?app_id=new-shop", provision, nil, 403)
	check(first, "POST", "/beacon/v1/forget", user, obj{}, 403)
	check(first, "POST", "/internal/v1/apps/new-shop/conversions", "Bearer "+target.ConversionKey, obj{}, 401)
	var wg sync.WaitGroup
	for _, svc := range []*Service{first, second} {
		for range 5 {
			wg.Go(func() {
				if status, _ := call(svc, "POST", endpoint, provision, body); status != 200 {
					t.Errorf("concurrent POST: %d", status)
				}
			})
		}
	}
	wg.Wait()
	var n int
	var actor string
	if err := first.db.QueryRow(ctx, "SELECT count(*),min(enrolled_by) FROM beacon_enrollments").Scan(&n, &actor); err != nil || n != 1 || actor != "alice" {
		t.Fatal(n, actor, err)
	}
	for _, s := range []*Service{first, second, instance(cfg)} {
		o := check(s, "GET", detail, manager, nil, 200)
		if o["enabled"] != true || o["can_enroll"] != false {
			t.Fatal(o)
		}
		o = check(s, "GET", "/v1/admin/operator?app_id=new-shop", manager, nil, 200)
		if _, ok := o["can_enroll"]; ok || len(o["apps"].([]any)) != 1 {
			t.Fatal(o)
		}
		check(s, "GET", "/v1/admin/summary"+scope, manager, nil, 200)
		check(s, "GET", "/v1/admin/summary"+scope, provision, nil, 403)
		check(s, "POST", "/beacon/v1/forget", user, obj{}, 204)
	}
	check(first, "POST", "/v1/admin/channels"+scope, manager, obj{"name": "can edit"}, 200)
	// Different management bindings in a rolling deployment may never take over an existing enrollment.
	cfg.Enrollment.Targets = []App{target}
	cfg.Enrollment.Targets[0].AdminRole = "different"
	different := instance(cfg)
	check(different, "POST", endpoint, provision, body, 409)
	check(different, "GET", detail, provision, nil, 409)
	check(different, "GET", detail, user, nil, 403)
	check(different, "GET", "/v1/admin/summary"+scope, token("eve", "platform", "different"), nil, 403)
	cfg.Env = "staging"
	fresh := instance(cfg)
	o := check(fresh, "GET", detail, provision, nil, 200)
	if o["enabled"] != false {
		t.Fatal(o)
	}
}

func TestEnrollmentValidation(t *testing.T) {
	app := func(id, key string) App {
		return App{ID: id, MastKey: "mk_" + key, ConversionKey: strings.Repeat(key, 32), PublicURL: "https://go.example", Destinations: []string{"https://shop.example"}}
	}
	base := func() Config {
		return Config{Env: "dev", Mast: "https://mast.example", Apps: []App{app("one", "a")}, Enrollment: EnrollmentConfig{AdminApp: "ops", Role: "beacon_provision", Targets: []App{app("two", "b")}}}
	}
	bare := base()
	bare.Apps = nil
	if err := bare.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Config){
		"missing provision audience": func(c *Config) { c.Enrollment.AdminApp = "" },
		"missing provision role":     func(c *Config) { c.Enrollment.Role = "" },
		"tenant audience":            func(c *Config) { c.Enrollment.AdminApp = "two" },
		"same management permission": func(c *Config) {
			c.Enrollment.Targets[0].AdminApp = "ops"
			c.Enrollment.Targets[0].AdminRole = "beacon_provision"
		},
		"duplicate target":         func(c *Config) { c.Enrollment.Targets[0].ID = "one" },
		"shared Mast key":          func(c *Config) { c.Enrollment.Targets[0].MastKey = c.Apps[0].MastKey },
		"shared conversion secret": func(c *Config) { c.Enrollment.Targets[0].ConversionKey = c.Apps[0].ConversionKey },
		"shared webhook secret": func(c *Config) {
			c.Apps[0].WardWebhookSecrets = []string{"shared"}
			c.Enrollment.Targets[0].WardWebhookSecrets = []string{"shared"}
		},
		"missing destinations": func(c *Config) { c.Enrollment.Targets[0].Destinations = nil },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			c := base()
			edit(&c)
			if c.Validate() == nil {
				t.Fatal("accepted invalid config")
			}
		})
	}
}
