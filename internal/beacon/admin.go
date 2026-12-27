package beacon

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
)

type Resource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Channel = Resource
type Placement struct {
	Resource
	Channel string `json:"channel"`
}

type Campaign struct {
	Resource
	Goal        string `json:"goal"`
	Destination string `json:"destination"`
	Status      string `json:"status"`
	StartsAt    string `json:"starts_at"`
	EndsAt      string `json:"ends_at"`
}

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

func (a App) short(id string) string { return strings.TrimRight(a.PublicURL, "/") + "/r/" + id }
func validStatus(current, old string) bool {
	return old != "revoked" && slices.Contains([]string{"active", "paused", "revoked"}, current)
}

func period(start, end string) (time.Time, time.Time, bool) {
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

func live(status, start, end string, now time.Time) bool {
	from, to, ok := period(start, end)
	return status == "active" && ok && !from.After(now) && (end == "" || now.Before(to))
}

func (s *Service) admin(w http.ResponseWriter, r *http.Request) error {
	id, err := s.verify(r)
	if err != nil {
		return err
	}
	var apps []string
	for _, a := range s.cfg.Apps {
		if id.AppID == a.AdminApp && id.HasRole(a.AdminRole) {
			apps = append(apps, a.ID)
		}
	}
	if len(apps) == 0 {
		return denied
	}
	q := r.URL.Query()
	selected := q.Get("app_id")
	operator := r.URL.Path == "/v1/admin/operator"
	if operator && selected == "" {
		selected = apps[0]
	}
	if !slices.Contains(apps, selected) {
		return denied
	}
	a, _ := s.app(selected)
	if operator {
		events := slices.Concat([]string{"redirect"}, a.Events, []string{"login", "ward.user.created"}, a.Conversions)
		return respond(w, 200, map[string]any{
			"id": id.UserID, "apps": apps, "destinations": a.Destinations,
			"env": s.cfg.Env, "attribution": a.Attribution, "events": events,
		})
	}
	if q.Get("env") != s.cfg.Env {
		return denied
	}
	switch r.URL.Path {
	case "/v1/admin/state":
		if r.Method != http.MethodGet {
			return invalid
		}
		return s.state(w, r, a)
	case "/v1/admin/funnel":
		return s.funnel(w, r, a)
	}
	return s.save(w, r, a, id.UserID)
}

func (s *Service) state(w http.ResponseWriter, r *http.Request, a App) error {
	rows, err := s.db.Query(r.Context(), `SELECT kind,body FROM beacon_resources WHERE app=$1 AND env=$2 ORDER BY created_at,id`, a.ID, s.cfg.Env)
	if err != nil {
		return err
	}
	defer rows.Close()
	result := map[string][]json.RawMessage{"campaigns": {}, "channels": {}, "placements": {}, "links": {}}
	for rows.Next() {
		var kind string
		var body json.RawMessage
		if err = rows.Scan(&kind, &body); err != nil {
			return err
		}
		if kind == "links" {
			var l Link
			if err = json.Unmarshal(body, &l); err != nil {
				return err
			}
			l.URL = a.short(l.ID)
			body, _ = json.Marshal(l)
		}
		result[kind] = append(result[kind], body)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return respond(w, 200, result)
}

func (s *Service) save(w http.ResponseWriter, r *http.Request, a App, actor string) error {
	ctx := r.Context()
	kind := r.PathValue("action")
	var c Campaign
	var p Placement
	var l Link
	var ch Channel
	var item any
	var meta *Resource
	switch kind {
	case "campaigns":
		item, meta = &c, &c.Resource
	case "channels":
		item, meta = &ch, &ch
	case "placements":
		item, meta = &p, &p.Resource
	case "links":
		item, meta = &l, &l.Resource
	default:
		return missing
	}
	if read(r, item) != nil {
		return invalid
	}
	meta.Name = strings.TrimSpace(meta.Name)
	if meta.Name == "" || len(meta.Name) > 200 || len(c.Goal) > 500 {
		return invalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	get := func(k, id string, x any) error {
		return found(tx.QueryRow(ctx, `SELECT body FROM beacon_resources WHERE app=$1 AND env=$2 AND kind=$3 AND id=$4 FOR SHARE`, a.ID, s.cfg.Env, k, id).Scan(x))
	}
	create := meta.ID == ""
	var old struct{ Status, Channel, Campaign, Placement string }
	if create {
		meta.ID = code()
	} else {
		if err = tx.QueryRow(ctx, `SELECT body FROM beacon_resources WHERE app=$1 AND env=$2 AND kind=$3 AND id=$4 FOR UPDATE`, a.ID, s.cfg.Env, kind, meta.ID).Scan(&old); err != nil {
			return found(err)
		}
	}
	switch kind {
	case "campaigns":
		if _, _, ok := period(c.StartsAt, c.EndsAt); !ok || !validStatus(c.Status, old.Status) || !slices.Contains(a.Destinations, c.Destination) {
			return invalid
		}
	case "placements":
		if !create && p.Channel != old.Channel {
			return invalid
		}
		if err = get("channels", p.Channel, &ch); err != nil {
			return err
		}
	case "links":
		if _, _, ok := period("", l.ExpiresAt); !ok || !validStatus(l.Status, old.Status) {
			return invalid
		}
		if !create && (l.Campaign != old.Campaign || l.Placement != old.Placement) {
			return invalid
		}
		if err = get("campaigns", l.Campaign, &c); err != nil {
			return err
		}
		if err = get("placements", l.Placement, &p); err != nil {
			return err
		}
		l.Code, l.URL = l.ID, a.short(l.ID)
	}
	if create {
		_, err = tx.Exec(ctx, `INSERT INTO beacon_resources(app,env,kind,id,body,creator,editor) VALUES ($1,$2,$3,$4,$5,$6,$6)`, a.ID, s.cfg.Env, kind, meta.ID, item, actor)
	} else {
		_, err = tx.Exec(ctx, `UPDATE beacon_resources SET body=$1,editor=$2,updated_at=clock_timestamp() WHERE id=$3 AND app=$4 AND env=$5`, item, actor, meta.ID, a.ID, s.cfg.Env)
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	return respond(w, 200, item)
}

type target struct {
	app       App
	link      Link
	campaign  Campaign
	placement Placement
	inviter   string
}

func (s *Service) resolve(ctx context.Context, key string) (target, error) {
	var t target
	if !codePattern.MatchString(key) {
		return t, missing
	}
	var app string
	err := s.db.QueryRow(ctx, `SELECT l.app,l.body,c.body,p.body,coalesce(r.inviter,'')
 FROM beacon_resources l JOIN beacon_resources c ON c.id=l.body->>'campaign' AND c.app=l.app AND c.env=l.env AND c.kind='campaigns'
 JOIN beacon_resources p ON p.id=l.body->>'placement' AND p.app=l.app AND p.env=l.env AND p.kind='placements'
 LEFT JOIN beacon_shares r ON r.code=$1 AND r.link=l.id
 WHERE l.id=coalesce((SELECT link FROM beacon_shares WHERE code=$1),$1) AND l.env=$2 AND l.kind='links'`, key, s.cfg.Env).Scan(&app, &t.link, &t.campaign, &t.placement, &t.inviter)
	if err != nil {
		return t, found(err)
	}
	t.app, err = s.app(app)
	now := time.Now()
	if err != nil || !live(t.campaign.Status, t.campaign.StartsAt, t.campaign.EndsAt, now) || !live(t.link.Status, "", t.link.ExpiresAt, now) ||
		!slices.Contains(t.app.Destinations, t.campaign.Destination) || t.inviter != "" && !t.link.Shareable {
		return t, missing
	}
	return t, nil
}
