package campaign

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// AttributionWindow is the 30-day (720h) retention and attribution window for touches.
const AttributionWindow = 720 * time.Hour

// ShareLink is a stable personal referral link issued to an inviter.
type ShareLink struct {
	Code string `json:"code"`
	URL  string `json:"url"`
}

// Delivery is a queued analytics event leased for delivery to Mast.
type Delivery struct {
	ID       string
	Name     string
	Platform string
	Anon     string
	Subject  string
	Occurred time.Time
	Dims     map[string]string
}

// ConversionFact is a server-verified business outcome submitted by an app backend.
type ConversionFact struct {
	ID       string    `json:"id"`
	Subject  string    `json:"subject"`
	Event    string    `json:"event"`
	Occurred time.Time `json:"occurred_at"`
}

// Validate checks fact bounds, configured allowlist membership, and timestamp skew.
func (f ConversionFact) Validate(app App, now time.Time) error {
	if f.ID == "" || len(f.ID) > 256 || f.Subject == "" || len(f.Subject) > 128 ||
		!app.AllowsConversion(f.Event) || f.Occurred.IsZero() || f.Occurred.After(now.Add(time.Minute)) {
		return ErrInvalid
	}
	return nil
}

// DeliveryID computes the stable deduplication key for a business conversion fact.
func (f ConversionFact) DeliveryID() string {
	digest := sha256.Sum256([]byte(f.Event + "\x00" + f.ID))
	return "fact:" + hex.EncodeToString(digest[:])
}

// FunnelQuery specifies a Mast funnel report scoped to Beacon events.
type FunnelQuery struct {
	Campaign    string    `json:"campaign"`
	Referral    string    `json:"referral,omitempty"`
	Channel     string    `json:"channel"`
	Placement   string    `json:"placement"`
	Link        string    `json:"link"`
	Start       time.Time `json:"startTime"`
	End         time.Time `json:"endTime"`
	Steps       []string  `json:"steps"`
	Env         string    `json:"env"`
	Source      string    `json:"source"`
	Attribution string    `json:"attribution"`
}

// FunnelStep is one ordered step count returned by Mast.
type FunnelStep struct {
	Name    string `json:"name"`
	Count   int64  `json:"count"`
	Unique  int64  `json:"unique"`
	Reached int64  `json:"reached"`
}

// FunnelResult is the Mast funnel report payload.
type FunnelResult struct {
	Steps []FunnelStep `json:"steps"`
}
