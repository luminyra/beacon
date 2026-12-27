// Package beacon resolves public promotion links and forwards attributed
// events. It never grants access to the destination.
package beacon

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	ward "github.com/luminyra/ward/sdk"
)

//go:embed schema.sql
var schema string

type Config struct {
	Env     string `toml:"env"`
	Issuer  string `toml:"issuer"`
	JWKSURL string `toml:"jwks_url"`
	Mast    string `toml:"mast"`
	Apps    []App  `toml:"apps"`
}

type App struct {
	ID                 string   `toml:"id"`
	WardWebhookSecrets []string `toml:"ward_webhook_secrets"`
	// An admin role in a separate audience must be explicitly delegated.
	AdminApp      string   `toml:"admin_app"`
	AdminRole     string   `toml:"admin_role"`
	PublicURL     string   `toml:"public_url"`
	Destinations  []string `toml:"destinations"`
	MastKey       string   `toml:"mast_key"`
	ConversionKey string   `toml:"conversion_key"`
	Conversions   []string `toml:"conversions"`
	Events        []string `toml:"events"`
	Attribution   string   `toml:"attribution"`
}

type Service struct {
	cfg       Config
	db        *pgxpool.Pool
	deletions http.Handler
	verifier  *ward.Verifier
	client    *http.Client
}

var (
	codePattern  = regexp.MustCompile("^[A-Za-z0-9_-]{22}$")
	tag          = regexp.MustCompile("^[a-z][a-z0-9_-]{0,31}$")
	appID        = regexp.MustCompile("^[A-Za-z0-9_-]{1,100}$")
	eventName    = regexp.MustCompile("^[a-z][a-z0-9_-]{0,63}$")
	invalid      = errors.New("invalid request")
	missing      = errors.New("unavailable")
	denied       = errors.New("forbidden")
	unauthorized = errors.New("unauthorized")
	downstream   = errors.New("analytics unavailable")
)

func code() string {
	var b [16]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func safeURL(s string, local bool) bool {
	u, err := url.Parse(s)
	return err == nil && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(s, "?#\\") &&
		(u.Scheme == "https" || local && u.Scheme == "http" && slices.Contains([]string{"127.0.0.1", "localhost", "::1"}, u.Hostname()))
}

func (cfg *Config) validate() error {
	if !tag.MatchString(cfg.Env) || len(cfg.Apps) == 0 || !safeURL(cfg.Mast, true) {
		return invalid
	}
	for i := range cfg.Apps {
		a := &cfg.Apps[i]
		if a.AdminApp == "" {
			a.AdminApp = a.ID
		}
		if a.AdminRole == "" {
			a.AdminRole = "beacon_admin"
		}
		if a.Attribution == "" {
			a.Attribution = "last"
		}
		if !appID.MatchString(a.ID) || !appID.MatchString(a.AdminApp) || !safeURL(a.PublicURL, false) || len(a.Destinations) == 0 ||
			!strings.HasPrefix(a.MastKey, "mk_") || len(a.ConversionKey) < 32 || (a.Attribution != "last" && a.Attribution != "first") {
			return invalid
		}
		for _, other := range cfg.Apps[:i] {
			if other.ID == a.ID || other.ConversionKey == a.ConversionKey || other.MastKey == a.MastKey {
				return invalid
			}
		}
		for _, dst := range a.Destinations {
			if !safeURL(dst, false) {
				return invalid
			}
		}
		for _, n := range slices.Concat(a.Events, a.Conversions) {
			if !eventName.MatchString(n) || n == "redirect" || n == "login" || slices.Contains(a.Events, n) && slices.Contains(a.Conversions, n) {
				return invalid
			}
		}
	}
	return nil
}

func New(ctx context.Context, db *pgxpool.Pool, cfg Config) (*Service, error) {
	if err := cfg.validate(); err != nil {
		return nil, errors.New("invalid beacon configuration")
	}
	var audiences []string
	for _, a := range cfg.Apps {
		audiences = append(audiences, a.ID, a.AdminApp)
	}
	v, err := ward.NewVerifier(ward.VerifierConfig{Issuer: cfg.Issuer, JWKSURL: cfg.JWKSURL, Apps: audiences})
	if err != nil {
		return nil, err
	}
	if _, err = db.Exec(ctx, schema); err != nil {
		return nil, err
	}
	s := &Service{cfg: cfg, db: db, client: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	s.verifier = v
	s.deletions, err = s.deletionHook()
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Service) verify(r *http.Request) (ward.Identity, error) {
	ctx, err := s.verifier.AuthenticateRequest(r)
	if err != nil {
		return ward.Identity{}, unauthorized
	}
	id, ok := ward.FromContext(ctx)
	if !ok || id.IsMachine() || id.UserID == "" {
		return ward.Identity{}, denied
	}
	return id, nil
}

func (s *Service) app(id string) (App, error) {
	for _, a := range s.cfg.Apps {
		if a.ID == id {
			return a, nil
		}
	}
	return App{}, denied
}

type endpoint func(http.ResponseWriter, *http.Request) error

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	if s.deletions != nil {
		mux.Handle("POST /internal/v1/ward", s.deletions)
	}
	for route, fn := range map[string]endpoint{
		"GET /readyz":                              func(w http.ResponseWriter, r *http.Request) error { return s.db.Ping(r.Context()) },
		"GET /r/{code}":                            s.redirect,
		"POST /beacon/v1/events":                   s.track,
		"POST /beacon/v1/bind":                     s.user,
		"POST /beacon/v1/share":                    s.user,
		"POST /beacon/v1/forget":                   s.user,
		"POST /internal/v1/apps/{app}/conversions": s.convert,
		"GET /v1/admin/operator":                   s.admin,
		"GET /v1/admin/state":                      s.admin,
		"POST /v1/admin/{action}":                  s.admin,
	} {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			r.Body = http.MaxBytesReader(w, r.Body, 16384)
			if err := fn(w, r); err != nil {
				status := map[error]int{invalid: 400, missing: 404, denied: 403, unauthorized: 401, downstream: 502}[err]
				if status == 0 {
					slog.Error("request failed", "route", route, "type", errorType(err))
					status = 503
					err = errors.New("service unavailable")
				}
				respond(w, status, map[string]string{"error": err.Error()})
			}
		})
	}
	return mux
}

func errorType(err error) string {
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		return state.SQLState()
	}
	return "internal"
}

func respond(w http.ResponseWriter, status int, x any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(x)
	return nil
}

func read(r *http.Request, x any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(x) != nil || d.Decode(new(any)) != io.EOF {
		return invalid
	}
	return nil
}

func found(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return missing
	}
	return err
}
