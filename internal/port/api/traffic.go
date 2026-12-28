package api

import (
	"net/http"

	"github.com/luminyra/beacon/internal/application/campaigns"
	"github.com/luminyra/beacon/internal/domain/campaign"
)

func optedOut(r *http.Request) bool {
	return r.Header.Get("DNT") == "1" || r.Header.Get("Sec-GPC") == "1"
}

func (s *server) redirect(w http.ResponseWriter, r *http.Request) error {
	res, err := s.commands.RecordRedirect.Handle(r.Context(), campaigns.RecordRedirectCmd{
		Code:        r.PathValue("code"),
		RecordTouch: !optedOut(r) && r.Method == http.MethodGet,
	})
	if err != nil {
		return err
	}
	http.Redirect(w, r, res.Destination, http.StatusFound)
	return nil
}

func (s *server) track(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Touch    string `json:"touch"`
		Event    string `json:"event"`
		Platform string `json:"platform"`
	}
	if readJSON(r, &in) != nil {
		return campaign.ErrInvalid
	}
	if _, err := s.commands.TrackEvent.Handle(r.Context(), campaigns.TrackEventCmd{
		Touch:    in.Touch,
		Event:    in.Event,
		Platform: in.Platform,
		OptedOut: optedOut(r),
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) share(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	if _, err := s.queries.ResolveApp(r.Context(), id.AppID); err != nil {
		return err
	}
	var in struct {
		Code string `json:"code"`
	}
	if readJSON(r, &in) != nil {
		return campaign.ErrInvalid
	}
	out, err := s.commands.CreateShare.Handle(r.Context(), campaigns.CreateShareCmd{
		Identity: id,
		Code:     in.Code,
	})
	if err != nil {
		return err
	}
	return respond(w, http.StatusOK, out)
}

func (s *server) bind(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	if _, err := s.queries.ResolveApp(r.Context(), id.AppID); err != nil {
		return err
	}
	var in struct {
		Touch string `json:"touch"`
	}
	if readJSON(r, &in) != nil {
		return campaign.ErrInvalid
	}
	if _, err := s.commands.BindTouch.Handle(r.Context(), campaigns.BindTouchCmd{
		Identity: id,
		Touch:    in.Touch,
		OptedOut: optedOut(r),
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) forget(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	if _, err := s.commands.ForgetUser.Handle(r.Context(), campaigns.ForgetUserCmd{
		AppID:   id.AppID,
		Subject: id.UserID,
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) convert(w http.ResponseWriter, r *http.Request) error {
	appID := r.PathValue("app")
	authHeader := r.Header.Get("Authorization")
	if err := s.queries.AuthorizeConversion(r.Context(), appID, authHeader); err != nil {
		return err
	}
	var fact campaign.ConversionFact
	if readJSON(r, &fact) != nil {
		return campaign.ErrInvalid
	}
	if _, err := s.commands.RecordConversion.Handle(r.Context(), campaigns.RecordConversionCmd{
		AppID:      appID,
		AuthHeader: authHeader,
		Fact:       fact,
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
