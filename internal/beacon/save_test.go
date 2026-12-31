package beacon

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/luminyra/seal"
)

// keyed posts body as user, an operator, under an idempotency key.
func (s testServer) keyed(t *testing.T, user, path, key string, body map[string]any) (int, map[string]any) {
	t.Helper()
	token, err := s.signer.Sign(t.Context(), seal.Token{Subject: user, Audience: []string{"demo"}, Extra: map[string]any{"roles": []string{"beacon_admin"}}})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/v1/admin/"+path+"?app_id=demo&env=prod", bytes.NewReader(data))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	s.service.Handler().ServeHTTP(w, r)
	out := map[string]any{}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return w.Code, out
}

func TestSaveKeepsChangesOfOthers(t *testing.T) {
	srv := newTestServer(t)
	type obj = map[string]any
	const scope = "?app_id=demo&env=prod"
	save := func(kind string, body obj, status int) obj {
		t.Helper()
		return srv.request("POST", "/v1/admin/"+kind+scope, "operator", body, status)
	}
	read := func(kind, id string) obj {
		t.Helper()
		page := srv.request("GET", "/v1/admin/catalog"+scope+"&kind="+kind+"&id="+id, "operator", nil, 200)
		return page["items"].([]any)[0].(obj)
	}
	channel := save("channels", obj{"name": "print"}, 200)
	placement := save("placements", obj{"name": "door", "channel": channel["id"]}, 200)
	campaign := save("campaigns", obj{"name": "launch", "destination": srv.app.Destinations[0], "status": "active"}, 200)
	link := save("links", obj{"name": "poster", "campaign": campaign["id"], "placement": placement["id"], "status": "active"}, 200)
	for kind, made := range map[string]obj{"channels": channel, "placements": placement, "campaigns": campaign, "links": link} {
		id := made["id"].(string)
		stale := read(kind, id)
		if stale["revision"] == nil || stale["revision"] == "" {
			t.Fatalf("%s: no revision in %v", kind, stale)
		}
		theirs := read(kind, id)
		theirs["name"] = "theirs"
		save(kind, theirs, 200)
		stale["name"] = "mine"
		save(kind, stale, 409)
		now := read(kind, id)
		if now["name"] != "theirs" || now["revision"] == stale["revision"] {
			t.Errorf("%s: %v", kind, now)
		}
		now["name"] = "mine after all"
		save(kind, now, 200)
		// A client that knows no revisions saves as before.
		delete(stale, "revision")
		save(kind, stale, 200)
	}
	var stored int
	if err := srv.service.db.QueryRow(t.Context(), "SELECT count(*) FROM beacon_resources WHERE body ? 'revision'").Scan(&stored); err != nil || stored != 0 {
		t.Errorf("%d resources store a revision, %v", stored, err)
	}
}

func TestRetriedCreateMakesOne(t *testing.T) {
	srv := newTestServer(t)
	type obj = map[string]any
	count := func(table string) (n int) {
		t.Helper()
		if err := srv.service.db.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	var wg sync.WaitGroup
	ids := make([]any, 5)
	for i := range ids {
		wg.Go(func() {
			status, out := srv.keyed(t, "operator", "channels", "one", obj{"name": "print"})
			if status != 200 {
				t.Errorf("%d %v", status, out)
			}
			ids[i] = out["id"]
		})
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] || id == "" {
			t.Errorf("ids: %v", ids)
		}
	}
	if n := count("beacon_resources"); n != 1 {
		t.Fatalf("%d channels", n)
	}
	if status, out := srv.keyed(t, "operator", "channels", "one", obj{"name": "other"}); status != 409 {
		t.Errorf("other content: %d %v", status, out)
	}
	if status, _ := srv.keyed(t, "colleague", "channels", "one", obj{"name": "print"}); status != 200 || count("beacon_resources") != 2 {
		t.Errorf("the key of another operator: %d", status)
	}
	if status, _ := srv.keyed(t, "operator", "channels", "two", obj{"name": "print"}); status != 200 || count("beacon_resources") != 3 {
		t.Errorf("another key: %d", status)
	}
}

func TestRetriedIssueReplacesTheBatch(t *testing.T) {
	srv := newTestServer(t)
	type obj = map[string]any
	const api = "/internal/v1/apps/demo/invitations/"
	ward, service := "Bearer "+srv.app.InvitationKey, "Bearer "+srv.app.InvitationServiceKey
	issue := func(key string, status int) obj {
		t.Helper()
		got, out := srv.keyed(t, "operator", "invitations", key, obj{"count": 2, "maxUses": 1})
		if got != status {
			t.Fatalf("issue: %d %v", got, out)
		}
		return out
	}
	code := func(batch obj) any { return batch["items"].([]any)[0].(obj)["code"] }
	lost := issue("one", 200)
	again := issue("one", 200)
	if again["batchId"] != lost["batchId"] || code(again) == code(lost) {
		t.Errorf("retry: %v after %v", again, lost)
	}
	srv.request("POST", api+"check", service, obj{"code": code(lost)}, 404)
	page := srv.request("GET", "/v1/admin/invitations?app_id=demo&env=prod", "operator", nil, 200)
	if len(page["items"].([]any)) != 2 {
		t.Errorf("list: %v", page)
	}
	if other := issue("two", 200); other["batchId"] == lost["batchId"] {
		t.Error("another key shares the batch")
	}
	// Codes that somebody has already are never taken away.
	srv.request("POST", api+"reserve", ward, obj{"requestId": "r1", "code": code(again)}, 200)
	issue("one", 409)
	srv.request("POST", api+"check", service, obj{"code": code(again)}, 200)
}
