package beacon

import (
	"context"
	"net/http"
	"net/url"
)

type Channel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Placement struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Channel string `json:"channel"`
}

type Campaign struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Goal        string `json:"goal"`
	Destination string `json:"destination"`
	Status      string `json:"status"`
	StartsAt    string `json:"starts_at"`
	EndsAt      string `json:"ends_at"`
}

type Link struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Campaign  string `json:"campaign"`
	Placement string `json:"placement"`
	Status    string `json:"status"`
	ExpiresAt string `json:"expires_at"`
	Shareable bool   `json:"shareable"`
	Code      string `json:"code"`
	URL       string `json:"url"`
}

type CatalogSummary struct {
	Campaigns         int `json:"campaigns"`
	Channels          int `json:"channels"`
	Placements        int `json:"placements"`
	Links             int `json:"links"`
	EligibleCampaigns int `json:"eligible_campaigns"`
}

type CatalogState struct {
	Campaigns  []Campaign  `json:"campaigns"`
	Channels   []Channel   `json:"channels"`
	Placements []Placement `json:"placements"`
	Links      []Link      `json:"links"`
}

type CatalogRelated struct {
	Campaigns  []Campaign  `json:"campaigns"`
	Placements []Placement `json:"placements"`
	Channels   []Channel   `json:"channels"`
}

type CatalogPage[T any] struct {
	Items       []T            `json:"items"`
	NextCursor  string         `json:"next_cursor"`
	ActiveCount *int           `json:"active_count"`
	Related     CatalogRelated `json:"related"`
}

// CatalogFilter is scoped to one resource kind. Eligible filters campaigns,
// Channel filters placements and links, Active, Campaign and Placement filter links.
type CatalogFilter struct {
	Query, ID                    string
	Campaign, Channel, Placement string
	Active, Eligible             bool
	Limit                        int
	Cursor                       string
}

func (f CatalogFilter) query(kind string) url.Values {
	q := pageQuery(f.Limit, f.Cursor)
	q.Set("kind", kind)
	for key, value := range map[string]string{"q": f.Query, "id": f.ID, "campaign": f.Campaign, "channel": f.Channel, "placement": f.Placement} {
		if value != "" {
			q.Set(key, value)
		}
	}
	if f.Active {
		q.Set("active", "true")
	}
	if f.Eligible {
		q.Set("eligible", "true")
	}
	return q
}

// State reads the whole catalog. Prefer the paginated methods for large catalogs.
func (c *Client) State(ctx context.Context) (CatalogState, error) {
	return admin[CatalogState](ctx, c, http.MethodGet, "state", nil, nil)
}

func (c *Client) Summary(ctx context.Context) (CatalogSummary, error) {
	return admin[CatalogSummary](ctx, c, http.MethodGet, "summary", nil, nil)
}

func (c *Client) Channels(ctx context.Context, f CatalogFilter) (CatalogPage[Channel], error) {
	return admin[CatalogPage[Channel]](ctx, c, http.MethodGet, "catalog", f.query("channels"), nil)
}

func (c *Client) Placements(ctx context.Context, f CatalogFilter) (CatalogPage[Placement], error) {
	return admin[CatalogPage[Placement]](ctx, c, http.MethodGet, "catalog", f.query("placements"), nil)
}

func (c *Client) Campaigns(ctx context.Context, f CatalogFilter) (CatalogPage[Campaign], error) {
	return admin[CatalogPage[Campaign]](ctx, c, http.MethodGet, "catalog", f.query("campaigns"), nil)
}

func (c *Client) Links(ctx context.Context, f CatalogFilter) (CatalogPage[Link], error) {
	return admin[CatalogPage[Link]](ctx, c, http.MethodGet, "catalog", f.query("links"), nil)
}

func (c *Client) SaveChannel(ctx context.Context, in Channel) (Channel, error) {
	return admin[Channel](ctx, c, http.MethodPost, "channels", nil, in)
}

func (c *Client) SavePlacement(ctx context.Context, in Placement) (Placement, error) {
	return admin[Placement](ctx, c, http.MethodPost, "placements", nil, in)
}

func (c *Client) SaveCampaign(ctx context.Context, in Campaign) (Campaign, error) {
	return admin[Campaign](ctx, c, http.MethodPost, "campaigns", nil, in)
}

func (c *Client) SaveLink(ctx context.Context, in Link) (Link, error) {
	return admin[Link](ctx, c, http.MethodPost, "links", nil, in)
}
