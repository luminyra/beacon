package invitations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	ErrUnauthorized      = errors.New("beacon invitations: unauthorized")
	ErrForbidden         = errors.New("beacon invitations: forbidden")
	ErrInvalid           = errors.New("beacon invitations: invalid request")
	ErrUnavailable       = errors.New("beacon invitations: unavailable")
	ErrConflict          = errors.New("beacon invitations: conflict")
	ErrUnknown           = errors.New("beacon invitations: invitation unavailable")
	ErrMissingCredential = errors.New("beacon invitations: missing credential")
)

type HTTPDoer interface {
	Do(*http.Request) (*http.Response, error)
}

// Config configures a trusted Beacon invitation client. AdmissionKey is used
// only for reserve, confirm and release. ServiceKey is used for the remaining
// application-backend operations.
type Config struct {
	BaseURL      string
	App          string
	ServiceKey   string
	AdmissionKey string
	HTTPClient   HTTPDoer
	Timeout      time.Duration
}

// Client calls Beacon's app-scoped internal invitation endpoints.
type Client struct {
	baseURL, serviceKey, admissionKey string
	http                              HTTPDoer
}

// New validates the endpoint scope and returns a client. Keys are never put in
// URLs or errors.
func New(c Config) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(c.BaseURL, "/"))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("beacon invitations: invalid base URL")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
		return nil, fmt.Errorf("beacon invitations: base URL must use HTTPS or loopback HTTP")
	}
	if c.App == "" || c.App == "." || c.App == ".." || strings.Contains(c.App, "/") {
		return nil, fmt.Errorf("beacon invitations: invalid app")
	}
	if c.ServiceKey == "" {
		return nil, ErrMissingCredential
	}
	h := c.HTTPClient
	if h == nil {
		t := c.Timeout
		if t <= 0 {
			t = 5 * time.Second
		}
		h = &http.Client{Timeout: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return &Client{baseURL: strings.TrimRight(c.BaseURL, "/") + "/internal/v1/apps/" + url.PathEscape(c.App) + "/invitations/", serviceKey: c.ServiceKey, admissionKey: c.AdmissionKey, http: h}, nil
}

func isLoopback(host string) bool { return host == "localhost" || host == "127.0.0.1" || host == "::1" }

type Invite struct {
	ID            string    `json:"id"`
	BatchID       string    `json:"batchId"`
	InviterID     string    `json:"inviterId"`
	Code          string    `json:"code,omitempty"`
	CodeHint      string    `json:"codeHint"`
	Status        string    `json:"status"`
	Admin         bool      `json:"admin"`
	MaxUses       int       `json:"maxUses"`
	UsedCount     int       `json:"usedCount"`
	ReservedCount int       `json:"reservedCount"`
	CreatedAt     time.Time `json:"createdAt"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

type Reservation struct {
	Admin         bool   `json:"admin"`
	ReservationID string `json:"reservationId"`
	InviterID     string `json:"inviterId"`
	InviteID      string `json:"inviteId"`
}

type Redemption struct {
	ReservationID string     `json:"reservationId"`
	UserID        string     `json:"userId"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"createdAt"`
	ExpiresAt     time.Time  `json:"expiresAt"`
	ConfirmedAt   *time.Time `json:"confirmedAt,omitempty"`
}

type InvitePage struct {
	Items      []Invite `json:"items"`
	NextCursor string   `json:"nextCursor"`
	BatchID    string   `json:"batchId,omitempty"`
}

func (c *Client) call(ctx context.Context, action string, body any, out any, key string) error {
	if key == "" {
		return ErrMissingCredential
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+action, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("beacon invitations: request %s: %w", action, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			return ErrUnauthorized
		case http.StatusForbidden:
			return ErrForbidden
		case http.StatusBadRequest:
			return ErrInvalid
		case http.StatusConflict:
			return ErrConflict
		case http.StatusNotFound:
			var e struct {
				Error string `json:"error"`
			}
			if json.Unmarshal(data, &e) == nil && e.Error == "unavailable" {
				return ErrUnknown
			}
		}
		return ErrUnavailable
	}
	if out != nil && json.Unmarshal(data, out) != nil {
		return fmt.Errorf("beacon invitations: invalid response")
	}
	return nil
}

func (c *Client) Issue(ctx context.Context, inviterID string, admin bool, maxUses int, ttl time.Duration) (Invite, error) {
	var out Invite
	err := c.call(ctx, "issue", map[string]any{"inviterId": inviterID, "admin": admin, "maxUses": maxUses, "ttlSeconds": int64(ttl / time.Second)}, &out, c.serviceKey)
	return out, err
}

func (c *Client) Check(ctx context.Context, code string) (Invite, error) {
	var out Invite
	err := c.call(ctx, "check", map[string]string{"code": code}, &out, c.serviceKey)
	return out, err
}

func (c *Client) Redeemed(ctx context.Context, userID string) (Reservation, error) {
	var out Reservation
	err := c.call(ctx, "redeemed", map[string]string{"userId": userID}, &out, c.serviceKey)
	return out, err
}

// List returns invitations issued by inviterID. The cursor is an opaque value
// returned by the previous page. A zero limit lets Beacon apply its default.
func (c *Client) List(ctx context.Context, inviterID string, limit int, cursor string) (InvitePage, error) {
	var out InvitePage
	err := c.call(ctx, "list", map[string]any{"inviterId": inviterID, "limit": limit, "cursor": cursor}, &out, c.serviceKey)
	return out, err
}

func (c *Client) Reserve(ctx context.Context, code, requestID string) (Reservation, error) {
	var out Reservation
	err := c.call(ctx, "reserve", map[string]string{"code": code, "requestId": requestID}, &out, c.admissionKey)
	return out, err
}

func (c *Client) Confirm(ctx context.Context, reservationID, userID string) error {
	return c.ack(ctx, "confirm", map[string]string{"reservationId": reservationID, "userId": userID}, c.admissionKey)
}

func (c *Client) Release(ctx context.Context, reservationID, userID string) error {
	body := map[string]string{"reservationId": reservationID}
	if userID != "" {
		body["userId"] = userID
	}
	return c.ack(ctx, "release", body, c.admissionKey)
}

func (c *Client) Revoke(ctx context.Context, id, inviterID string, admin bool) error {
	return c.ack(ctx, "revoke", map[string]any{"id": id, "inviterId": inviterID, "admin": admin}, c.serviceKey)
}

func (c *Client) RevokeAll(ctx context.Context, inviterID string) error {
	return c.ack(ctx, "revokeAll", map[string]string{"inviterId": inviterID}, c.serviceKey)
}

func (c *Client) ack(ctx context.Context, action string, body any, key string) error {
	var out struct {
		OK bool `json:"ok"`
	}
	if err := c.call(ctx, action, body, &out, key); err != nil {
		return err
	}
	if !out.OK {
		return ErrUnavailable
	}
	return nil
}
