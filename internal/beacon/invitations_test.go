package beacon

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestInvitationLifecycle(t *testing.T) {
	srv := newTestServer(t)
	request := srv.request
	type obj = map[string]any
	const api = "/internal/v1/apps/demo/invitations/"
	const admin = "/v1/admin/invitations"
	const query = "?app_id=demo&env=prod"
	ward, service := "Bearer "+srv.app.InvitationKey, "Bearer "+srv.app.InvitationServiceKey
	request("POST", api+"issue", ward, obj{"inviterId": "alice"}, 401)
	request("POST", api+"reserve", service, obj{}, 401)
	request("POST", api+"issue", service, obj{"inviterId": "alice", "maxUses": 11}, 400)
	request("GET", admin+query, "alice", nil, 403)
	request("GET", admin+"?app_id=demo&env=other", "operator", nil, 403)
	request("POST", "/internal/v1/apps/other/invitations/reserve", ward, obj{}, 403)
	batch := request("POST", admin+query, "operator", obj{"count": 2, "maxUses": 1}, 200)
	item := batch["items"].([]any)[0].(obj)
	id, code := item["id"].(string), item["code"].(string)
	page := request("GET", admin+query+"&batchId="+batch["batchId"].(string)+"&limit=1", "operator", nil, 200)
	if page["nextCursor"] == "" || page["items"].([]any)[0].(obj)["code"] != nil {
		t.Fatal("pagination or code leak")
	}
	request("GET", admin+query+"&cursor="+page["nextCursor"].(string), "operator", nil, 200)
	input := obj{"requestId": "r1", "code": code}
	reservation := request("POST", api+"reserve", ward, input, 200)
	if request("POST", api+"reserve", ward, input, 200)["reservationId"] != reservation["reservationId"] {
		t.Fatal("retry changed reservation")
	}
	request("POST", api+"reserve", ward, obj{"requestId": "r2", "code": code}, 409)
	release := obj{"reservationId": reservation["reservationId"]}
	request("POST", api+"release", ward, release, 200)
	request("POST", api+"release", ward, release, 200)
	request("POST", api+"reserve", ward, input, 409)
	input["requestId"] = "r3"
	expired := request("POST", api+"reserve", ward, input, 200)
	if _, err := srv.service.db.Exec(t.Context(), "UPDATE beacon_reservations SET expires_at=now() WHERE id=$1", expired["reservationId"]); err != nil {
		t.Fatal(err)
	}
	request("POST", api+"confirm", ward, obj{"reservationId": expired["reservationId"], "userId": "bob"}, 409)
	input["requestId"] = "r4"
	current := request("POST", api+"reserve", ward, input, 200)
	confirmation := obj{"reservationId": current["reservationId"], "userId": "bob"}
	request("POST", api+"confirm", ward, confirmation, 200)
	request("POST", api+"confirm", ward, confirmation, 200)
	request("POST", api+"release", ward, obj{"reservationId": current["reservationId"]}, 409)
	request("POST", api+"release", ward, obj{"reservationId": current["reservationId"], "userId": "eve"}, 409)
	check := request("POST", api+"check", service, obj{"code": code}, 200)
	if check["status"] != "exhausted" || check["code"] != nil || check["usedCount"] != float64(1) {
		t.Fatal(check)
	}
	r := request("POST", api+"redeemed", service, obj{"userId": "bob"}, 200)
	if r["admin"] != true || r["inviteId"] != id {
		t.Fatal(r)
	}
	history := request("GET", admin+"/"+id+"/redemptions"+query, "operator", nil, 200)
	if len(history["items"].([]any)) != 3 {
		t.Fatal(history)
	}
	request("POST", api+"release", ward, confirmation, 200)
	request("POST", api+"redeemed", service, obj{"userId": "bob"}, 404)
	input["requestId"] = "r5"
	current = request("POST", api+"reserve", ward, input, 200)
	request("POST", admin+"/"+id+"/revoke"+query, "operator", obj{}, 200)
	request("POST", api+"confirm", ward, obj{"reservationId": current["reservationId"], "userId": "bob"}, 409)
	request("POST", api+"reserve", ward, input, 409)
}

func TestInvitationImportAndQuota(t *testing.T) {
	srv := newTestServer(t)
	request := srv.request
	type obj = map[string]any
	const api = "/internal/v1/apps/demo/invitations/"
	ward, service := "Bearer "+srv.app.InvitationKey, "Bearer "+srv.app.InvitationServiceKey
	now := time.Now().UTC()
	digest := sha256.Sum256([]byte("AHA-7K3P9"))
	legacy := obj{"id": "inv_old", "inviterId": "alice", "codeHash": hex.EncodeToString(digest[:]), "codeHint": "P9", "maxUses": 2, "createdAt": now.Add(-time.Hour), "expiresAt": now.Add(time.Hour), "redemptions": []obj{{"userId": "bob", "confirmedAt": now}}}
	request("POST", api+"import", service, legacy, 200)
	request("POST", api+"import", service, legacy, 200)
	legacy["maxUses"] = 3
	request("POST", api+"import", service, legacy, 409)
	check := request("POST", api+"check", service, obj{"code": "aha 7k3p9"}, 200)
	if check["usedCount"] != float64(1) {
		t.Fatal(check)
	}
	r := request("POST", api+"reserve", ward, obj{"code": "7K3P9", "requestId": "first"}, 200)
	for _, user := range []string{"alice", "bob"} {
		request("POST", api+"confirm", ward, obj{"reservationId": r["reservationId"], "userId": user}, 409)
	}
	for range 19 {
		request("POST", api+"issue", service, obj{"inviterId": "alice"}, 200)
	}
	request("POST", api+"issue", service, obj{"inviterId": "alice"}, 409)
	list := request("POST", api+"list", service, obj{"inviterId": "alice"}, 200)
	if len(list["items"].([]any)) != 20 {
		t.Fatal("quota mismatch")
	}
	request("POST", api+"revoke", service, obj{"id": "inv_old", "inviterId": "eve"}, 404)
	request("POST", api+"revokeAll", service, obj{"inviterId": "alice"}, 200)
	request("POST", api+"issue", service, obj{"inviterId": "alice"}, 200)
	request("POST", api+"confirm", ward, obj{"reservationId": r["reservationId"], "userId": "carol"}, 409)
}
func TestConcurrentInvitationReservation(t *testing.T) {
	srv := newTestServer(t)
	const api = "/internal/v1/apps/demo/invitations/"
	code := srv.request("POST", api+"issue", "Bearer "+srv.app.InvitationServiceKey, map[string]any{"inviterId": "alice"}, 200)["code"]
	results := make(chan int, 16)
	for n := range cap(results) {
		go func() {
			r := httptest.NewRequest("POST", api+"reserve", strings.NewReader(fmt.Sprintf(`{"requestId":"request-%d","code":%q}`, n, code)))
			r.Header.Set("Authorization", "Bearer "+srv.app.InvitationKey)
			w := httptest.NewRecorder()
			srv.service.Handler().ServeHTTP(w, r)
			results <- w.Code
		}()
	}
	counts := map[int]int{}
	for range cap(results) {
		counts[<-results]++
	}
	if counts[200] != 1 || counts[409] != 15 {
		t.Fatal(counts)
	}
}
