package api

import (
	"net/http"

	"github.com/luminyra/beacon/internal/application/campaigns"
	"github.com/luminyra/beacon/internal/domain/campaign"
)

func (s *server) settings(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	out, err := s.queries.Settings(r.Context(), id, q.Get("app_id"), q.Get("env"))
	if err != nil {
		return err
	}
	return respond(w, http.StatusOK, out)
}

func (s *server) settingsChanges(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	out, err := s.queries.SettingsChanges(r.Context(), id, q.Get("app_id"), q.Get("env"), q.Get("cursor"))
	if err != nil {
		return err
	}
	return respond(w, http.StatusOK, out)
}

func (s *server) saveSettings(w http.ResponseWriter, r *http.Request) error {
	id, err := s.auth.Authenticate(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	appID, env := q.Get("app_id"), q.Get("env")
	if _, err := s.queries.AuthorizeAdmin(r.Context(), id, appID, env); err != nil {
		return err
	}
	var in struct {
		campaign.Settings
		Revision string `json:"revision"`
	}
	if readJSON(r, &in) != nil {
		return campaign.ErrInvalid
	}
	out, err := s.commands.SaveSettings.Handle(r.Context(), campaigns.SaveSettingsCmd{
		Identity: id, AppID: appID, Env: env, Settings: in.Settings, Revision: in.Revision,
	})
	if err != nil {
		return err
	}
	return respond(w, http.StatusOK, out)
}

type usingCampaign struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Destination string `json:"destination"`
}

// destinationInUse is the answer to a save that would stop the links of
// campaigns, which it names.
func destinationInUse(err *campaign.DestinationInUseError) map[string]any {
	using := make([]usingCampaign, len(err.Campaigns))
	for i, c := range err.Campaigns {
		using[i] = usingCampaign{ID: c.ID, Name: c.Name, Destination: c.Destination}
	}
	return map[string]any{"error": err.Error(), "campaigns": using}
}
