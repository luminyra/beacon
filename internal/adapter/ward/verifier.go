// Package ward adapts Ward SDK JWT verification and deletion webhooks to
// Beacon's domain identity and application callbacks.
package ward

import (
	"net/http"

	"github.com/luminyra/beacon/internal/domain/campaign"
	wardsdk "github.com/luminyra/ward/sdk"
)

// Verifier authenticates HTTP requests using Ward access tokens and maps them
// to domain identities.
type Verifier struct {
	verifier *wardsdk.Verifier
}

// NewVerifier constructs a Ward JWT verifier for the configured issuer, JWKS
// endpoint and accepted audiences.
func NewVerifier(issuer, jwksURL string, audiences []string) (*Verifier, error) {
	v, err := wardsdk.NewVerifier(wardsdk.VerifierConfig{
		Issuer:  issuer,
		JWKSURL: jwksURL,
		Apps:    audiences,
	})
	if err != nil {
		return nil, err
	}
	return &Verifier{verifier: v}, nil
}

// Authenticate verifies the bearer JWT on r and returns a human domain identity.
func (v *Verifier) Authenticate(r *http.Request) (campaign.Identity, error) {
	ctx, err := v.verifier.AuthenticateRequest(r)
	if err != nil {
		return campaign.Identity{}, campaign.ErrUnauthorized
	}
	id, ok := wardsdk.FromContext(ctx)
	if !ok || id.IsMachine() || id.UserID == "" {
		return campaign.Identity{}, campaign.ErrForbidden
	}
	return campaign.Identity{
		AppID:   id.AppID,
		UserID:  id.UserID,
		Roles:   id.Roles,
		Machine: id.IsMachine(),
	}, nil
}
