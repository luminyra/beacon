package beacon

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/luminyra/beacon/sdk/go/internal/wire"
)

// Event is an anonymous event from the application's allowlist.
type Event struct {
	Touch    string `json:"touch"`
	Event    string `json:"event"`
	Platform string `json:"platform"`
}

// Conversion is a verified business outcome. Reuse the same ID for retries
// of one fact within the application and event name.
type Conversion struct {
	ID         string    `json:"id"`
	Subject    string    `json:"subject"`
	Event      string    `json:"event"`
	OccurredAt time.Time `json:"occurred_at"`
}

// ShareLink is a personal referral link for the authenticated user.
type ShareLink struct {
	Code string `json:"code"`
	URL  string `json:"url"`
}

// Resolve returns the short link destination without following it or creating
// a touch. Visit performs the GET that records an opted-in visitor instead.
func (c *Client) Resolve(ctx context.Context, code string) (*url.URL, error) {
	return c.redirect(ctx, http.MethodHead, code)
}

// Visit returns the redirect destination. Its bc parameter, when present,
// is the touch for Track and Bind.
func (c *Client) Visit(ctx context.Context, code string) (*url.URL, error) {
	return c.redirect(ctx, http.MethodGet, code)
}

func (c *Client) redirect(ctx context.Context, method, code string) (*url.URL, error) {
	if len(code) != 22 || !wire.ValidID(code) {
		return nil, ErrInvalid
	}
	res, err := c.request(ctx, method, "/r/"+code, "", nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusFound {
		return nil, &HTTPError{StatusCode: res.StatusCode}
	}
	dest, err := url.Parse(res.Header.Get("Location"))
	if err != nil || dest.Scheme != "https" || dest.Hostname() == "" || dest.User != nil {
		return nil, ErrResponse
	}
	return dest, nil
}

func (c *Client) Track(ctx context.Context, event Event) error {
	return c.call(ctx, http.MethodPost, "/beacon/v1/events", "", event, nil)
}

func (c *Client) Share(ctx context.Context, code string) (ShareLink, error) {
	var out ShareLink
	err := c.call(ctx, http.MethodPost, "/beacon/v1/share", c.token, map[string]string{"code": code}, &out)
	return out, err
}

func (c *Client) Bind(ctx context.Context, touch string) error {
	return c.call(ctx, http.MethodPost, "/beacon/v1/bind", c.token, map[string]string{"touch": touch}, nil)
}

// Forget deletes this user's Beacon touches, pending deliveries and personal
// links. It leaves the user's invitations alone, and does not erase previously
// delivered Mast history.
func (c *Client) Forget(ctx context.Context) error {
	return c.call(ctx, http.MethodPost, "/beacon/v1/forget", c.token, nil, nil)
}

// Convert submits a trusted server fact. Success does not imply attribution.
func (c *Client) Convert(ctx context.Context, fact Conversion) error {
	if c.app == "" {
		return ErrInvalid
	}
	return c.call(ctx, http.MethodPost, "/internal/v1/apps/"+c.app+"/conversions", c.conversionKey, fact, nil)
}
