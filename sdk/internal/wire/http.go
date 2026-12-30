// Package wire implements shared Beacon endpoint and redirect policy.
package wire

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var id = regexp.MustCompile("^[A-Za-z0-9_-]{1,100}$")

func ValidID(s string) bool { return id.MatchString(s) }

func ValidBase(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(s, "?#\\") {
		return false
	}
	host := u.Hostname()
	return u.Scheme == "https" || u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1")
}

// Client copies the transport settings, never following redirects with user
// credentials or replaying private JSON request bodies at a new destination.
func Client(src *http.Client, timeout time.Duration) *http.Client {
	var c http.Client
	if src != nil {
		c = *src
	}
	if timeout > 0 {
		c.Timeout = timeout
	} else if c.Timeout <= 0 {
		c.Timeout = 5 * time.Second
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}
