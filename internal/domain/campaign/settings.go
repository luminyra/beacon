package campaign

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// DefaultWindowDays is the attribution window of an app that set none.
	DefaultWindowDays = 30
	// MaxWindowDays bounds the attribution window, and with it how long Beacon
	// keeps who followed a link.
	MaxWindowDays = 90
	// RetentionDays is the least time that touches are kept, however short the
	// window is, so that an outcome reported late still finds its touch. A
	// delivery this old is no longer sent: Mast would move it to a later day.
	RetentionDays = 30

	maxDestinations     = 50
	maxDestinationBytes = 2000
	maxEvents           = 50
)

const day = 24 * time.Hour

// Settings are the rules of an app that its operators change at run time. Until
// they save some, those of the deployment configuration hold.
type Settings struct {
	// Destinations are the only pages that links lead to.
	Destinations []string `json:"destinations"`
	// Attribution credits the first or the last eligible touch.
	Attribution string `json:"attribution"`
	// WindowDays is how long after a touch something counts for it.
	WindowDays int `json:"window_days"`
	// Events are what anyone may report, and Conversions what only the app's
	// backend may.
	Events      []string `json:"events"`
	Conversions []string `json:"conversions"`
}

// SavedSettings are Settings that an operator saved.
type SavedSettings struct {
	Settings
	// Revision counts the saves.
	Revision  int64
	UpdatedBy string
	UpdatedAt time.Time
}

// SettingsChange records one save of an app's settings.
type SettingsChange struct {
	Revision  int64     `json:"revision"`
	Actor     string    `json:"actor"`
	ChangedAt time.Time `json:"changed_at"`
	Before    Settings  `json:"before"`
	After     Settings  `json:"after"`
}

// ErrDestinationInUse refuses to take a destination away from a campaign that
// runs or is about to.
var ErrDestinationInUse = errors.New("destination in use by an active campaign")

// DestinationInUseError names campaigns that keep a destination.
type DestinationInUseError struct {
	Campaigns []Campaign
}

func (e *DestinationInUseError) Error() string { return ErrDestinationInUse.Error() }

func (e *DestinationInUseError) Unwrap() error { return ErrDestinationInUse }

// Settings returns the rules that hold for a.
func (a App) Settings() Settings {
	return Settings{
		Destinations: a.Destinations, Attribution: a.Attribution, WindowDays: cmp.Or(a.WindowDays, DefaultWindowDays),
		Events: a.Events, Conversions: a.Conversions,
	}.Normalized()
}

// WithSettings returns a with s in place of its configured rules.
func (a App) WithSettings(s Settings) App {
	a.Destinations, a.Attribution, a.WindowDays = s.Destinations, s.Attribution, s.WindowDays
	a.Events, a.Conversions = s.Events, s.Conversions
	return a
}

// Window is how long after a touch something counts for it.
func (a App) Window() time.Duration {
	return time.Duration(cmp.Or(a.WindowDays, DefaultWindowDays)) * day
}

// Retention is how long a's touches are kept.
func (a App) Retention() time.Duration { return max(a.Window(), RetentionDays*day) }

// Normalized returns s without repeated entries, and with empty lists in place
// of missing ones.
func (s Settings) Normalized() Settings {
	s.Destinations, s.Events, s.Conversions = distinct(s.Destinations), distinct(s.Events), distinct(s.Conversions)
	return s
}

func distinct(all []string) []string {
	out := make([]string, 0, len(all))
	for _, s := range all {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// Validate checks settings that are saved at run time: by the rules of the
// deployment configuration, and within bounds.
func (s Settings) Validate() error {
	if !validRules(s.Destinations, s.Attribution, s.Events, s.Conversions) ||
		s.WindowDays < 1 || s.WindowDays > MaxWindowDays ||
		len(s.Destinations) > maxDestinations || len(s.Events) > maxEvents || len(s.Conversions) > maxEvents {
		return ErrInvalid
	}
	for _, dst := range s.Destinations {
		if len(dst) > maxDestinationBytes || !utf8.ValidString(dst) || strings.ContainsFunc(dst, unicode.IsSpace) {
			return ErrInvalid
		}
	}
	return nil
}

// Removed returns the destinations of s that next lacks.
func (s Settings) Removed(next Settings) []string {
	var gone []string
	for _, dst := range s.Destinations {
		if !slices.Contains(next.Destinations, dst) {
			gone = append(gone, dst)
		}
	}
	return gone
}

// validRules checks what the deployment configuration and saved settings have
// in common.
func validRules(destinations []string, attribution string, events, conversions []string) bool {
	if len(destinations) == 0 || attribution != "last" && attribution != "first" {
		return false
	}
	for _, dst := range destinations {
		if !SafeURL(dst, false) {
			return false
		}
	}
	for _, n := range slices.Concat(events, conversions) {
		if !ValidEventName(n) || n == "redirect" || n == "login" || slices.Contains(events, n) && slices.Contains(conversions, n) {
			return false
		}
	}
	return true
}
