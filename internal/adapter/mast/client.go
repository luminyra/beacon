// Package mast implements Beacon's outbound HTTP adapter to Mast analytics.
package mast

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/trans"
)

// Client sends funnel queries, identity aliases and attributed events to Mast.
type Client struct {
	baseURL string
	http    *http.Client
}

// NewClient creates a Mast HTTP client rooted at baseURL. If httpClient is nil,
// a 5-second non-redirecting client is used.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout:       5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    httpClient,
	}
}

// Funnel executes a Mast metrics:funnel request for app.
func (c *Client) Funnel(ctx context.Context, app campaign.App, q campaign.FunnelQuery) (campaign.FunnelResult, error) {
	var result *campaign.FunnelResult
	if err := c.post(ctx, app, "metrics:funnel", q, &result); err != nil {
		return campaign.FunnelResult{}, err
	}
	if result == nil {
		return campaign.FunnelResult{}, campaign.ErrDownstream
	}
	return *result, nil
}

// Deliver forwards a single attributed event to Mast, aliasing anonymous and
// subject identities first for login events.
func (c *Client) Deliver(ctx context.Context, app campaign.App, env string, d campaign.Delivery) error {
	if d.Name == "login" {
		var res struct{ Linked bool }
		if err := c.post(ctx, app, "identities:alias", map[string]string{
			"anonymousId": d.Anon,
			"subjectId":   d.Subject,
		}, &res); err != nil {
			return err
		}
		if !res.Linked {
			return campaign.ErrDownstream
		}
	}
	dims := maps.Clone(d.Dims)
	if dims == nil {
		dims = map[string]string{}
	}
	if d.Platform != "" {
		dims["platform"] = d.Platform
	}
	props, err := json.Marshal(dims)
	if err != nil {
		return err
	}
	item := map[string]any{
		"eventId":        "beacon:" + env + ":" + d.ID,
		"name":           d.Name,
		"env":            env,
		"source":         "beacon",
		"anonymousId":    d.Anon,
		"occurredAt":     d.Occurred,
		"propertiesJson": string(props),
	}
	if d.Name == "login" || strings.HasPrefix(d.ID, "fact:") {
		item["subjectId"] = d.Subject
	}
	var res struct{ Accepted, Deduplicated, Rejected int }
	if err := c.post(ctx, app, "events:ingest", map[string]any{"events": []any{item}}, &res); err != nil {
		return err
	}
	if res.Accepted+res.Deduplicated != 1 || res.Rejected != 0 {
		return campaign.ErrDownstream
	}
	return nil
}

func (c *Client) post(ctx context.Context, app campaign.App, path string, request, response any) error {
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	endpoint := c.baseURL + "/v1/apps/" + app.ID + "/" + path
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+app.MastKey)
	res, err := c.http.Do(r)
	if err != nil {
		return campaign.ErrDownstream
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusBadRequest {
		return campaign.ErrInvalid
	}
	body := trans.JSONBody{MaxBytes: 64 << 10}
	if res.StatusCode != http.StatusOK || body.Decode(res.Body, response) != nil {
		return campaign.ErrDownstream
	}
	return nil
}
