package campaign

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSettingsOfAnAppThatSavedNone(t *testing.T) {
	a := validApp("demo", "a")
	a.Attribution = "last"
	s := a.Settings()
	if s.WindowDays != 30 || !slices.Equal(s.Destinations, a.Destinations) || s.Validate() != nil {
		t.Fatalf("got %+v", s)
	}
	if a.Window() != 720*time.Hour || a.Retention() != 720*time.Hour {
		t.Fatalf("window %v, retention %v", a.Window(), a.Retention())
	}
	a = a.WithSettings(Settings{Destinations: s.Destinations, Attribution: "first", WindowDays: 7})
	if a.Window() != 168*time.Hour || a.Retention() != 720*time.Hour || a.AllowsEvent("landing") || a.Settings().Events == nil {
		t.Fatalf("got %+v", a)
	}
	if a.WindowDays = MaxWindowDays; a.Retention() != a.Window() {
		t.Fatalf("a window of %v keeps touches for %v", a.Window(), a.Retention())
	}
}

func TestSettingsValidate(t *testing.T) {
	valid := func() Settings {
		return Settings{Destinations: []string{"https://www.example.org/"}, Attribution: "last", WindowDays: 30, Events: []string{"landing"}, Conversions: []string{"paid"}}
	}
	for name, change := range map[string]func(*Settings){
		"no destination":       func(s *Settings) { s.Destinations = nil },
		"plain http":           func(s *Settings) { s.Destinations = []string{"http://www.example.org/"} },
		"loopback":             func(s *Settings) { s.Destinations = []string{"http://localhost/"} },
		"query":                func(s *Settings) { s.Destinations = []string{"https://www.example.org/?next=x"} },
		"fragment":             func(s *Settings) { s.Destinations = []string{"https://www.example.org/#x"} },
		"credentials":          func(s *Settings) { s.Destinations = []string{"https://user@www.example.org/"} },
		"backslash":            func(s *Settings) { s.Destinations = []string{`https://www.example.org\\evil`} },
		"no scheme":            func(s *Settings) { s.Destinations = []string{"//www.example.org/"} },
		"space":                func(s *Settings) { s.Destinations = []string{"https://www.example.org/a b"} },
		"long":                 func(s *Settings) { s.Destinations = []string{"https://www.example.org/" + strings.Repeat("x", 2000)} },
		"too many":             func(s *Settings) { s.Destinations = slices.Repeat(s.Destinations, 51) },
		"attribution":          func(s *Settings) { s.Attribution = "" },
		"no window":            func(s *Settings) { s.WindowDays = 0 },
		"long window":          func(s *Settings) { s.WindowDays = 91 },
		"reserved event":       func(s *Settings) { s.Events = []string{"redirect"} },
		"public and trusted":   func(s *Settings) { s.Events = []string{"paid"} },
		"malformed conversion": func(s *Settings) { s.Conversions = []string{"Paid!"} },
		"many events": func(s *Settings) {
			s.Events = nil
			for i := range 51 {
				s.Events = append(s.Events, fmt.Sprintf("e%d", i))
			}
		},
	} {
		s := valid()
		change(&s)
		if s.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, days := range []int{1, MaxWindowDays} {
		if s := valid(); true {
			s.WindowDays = days
			if err := s.Validate(); err != nil {
				t.Errorf("%d days: %v", days, err)
			}
		}
	}
	s := valid()
	s.Destinations = append(s.Destinations, "https://a.test/", "https://a.test/")
	if s = s.Normalized(); len(s.Destinations) != 2 {
		t.Errorf("repeated: %v", s.Destinations)
	}
	if gone := s.Removed(valid()); !slices.Equal(gone, []string{"https://a.test/"}) {
		t.Errorf("removed: %v", gone)
	}
}

func TestConfigures(t *testing.T) {
	a := App{AdminApp: "ops", AdminRole: "beacon_admin", SettingsRole: "beacon_settings"}
	both := []string{"beacon_admin", "beacon_settings"}
	if !Configures(Identity{AppID: "ops", UserID: "u", Roles: both}, a) {
		t.Fatal("refused")
	}
	for name, id := range map[string]Identity{
		"manager only":     {AppID: "ops", UserID: "u", Roles: both[:1]},
		"settings only":    {AppID: "ops", UserID: "u", Roles: both[1:]},
		"another audience": {AppID: "shop", UserID: "u", Roles: both},
		"machine":          {AppID: "ops", UserID: "u", Roles: both, Machine: true},
	} {
		if Configures(id, a) {
			t.Errorf("%s may change settings", name)
		}
	}
}
