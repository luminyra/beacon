// Package campaign holds Beacon's pure domain entities, value objects,
// validation policies, attribution rules and sentinel errors.
package campaign

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

var (
	codePattern = regexp.MustCompile("^[A-Za-z0-9_-]{22}$")
	tagPattern  = regexp.MustCompile("^[a-z][a-z0-9_-]{0,31}$")
	appIDPat    = regexp.MustCompile("^[A-Za-z0-9_-]{1,100}$")
	eventPat    = regexp.MustCompile("^[a-z][a-z0-9_-]{0,63}$")
)

// Config defines a Beacon deployment across one environment and its configured
// Ward applications and prepared enrollment targets.
type Config struct {
	Enrollment EnrollmentConfig `toml:"enrollment"`
	Env        string           `toml:"env"`
	Issuer     string           `toml:"issuer"`
	JWKSURL    string           `toml:"jwks_url"`
	Mast       string           `toml:"mast"`
	Apps       []App            `toml:"apps"`
}

// EnrollmentConfig authorizes a separate human operator to activate a prepared
// target. A target is a complete per-app profile, never a wildcard or a copy
// of another app's credentials.
type EnrollmentConfig struct {
	AdminApp string `toml:"admin_app"`
	Role     string `toml:"role"`
	Targets  []App  `toml:"targets"`
}

// App is a Ward application profile served by Beacon.
type App struct {
	ID                 string   `toml:"id"`
	WardWebhookSecrets []string `toml:"ward_webhook_secrets"`
	// An admin role in a separate audience must be explicitly delegated.
	AdminApp             string   `toml:"admin_app"`
	AdminRole            string   `toml:"admin_role"`
	PublicURL            string   `toml:"public_url"`
	Destinations         []string `toml:"destinations"`
	MastKey              string   `toml:"mast_key"`
	InvitationKey        string   `toml:"invitation_key"`
	InvitationServiceKey string   `toml:"invitation_service_key"`
	InvitationPrefix     string   `toml:"invitation_prefix"`
	ConversionKey        string   `toml:"conversion_key"`
	Conversions          []string `toml:"conversions"`
	Events               []string `toml:"events"`
	Attribution          string   `toml:"attribution"`
	// SettingsRole is what it takes, on top of AdminRole and in the same
	// audience, to change the app's Settings at run time.
	SettingsRole string `toml:"settings_role"`
	// WindowDays is set by Settings only; zero is DefaultWindowDays.
	WindowDays int `toml:"-"`
}

// EnrollmentBinding records the management delegation bound to an activated
// enrollment target.
type EnrollmentBinding struct {
	AdminApp  string
	AdminRole string
}

// Enrollment records activation of a prepared target app.
type Enrollment struct {
	AppID      string
	AdminApp   string
	AdminRole  string
	EnrolledBy string
}

// EnrollmentStatus describes whether an app target is active and whether the
// caller may activate it.
type EnrollmentStatus struct {
	Enabled   bool `json:"enabled"`
	CanEnroll bool `json:"can_enroll"`
}

// OperatorInfo describes the calling operator's visible apps and capabilities.
type OperatorInfo struct {
	ID           string   `json:"id"`
	Apps         []string `json:"apps"`
	Env          string   `json:"env"`
	Destinations []string `json:"destinations"`
	Events       []string `json:"events"`
	Attribution  string   `json:"attribution,omitempty"`
	WindowDays   int      `json:"window_days,omitempty"`
	CanEnroll    bool     `json:"can_enroll,omitempty"`
}

// ValidCode reports whether s is a valid 22-character URL-safe code or touch token.
func ValidCode(s string) bool { return codePattern.MatchString(s) }

// ValidTag reports whether s is a valid environment, role, or platform tag.
func ValidTag(s string) bool { return tagPattern.MatchString(s) }

// ValidAppID reports whether s is a valid Ward application ID.
func ValidAppID(s string) bool { return appIDPat.MatchString(s) }

// ValidEventName reports whether s is a valid event or conversion name.
func ValidEventName(s string) bool { return eventPat.MatchString(s) }

