package persistence

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/luminyra/beacon/internal/domain/campaign"
)

const catalogFrom = ` FROM beacon_resources r
 LEFT JOIN beacon_resources p ON r.kind='links' AND p.kind='placements' AND p.app=r.app AND p.env=r.env AND p.id=r.body->>'placement'
 LEFT JOIN beacon_resources c ON r.kind='links' AND c.kind='campaigns' AND c.app=r.app AND c.env=r.env AND c.id=r.body->>'campaign'
 LEFT JOIN beacon_resources ch ON ch.kind='channels' AND ch.app=r.app AND ch.env=r.env AND ch.id=CASE r.kind WHEN 'placements' THEN r.body->>'channel' WHEN 'links' THEN p.body->>'channel' END
 WHERE r.app=@app AND r.env=@env AND r.kind=@kind`

// Match the time boundaries enforced by redirect resolution, including scheduled starts.
const activeLink = ` AND r.body->>'status'='active' AND c.body->>'status'='active'
 AND coalesce(nullif(r.body->>'expires_at','')::timestamptz, 'infinity') > now()
 AND coalesce(nullif(c.body->>'starts_at','')::timestamptz, '-infinity') <= now()
 AND coalesce(nullif(c.body->>'ends_at','')::timestamptz, 'infinity') > now()`

// bodyWithRevision is a resource as clients read it. The time of the last save,
// in microseconds, names its revision.
const bodyWithRevision = `r.body || jsonb_build_object('revision', (extract(epoch FROM r.updated_at)*1000000)::bigint::text)`

func catalogPredicate(f campaign.CatalogFilter) (string, pgx.NamedArgs) {
	sql := catalogFrom
	args := pgx.NamedArgs{"app": f.App, "env": f.Env, "kind": string(f.Kind)}
	if f.Query != "" {
		sql += ` AND (strpos(lower(r.id),lower(@q))>0 OR strpos(lower(r.body->>'name'),lower(@q))>0)`
		args["q"] = f.Query
	}
	if f.ID != "" {
		sql += " AND r.id=@id"
		args["id"] = f.ID
	}
	if f.Placement != "" {
		sql += " AND r.body->>'placement'=@placement"
		args["placement"] = f.Placement
	}
	if f.Campaign != "" {
		sql += " AND r.body->>'campaign'=@campaign"
		args["campaign"] = f.Campaign
	}
	if f.Channel != "" {
		sql += " AND ch.id=@channel"
		args["channel"] = f.Channel
	}
	if f.Eligible {
		sql += " AND r.body->>'status'<>'revoked'"
	}
	return sql, args
}

