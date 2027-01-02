package beacon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/luminyra/seal"
)

// Every tool sends what its operation takes, against the real store: an item
// goes from nothing to a link and back, and invitations are issued and revoked.
func TestConsoleMCP(t *testing.T) {
	srv := newTestServer(t)
	token, err := srv.signer.Sign(t.Context(), seal.Token{Subject: "olive", Audience: []string{"demo"}, Extra: map[string]any{"roles": []string{"beacon_admin", "beacon_settings"}}})
	if err != nil {
		t.Fatal(err)
	}
	call := func(name string, args map[string]any) map[string]any {
		t.Helper()
		if name != "get_operator" && name != "get_enrollment" {
			args["app_id"], args["env"] = "demo", "prod"
		}
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		r := httptest.NewRequest(http.MethodPost, "/console/mcp", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		srv.service.Handler().ServeHTTP(w, r)
		var out struct {
			Result struct {
				Structured map[string]any `json:"structuredContent"`
				IsError    bool           `json:"isError"`
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK || out.Result.IsError || out.Result.Structured == nil {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
		return out.Result.Structured
	}
	type obj = map[string]any
	if env := call("get_operator", obj{})["env"]; env != "prod" {
		t.Fatalf("env %v", env)
	}
	call("get_enrollment", obj{"app_id": "demo"})
	channel := call("save_channel", obj{"name": "Posters", "idempotency_key": "k1"})["id"]
	placement := call("save_placement", obj{"name": "Station", "channel": channel})["id"]
	campaign := call("save_campaign", obj{"name": "Spring", "goal": "trials", "destination": "https://app.example", "status": "active", "ends_at": "2099-01-01T00:00:00Z"})["id"]
	link := call("save_link", obj{"name": "A1", "campaign": campaign, "placement": placement, "status": "active", "shareable": true, "expires_at": "2099-01-01T00:00:00Z"})
	if url, _ := link["url"].(string); url == "" {
		t.Fatalf("link %v", link)
	}
	listed := call("list_catalog", obj{"kind": "links", "campaign": campaign, "channel": channel, "placement": placement, "active": true, "limit": 5})
	item := listed["items"].([]any)[0].(obj)
	if item["id"] != link["id"] || item["revision"] == nil {
		t.Fatalf("links %v", listed)
	}
	if paused := call("save_link", obj{"id": item["id"], "revision": item["revision"], "name": "A1", "campaign": campaign, "placement": placement, "status": "paused"}); paused["status"] != "paused" {
		t.Fatalf("paused %v", paused)
	}
	if n := call("get_summary", obj{})["links"]; n != 1.0 {
		t.Fatalf("%v links", n)
	}
	rules := call("get_settings", obj{})
	call("save_settings", obj{"revision": rules["revision"], "destinations": rules["destinations"], "attribution": "first", "window_days": 60, "events": rules["events"], "conversions": rules["conversions"]})
	if changes := call("list_settings_changes", obj{})["items"].([]any); len(changes) != 1 || changes[0].(obj)["actor"] != "olive" {
		t.Fatalf("changes %v", changes)
	}
	batch := call("issue_invitations", obj{"count": 2, "maxUses": 3, "idempotency_key": "b1"})
	invitation := batch["items"].([]any)[0].(obj)
	if code, _ := invitation["code"].(string); code == "" {
		t.Fatalf("batch %v", batch)
	}
	call("revoke_invitation", obj{"id": invitation["id"]})
	if l := call("list_invitations", obj{"batchId": batch["batchId"], "limit": 10})["items"].([]any); len(l) != 2 {
		t.Fatalf("invitations %v", l)
	}
	call("list_redemptions", obj{"id": invitation["id"]})
}
