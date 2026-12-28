package mast

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

func TestClientFunnelAndDeliver(t *testing.T) {
	var seen []string
	var lastIngest map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mk_test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		seen = append(seen, r.URL.Path)
		switch r.URL.Path {
		case "/v1/apps/demo/metrics:funnel":
			var q campaign.FunnelQuery
			_ = json.NewDecoder(r.Body).Decode(&q)
			if len(q.Steps) == 0 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(campaign.FunnelResult{
				Steps: []campaign.FunnelStep{{Name: q.Steps[0], Count: 3, Unique: 2, Reached: 2}},
			})
		case "/v1/apps/demo/identities:alias":
			_ = json.NewEncoder(w).Encode(map[string]bool{"linked": true})
		case "/v1/apps/demo/events:ingest":
			var body struct {
				Events []map[string]any `json:"events"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body.Events) == 1 {
				lastIngest = body.Events[0]
			}
			_ = json.NewEncoder(w).Encode(map[string]int{"accepted": 1})
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, srv.Client())
	app := campaign.App{ID: "demo", MastKey: "mk_test"}

	res, err := client.Funnel(t.Context(), app, campaign.FunnelQuery{Steps: []string{"redirect"}})
	if err != nil || len(res.Steps) != 1 || res.Steps[0].Count != 3 {
		t.Fatalf("Funnel = %+v %v", res, err)
	}
	if _, err := client.Funnel(t.Context(), app, campaign.FunnelQuery{}); !errors.Is(err, campaign.ErrInvalid) {
		t.Fatalf("400 funnel = %v, want ErrInvalid", err)
	}

	origDims := map[string]string{"campaign": "c1"}
	err = client.Deliver(t.Context(), app, "prod", campaign.Delivery{
		ID:       "anon:login",
		Name:     "login",
		Platform: "web",
		Anon:     "beacon_1",
		Subject:  "user_1",
		Occurred: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
		Dims:     origDims,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, mutated := origDims["platform"]; mutated {
		t.Fatal("Deliver mutated caller's Dims map")
	}
	if lastIngest["eventId"] != "beacon:prod:anon:login" || lastIngest["subjectId"] != "user_1" {
		t.Fatalf("unexpected ingest payload: %v", lastIngest)
	}
	if len(seen) < 4 || seen[len(seen)-2] != "/v1/apps/demo/identities:alias" || seen[len(seen)-1] != "/v1/apps/demo/events:ingest" {
		t.Fatalf("expected alias before ingest, got %v", seen)
	}

	// Wrong key yields ErrDownstream (502).
	badApp := campaign.App{ID: "demo", MastKey: "mk_wrong"}
	if _, err := client.Funnel(t.Context(), badApp, campaign.FunnelQuery{Steps: []string{"redirect"}}); !errors.Is(err, campaign.ErrDownstream) {
		t.Fatalf("downstream error = %v, want ErrDownstream", err)
	}
}
