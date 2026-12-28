package ward

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/hail"
	"github.com/luminyra/seal"
)

func TestVerifierAuthenticate(t *testing.T) {
	ctx := t.Context()
	kp, err := seal.GenerateKey("ES256")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(kp)
	if err != nil {
		t.Fatal(err)
	}
	jwks := httptest.NewServer(ring.Handler(time.Minute))
	defer jwks.Close()
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: jwks.URL, Keys: ring, Type: seal.AccessTokenType})
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewVerifier(jwks.URL, "", []string{"demo"})
	if err != nil {
		t.Fatal(err)
	}

	// Missing token -> ErrUnauthorized.
	if _, err := v.Authenticate(httptest.NewRequest(http.MethodGet, "/", nil)); !errors.Is(err, campaign.ErrUnauthorized) {
		t.Fatalf("missing token: got %v, want ErrUnauthorized", err)
	}

	// Human token -> campaign.Identity.
	tok, err := signer.Sign(ctx, seal.Token{Subject: "alice", Audience: []string{"demo"}, Extra: map[string]any{"roles": []string{"beacon_admin"}}})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	id, err := v.Authenticate(req)
	if err != nil || id.AppID != "demo" || id.UserID != "alice" || !id.HasRole("beacon_admin") || !id.IsHuman() {
		t.Fatalf("Authenticate = %+v %v", id, err)
	}

	// Machine token -> ErrForbidden.
	mtok, err := signer.Sign(ctx, seal.Token{Subject: "machine_svc", Audience: []string{"demo"}})
	if err != nil {
		t.Fatal(err)
	}
	mreq := httptest.NewRequest(http.MethodGet, "/", nil)
	mreq.Header.Set("Authorization", "Bearer "+mtok)
	if _, err := v.Authenticate(mreq); !errors.Is(err, campaign.ErrForbidden) {
		t.Fatalf("machine token: got %v, want ErrForbidden", err)
	}
}

func TestDeletionWebhook(t *testing.T) {
	// No secrets -> nil handler.
	h, err := NewDeletionWebhook([]campaign.App{{ID: "demo"}}, nil)
	if err != nil || h != nil {
		t.Fatalf("expected nil webhook when no secrets configured: %v %v", h, err)
	}

	secret := hail.NewSecret()
	var deleted []string
	h, err = NewDeletionWebhook([]campaign.App{{ID: "demo", WardWebhookSecrets: []string{secret.Encode()}}}, func(_ context.Context, appID, userID string) error {
		deleted = append(deleted, appID+":"+userID)
		return nil
	})
	if err != nil || h == nil {
		t.Fatalf("NewDeletionWebhook: %v %v", h, err)
	}

	send := func(sigSecret hail.Secret, body string) int {
		raw := []byte(body)
		r := httptest.NewRequest(http.MethodPost, "/internal/v1/ward", bytes.NewReader(raw))
		now := time.Now()
		r.Header.Set("Webhook-Id", "msg_1")
		r.Header.Set("Webhook-Timestamp", strconv.FormatInt(now.Unix(), 10))
		r.Header.Set("Webhook-Signature", hail.Sign("msg_1", now, raw, sigSecret))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}

	if code := send(hail.NewSecret(), `{"type":"user.deleted","data":{"appId":"demo","user":{"userId":"u1"}}}`); code != http.StatusUnauthorized {
		t.Fatalf("invalid signature = %d, want 401", code)
	}
	if code := send(secret, `{"type":"user.deleted","data":{"appId":"demo","user":{"userId":"u1"}}}`); code != http.StatusNoContent {
		t.Fatalf("valid deletion = %d, want 204", code)
	}
	if len(deleted) != 1 || deleted[0] != "demo:u1" {
		t.Fatalf("deleted = %v", deleted)
	}
}
