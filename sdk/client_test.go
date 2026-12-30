package beacon

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminPages(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("app_id") != "demo" || q.Get("env") != "prod" || r.Header.Get("Authorization") != "Bearer operator" {
			t.Error("wrong scope or credential")
		}
		if r.Method == "GET" && (q.Get("limit") != "2" || q.Get("cursor") != "a+b&c") {
			t.Error("pagination")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/admin/invitations":
			var in IssueInvitationsRequest
			if json.NewDecoder(r.Body).Decode(&in) != nil || in.Count != 1 || in.TTLSeconds != 60 {
				t.Error("issue payload")
			}
			io.WriteString(w, `{"batchId":"b","items":[{"id":"inv","code":"once"}]}`)
		case "GET /v1/admin/invitations":
			if q.Get("batchId") != "b" {
				t.Error("batch filter")
			}
			io.WriteString(w, `{"items":[{"id":"inv","codeHint":"ce"}],"nextCursor":"next"}`)
		case "GET /v1/admin/invitations/inv/redemptions":
			io.WriteString(w, `{"items":[{"userId":"usr","status":"confirmed"}]}`)
		case "POST /v1/admin/invitations/inv/revoke":
			io.WriteString(w, `{"ok":true}`)
		case "GET /v1/admin/catalog":
			if q.Get("kind") != "links" || q.Get("q") != "a & b" || q.Get("active") != "true" {
				t.Error("catalog filter")
			}
			io.WriteString(w, `{"items":[{"id":"link"}],"active_count":1,"next_cursor":"next","related":{"campaigns":[{"id":"campaign"}]}}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer ts.Close()
	c, err := New(Config{BaseURL: ts.URL, Token: "operator", App: "demo", Env: "prod", ConversionKey: "conversion"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	issued, err := c.IssueInvitations(ctx, IssueInvitationsRequest{Count: 1, TTLSeconds: 60})
	if err != nil || len(issued.Items) != 1 || issued.Items[0].Code != "once" {
		t.Fatalf("issue: %+v %v", issued, err)
	}
	f := InvitationFilter{BatchID: issued.BatchID, Limit: 2, Cursor: "a+b&c"}
	list, err := c.Invitations(ctx, f)
	if err != nil || list.NextCursor != "next" || len(list.Items) != 1 || list.Items[0].CodeHint != "ce" {
		t.Fatalf("list: %+v %v", list, err)
	}
	uses, err := c.Redemptions(ctx, "inv", f)
	if err != nil || len(uses.Items) != 1 || uses.Items[0].UserID != "usr" {
		t.Fatalf("redemptions: %+v %v", uses, err)
	}
	if err := c.RevokeInvitation(ctx, "inv"); err != nil {
		t.Fatal(err)
	}
	page, err := c.Links(ctx, CatalogFilter{Query: "a & b", Active: true, Limit: 2, Cursor: f.Cursor})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "link" || page.ActiveCount == nil || *page.ActiveCount != 1 || page.NextCursor != "next" || len(page.Related.Campaigns) != 1 {
		t.Fatalf("links: %+v %v", page, err)
	}
}

func TestCredentialIsolationAndErrors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/beacon/v1/events":
			if auth != "" || r.Header.Get("DNT") != "1" {
				t.Error("expected anonymous DNT")
			}
			w.WriteHeader(204)
		case "/internal/v1/apps/demo/conversions":
			if auth != "Bearer private" {
				t.Error("conversion credential")
			}
			w.Header().Set("Location", "/forbidden")
			w.WriteHeader(307)
		case "/beacon/v1/share":
			io.WriteString(w, "null")
		case "/v1/admin/operator":
			http.Error(w, "sensitive body", 403)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer ts.Close()
	client := ts.Client()
	c, err := New(Config{BaseURL: ts.URL, App: "demo", Token: "op", ConversionKey: "private", HTTPClient: client, OptedOut: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := c.Track(ctx, Event{}); err != nil {
		t.Fatal(err)
	}
	var status *HTTPError
	if err := c.Convert(ctx, Conversion{}); !errors.As(err, &status) || status.StatusCode != 307 || client.CheckRedirect != nil {
		t.Fatalf("redirect: %v", err)
	}
	if _, err := c.Share(ctx, ""); !errors.Is(err, ErrResponse) {
		t.Fatalf("malformed response: %v", err)
	}
	if _, err := c.Operator(ctx); !errors.Is(err, ErrForbidden) || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("forbidden: %v", err)
	}
	if err := c.RevokeInvitation(ctx, "../escape"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid path: %v", err)
	}
	anonymous, err := New(Config{BaseURL: ts.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := anonymous.Forget(ctx); !errors.Is(err, ErrMissingCredential) {
		t.Fatalf("missing token: %v", err)
	}
	for _, base := range []string{"http://remote.test", "https://name@host.test", "https://host.test?token=value", "https://host.test#fragment"} {
		if _, err := New(Config{BaseURL: base}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("base: %v", err)
		}
	}
	for code, want := range map[int]error{400: ErrInvalid, 401: ErrUnauthorized, 404: ErrNotFound, 409: ErrConflict, 429: ErrLimited, 502: ErrUnavailable} {
		if !errors.Is(&HTTPError{StatusCode: code}, want) {
			t.Errorf("unexpected mapping %d", code)
		}
	}
}
