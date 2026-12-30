package beacon

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/luminyra/beacon/sdk/go/internal/wire"
	"github.com/luminyra/beacon/sdk/go/invitations"
)

type OperatorInfo struct {
	ID           string   `json:"id"`
	Apps         []string `json:"apps"`
	Env          string   `json:"env"`
	Destinations []string `json:"destinations"`
	Events       []string `json:"events"`
	Attribution  string   `json:"attribution"`
	CanEnroll    bool     `json:"can_enroll"`
}

type EnrollmentStatus struct {
	Enabled   bool `json:"enabled"`
	CanEnroll bool `json:"can_enroll"`
}

type EnrollmentResult struct {
	Enabled bool `json:"enabled"`
}

func admin[T any](ctx context.Context, c *Client, method, action string, q url.Values, body any) (T, error) {
	var out T
	if q == nil {
		q = make(url.Values)
	}
	if c.app != "" {
		q.Set("app_id", c.app)
	}
	if action != "operator" && action != "enrollments" && c.env != "" {
		q.Set("env", c.env)
	}
	path := "/v1/admin/" + action
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	err := c.call(ctx, method, path, c.token, body, &out)
	return out, err
}

// Operator discovers accessible apps. App can be empty when discovering scope.
func (c *Client) Operator(ctx context.Context) (OperatorInfo, error) {
	return admin[OperatorInfo](ctx, c, http.MethodGet, "operator", nil, nil)
}

func (c *Client) Enrollment(ctx context.Context) (EnrollmentStatus, error) {
	return admin[EnrollmentStatus](ctx, c, http.MethodGet, "enrollments", nil, nil)
}

// Enroll activates an already prepared target using a provisioner's Ward token.
func (c *Client) Enroll(ctx context.Context) (EnrollmentResult, error) {
	return admin[EnrollmentResult](ctx, c, http.MethodPost, "enrollments", nil, map[string]string{"app_id": c.app})
}

type FunnelQuery struct {
	Campaign    string    `json:"campaign,omitempty"`
	Referral    string    `json:"referral,omitempty"`
	Channel     string    `json:"channel,omitempty"`
	Placement   string    `json:"placement,omitempty"`
	Link        string    `json:"link,omitempty"`
	Start       time.Time `json:"startTime,omitzero"`
	End         time.Time `json:"endTime,omitzero"`
	Steps       []string  `json:"steps"`
	Attribution string    `json:"attribution,omitempty"`
}

type FunnelStep struct {
	Name    string `json:"name"`
	Count   int64  `json:"count"`
	Unique  int64  `json:"unique"`
	Reached int64  `json:"reached"`
}

type FunnelResult struct {
	Steps []FunnelStep `json:"steps"`
}

func (c *Client) Funnel(ctx context.Context, query FunnelQuery) (FunnelResult, error) {
	return admin[FunnelResult](ctx, c, http.MethodPost, "funnel", nil, query)
}

// IssueInvitationsRequest specifies one batch. Use either TTLSeconds or ExpiresAt.
type IssueInvitationsRequest struct {
	Count      int       `json:"count"`
	InviterID  string    `json:"inviterId,omitempty"`
	MaxUses    int       `json:"maxUses,omitempty"`
	TTLSeconds int64     `json:"ttlSeconds,omitempty"`
	ExpiresAt  time.Time `json:"expiresAt,omitzero"`
}

type InvitationFilter struct {
	BatchID string
	Limit   int
	Cursor  string
}

func (f InvitationFilter) query() url.Values {
	q := pageQuery(f.Limit, f.Cursor)
	if f.BatchID != "" {
		q.Set("batchId", f.BatchID)
	}
	return q
}

func pageQuery(limit int, cursor string) url.Values {
	q := make(url.Values)
	if limit != 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return q
}

type RedemptionPage struct {
	Items      []invitations.Redemption `json:"items"`
	NextCursor string                   `json:"nextCursor"`
	BatchID    string                   `json:"batchId,omitempty"`
}

// IssueInvitations returns plaintext codes only at issuance.
func (c *Client) IssueInvitations(ctx context.Context, in IssueInvitationsRequest) (invitations.InvitePage, error) {
	return admin[invitations.InvitePage](ctx, c, http.MethodPost, "invitations", nil, in)
}

func (c *Client) Invitations(ctx context.Context, filter InvitationFilter) (invitations.InvitePage, error) {
	return admin[invitations.InvitePage](ctx, c, http.MethodGet, "invitations", filter.query(), nil)
}

func (c *Client) Redemptions(ctx context.Context, id string, filter InvitationFilter) (RedemptionPage, error) {
	if !wire.ValidID(id) {
		return RedemptionPage{}, ErrInvalid
	}
	return admin[RedemptionPage](ctx, c, http.MethodGet, "invitations/"+id+"/redemptions", filter.query(), nil)
}

func (c *Client) RevokeInvitation(ctx context.Context, id string) error {
	if !wire.ValidID(id) {
		return ErrInvalid
	}
	out, err := admin[struct {
		OK bool `json:"ok"`
	}](ctx, c, http.MethodPost, "invitations/"+id+"/revoke", nil, nil)
	if err == nil && !out.OK {
		return ErrResponse
	}
	return err
}
