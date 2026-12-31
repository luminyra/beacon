package campaign

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// ResourceKind identifies one of the four Beacon catalog entity types.
type ResourceKind string

const (
	KindCampaigns  ResourceKind = "campaigns"
	KindChannels   ResourceKind = "channels"
	KindPlacements ResourceKind = "placements"
	KindLinks      ResourceKind = "links"
)

// ValidKind reports whether kind is a supported catalog resource kind.
func ValidKind(kind ResourceKind) bool {
	return kind == KindCampaigns || kind == KindChannels || kind == KindPlacements || kind == KindLinks
}

// Resource holds the common identity and display name of catalog entities.
type Resource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Revision names the saved state that a catalog read returned. A save that
	// carries one is refused when another save came in between. It is not
	// stored with the resource.
	Revision string `json:"revision,omitempty"`
}

// Channel represents a marketing distribution channel.
type Channel = Resource

// Placement represents a specific placement within a channel.
type Placement struct {
	Resource
	Channel string `json:"channel"`
}

// Campaign represents a promotional campaign targeting an allowed destination.
type Campaign struct {
	Resource
	Goal        string `json:"goal"`
	Destination string `json:"destination"`
	Status      string `json:"status"`
	StartsAt    string `json:"starts_at"`
	EndsAt      string `json:"ends_at"`
}

// Link represents a short link binding a campaign and a placement.
type Link struct {
	Resource
	Campaign  string `json:"campaign"`
	Placement string `json:"placement"`
	Status    string `json:"status"`
	ExpiresAt string `json:"expires_at"`
	Shareable bool   `json:"shareable"`
	Code      string `json:"code"`
	URL       string `json:"url"`
}

// ExistingResource captures the immutable/lifecycle fields of a stored resource
// before an update.
type ExistingResource struct {
	Status    string `json:"status"`
	Channel   string `json:"channel"`
	Campaign  string `json:"campaign"`
	Placement string `json:"placement"`
	Revision  string `json:"revision"`
}

// ResolvedTarget is a fully resolved short link or personal referral share.
type ResolvedTarget struct {
	App       App
	Link      Link
	Campaign  Campaign
	Placement Placement
	Inviter   string
}

// CatalogSummary holds aggregate resource counts for an app and environment.
type CatalogSummary struct {
	Campaigns         int `json:"campaigns"`
	Channels          int `json:"channels"`
	Placements        int `json:"placements"`
	Links             int `json:"links"`
	EligibleCampaigns int `json:"eligible_campaigns"`
}

// CatalogState holds the full catalog snapshot grouped by resource kind.
type CatalogState struct {
	Campaigns  []json.RawMessage `json:"campaigns"`
	Channels   []json.RawMessage `json:"channels"`
	Placements []json.RawMessage `json:"placements"`
	Links      []json.RawMessage `json:"links"`
}

// NewCatalogState returns an initialized CatalogState with non-nil empty slices.
func NewCatalogState() CatalogState {
	return CatalogState{
		Campaigns:  []json.RawMessage{},
		Channels:   []json.RawMessage{},
		Placements: []json.RawMessage{},
		Links:      []json.RawMessage{},
	}
}

// ValidStatusTransition enforces Beacon's lifecycle rule: active/paused are
// reversible, while revoked is terminal.
func ValidStatusTransition(current, old string) bool {
	return old != "revoked" && slices.Contains([]string{"active", "paused", "revoked"}, current)
}

// ParsePeriod parses optional RFC3339 start and end bounds and ensures end > start.
func ParsePeriod(start, end string) (time.Time, time.Time, bool) {
	var from, to time.Time
	var err error
	if start != "" {
		from, err = time.Parse(time.RFC3339, start)
		if err != nil {
			return from, to, false
		}
	}
	if end != "" {
		to, err = time.Parse(time.RFC3339, end)
		if err != nil || !to.After(from) {
			return from, to, false
		}
	}
	return from, to, true
}