// NewCode generates a cryptographically random 128-bit URL-safe identifier.
func NewCode() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// CodeOf derives an identifier like those of NewCode from parts, the same one
// for the same parts.
func CodeOf(parts ...string) string {
	b, _ := json.Marshal(parts)
	sum := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

// SafeURL validates that s is an HTTPS URL (or loopback HTTP when allowLocal is
// true) without embedded credentials, query string, fragment, or backslashes.
func SafeURL(s string, allowLocal bool) bool {
	u, err := url.Parse(s)
	return err == nil && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(s, "?#\\") &&
		(u.Scheme == "https" || allowLocal && u.Scheme == "http" && slices.Contains([]string{"127.0.0.1", "localhost", "::1"}, u.Hostname()))
}

// Validate normalizes defaults and checks all deployment invariants across
// static apps and prepared enrollment targets.
func (cfg *Config) Validate() error {
	if !ValidTag(cfg.Env) || len(cfg.Apps)+len(cfg.Enrollment.Targets) == 0 || !SafeURL(cfg.Mast, true) {
		return ErrInvalid
	}
	all := slices.Concat(cfg.Apps, cfg.Enrollment.Targets)
	e := cfg.Enrollment
	if len(e.Targets) != 0 || e.AdminApp != "" || e.Role != "" {
		if len(e.Targets) == 0 || !ValidAppID(e.AdminApp) || !ValidTag(e.Role) {
			return ErrInvalid
		}
	}
	if !validInvitationKeys(all) {
		return ErrInvalid
	}
	for i := range all {
		a := &all[i]
		if a.AdminApp == "" {
			a.AdminApp = a.ID
		}
		if a.AdminRole == "" {
			a.AdminRole = "beacon_admin"
		}
		if a.SettingsRole == "" {
			a.SettingsRole = "beacon_settings"
		}
		if a.Attribution == "" {
			a.Attribution = "last"
		}
		if !ValidAppID(a.ID) || !ValidAppID(a.AdminApp) || !SafeURL(a.PublicURL, false) ||
			!strings.HasPrefix(a.MastKey, "mk_") || len(a.ConversionKey) < 32 ||
			!validRules(a.Destinations, a.Attribution, a.Events, a.Conversions) {
			return ErrInvalid
		}
		if e.AdminApp != "" && (e.AdminApp == a.ID || e.AdminApp == a.AdminApp && e.Role == a.AdminRole) {
			return ErrInvalid
		}
		for _, other := range all[:i] {
			if i >= len(cfg.Apps) {
				for _, secret := range a.WardWebhookSecrets {
					if slices.Contains(other.WardWebhookSecrets, secret) {
						return ErrInvalid
					}
				}
			}
			if other.ID == a.ID || other.ConversionKey == a.ConversionKey || other.MastKey == a.MastKey {
				return ErrInvalid
			}
		}
	}
	cfg.Enrollment.Targets = all[len(cfg.Apps):]
	cfg.Apps = all[:len(cfg.Apps):len(cfg.Apps)]
	return nil
}

// Profile finds an app by ID and reports whether it is a prepared enrollment target.
func (cfg Config) Profile(id string) (a App, prepared bool) {
	for _, a := range cfg.Apps {
		if a.ID == id {
			return a, false
		}
	}
	for _, a := range cfg.Enrollment.Targets {
		if a.ID == id {
			return a, true
		}
	}
	return App{}, false
}

// AllApps returns all configured static apps and prepared enrollment targets.
func (cfg Config) AllApps() []App {
	return slices.Concat(cfg.Apps, cfg.Enrollment.Targets)
}

// Audiences returns all Ward JWT audiences accepted by this deployment.
func (cfg Config) Audiences() []string {
	var audiences []string
	for _, a := range cfg.AllApps() {
		audiences = append(audiences, a.ID, a.AdminApp)
	}
	if cfg.Enrollment.AdminApp != "" {
		audiences = append(audiences, cfg.Enrollment.AdminApp)
	}
	return audiences
}

// ShortURL builds the public redirect URL for a link or share code.
func (a App) ShortURL(id string) string {
	return strings.TrimRight(a.PublicURL, "/") + "/r/" + id
}

// EventsVocabulary returns the ordered funnel event names configured for a.
func (a App) EventsVocabulary() []string {
	return slices.Concat([]string{"redirect"}, a.Events, []string{"login", "ward.user.created"}, a.Conversions)
}

// AllowsEvent reports whether event is permitted as an anonymous public event.
func (a App) AllowsEvent(event string) bool {
	return slices.Contains(a.Events, event)
}

// AllowsConversion reports whether event is permitted as a trusted server conversion.
func (a App) AllowsConversion(event string) bool {
	return slices.Contains(a.Conversions, event)
}

// AllowsDestination reports whether dst is in the app's destination allowlist.
func (a App) AllowsDestination(dst string) bool {
	return slices.Contains(a.Destinations, dst)
}

// CheckConversionKey verifies the Authorization header against the app's private conversion key.
func (a App) CheckConversionKey(authHeader string) bool {
	return subtle.ConstantTimeCompare([]byte(authHeader), []byte("Bearer "+a.ConversionKey)) == 1
}

// MatchesEnrollment reports whether a stored enrollment delegation matches a's current config.
func (a App) MatchesEnrollment(binding EnrollmentBinding) bool {
	return binding.AdminApp == a.AdminApp && binding.AdminRole == a.AdminRole
}
