package campaign

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// CatalogQueryParams carries raw string query parameters for catalog pagination.
type CatalogQueryParams struct {
	Kind      string
	Query     string
	ID        string
	Campaign  string
	Channel   string
	Placement string
	Active    string
	Eligible  string
	Limit     string
	Cursor    string
}

// CatalogFilter is a validated catalog scope and predicate specification.
type CatalogFilter struct {
	App       string
	Env       string
	Kind      ResourceKind
	Query     string
	ID        string
	Campaign  string
	Channel   string
	Placement string
	Eligible  bool
	Active    bool
}

// CatalogCursor is a keyset pagination cursor bound to a CatalogFilter scope.
type CatalogCursor struct {
	Created time.Time `json:"t"`
	ID      string    `json:"i"`
	Scope   string    `json:"s"`
}

// CatalogRelated carries the referenced parent entities for items on a page.
type CatalogRelated struct {
	Campaigns  []Campaign  `json:"campaigns"`
	Placements []Placement `json:"placements"`
	Channels   []Channel   `json:"channels"`
}

// CatalogPage is one paginated catalog response.
type CatalogPage struct {
	Items       []json.RawMessage `json:"items"`
	Next        string            `json:"next_cursor,omitempty"`
	ActiveCount *int              `json:"active_count,omitempty"`
	Related     CatalogRelated    `json:"related"`
}

// NewCatalogPage initializes a CatalogPage with non-nil empty slices.
func NewCatalogPage() CatalogPage {
	return CatalogPage{
		Items: []json.RawMessage{},
		Related: CatalogRelated{
			Campaigns:  []Campaign{},
			Placements: []Placement{},
			Channels:   []Channel{},
		},
	}
}

// ScopeHash computes a deterministic hash tying a cursor to the exact filter scope.
func (f CatalogFilter) ScopeHash() string {
	b, _ := json.Marshal(f)
	sum := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Encode serializes c into an opaque URL-safe cursor token.
func (c CatalogCursor) Encode() (string, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ParseCatalogQuery validates raw catalog parameters and decodes any pagination cursor.
func ParseCatalogQuery(p CatalogQueryParams, app, env string) (CatalogFilter, int, CatalogCursor, error) {
	f := CatalogFilter{
		App:       app,
		Env:       env,
		Kind:      ResourceKind(p.Kind),
		Query:     strings.TrimSpace(p.Query),
		ID:        p.ID,
		Campaign:  p.Campaign,
		Channel:   p.Channel,
		Placement: p.Placement,
	}
	var c CatalogCursor
	if !ValidKind(f.Kind) || !validCatalogText(f.Query, 512) {
		return f, 0, c, ErrInvalid
	}
	for _, v := range []string{f.ID, f.Campaign, f.Channel, f.Placement} {
		if !validCatalogText(v, 200) {
			return f, 0, c, ErrInvalid
		}
	}
	for _, v := range []string{p.Active, p.Eligible} {
		if v != "" && v != "true" && v != "false" {
			return f, 0, c, ErrInvalid
		}
	}
	f.Active, f.Eligible = p.Active == "true", p.Eligible == "true"
	if (f.Eligible && f.Kind != KindCampaigns) ||
		((f.Active || f.Campaign != "" || f.Placement != "") && f.Kind != KindLinks) ||
		(f.Channel != "" && f.Kind != KindPlacements && f.Kind != KindLinks) {
		return f, 0, c, ErrInvalid
	}
	limit := 20
	if p.Limit != "" {
		n, err := strconv.Atoi(p.Limit)
		if err != nil || n < 1 || n > 100 {
			return f, 0, c, ErrInvalid
		}
		limit = n
	}
	if p.Cursor != "" {
		if len(p.Cursor) > 1024 {
			return f, 0, c, ErrInvalid
		}
		b, err := base64.RawURLEncoding.DecodeString(p.Cursor)
		if err != nil || json.Unmarshal(b, &c) != nil || c.Created.IsZero() || !ValidCode(c.ID) || c.Scope != f.ScopeHash() {
			return f, 0, c, ErrInvalid
		}
	}
	return f, limit, c, nil
}

func validCatalogText(s string, max int) bool {
	return len(s) <= max && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}
