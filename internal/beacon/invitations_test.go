package beacon

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/beacon/internal/application/campaigns"
	"github.com/luminyra/hail"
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
	input["requestId"] = "r4"
	current := request("POST", api+"reserve", ward, input, 200)
	request("POST", api+"confirm", ward, obj{"reservationId": expired["reservationId"], "userId": "bob"}, 409)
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
	// Revoking admits no one new, and keeps the promise already made.
	request("POST", api+"reserve", ward, obj{"requestId": "r6", "code": code}, 409)
	request("POST", api+"confirm", ward, obj{"reservationId": current["reservationId"], "userId": "bob"}, 200)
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
	request("POST", api+"confirm", ward, obj{"reservationId": r["reservationId"], "userId": "carol"}, 200)
}

func TestInviteesOfAnInviter(t *testing.T) {
	srv := newTestServer(t)
	type obj = map[string]any
	const api = "/internal/v1/apps/demo/invitations/"
	ward, service := "Bearer "+srv.app.InvitationKey, "Bearer "+srv.app.InvitationServiceKey
	invitees := func(inviter, cursor string, limit int) (users []string, next string) {
		t.Helper()
		page := srv.request("POST", api+"invitees", service, obj{"inviterId": inviter, "limit": limit, "cursor": cursor}, 200)
		for _, v := range page["items"].([]any) {
			item := v.(obj)
			if item["inviteId"] == "" || item["confirmedAt"] == nil {
				t.Fatalf("incomplete: %v", item)
			}
			users = append(users, item["userId"].(string))
		}
		return users, page["nextCursor"].(string)
	}
	hold := func(code, user string) any {
		t.Helper()
		return srv.request("POST", api+"reserve", ward, obj{"code": code, "requestId": user}, 200)["reservationId"]
	}
	issue := func(inviter string) string {
		t.Helper()
		return srv.request("POST", api+"issue", service, obj{"inviterId": inviter, "maxUses": 5}, 200)["code"].(string)
	}
	first, second, other := issue("alice"), issue("alice"), issue("eve")
	for _, v := range [][2]string{{first, "bob"}, {second, "carol"}, {first, "dan"}, {other, "mallory"}} {
		srv.request("POST", api+"confirm", ward, obj{"reservationId": hold(v[0], v[1]), "userId": v[1]}, 200)
	}
	hold(first, "undecided")
	// The same moment twice: pages must not lose or repeat anybody.
	if _, err := srv.service.db.Exec(t.Context(), "UPDATE beacon_reservations SET confirmed_at='2027-01-02T03:04:05Z' WHERE subject IN ('bob','carol')"); err != nil {
		t.Fatal(err)
	}
	var all []string
	for cursor := ""; ; {
		users, next := invitees("alice", cursor, 1)
		all = append(all, users...)
		if cursor = next; next == "" {
			break
		}
	}
	if len(all) != 3 || !slices.Contains(all, "bob") || !slices.Contains(all, "carol") || !slices.Contains(all, "dan") {
		t.Fatalf("got %v", all)
	}
	if _, err := srv.service.db.Exec(t.Context(), "UPDATE beacon_reservations SET subject=NULL WHERE subject='dan'"); err != nil {
		t.Fatal(err)
	}
	if users, _ := invitees("alice", "", 50); len(users) != 2 || slices.Contains(users, "dan") {
		t.Fatalf("deleted account: %v", users)
	}
	srv.request("POST", api+"invitees", ward, obj{"inviterId": "alice"}, 401)
	srv.request("POST", api+"invitees", service, obj{}, 400)
	srv.request("POST", api+"invitees", service, obj{"inviterId": "alice", "cursor": "x"}, 400)
}

// invitee drives one single-use code as Ward does.
type invitee struct {
	testServer
	t    *testing.T
	id   string
	code any
}

func newInvitee(t *testing.T) invitee {
	srv := newTestServer(t)
	batch := srv.request("POST", "/v1/admin/invitations?app_id=demo&env=prod", "operator", map[string]any{"count": 1, "maxUses": 1}, 200)
	item := batch["items"].([]any)[0].(map[string]any)
	return invitee{testServer: srv, t: t, id: item["id"].(string), code: item["code"]}
}

