package api

import (
	"net/http"
	"strconv"

	"github.com/luminyra/beacon/internal/application/campaigns"
	"github.com/luminyra/beacon/internal/domain/campaign"
)

func (s *server) invitationAdmin(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	c := campaigns.InvitationRequest{InvitationAccess: campaigns.InvitationAccess{Operator: &id, AppID: q.Get("app_id"), Env: q.Get("env")}, ID: r.PathValue("id")}
	if r.Method == http.MethodGet {
		c.Action = "list"
		if c.ID != "" {
			c.Action = "redemptions"
		}
		c.Filter.BatchID = q.Get("batchId")
		c.Filter.Cursor = q.Get("cursor")
		if q.Get("limit") != "" {
			c.Filter.Limit, err = strconv.Atoi(q.Get("limit"))
			if err != nil {
				return campaign.ErrInvalid
			}
		}
	} else if c.ID != "" {
		c.Action = "revoke"
	} else {
		c.Action = "issue"
		c.Key = r.Header.Get("Idempotency-Key")
		if err := readJSON(r, &c.Issue); err != nil {
			return err
		}
	}
	return s.invitationResult(w, r, c)
}

func (s *server) invitationInternal(w http.ResponseWriter, r *http.Request) error {
	c := campaigns.InvitationRequest{InvitationAccess: campaigns.InvitationAccess{AppID: r.PathValue("app"), Header: r.Header.Get("Authorization")}, Action: r.PathValue("action")}
	if err := s.queries.AuthorizeInvitation(r.Context(), c.InvitationAccess, c.Action); err != nil {
		return err
	}
	var body any
	switch c.Action {
	case "issue":
		body = &c.Issue
	case "import":
		body = &c.Import
	case "list":
		body = &c.Filter
	case "invitees":
		body = &struct {
			InviterID, Cursor *string
			Limit             *int
		}{&c.Filter.InviterID, &c.Filter.Cursor, &c.Filter.Limit}
	case "reserve":
		c.Key = r.Header.Get("Idempotency-Key")
		body = &struct{ Code, RequestID *string }{&c.Code, &c.RequestID}
	case "confirm", "release":
		body = &struct{ ReservationID, UserID *string }{&c.ReservationID, &c.UserID}
	case "check":
		body = &struct{ Code *string }{&c.Code}
	case "redeemed":
		body = &struct{ UserID *string }{&c.UserID}
	case "revokeAll":
		body = &struct{ InviterID *string }{&c.InviterID}
	case "revoke":
		body = &struct {
			ID, InviterID *string
			Admin         *bool
		}{&c.ID, &c.InviterID, &c.Admin}
	default:
		return campaign.ErrUnavailable
	}
	if err := readJSON(r, body); err != nil {
		return err
	}
	return s.invitationResult(w, r, c)
}

func (s *server) invitationResult(w http.ResponseWriter, r *http.Request, c campaigns.InvitationRequest) error {
	var out any
	var err error
	switch c.Action {
	case "check", "redeemed", "list", "redemptions", "invitees":
		out, err = s.queries.Invitation(r.Context(), c)
	default:
		out, err = s.commands.Invitation.Handle(r.Context(), c)
	}
	if err != nil {
		return err
	}
	return respond(w, http.StatusOK, out)
}