// IsLive reports whether an entity with status and optional [start, end) window
// is active at now.
func IsLive(status, start, end string, now time.Time) bool {
	from, to, ok := ParsePeriod(start, end)
	return status == "active" && ok && !from.After(now) && (end == "" || now.Before(to))
}

// NormalizeName trims whitespace and validates resource name length bounds.
func NormalizeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 200 {
		return "", ErrInvalid
	}
	return name, nil
}

// ValidateForSave normalizes and validates a channel for creation or update.
func (ch *Channel) ValidateForSave() error {
	name, err := NormalizeName(ch.Name)
	if err != nil {
		return err
	}
	ch.Name = name
	return nil
}

// ValidateForSave normalizes and validates a placement against immutability rules.
func (p *Placement) ValidateForSave(isCreate bool, existing ExistingResource) error {
	name, err := NormalizeName(p.Name)
	if err != nil {
		return err
	}
	p.Name = name
	if !isCreate && p.Channel != existing.Channel {
		return ErrInvalid
	}
	return nil
}

// ValidateForSave normalizes and validates a campaign against app allowlist and lifecycle rules.
func (c *Campaign) ValidateForSave(app App, existing ExistingResource) error {
	name, err := NormalizeName(c.Name)
	if err != nil {
		return err
	}
	c.Name = name
	if len(c.Goal) > 500 {
		return ErrInvalid
	}
	if _, _, ok := ParsePeriod(c.StartsAt, c.EndsAt); !ok || !ValidStatusTransition(c.Status, existing.Status) || !app.AllowsDestination(c.Destination) {
		return ErrInvalid
	}
	return nil
}

// ValidateForSave normalizes and validates a link against lifecycle and immutability rules.
func (l *Link) ValidateForSave(isCreate bool, existing ExistingResource) error {
	name, err := NormalizeName(l.Name)
	if err != nil {
		return err
	}
	l.Name = name
	if _, _, ok := ParsePeriod("", l.ExpiresAt); !ok || !ValidStatusTransition(l.Status, existing.Status) {
		return ErrInvalid
	}
	if !isCreate && (l.Campaign != existing.Campaign || l.Placement != existing.Placement) {
		return ErrInvalid
	}
	return nil
}

// IsResolvableAt reports whether the target may serve redirects at now.
func (t ResolvedTarget) IsResolvableAt(now time.Time) bool {
	return IsLive(t.Campaign.Status, t.Campaign.StartsAt, t.Campaign.EndsAt, now) &&
		IsLive(t.Link.Status, "", t.Link.ExpiresAt, now) &&
		t.App.AllowsDestination(t.Campaign.Destination) &&
		(t.Inviter == "" || t.Link.Shareable)
}

// VisitDimensions builds the analytics dimension map for a redirect visit.
func (t ResolvedTarget) VisitDimensions() map[string]string {
	dims := map[string]string{
		"campaign":  t.Campaign.ID,
		"placement": t.Placement.ID,
		"channel":   t.Placement.Channel,
		"link":      t.Link.ID,
	}
	if t.Inviter != "" {
		dims["referral"] = "true"
	}
	return dims
}

// RedirectURL builds the final destination URL, appending ?bc=<touch> when recorded.
func (t ResolvedTarget) RedirectURL(touch string) string {
	if touch == "" {
		return t.Campaign.Destination
	}
	return t.Campaign.Destination + "?bc=" + touch
}

// HydrateBody injects derived fields (such as public short URL for links) into
// a stored JSON resource body.
func (a App) HydrateBody(kind ResourceKind, body json.RawMessage) (json.RawMessage, error) {
	if kind != KindLinks {
		return body, nil
	}
	var l Link
	if err := json.Unmarshal(body, &l); err != nil {
		return nil, err
	}
	l.URL = a.ShortURL(l.ID)
	return json.Marshal(l)
}