func (s invitee) call(action, key string, in map[string]any, status int) map[string]any {
	s.t.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		s.t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/internal/v1/apps/demo/invitations/"+action, bytes.NewReader(body))
	auth := s.app.InvitationKey
	if action == "redeemed" {
		auth = s.app.InvitationServiceKey
	}
	r.Header.Set("Authorization", "Bearer "+auth)
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	s.service.Handler().ServeHTTP(w, r)
	if w.Code != status {
		s.t.Fatalf("%s %v: %d %s, want %d", action, in, w.Code, w.Body, status)
	}
	out := map[string]any{}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s invitee) reserve(key, user string, status int) any {
	s.t.Helper()
	return s.call("reserve", key, map[string]any{"code": s.code, "requestId": user}, status)["reservationId"]
}

func (s invitee) finish(action string, reservation any, user string, status int) {
	s.t.Helper()
	s.call(action, "", map[string]any{"reservationId": reservation, "userId": user}, status)
}

func (s invitee) exec(sql string) {
	s.t.Helper()
	if _, err := s.service.db.Exec(s.t.Context(), sql); err != nil {
		s.t.Fatal(err)
	}
}

func TestLostReserveReplyFindsItsHold(t *testing.T) {
	s := newInvitee(t)
	first := s.reserve("ada", "u1", 200) // the reply is lost
	s.reserve("eve", "u2", 409)          // nobody else takes the hold over
	s.reserve("", "u2", 409)
	if again := s.reserve("ada", "u3", 200); again != first {
		t.Fatalf("retry got %v, want %v", again, first)
	}
	// The hold outlives the attempt that gives up, until the last one does.
	s.finish("release", first, "u1", 200)
	s.finish("release", first, "u1", 200)
	s.reserve("eve", "u2", 409)
	s.finish("confirm", first, "u3", 200)
	s.finish("confirm", first, "u3", 200)
	s.finish("confirm", first, "u1", 409)
	s.reserve("ada", "u4", 409) // a used hold is not shared again
	s.finish("release", first, "u1", 409)
}

func TestReleaseWithoutTheReservation(t *testing.T) {
	s := newInvitee(t)
	lost := s.reserve("ada", "u1", 200)
	s.finish("release", "", "u2", 404)
	s.finish("release", "", "", 400)
	s.finish("release", "", "u1", 200)
	// A confirmation that arrives late spends nothing.
	s.finish("confirm", lost, "u1", 409)
	s.reserve("eve", "u2", 200)
}

func TestConfirmOutlivesTheInvitation(t *testing.T) {
	for name, end := range map[string]string{
		"expired": "UPDATE beacon_invitations SET created_at=now()-interval '2 days',expires_at=now()-interval '1 day'",
		"revoked": "UPDATE beacon_invitations SET revoked_at=now()",
	} {
		t.Run(name, func(t *testing.T) {
			s := newInvitee(t)
			r := s.reserve("ada", "u1", 200)
			s.exec(end)
			s.reserve("eve", "u2", 409)
			s.finish("confirm", r, "u1", 200)
		})
	}
	s := newInvitee(t)
	s.reserve("ada", "u1", 200)
	var hours float64
	if err := s.service.db.QueryRow(t.Context(), "SELECT extract(epoch FROM expires_at-created_at)/3600 FROM beacon_reservations").Scan(&hours); err != nil || hours != 24 {
		t.Fatalf("hold of %v hours, %v", hours, err)
	}
}

func TestLapsedHoldNeverExceedsMaxUses(t *testing.T) {
	const lapse = "UPDATE beacon_reservations SET expires_at=now() WHERE confirmed_at IS NULL"
	s := newInvitee(t)
	late := s.reserve("ada", "u1", 200)
	s.exec(lapse)
	next := s.reserve("bob", "u2", 200)
	s.finish("confirm", late, "u1", 409) // the use is held
	s.finish("confirm", next, "u2", 200)
	s.finish("confirm", late, "u1", 409) // the use is spent
	s.finish("release", next, "u2", 200)
	s.finish("confirm", late, "u1", 200) // the use is free

	// However the late confirmation and a new sign-up race, one gets it.
	for range 10 {
		s := newInvitee(t)
		late := s.reserve("ada", "u1", 200)
		s.exec(lapse)
		codes := make(chan int, 2)
		send := func(action, body string) {
			r := httptest.NewRequest("POST", "/internal/v1/apps/demo/invitations/"+action, strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+s.app.InvitationKey)
			w := httptest.NewRecorder()
			s.service.Handler().ServeHTTP(w, r)
			codes <- w.Code
		}
		go send("confirm", fmt.Sprintf(`{"reservationId":%q,"userId":"u1"}`, late))
		go send("reserve", fmt.Sprintf(`{"code":%q,"requestId":"u2"}`, s.code))
		if a, b := <-codes, <-codes; a+b != 200+409 {
			t.Fatalf("got %d and %d", a, b)
		}
	}
}

