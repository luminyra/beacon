// Package beacon calls Beacon's public, Ward, conversion and operator HTTP
// APIs. For private registration workflows use the invitations subpackage.
package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/luminyra/beacon/sdk/go/internal/wire"
)

var (
	ErrInvalid           = errors.New("beacon: invalid request")
	ErrMissingCredential = errors.New("beacon: missing credential")
	ErrUnauthorized      = errors.New("beacon: unauthorized")
	ErrForbidden         = errors.New("beacon: forbidden")
	ErrNotFound          = errors.New("beacon: not found")
	ErrConflict          = errors.New("beacon: conflict")
	ErrLimited           = errors.New("beacon: too many requests")
	ErrUnavailable       = errors.New("beacon: unavailable")
	ErrResponse          = errors.New("beacon: invalid response")
)

// HTTPError never includes raw response bodies, request URLs or credentials.
type HTTPError struct {
	StatusCode int
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("%s (HTTP %d)", e.Unwrap(), e.StatusCode)
}

func (e *HTTPError) Unwrap() error {
	switch e.StatusCode {
	case http.StatusBadRequest:
		return ErrInvalid
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusConflict:
		return ErrConflict
	case http.StatusTooManyRequests:
		return ErrLimited
	default:
		return ErrUnavailable
	}
}

// Config scopes a client to one Beacon endpoint and caller. Token is a Ward
// bearer token. ConversionKey is sent exclusively to the private conversion
// endpoint. Neither is needed for anonymous visits and events.
type Config struct {
	BaseURL       string
	App           string
	Env           string
	Token         string
	ConversionKey string
	// OptedOut forwards a visitor's privacy preference as DNT on traffic requests.
	OptedOut   bool
	HTTPClient *http.Client
	Timeout    time.Duration
}

// Client is safe for concurrent use. Requests use the supplied context and
// writes are never retried by the SDK.
type Client struct {
	base, app, env, token, conversionKey string
	optedOut                             bool
	http                                 *http.Client
}

// New accepts an HTTPS base URL or loopback HTTP. A zero Timeout uses the
// supplied client's timeout or five seconds. Redirects are never followed.
func New(cfg Config) (*Client, error) {
	if !wire.ValidBase(cfg.BaseURL) || cfg.App != "" && !wire.ValidID(cfg.App) ||
		strings.ContainsAny(cfg.Token, " \t\r\n") || strings.ContainsAny(cfg.ConversionKey, " \t\r\n") {
		return nil, ErrInvalid
	}
	return &Client{
		base: strings.TrimRight(cfg.BaseURL, "/"), app: cfg.App, env: cfg.Env,
		token: cfg.Token, conversionKey: cfg.ConversionKey, optedOut: cfg.OptedOut,
		http: wire.Client(cfg.HTTPClient, cfg.Timeout),
	}, nil
}

func (c *Client) request(ctx context.Context, method, path, key string, in any) (*http.Response, error) {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, ErrInvalid
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if c.optedOut && (strings.HasPrefix(path, "/r/") || strings.HasPrefix(path, "/beacon/v1/")) {
		req.Header.Set("DNT", "1")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return res, nil
}

func (c *Client) call(ctx context.Context, method, path, key string, in, out any) error {
	if key == "" && path != "/beacon/v1/events" {
		return ErrMissingCredential
	}
	res, err := c.request(ctx, method, path, key, in)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil && res.StatusCode == http.StatusNoContent {
		return nil
	}
	if res.StatusCode != http.StatusOK || out == nil {
		return &HTTPError{StatusCode: res.StatusCode}
	}
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if len(data) > limit || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) || json.Unmarshal(data, out) != nil {
		return ErrResponse
	}
	return nil
}