// State returns all resources for app and env ordered by creation time and ID.
func (s *Store) State(ctx context.Context, app campaign.App, env string) (campaign.CatalogState, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT kind,`+bodyWithRevision+` FROM beacon_resources r WHERE app=$1 AND env=$2 ORDER BY created_at,id`, app.ID, env)
	if err != nil {
		return campaign.CatalogState{}, err
	}
	defer rows.Close()

	state := campaign.NewCatalogState()
	for rows.Next() {
		var kind string
		var body json.RawMessage
		if err = rows.Scan(&kind, &body); err != nil {
			return campaign.CatalogState{}, err
		}
		k := campaign.ResourceKind(kind)
		body, err = app.HydrateBody(k, body)
		if err != nil {
			return campaign.CatalogState{}, err
		}
		switch k {
		case campaign.KindCampaigns:
			state.Campaigns = append(state.Campaigns, body)
		case campaign.KindChannels:
			state.Channels = append(state.Channels, body)
		case campaign.KindPlacements:
			state.Placements = append(state.Placements, body)
		case campaign.KindLinks:
			state.Links = append(state.Links, body)
		}
	}
	if err = rows.Err(); err != nil {
		return campaign.CatalogState{}, err
	}
	return state, nil
}

// Summary returns aggregate resource counts for appID and env.
func (s *Store) Summary(ctx context.Context, appID, env string) (campaign.CatalogSummary, error) {
	var v campaign.CatalogSummary
	err := s.db(ctx).QueryRow(ctx, `SELECT count(*) FILTER (WHERE kind='campaigns'),
 count(*) FILTER (WHERE kind='channels'), count(*) FILTER (WHERE kind='placements'),
 count(*) FILTER (WHERE kind='links'), count(*) FILTER (WHERE kind='campaigns' AND body->>'status'<>'revoked')
 FROM beacon_resources WHERE app=$1 AND env=$2`, appID, env).
		Scan(&v.Campaigns, &v.Channels, &v.Placements, &v.Links, &v.EligibleCampaigns)
	return v, err
}

// CatalogPage reads one paginated slice and matching active_count under a
// repeatable-read read-only transaction.
func (s *Store) CatalogPage(ctx context.Context, app campaign.App, filter campaign.CatalogFilter, limit int, cursor campaign.CatalogCursor) (campaign.CatalogPage, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return campaign.CatalogPage{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	page := campaign.NewCatalogPage()
	predicate, args := catalogPredicate(filter)
	if filter.Kind == campaign.KindLinks {
		var count int
		if err = tx.QueryRow(ctx, "SELECT count(*)"+predicate+activeLink, args).Scan(&count); err != nil {
			return campaign.CatalogPage{}, err
		}
		page.ActiveCount = &count
	}
	if filter.Active {
		predicate += activeLink
	}
	if cursor.ID != "" {
		predicate += " AND (r.created_at,r.id)>(@created,@after)"
		args["created"], args["after"] = cursor.Created, cursor.ID
	}
	args["limit"] = limit + 1
	rows, err := tx.Query(ctx, "SELECT r.created_at,r.id,"+bodyWithRevision+",c.body,p.body,ch.body"+predicate+" ORDER BY r.created_at,r.id LIMIT @limit", args)
	if err != nil {
		return campaign.CatalogPage{}, err
	}
	defer rows.Close()

	seen := map[string]bool{}
	var last campaign.CatalogCursor
	for rows.Next() {
		if len(page.Items) == limit {
			last.Scope = filter.ScopeHash()
			next, err := last.Encode()
			if err != nil {
				return campaign.CatalogPage{}, err
			}
			page.Next = next
			break
		}
		var body json.RawMessage
		var c *campaign.Campaign
		var p *campaign.Placement
		var ch *campaign.Channel
		if err = rows.Scan(&last.Created, &last.ID, &body, &c, &p, &ch); err != nil {
			return campaign.CatalogPage{}, err
		}
		body, err = app.HydrateBody(filter.Kind, body)
		if err != nil {
			return campaign.CatalogPage{}, err
		}
		page.Items = append(page.Items, body)
		if c != nil && !seen[c.ID] {
			page.Related.Campaigns = append(page.Related.Campaigns, *c)
			seen[c.ID] = true
		}
		if p != nil && !seen[p.ID] {
			page.Related.Placements = append(page.Related.Placements, *p)
			seen[p.ID] = true
		}
		if ch != nil && !seen[ch.ID] {
			page.Related.Channels = append(page.Related.Channels, *ch)
			seen[ch.ID] = true
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return campaign.CatalogPage{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return campaign.CatalogPage{}, err
	}
	return page, nil
}

// LockResourceForUpdate locks an existing resource row for update and returns its
// immutable fields and its revision.
func (s *Store) LockResourceForUpdate(ctx context.Context, appID, env string, kind campaign.ResourceKind, id string) (campaign.ExistingResource, error) {
	var old campaign.ExistingResource
	err := s.db(ctx).QueryRow(ctx, `SELECT `+bodyWithRevision+` FROM beacon_resources r WHERE app=$1 AND env=$2 AND kind=$3 AND id=$4 FOR UPDATE`, appID, env, string(kind), id).Scan(&old)
	return old, mapNotFound(err)
}

// LockResourceForShare verifies a referenced parent resource exists and acquires a share lock.
func (s *Store) LockResourceForShare(ctx context.Context, appID, env string, kind campaign.ResourceKind, id string) error {
	var body json.RawMessage
	err := s.db(ctx).QueryRow(ctx, `SELECT body FROM beacon_resources WHERE app=$1 AND env=$2 AND kind=$3 AND id=$4 FOR SHARE`, appID, env, string(kind), id).Scan(&body)
	return mapNotFound(err)
}

// InsertResource inserts a newly created catalog resource. Inserting the same
// one again changes nothing.
func (s *Store) InsertResource(ctx context.Context, appID, env string, kind campaign.ResourceKind, id, actor string, body any) error {
	tag, err := s.db(ctx).Exec(ctx, `INSERT INTO beacon_resources(app,env,kind,id,body,creator,editor) VALUES ($1,$2,$3,$4,$5,$6,$6) ON CONFLICT (id) DO NOTHING`,
		appID, env, string(kind), id, body, actor)
	if err != nil || tag.RowsAffected() == 1 {
		return err
	}
	var same bool
	err = s.db(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT FROM beacon_resources WHERE app=$1 AND env=$2 AND kind=$3 AND id=$4 AND body=$5)`,
		appID, env, string(kind), id, body).Scan(&same)
	if err == nil && !same {
		return campaign.ErrAlreadyCreated
	}
	return err
}

// UpdateResource updates an existing catalog resource body and editor metadata.
func (s *Store) UpdateResource(ctx context.Context, appID, env, id, actor string, body any) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE beacon_resources SET body=$1,editor=$2,updated_at=clock_timestamp() WHERE id=$3 AND app=$4 AND env=$5`,
		body, actor, id, appID, env)
	return err
}

// ResolveLink looks up a short link or personal referral share code in env.
func (s *Store) ResolveLink(ctx context.Context, env, key string) (string, campaign.Link, campaign.Campaign, campaign.Placement, string, error) {
	var appID, inviter string
	var link campaign.Link
	var camp campaign.Campaign
	var placement campaign.Placement
	err := s.db(ctx).QueryRow(ctx, `SELECT l.app,l.body,c.body,p.body,coalesce(r.inviter,'')
 FROM beacon_resources l JOIN beacon_resources c ON c.id=l.body->>'campaign' AND c.app=l.app AND c.env=l.env AND c.kind='campaigns'
 JOIN beacon_resources p ON p.id=l.body->>'placement' AND p.app=l.app AND p.env=l.env AND p.kind='placements'
 LEFT JOIN beacon_shares r ON r.code=$1 AND r.link=l.id
 WHERE l.id=coalesce((SELECT link FROM beacon_shares WHERE code=$1),$1) AND l.env=$2 AND l.kind='links'`, key, env).
		Scan(&appID, &link, &camp, &placement, &inviter)
	if err != nil {
		return "", link, camp, placement, "", mapNotFound(err)
	}
	return appID, link, camp, placement, inviter, nil
}
