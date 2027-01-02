// Package api implements Beacon's inbound HTTP port, translating HTTP requests
// and responses to application Commands and Queries.
package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/luminyra/beacon/internal/application/campaigns"
	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/trans"
)

// Authenticator verifies a Ward bearer token on an incoming HTTP request.
type Authenticator interface {
	Authenticate(r *http.Request) (campaign.Identity, error)
}

type server struct {
	commands  *campaigns.Commands
	queries   *campaigns.Queries
	auth      Authenticator
	deletions http.Handler
}

type endpoint func(http.ResponseWriter, *http.Request) error

// routes names every route of the mux but that of Ward's webhook.
func (s *server) routes() map[string]endpoint {
	return map[string]endpoint{
		"GET /v1/admin/invitations":                         s.invitationAdmin,
		"POST /v1/admin/invitations":                        s.invitationAdmin,
		"POST /v1/admin/invitations/{id}/revoke":            s.invitationAdmin,
		"GET /v1/admin/invitations/{id}/redemptions":        s.invitationAdmin,
		"POST /internal/v1/apps/{app}/invitations/{action}": s.invitationInternal,
		"GET /readyz":                              s.readyz,
		"GET /r/{code}":                            s.redirect,
		"POST /beacon/v1/events":                   s.track,
		"POST /beacon/v1/bind":                     s.bind,
		"POST /beacon/v1/share":                    s.share,
		"POST /beacon/v1/forget":                   s.forget,
		"POST /internal/v1/apps/{app}/conversions": s.convert,
		"GET /v1/admin/enrollments":                s.enroll,
		"POST /v1/admin/enrollments":               s.enroll,
		"GET /v1/admin/operator":                   s.operator,
		"GET /v1/admin/catalog":                    s.catalog,
		"GET /v1/admin/summary":                    s.summary,
		"GET /v1/admin/state":                      s.state,
		"GET /v1/admin/settings":                   s.settings,
		"POST /v1/admin/settings":                  s.saveSettings,
		"GET /v1/admin/settings/changes":           s.settingsChanges,
		"POST /v1/admin/{action}":                  s.adminAction,
	}
}

// NewHandler constructs Beacon's HTTP mux for all public, internal and admin
// routes, and serves the admin ones as tools too. version is what MCP clients
// are told.
func NewHandler(commands *campaigns.Commands, queries *campaigns.Queries, auth Authenticator, deletions http.Handler, version string) (http.Handler, error) {
	s := &server{
		commands:  commands,
		queries:   queries,
		auth:      notingAuth{auth},
		deletions: deletions,
	}
	mux := http.NewServeMux()
	if s.deletions != nil {
		mux.Handle("POST /internal/v1/ward", s.deletions)
	}
	for route, fn := range s.routes() {
		serve := func(w http.ResponseWriter, r *http.Request) int {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			limit := int64(16384)
			if r.PathValue("action") == "import" && r.PathValue("app") != "" {
				limit = 4 << 20
			}
			if route == "POST /v1/admin/settings" {
				limit = 256 << 10
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			if err := fn(w, r); err != nil {
				if inUse, ok := errors.AsType[*campaign.DestinationInUseError](err); ok {
					_ = respond(w, http.StatusConflict, destinationInUse(inUse))
					return http.StatusConflict
				}
				status, msg := mapError(err)
				if status == http.StatusServiceUnavailable {
					slog.Error("request failed", "route", route, "type", campaigns.ErrorType(err))
				}
				_ = respond(w, status, map[string]string{"error": msg})
				return status
			}
			return http.StatusOK
		}
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			logAssisted(r, route, func(r *http.Request) int { return serve(w, r) })
		})
	}
	mcp, err := newMCP(mux, version)
	if err != nil {
		return nil, err
	}
	mux.Handle(mcpPath, mcp)
	return mux, nil
}

func (s *server) readyz(_ http.ResponseWriter, r *http.Request) error {
	return s.queries.Ready(r.Context())
}

func mapError(err error) (int, string) {
	switch {
	case errors.Is(err, campaign.ErrInvalid):
		return http.StatusBadRequest, campaign.ErrInvalid.Error()
	case errors.Is(err, campaign.ErrInvitationConflict):
		return http.StatusConflict, campaign.ErrInvitationConflict.Error()
	case errors.Is(err, campaign.ErrConflict):
		return http.StatusConflict, campaign.ErrConflict.Error()
	case errors.Is(err, campaign.ErrChanged):
		return http.StatusConflict, campaign.ErrChanged.Error()
	case errors.Is(err, campaign.ErrAlreadyCreated):
		return http.StatusConflict, campaign.ErrAlreadyCreated.Error()
	case errors.Is(err, campaign.ErrUnavailable):
		return http.StatusNotFound, campaign.ErrUnavailable.Error()
	case errors.Is(err, campaign.ErrForbidden):
		return http.StatusForbidden, campaign.ErrForbidden.Error()
	case errors.Is(err, campaign.ErrUnauthorized):
		return http.StatusUnauthorized, campaign.ErrUnauthorized.Error()
	case errors.Is(err, campaign.ErrDownstream):
		return http.StatusBadGateway, campaign.ErrDownstream.Error()
	default:
		return http.StatusServiceUnavailable, "service unavailable"
	}
}

func respond(w http.ResponseWriter, status int, x any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(x)
	return nil
}

func readJSON(r *http.Request, x any) error {
	body := trans.JSONBody{DisallowUnknownFields: true}
	if body.Decode(r.Body, x) != nil {
		return campaign.ErrInvalid
	}
	return nil
}