// Ward tells the app of an account before it confirms: the app must not take
// the account for one without an invitation.
func TestRedeemedBeforeTheConfirmation(t *testing.T) {
	s := newInvitee(t)
	r := s.reserve("ada", "u1", 200)
	if got := s.call("redeemed", "", map[string]any{"userId": "u1"}, 200); got["reservationId"] != r || got["inviteId"] != s.id {
		t.Fatal(got)
	}
	s.call("redeemed", "", map[string]any{"userId": "u2"}, 404)
	s.finish("release", r, "u1", 200)
	s.call("redeemed", "", map[string]any{"userId": "u1"}, 404)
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

func TestDeletingAUserBeforeTheConfirmation(t *testing.T) {
	s := newInvitee(t)
	r := s.reserve("ada", "u1", 200)
	if _, err := s.service.commands.ForgetUser.Handle(t.Context(), campaigns.ForgetUserCmd{AppID: "demo", Subject: "u1", Deleted: true}); err != nil {
		t.Fatal(err)
	}
	s.call("redeemed", "", map[string]any{"userId": "u1"}, 404)
	s.reserve("eve", "u2", 409)
	s.finish("confirm", r, "u1", 200) // the use was spent all the same
}

// Clearing attribution data is no reason to lose invitations; deleting the
// account is.
func TestForgetKeepsInvitationsAndDeletionErasesThem(t *testing.T) {
	srv := newTestServer(t)
	type obj = map[string]any
	const api = "/internal/v1/apps/demo/invitations/"
	ward, service := "Bearer "+srv.app.InvitationKey, "Bearer "+srv.app.InvitationServiceKey
	issue := func(inviter string) obj {
		return srv.request("POST", api+"issue", service, obj{"inviterId": inviter}, 200)
	}
	// alice redeemed bob's invitation, and issued one that is still open.
	from := issue("bob")
	r := srv.request("POST", api+"reserve", ward, obj{"code": from["code"], "requestId": "alice"}, 200)
	srv.request("POST", api+"confirm", ward, obj{"reservationId": r["reservationId"], "userId": "alice"}, 200)
	open := issue("alice")
	touches := func() (n int) {
		t.Helper()
		if err := srv.service.db.QueryRow(t.Context(), "SELECT count(*) FROM beacon_touches WHERE subject='alice' OR inviter='alice'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	touch := func() {
		t.Helper()
		if _, err := srv.service.db.Exec(t.Context(), `INSERT INTO beacon_touches(token,anon,app,env,dims,inviter,subject)
 VALUES(gen_random_uuid(),gen_random_uuid(),'demo','prod','{}','','alice'),(gen_random_uuid(),gen_random_uuid(),'demo','prod','{}','alice','carol')`); err != nil {
			t.Fatal(err)
		}
	}
	check := func(invite obj) obj {
		t.Helper()
		return srv.request("POST", api+"check", service, obj{"code": invite["code"]}, 200)
	}

	touch()
	srv.request("POST", "/beacon/v1/forget", "alice", obj{}, 204)
	if n := touches(); n != 0 {
		t.Fatalf("forget left %d touches", n)
	}
	if got := check(open); got["status"] != "active" || got["inviterId"] != "alice" {
		t.Fatalf("forget changed the invitation: %v", got)
	}
	srv.request("POST", api+"redeemed", service, obj{"userId": "alice"}, 200)

	touch()
	body := []byte(`{"type":"user.deleted","data":{"appId":"demo","user":{"userId":"alice"}}}`)
	now := time.Now()
	hook := httptest.NewRequest("POST", "/internal/v1/ward", bytes.NewReader(body))
	hook.Header.Set("Webhook-Id", "msg_1")
	hook.Header.Set("Webhook-Timestamp", strconv.FormatInt(now.Unix(), 10))
	hook.Header.Set("Webhook-Signature", hail.Sign("msg_1", now, body, srv.hookSecret))
	w := httptest.NewRecorder()
	srv.service.Handler().ServeHTTP(w, hook)
	if w.Code != 204 {
		t.Fatalf("deletion: %d", w.Code)
	}
	if n := touches(); n != 0 {
		t.Fatalf("deletion left %d touches", n)
	}
	if got := check(open); got["status"] != "revoked" || got["inviterId"] != "" {
		t.Fatalf("deletion left the invitation: %v", got)
	}
	srv.request("POST", api+"redeemed", service, obj{"userId": "alice"}, 404)
	if got := check(from); got["usedCount"] != float64(1) || got["inviterId"] != "bob" {
		t.Fatalf("deletion gave the use back: %v", got)
	}
}
