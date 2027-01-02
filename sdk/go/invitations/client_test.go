package invitations

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInvitationActions(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := strings.TrimPrefix(r.URL.Path, "/internal/v1/apps/demo/invitations/")
		key := "service"
		if action == "reserve" || action == "confirm" || action == "release" {
			key = "admission"
		}
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+key || r.URL.RawQuery != "" {
			t.Errorf("scope of %s", action)
		}
		switch action {
		case "issue", "check":
			io.WriteString(w, `{"id":"inv","inviterId":"u"}`)
			return
		case "redeemed", "reserve":
			io.WriteString(w, `{"reservationId":"r"}`)
			return
		case "import":
			var v LegacyInvitation
			if json.NewDecoder(r.Body).Decode(&v) != nil || v.ID != "old" || len(v.Redemptions) != 1 || v.Redemptions[0].UserID != "redeemer" {
				t.Error("import body")
			}
		case "list":
			var f ListFilter
			if json.NewDecoder(r.Body).Decode(&f) != nil || f.InviterID != "u" || f.Limit != 2 || f.BatchID != "b" || f.Cursor != "next" {
				t.Error("filter")
			}
			io.WriteString(w, `{"items":[{"id":"inv"}],"nextCursor":"more"}`)
			return
		case "invitees":
			var f ListFilter
			if json.NewDecoder(r.Body).Decode(&f) != nil || f.InviterID != "u" || f.Limit != 2 || f.Cursor != "next" {
				t.Error("invitees body")
			}
			io.WriteString(w, `{"items":[{"inviteId":"inv","userId":"bob","confirmedAt":"2027-01-02T03:04:05Z"}],"nextCursor":"more"}`)
			return
		case "confirm", "release", "revoke", "revokeAll":
		default:
			t.Errorf("unexpected action %q", action)
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	defer ts.Close()
	s, err := New(Config{BaseURL: ts.URL, App: "demo", ServiceKey: "service"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{BaseURL: ts.URL, App: "demo", AdmissionKey: "admission"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := a.Check(ctx, "x"); !errors.Is(err, ErrMissingCredential) {
		t.Fatal(err)
	}
	if _, err := s.Reserve(ctx, "x", "y"); !errors.Is(err, ErrMissingCredential) {
		t.Fatal(err)
	}
	if _, err := s.Issue(ctx, "u", false, 1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Check(ctx, "code"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Redeemed(ctx, "usr"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Reserve(ctx, "code", "request"); err != nil {
		t.Fatal(err)
	}
	if err := a.Confirm(ctx, "r", "usr"); err != nil {
		t.Fatal(err)
	}
	if err := a.Release(ctx, "r", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Revoke(ctx, "inv", "u", false); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeAll(ctx, "u"); err != nil {
		t.Fatal(err)
	}
	if err := s.Import(ctx, LegacyInvitation{ID: "old", Redemptions: []LegacyRedemption{{UserID: "redeemer"}}}); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListWithFilter(ctx, ListFilter{InviterID: "u", BatchID: "b", Limit: 2, Cursor: "next"})
	if err != nil || len(page.Items) != 1 || page.NextCursor != "more" {
		t.Fatalf("list: %+v %v", page, err)
	}
	joined, err := s.Invitees(ctx, "u", 2, "next")
	if err != nil || len(joined.Items) != 1 || joined.Items[0].UserID != "bob" || joined.Items[0].ConfirmedAt.IsZero() || joined.NextCursor != "more" {
		t.Fatalf("invitees: %+v %v", joined, err)
	}
}

func TestInvitationErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"redirect", http.StatusTemporaryRedirect, "", ErrUnavailable},
		{"missing", http.StatusNotFound, `{"error":"unavailable"}`, ErrUnknown},
		{"wrong route", http.StatusNotFound, "", ErrUnavailable},
		{"invalid", http.StatusBadRequest, "", ErrInvalid},
		{"unauthorized", http.StatusUnauthorized, "", ErrUnauthorized},
		{"forbidden", http.StatusForbidden, "", ErrForbidden},
		{"conflict", http.StatusConflict, "", ErrConflict},
		{"null", http.StatusOK, "null", ErrResponse},
		{"oversized", http.StatusOK, "{}" + strings.Repeat(" ", 1<<20), ErrResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/redirect" {
					t.Error("credentials and payload were redirected")
					return
				}
				w.Header().Set("Location", "/redirect")
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer ts.Close()
			h := ts.Client()
			c, err := New(Config{BaseURL: ts.URL, App: "demo", ServiceKey: "secret", HTTPClient: h})
			if err != nil {
				t.Fatal(err)
			}
			if h.CheckRedirect != nil {
				t.Fatal("modified caller's client")
			}
			if _, err := c.Check(t.Context(), "code"); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
