package api

import (
	"net/http"
	"net/url"

	"github.com/luminyra/beacon/internal/application/campaigns"
	"github.com/luminyra/beacon/internal/domain/campaign"
)

func (s *server) operator(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	out, err := s.queries.Operator(r.Context(), id, r.URL.Query().Get("app_id"))
	if err != nil {
		return err
	}
	return respond(w, http.StatusOK, out)
}

func (s *server) enroll(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) > 1 || (len(q) == 1 && len(q["app_id"]) != 1) {
		return campaign.ErrInvalid
	}
	selected := q.Get("app_id")
	if r.Method == http.MethodGet {
		status, err := s.queries.EnrollmentStatus(r.Context(), id, selected)
		if err != nil {
			return err
		}
		return respond(w, http.StatusOK, status)
	}
	if !s.queries.CanProvision(id) {
		return campaign.ErrForbidden
	}
	var in struct {
		AppID string `json:"app_id"`
	}
	if readJSON(r, &in) != nil || (q.Has("app_id") && selected != in.AppID) {
		return campaign.ErrInvalid
	}
	res, err := s.commands.EnrollApp.Handle(r.Context(), campaigns.EnrollAppCmd{
		Identity: id,
		AppID:    in.AppID,
	})
	if err != nil {
		return err
	}
	return respond(w, http.StatusOK, res)
}

func (s *server) state(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	out, err := s.queries.State(r.Context(), id, q.Get("app_id"), q.Get("env"))
	if err != nil {
		return err
	}
	return respond(w, http.StatusOK, out)
}

func (s *server) summary(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	out, err := s.queries.Summary(r.Context(), id, q.Get("app_id"), q.Get("env"))
	if err != nil {
		return err
	}
	return respond(w, http.StatusOK, out)
}

func (s *server) catalog(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	params := campaign.CatalogQueryParams{
		Kind:      q.Get("kind"),
		Query:     q.Get("q"),
		ID:        q.Get("id"),
		Campaign:  q.Get("campaign"),
		Channel:   q.Get("channel"),
		Placement: q.Get("placement"),
		Active:    q.Get("active"),
		Eligible:  q.Get("eligible"),
		Limit:     q.Get("limit"),
		Cursor:    q.Get("cursor"),
	}
	out, err := s.queries.Catalog(r.Context(), id, q.Get("app_id"), q.Get("env"), params)
	if err != nil {
		return err
	}
	return respond(w, http.StatusOK, out)
}

func (s *server) adminAction(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	appID, env := q.Get("app_id"), q.Get("env")
	if _, err := s.queries.AuthorizeAdmin(r.Context(), id, appID, env); err != nil {
		return err
	}
	action := r.PathValue("action")
	switch action {
	case "catalog", "summary", "state":
		return campaign.ErrInvalid
	case "funnel":
		var fq campaign.FunnelQuery
		if readJSON(r, &fq) != nil {
			return campaign.ErrInvalid
		}
		out, err := s.queries.Funnel(r.Context(), id, appID, env, fq)
		if err != nil {
			return err
		}
		return respond(w, http.StatusOK, out)
	}

	cmd := campaigns.SaveResourceCmd{
		Identity: id,
		AppID:    appID,
		Env:      env,
		Kind:     campaign.ResourceKind(action),
		Key:      r.Header.Get("Idempotency-Key"),
	}
	switch cmd.Kind {
	case campaign.KindCampaigns:
		var c campaign.Campaign
		if readJSON(r, &c) != nil {
			return campaign.ErrInvalid
		}
		cmd.Campaign = &c
	case campaign.KindChannels:
		var ch campaign.Channel
		if readJSON(r, &ch) != nil {
			return campaign.ErrInvalid
		}
		cmd.Channel = &ch
	case campaign.KindPlacements:
		var p campaign.Placement
		if readJSON(r, &p) != nil {
			return campaign.ErrInvalid
		}
		cmd.Placement = &p
	case campaign.KindLinks:
		var l campaign.Link
		if readJSON(r, &l) != nil {
			return campaign.ErrInvalid
		}
		cmd.Link = &l
	default:
		return campaign.ErrUnavailable
	}
	item, err := s.commands.SaveResource.Handle(r.Context(), cmd)
	if err != nil {
		return err
	}
	return respond(w, http.StatusOK, item)
}
