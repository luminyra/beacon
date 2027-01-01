package beacon

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/beacon/internal/application/campaigns"
	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/seal"
)

func TestSettings(t *testing.T) {
	srv := newTestServer(t)
	type obj = map[string]any
	const scope = "?app_id=demo&env=prod"
	ctx, db, a := t.Context(), srv.service.db, srv.app
	token, err := srv.signer.Sign(ctx, seal.Token{Subject: "editor", Audience: []string{"demo"}, Extra: map[string]any{"roles": []string{"beacon_admin", "beacon_settings"}}})
	if err != nil {
		t.Fatal(err)
	}
	editor := "Bearer " + token
	settings := func(destination string, days int, revision any) obj {
		return obj{"destinations": []string{destination}, "attribution": "last", "window_days": days, "events": []string{"landing"}, "conversions": []string{"adopted"}, "revision": revision}
	}
	save := func(destination string, days int, revision any, status int) obj {
		t.Helper()
		return srv.request("POST", "/v1/admin/settings"+scope, editor, settings(destination, days, revision), status)
	}
	admin := func(kind string, x any, status int) obj {
		t.Helper()
		return srv.request("POST", "/v1/admin/"+kind+scope, "operator", x, status)
	}
	srv.request("POST", "/v1/admin/settings"+scope, "operator", settings(a.Destinations[0], 7, "0"), http.StatusForbidden)

	c := admin("campaigns", obj{"name": "launch", "destination": a.Destinations[0], "status": "active"}, 200)
	refused := save(a.Destinations[1], 30, "0", 409)
	if using := refused["campaigns"].([]any); len(using) != 1 || using[0].(obj)["id"] != c["id"] {
		t.Fatalf("in use: %v", refused)
	}
	c["status"] = "paused"
	admin("campaigns", c, 200)
	if out := save(a.Destinations[1], 30, "0", 200); out["revision"] != "1" || out["updated_by"] != "editor" {
		t.Fatalf("saved: %v", out)
	}
	save(a.Destinations[1], 30, "0", 409)
	// It cannot run again without a page that is allowed.
	c["status"] = "active"
	admin("campaigns", c, 400)
	c["destination"] = a.Destinations[1]
	admin("campaigns", c, 200)

	touch := func(age time.Duration, subject string) string {
		t.Helper()
		code := campaign.NewCode()
		if _, err := db.Exec(ctx, `INSERT INTO beacon_touches(token,anon,app,env,dims,inviter,subject,occurred) VALUES($1,$1,'demo','prod','{}','',$2,now()-$3::interval)`, code, subject, age); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, `INSERT INTO beacon_delivery(app,env,id,touch,name,platform,occurred) VALUES('demo','prod',$1||':redirect',$1,'redirect','',now()-$2::interval)`, code, age); err != nil {
			t.Fatal(err)
		}
		return code
	}
	count := func(query string, args ...any) (n int) {
		t.Helper()
		if err := db.QueryRow(ctx, "SELECT count(*) FROM "+query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	convert := func(id, subject string, age time.Duration) int {
		t.Helper()
		srv.request("POST", "/internal/v1/apps/demo/conversions", "Bearer "+a.ConversionKey,
			obj{"id": id, "subject": subject, "event": "adopted", "occurred_at": time.Now().Add(-age)}, 204)
		return count("beacon_delivery WHERE name='adopted'")
	}
	const day = 24 * time.Hour
	purge := func() {
		t.Helper()
		if _, err := srv.service.commands.PurgeTouches.Handle(ctx, campaigns.PurgeTouchesCmd{}); err != nil {
			t.Fatal(err)
		}
	}

	// A shorter window credits less, and keeps touches for outcomes told late.
	save(a.Destinations[1], 7, "1", 200)
	old := touch(10*day, "u1")
	srv.request("POST", "/beacon/v1/events", "", obj{"event": "landing", "platform": "web", "touch": old}, 404)
	if n := convert("now", "u1", 0); n != 0 {
		t.Errorf("credited after the window: %d", n)
	}
	if n := convert("late", "u1", 5*day); n != 1 {
		t.Errorf("an outcome within the window, told later: %d", n)
	}
	purge()
	if n := count("beacon_touches WHERE token=$1", old); n != 1 {
		t.Error("a shorter window deleted a touch early")
	}

	// A longer one keeps touches for as long, and sends nothing that is too old.
	save(a.Destinations[1], 60, "2", 200)
	kept, gone := touch(50*day, "u2"), touch(61*day, "u3")
	purge()
	if count("beacon_touches WHERE token=$1", kept) != 1 || count("beacon_touches WHERE token=$1", gone) != 0 {
		t.Error("touches are not kept for the window")
	}
	if n := count("beacon_delivery WHERE touch=$1 AND due IS NOT NULL", kept); n != 0 {
		t.Error("a delivery of 50 days ago is still due")
	}
	if n := convert("long", "u2", 0); n != 2 {
		t.Errorf("within the longer window: %d", n)
	}
	if n := convert("stale", "u2", 40*day); n != 2 {
		t.Errorf("an outcome of 40 days ago: %d", n)
	}

	changes := srv.request("GET", "/v1/admin/settings/changes"+scope, "operator", nil, 200)["items"].([]any)
	if len(changes) != 3 || changes[0].(obj)["actor"] != "editor" || changes[0].(obj)["before"].(obj)["window_days"] != float64(7) {
		t.Errorf("changes: %v", changes)
	}
	if _, err := db.Exec(ctx, `UPDATE beacon_settings SET body=jsonb_set(body,'{window_days}','3650')`); err == nil || !strings.Contains(err.Error(), "check") {
		t.Errorf("a window of ten years: %v", err)
	}
}
