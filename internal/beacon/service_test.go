package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/hail"
	"github.com/luminyra/seal"
)

func TestPolicies(t *testing.T) {
	for _, dst := range []string{"http://foo.test", "https://user@foo.test", "//foo.test", "https://a.test/?invite=x", "https://a.test/#secret", "https://a.test/\\evil"} {
		if campaign.SafeURL(dst, false) {
			t.Error(dst)
		}
	}
	now := time.Now().UTC()
	if !campaign.IsLive("active", now.Format(time.RFC3339Nano), "", now) || campaign.IsLive("active", "", now.Format(time.RFC3339Nano), now) || campaign.IsLive("paused", "", "", now) || campaign.ValidStatusTransition("active", "revoked") {
		t.Fatal("lifecycle")
	}
	cfg := Config{Env: "prod", Mast: "https://analytics.test", Apps: []App{{ID: "demo", PublicURL: "https://go.test", Destinations: []string{"https://test.test/"}, ConversionKey: strings.Repeat("a", 32), MastKey: "mk_test", Events: []string{"landing"}, Conversions: []string{"landing"}}}}
	if cfg.Validate() == nil {
		t.Fatal("accepted overlap between public events and trusted facts")
	}
}

type testServer struct {
	service    *Service
	app        App
	hookSecret hail.Secret
	request    func(method, path, auth string, in any, status int) map[string]any
	signer     *seal.Signer
}

