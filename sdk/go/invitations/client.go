package invitations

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
	ErrUnauthorized      = errors.New("beacon invitations: unauthorized")
	ErrForbidden         = errors.New("beacon invitations: forbidden")
	ErrInvalid           = errors.New("beacon invitations: invalid request")
	ErrUnavailable       = errors.New("beacon invitations: unavailable")
	ErrConflict          = errors.New("beacon invitations: conflict")
	ErrUnknown           = errors.New("beacon invitations: invitation unavailable")
	ErrResponse          = errors.New("beacon invitations: invalid response")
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
	if !wire.ValidBase(c.BaseURL) || !wire.ValidID(c.App) ||
		strings.ContainsAny(c.ServiceKey, " \t\r\n") || strings.ContainsAny(c.AdmissionKey, " \t\r\n") {
		return nil, ErrInvalid
	}
	if c.ServiceKey == "" && c.AdmissionKey == "" {
		return nil, ErrMissingCredential
	}
	h := c.HTTPClient
	if client, ok := h.(*http.Client); ok || h == nil {
		h = wire.Client(client, c.Timeout)
	}
	return &Client{
		baseURL:    strings.TrimRight(c.BaseURL, "/") + "/internal/v1/apps/" + c.App + "/invitations/",
		serviceKey: c.ServiceKey, admissionKey: c.AdmissionKey, http: h,
	}, nil
}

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

// Invitee is a user who registered with an invitation.
type Invitee struct {
	InviteID    string    `json:"inviteId"`
	UserID      string    `json:"userId"`
	ConfirmedAt time.Time `json:"confirmedAt"`
}

type InviteePage struct {
	Items      []Invitee `json:"items"`
	NextCursor string    `json:"nextCursor"`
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
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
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
	if len(data) > limit || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) || json.Unmarshal(data, out) != nil {
		return ErrResponse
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
	return c.ListWithFilter(ctx, ListFilter{InviterID: inviterID, Limit: limit, Cursor: cursor})
}

type ListFilter struct {
	InviterID string `json:"inviterId"`
	BatchID   string `json:"batchId,omitempty"`
	Limit     int    `json:"limit"`
	Cursor    string `json:"cursor"`
}

// ListWithFilter supports narrowing an inviter's list to one issuance batch.
func (c *Client) ListWithFilter(ctx context.Context, f ListFilter) (InvitePage, error) {
	var out InvitePage
	err := c.call(ctx, "list", f, &out, c.serviceKey)
	return out, err
}

// Invitees returns who registered with the invitations of inviterID, the latest
// first, without deleted accounts. It takes Beacon v0.9.0. The cursor is an
// opaque value returned by the previous page. A zero limit lets Beacon apply
// its default.
func (c *Client) Invitees(ctx context.Context, inviterID string, limit int, cursor string) (InviteePage, error) {
	var out InviteePage
	err := c.call(ctx, "invitees", map[string]any{"inviterId": inviterID, "limit": limit, "cursor": cursor}, &out, c.serviceKey)
	return out, err
}

type LegacyRedemption struct {
	UserID      string    `json:"userId"`
	ConfirmedAt time.Time `json:"confirmedAt"`
}

type LegacyInvitation struct {
	ID          string             `json:"id"`
	InviterID   string             `json:"inviterId"`
	Admin       bool               `json:"admin"`
	CodeHash    string             `json:"codeHash"`
	CodeHint    string             `json:"codeHint"`
	MaxUses     int                `json:"maxUses"`
	CreatedAt   time.Time          `json:"createdAt"`
	ExpiresAt   time.Time          `json:"expiresAt"`
	Revoked     bool               `json:"revoked"`
	Redemptions []LegacyRedemption `json:"redemptions"`
}

// Import migrates an existing invitation hash and its confirmed redemptions.
func (c *Client) Import(ctx context.Context, in LegacyInvitation) error {
	return c.ack(ctx, "import", in, c.serviceKey)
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
