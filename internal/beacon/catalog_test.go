package beacon

import (
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

func parseCatalogValues(q url.Values, app, env string) (campaign.CatalogFilter, int, campaign.CatalogCursor, error) {
	return campaign.ParseCatalogQuery(campaign.CatalogQueryParams{
		Kind:      q.Get("kind"),
		Query:     q.Get("q"),
		ID:        q.Get("id"),
		Campaign:  q.Get("campaign"),
		Channel:   q.Get("channel"),
		Placement: q.Get("placement"),
		Active:    q.Get("active"),
		Eligible:  q.Get("eligible"),
		Limit:     q.Get("limit"),
		Cursor:    q.Get("cursor"),
	}, app, env)
}

func TestCatalogQuery(t *testing.T) {
	for _, query := range []string{"kind=bogus", "kind=channels&limit=-1", "kind=channels&limit=101", "kind=links&cursor=broken", "kind=placements&eligible=true", "kind=links&active=maybe", "kind=channels&q=%00"} {
		q, _ := url.ParseQuery(query)
		if _, _, _, err := parseCatalogValues(q, "app", "prod"); err != campaign.ErrInvalid {
			t.Errorf("accepted %q", query)
		}
	}
}

func TestCatalog(t *testing.T) {
	srv := newTestServer(t)
	db, request := srv.service.db, srv.request
	type obj = map[string]any
	const scope = "?app_id=demo&env=prod"
	get := func(path string) obj { t.Helper(); return request("GET", "/v1/admin/"+path, "operator", nil, 200) }
	save := func(kind string, body obj) string {
		t.Helper()
		return request("POST", "/v1/admin/"+kind+scope, "operator", body, 200)["id"].(string)
	}
	items := func(page obj) []any { return page["items"].([]any) }
	page := func(kind, query string) obj { t.Helper(); return get("catalog" + scope + "&kind=" + kind + query) }
	firstID := func(items []any) string {
		t.Helper()
		if len(items) == 0 {
			t.Fatal("missing item")
		}
		return items[0].(obj)["id"].(string)
	}
	otherChannel := save("channels", obj{"name": "Store"})
	otherPlacement := save("placements", obj{"name": "Lobby", "channel": otherChannel})
	revoked := save("campaigns", obj{"name": "Over", "destination": "https://app.example", "status": "revoked"})
	save("links", obj{"name": "Old", "campaign": revoked, "placement": otherPlacement, "status": "active"})
	ch := save("channels", obj{"name": "Catalog_ch%"})
	p := save("placements", obj{"name": "Catalog_p%", "channel": ch})
	c := save("campaigns", obj{"name": "Catalog_c%", "destination": "https://app.example", "status": "active"})
	future := save("campaigns", obj{"name": "Scheduled", "destination": "https://app.example", "status": "active", "starts_at": "2100-01-01T00:00:00Z"})
	mkLink := func(name, campaign, status, expires string) string {
		return save("links", obj{"name": name, "placement": p, "campaign": campaign, "status": status, "expires_at": expires})
	}
	live := mkLink("Catalog_l%", c, "active", "")
	live2 := mkLink("Live", c, "active", "")
	mkLink("Paused", c, "paused", "")
	mkLink("Expired", c, "active", "2000-01-01T00:00:00Z")
	mkLink("Scheduled", future, "active", "")
	// Equal timestamps force every boundary to also use the row ID. Seed inaccessible rows to test scope predicates.
	if _, err := db.Exec(t.Context(), "UPDATE beacon_resources SET created_at='2026-01-01'"); err != nil {
		t.Fatal(err)
	}
	for _, other := range [][2]string{{"other", "prod"}, {"demo", "dev"}} {
		id := campaign.NewCode()
		_, err := db.Exec(t.Context(), "INSERT INTO beacon_resources(app,env,kind,id,body,creator,editor) VALUES ($1,$2,'channels',$3,jsonb_build_object('id',$3::text,'name','hidden'),'test','test')", other[0], other[1], id)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"summary", "catalog"} {
		for _, scope := range []string{"?app_id=other&env=prod", "?app_id=demo&env=dev"} {
			request("GET", "/v1/admin/"+path+scope, "operator", nil, 403)
		}
		request("GET", "/v1/admin/"+path+scope, "ordinary", nil, 403)
	}
	counts := get("summary" + scope)
	want := obj{"channels": float64(2), "placements": float64(2), "campaigns": float64(3), "links": float64(6), "eligible_campaigns": float64(2)}
	if !reflect.DeepEqual(counts, want) {
		t.Fatalf("summary = %v, want %v", counts, want)
	}
	state := get("state" + scope)
	for kind, target := range map[string]string{"channels": ch, "placements": p, "campaigns": c, "links": live} {
		// The legacy catalog order is the reference for a full traversal.
		var ids, expected []string
		var next string
		for _, raw := range state[kind].([]any) {
			expected = append(expected, raw.(obj)["id"].(string))
		}
		for {
			data := page(kind, "&limit=1&cursor="+url.QueryEscape(next))
			ids = append(ids, firstID(items(data)))
			if len(ids) > len(expected) {
				t.Fatal("repeated cursor", kind)
			}
			next, _ = data["next_cursor"].(string)
			if next == "" {
				break
			}
		}
		if !slices.Equal(ids, expected) {
			t.Fatalf("%s ids %v, want %v", kind, ids, expected)
		}
		for _, query := range []string{"&q=cAtAlOg%5F", "&q=%25", "&id=" + target} {
			data := page(kind, query)
			if len(items(data)) != 1 || firstID(items(data)) != target {
				t.Fatal(kind, query, data)
			}
		}
		// Search for a record beyond the first page by a differently cased ID.
		last := ids[len(ids)-1]
		if got := firstID(items(page(kind, "&limit=1&q="+strings.ToUpper(last)))); got != last {
			t.Fatal(kind, last, got)
		}
	}
	first := page("links", "&limit=1")
	cursor := first["next_cursor"].(string)
	// Even an operator authorized for both apps must start a fresh traversal after switching scope.
	q := url.Values{"kind": {"links"}, "cursor": {cursor}}
	for _, other := range [][2]string{{"other", "prod"}, {"demo", "dev"}} {
		if _, _, _, err := parseCatalogValues(q, other[0], other[1]); err != campaign.ErrInvalid {
			t.Fatalf("accepted cursor in %v", other)
		}
	}
	request("GET", "/v1/admin/catalog"+scope+"&kind=links&q=other&cursor="+cursor, "operator", nil, 400)
	request("GET", "/v1/admin/catalog"+scope+"&kind=campaigns&cursor="+cursor, "operator", nil, 400)
	scoped := "&campaign=" + c + "&placement=" + p + "&channel=" + ch
	all := page("links", scoped)
	if len(items(all)) != 4 || all["active_count"] != float64(2) {
		t.Fatal(all)
	}
	for related, expected := range map[string]string{"campaigns": c, "placements": p, "channels": ch} {
		list := all["related"].(obj)[related].([]any)
		if len(list) != 1 || firstID(list) != expected {
			t.Fatal(all["related"])
		}
	}
	first = page("links", scoped+"&active=true&limit=1")
	second := page("links", scoped+"&active=true&limit=1&cursor="+first["next_cursor"].(string))
	ids := []string{firstID(items(first)), firstID(items(second))}
	if !slices.Contains(ids, live) || !slices.Contains(ids, live2) || second["next_cursor"] != nil || second["active_count"] != float64(2) {
		t.Fatal(first, second)
	}
	if got := page("links", scoped+"&q=Catalog_l"); got["active_count"] != float64(1) || items(got)[0].(obj)["url"] != "https://go.example/r/"+live {
		t.Fatal(got)
	}
	if got := page("placements", "&channel="+ch); len(items(got)) != 1 || firstID(items(got)) != p || firstID(got["related"].(obj)["channels"].([]any)) != ch {
		t.Fatal(got)
	}
	if got := page("campaigns", "&eligible=true"); len(items(got)) != 2 {
		t.Fatal(got)
	}
	if got := page("links", "&active=true"); len(items(got)) != 2 {
		t.Fatal(got)
	}
	if got := page("links", "&channel=missing"); len(items(got)) != 0 || got["active_count"] != float64(0) {
		t.Fatal(got)
	}
}