func newTestServer(t *testing.T) testServer {
	t.Helper()
	dsn := os.Getenv("BEACON_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set BEACON_TEST_DATABASE_URL to use an isolated PostgreSQL schema")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ns := "qa_" + strings.ToLower(strings.ReplaceAll(campaign.NewCode(), "-", "_"))
	if _, err = pool.Exec(ctx, "CREATE SCHEMA "+ns); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, err := pool.Exec(context.WithoutCancel(ctx), "DROP SCHEMA "+ns+" CASCADE")
		if err != nil {
			t.Error(err)
		}
	})
	settings := pool.Config()
	settings.ConnConfig.RuntimeParams["search_path"] = ns
	db, err := pgxpool.NewWithConfig(ctx, settings)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	mast := os.Getenv("BEACON_TEST_MAST")
	key := "mk_demo"
	if mast != "" {
		secret, err := os.ReadFile(os.Getenv("BEACON_TEST_KEY"))
		if err != nil {
			t.Fatal(err)
		}
		key = strings.TrimSpace(string(secret))
	} else {
		mast = "http://localhost:1"
	}
	a := App{ID: "demo", PublicURL: "https://go.example", Destinations: []string{"https://www.example/start", "https://app.example"}, ConversionKey: strings.Repeat("b", 32), MastKey: key, Events: []string{"landing", "download"}, Conversions: []string{"adopted"}}
	hookSecret := hail.NewSecret()
	a.WardWebhookSecrets = []string{hookSecret.Encode()}
	keypair, err := seal.GenerateKey("ES256")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(keypair)
	if err != nil {
		t.Fatal(err)
	}
	keys := httptest.NewServer(ring.Handler(time.Minute))
	t.Cleanup(keys.Close)
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: keys.URL, Keys: ring, Type: seal.AccessTokenType})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, db, Config{Issuer: keys.URL, Env: "prod", Mast: mast, Apps: []App{a}})
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	type obj = map[string]any
	request := func(method, path, auth string, in any, status int) obj {
		t.Helper()
		data, _ := json.Marshal(in)
		r := httptest.NewRequest(method, path, bytes.NewReader(data))
		if auth != "" && auth != "dnt" && !strings.HasPrefix(auth, "Bearer ") {
			extra := map[string]any{}
			if auth == "operator" {
				extra["roles"] = []string{"beacon_admin"}
			}
			token, err := signer.Sign(ctx, seal.Token{Subject: auth, Audience: []string{"demo"}, Extra: extra})
			if err != nil {
				t.Fatal(err)
			}
			auth = "Bearer " + token
		}
		r.Header.Set("Authorization", auth)
		if auth == "dnt" {
			r.Header.Set("DNT", "1")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got %d want %d (%s)", path, w.Code, status, w.Body.String())
		}
		out := obj{}
		if status == 302 {
			out["location"] = w.Header().Get("Location")
		} else if status != 204 {
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	return testServer{s, a, hookSecret, request, signer}
}

func TestCampaign(t *testing.T) {
	srv := newTestServer(t)
	s, a, hookSecret, request := srv.service, srv.app, srv.hookSecret, srv.request
	handler := s.Handler()
	ctx, db := t.Context(), s.db
	type obj = map[string]any
	const scope = "?app_id=demo&env=prod"
	admin := func(kind string, x any, status int) obj {
		t.Helper()
		return request("POST", "/v1/admin/"+kind+scope, "operator", x, status)
	}
	request("GET", "/v1/admin/operator", "", nil, 401)
	request("GET", "/v1/admin/operator", "ordinary", nil, 403)
	request("GET", "/v1/admin/state?app_id=other&env=prod", "operator", nil, 403)
	request("GET", "/v1/admin/state?app_id=demo&env=dev", "operator", nil, 403)
	ch := admin("channels", obj{"name": "poster"}, 200)
	p := admin("placements", obj{"name": "entrance", "channel": ch["id"]}, 200)
	admin("campaigns", obj{"name": "unsafe", "destination": "https://evil.example", "status": "active"}, 400)
	c := admin("campaigns", obj{"name": "launch", "destination": a.Destinations[0], "status": "active"}, 200)
	l := admin("links", obj{"name": "poster", "campaign": c["id"], "placement": p["id"], "status": "active", "shareable": true}, 200)
	share := func() obj { return request("POST", "/beacon/v1/share", "inviter", obj{"code": l["code"]}, 200) }
	ref := share()
	if ref["code"] == l["code"] || ref["url"] != share()["url"] {
		t.Fatal("expected stable personal link")
	}
	route := "/r/" + ref["code"].(string)
	if request("GET", route+"?url=evil", "dnt", nil, 302)["location"] != a.Destinations[0] {
		t.Fatal("tracking opt-out failed")
	}
	c["destination"] = a.Destinations[1]
	admin("campaigns", c, 200)
	dst, _ := url.Parse(request("GET", route, "", nil, 302)["location"].(string))
	touch := dst.Query().Get("bc")
	if dst.Host != "app.example" || !campaign.ValidCode(touch) {
		t.Fatal("redirect")
	}
	for _, e := range []string{"landing", "landing", "download"} {
		request("POST", "/beacon/v1/events", "", obj{"event": e, "platform": "web", "touch": touch}, 204)
	}
	request("POST", "/beacon/v1/events", "", obj{"event": "adopted", "platform": "web", "touch": touch}, 400)
	user := "test-" + campaign.NewCode()
	if file := os.Getenv("BEACON_TEST_WARD"); file != "" {
		if err := exec.CommandContext(ctx, file, user, time.Now().UTC().Format(time.RFC3339Nano)).Run(); err != nil {
			t.Fatal(err)
		}
	}
	for _, who := range []string{"inviter", user, user, "another"} {
		request("POST", "/beacon/v1/bind", who, obj{"touch": touch}, 204)
	}
	conversion := obj{"id": campaign.NewCode(), "subject": user, "event": "adopted", "occurred_at": time.Now()}
	const endpoint = "/internal/v1/apps/demo/conversions"
	request("POST", endpoint, user, conversion, 401)
	for range 2 {
		request("POST", endpoint, "Bearer "+a.ConversionKey, conversion, 204)
	}
	var count int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM beacon_delivery").Scan(&count); err != nil || count != 5 {
		t.Fatalf("deliveries = %d, want 5, %v", count, err)
	}
	if os.Getenv("BEACON_TEST_MAST") != "" {
		for range count {
			if ok, err := s.flush(ctx, a); !ok || err != nil {
				t.Fatalf("delivery: %v %v", ok, err)
			}
		}
		steps := []string{"redirect", "landing", "download", "login", "adopted"}
		if os.Getenv("BEACON_TEST_WARD") != "" {
			steps = append(steps[:3], "ward.user.created", "login", "adopted")
		}
		for retry := 0; ; retry++ {
			result := admin("funnel", obj{"steps": steps, "referral": "true", "link": l["code"], "startTime": time.Now().Add(-time.Hour), "endTime": time.Now().Add(time.Minute)}, 200)
			rows := result["steps"].([]any)
			if len(rows) == len(steps) && rows[len(rows)-1].(obj)["reached"] == float64(1) {
				for _, row := range rows {
					v := row.(obj)
					if v["unique"] != float64(1) || v["count"] != float64(1) {
						t.Fatal(v)
					}
				}
				direct := admin("funnel", obj{"steps": []string{"redirect"}, "link": l["code"], "referral": "false", "startTime": time.Now().Add(-time.Hour), "endTime": time.Now().Add(time.Minute)}, 200)
				if direct["steps"].([]any)[0].(obj)["count"] != float64(0) {
					t.Fatal("referral counted as direct")
				}
				t.Log("Mast", rows)
				break
			}
			if retry == 25 {
				t.Fatal(rows)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	l["status"] = "paused"
	admin("links", l, 200)
	request("GET", route, "", nil, 404)
	l["status"] = "active"
	admin("links", l, 200)
	request("POST", "/beacon/v1/forget", user, obj{}, 204)
	request("POST", endpoint, "Bearer "+a.ConversionKey, conversion, 204)
	if err := db.QueryRow(ctx, "SELECT count(*) FROM beacon_delivery").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	request("POST", "/beacon/v1/forget", "inviter", obj{}, 204)
	request("GET", route, "", nil, 404)
	newRoute := "/r/" + share()["code"].(string)
	deleted := func(secret hail.Secret, want int) {
		body := []byte(`{"type":"user.deleted","data":{"appId":"demo","user":{"userId":"inviter"}}}`)
		r := httptest.NewRequest("POST", "/internal/v1/ward", bytes.NewReader(body))
		now := time.Now()
		r.Header.Set("Webhook-Id", "msg_1")
		r.Header.Set("Webhook-Timestamp", strconv.FormatInt(now.Unix(), 10))
		r.Header.Set("Webhook-Signature", hail.Sign("msg_1", now, body, secret))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal("ward webhook", w.Code)
		}
	}
	deleted(hail.NewSecret(), 401)
	request("GET", newRoute, "dnt", nil, 302)
	deleted(hookSecret, 204)
	deleted(hookSecret, 204)
	request("GET", newRoute, "", nil, 404)
	c["status"] = "revoked"
	admin("campaigns", c, 200)
	c["status"] = "active"
	admin("campaigns", c, 400)
}
