package campaigns

import (
	"context"
	"strings"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

type InvitationStore interface {
	OpenInvitations(context.Context, campaign.InvitationScope, string) (int, error)
	WithdrawBatch(ctx context.Context, k campaign.InvitationScope, batch string) error
	AddInvitation(context.Context, campaign.InvitationScope, campaign.Invitation, string, string) (bool, error)
	ImportInvitation(context.Context, campaign.InvitationScope, campaign.LegacyInvitation) error
	RevokeInvitation(context.Context, campaign.InvitationScope, string, string, string) error
	ReserveInvitation(ctx context.Context, k campaign.InvitationScope, hash, request, key string) (campaign.Reservation, error)
	FinishInvitation(context.Context, campaign.InvitationScope, string, string, bool) error
	RevokeAllInvitations(context.Context, campaign.InvitationScope, string) error
	CheckInvitation(context.Context, campaign.InvitationScope, string) (campaign.Invitation, error)
	Invitations(context.Context, campaign.InvitationScope, campaign.InviteFilter) (campaign.InvitationPage[campaign.Invitation], error)
	Redemptions(context.Context, campaign.InvitationScope, string, campaign.InviteFilter) (campaign.InvitationPage[campaign.Redemption], error)
	Invitees(context.Context, campaign.InvitationScope, campaign.InviteFilter) (campaign.InvitationPage[campaign.Invitee], error)
	Redeemed(context.Context, campaign.InvitationScope, string) (campaign.Reservation, error)
}

type InvitationAccess struct {
	AppID, Env, Header string
	Operator           *campaign.Identity
}

func (r appResolver) invitationAccess(ctx context.Context, c InvitationAccess, action string) (campaign.App, error) {
	if c.Operator != nil {
		switch action {
		case "issue", "list", "revoke", "redemptions":
			return r.manage(ctx, *c.Operator, c.AppID, c.Env)
		default:
			return campaign.App{}, campaign.ErrForbidden
		}
	}
	a, err := r.enabledApp(ctx, c.AppID)
	if err != nil {
		return campaign.App{}, err
	}
	service := true
	switch action {
	case "reserve", "confirm", "release":
		service = false
	case "issue", "list", "revoke", "revokeAll", "import", "check", "redeemed", "invitees":
	default:
		return campaign.App{}, campaign.ErrUnavailable
	}
	if !a.CheckInvitationKey(c.Header, service) {
		return campaign.App{}, campaign.ErrUnauthorized
	}
	return a, nil
}

func (q *Queries) AuthorizeInvitation(ctx context.Context, c InvitationAccess, action string) error {
	_, err := q.resolver.invitationAccess(ctx, c, action)
	return err
}

type InvitationRequest struct {
	InvitationAccess
	Action                                                string
	Issue                                                 campaign.IssueInvitations
	Import                                                campaign.LegacyInvitation
	Filter                                                campaign.InviteFilter
	ID, InviterID, Code, RequestID, ReservationID, UserID string
	Admin                                                 bool
	// Key says whose hold a reserve asks for, and which batch an operator's
	// issue makes; see README.md.
	Key string
}

func validID(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= 256 && !strings.ContainsRune(id, 0)
}

func (q *Queries) Invitation(ctx context.Context, c InvitationRequest) (any, error) {
	a, err := q.resolver.invitationAccess(ctx, c.InvitationAccess, c.Action)
	if err != nil {
		return nil, err
	}
	k := campaign.InvitationScope{App: a.ID, Env: q.resolver.cfg.Env}
	f := c.Filter
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Limit < 1 || f.Limit > 100 || len(f.Cursor) > 100 || len(f.BatchID) > 100 {
		return nil, campaign.ErrInvalid
	}
	switch c.Action {
	case "list":
		if c.Operator == nil && !validID(f.InviterID) {
			return nil, campaign.ErrInvalid
		}
		return q.invitations.Invitations(ctx, k, f)
	case "redemptions":
		return q.invitations.Redemptions(ctx, k, c.ID, f)
	case "invitees":
		if !validID(f.InviterID) {
			return nil, campaign.ErrInvalid
		}
		return q.invitations.Invitees(ctx, k, f)
	case "redeemed":
		if !validID(c.UserID) {
			return nil, campaign.ErrInvalid
		}
		return q.invitations.Redeemed(ctx, k, c.UserID)
	case "check":
		hash, err := a.InvitationHash(c.Code)
		if err != nil {
			return nil, err
		}
		return q.invitations.CheckInvitation(ctx, k, hash)
	default:
		return nil, campaign.ErrInvalid
	}
}

type invitationHandler struct {
	resolver appResolver
	store    InvitationStore
	now      func() time.Time
}

func (h invitationHandler) Handle(ctx context.Context, c InvitationRequest) (any, error) {
	a, err := h.resolver.invitationAccess(ctx, c.InvitationAccess, c.Action)
	if err != nil {
		return nil, err
	}
	k := campaign.InvitationScope{App: a.ID, Env: h.resolver.cfg.Env}
	switch c.Action {
	case "issue":
		return h.issue(ctx, k, a, c)
	case "import":
		if err := c.Import.Validate(); err != nil {
			return nil, err
		}
		err = h.store.ImportInvitation(ctx, k, c.Import)
	case "revokeAll":
		if !validID(c.InviterID) {
			return nil, campaign.ErrInvalid
		}
		err = h.store.RevokeAllInvitations(ctx, k, c.InviterID)
	case "revoke":
		actor, owner := c.InviterID, c.InviterID
		if c.Operator != nil {
			actor, owner = c.Operator.UserID, ""
		} else if !validID(actor) {
			return nil, campaign.ErrInvalid
		} else if c.Admin {
			owner = ""
		}
		if !campaign.ValidAppID(c.ID) {
			return nil, campaign.ErrInvalid
		}
		err = h.store.RevokeInvitation(ctx, k, c.ID, owner, actor)
	case "reserve":
		hash, e := a.InvitationHash(c.Code)
		if e != nil || !validID(c.RequestID) || c.Key != "" && !validID(c.Key) {
			return nil, campaign.ErrInvalid
		}
		return h.store.ReserveInvitation(ctx, k, hash, c.RequestID, c.Key)
	case "confirm", "release":
		// A caller that lost the reply to its reserve releases by the user.
		lost := c.Action == "release" && c.ReservationID == "" && validID(c.UserID)
		if !lost && !campaign.ValidCode(c.ReservationID) || c.Action == "confirm" && !validID(c.UserID) {
			return nil, campaign.ErrInvalid
		}
		err = h.store.FinishInvitation(ctx, k, c.ReservationID, c.UserID, c.Action == "release")
	default:
		return nil, campaign.ErrInvalid
	}
	return map[string]bool{"ok": err == nil}, err
}
func (h invitationHandler) issue(ctx context.Context, k campaign.InvitationScope, a campaign.App, c InvitationRequest) (any, error) {
	spec := c.Issue
	actor := spec.InviterID
	if c.Operator != nil {
		spec.Admin = true
		actor = c.Operator.UserID
	} else {
		if !validID(actor) {
			return nil, campaign.ErrInvalid
		}
		spec.Count = 1
		spec.ExpiresAt = time.Time{}
	}
	now := h.now().UTC()
	if err := spec.Prepare(now); err != nil {
		return nil, err
	}
	if !spec.Admin {
		count, err := h.store.OpenInvitations(ctx, k, actor)
		if err != nil {
			return nil, err
		}
		if count >= 20 {
			return nil, campaign.ErrInvitationConflict
		}
	}
	page := campaign.InvitationPage[campaign.Invitation]{BatchID: campaign.NewCode()}
	if c.Operator != nil && c.Key != "" {
		if !validID(c.Key) {
			return nil, campaign.ErrInvalid
		}
		// The codes themselves are not kept, so a retry cannot return them
		// again. It replaces them.
		page.BatchID = campaign.CodeOf("invitations", k.Env, k.App, actor, c.Key)
		if err := h.store.WithdrawBatch(ctx, k, page.BatchID); err != nil {
			return nil, err
		}
	}
	for range spec.Count {
		for attempt := 0; ; attempt++ {
			if attempt >= 8 {
				return nil, campaign.ErrInvitationConflict
			}
			code := a.NewInvitationCode()
			hash, err := a.InvitationHash(code)
			if err != nil {
				return nil, err
			}
			item := campaign.Invitation{ID: campaign.NewCode(), BatchID: page.BatchID, InviterID: spec.InviterID, Admin: spec.Admin, Code: code, CodeHint: code[len(code)-2:], MaxUses: spec.MaxUses, Status: "active", CreatedAt: now, ExpiresAt: spec.ExpiresAt}
			ok, err := h.store.AddInvitation(ctx, k, item, hash, actor)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			if c.Operator == nil {
				return item, nil
			}
			page.Items = append(page.Items, item)
			break
		}
	}
	return page, nil
}
