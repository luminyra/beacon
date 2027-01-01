package persistence

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/luminyra/beacon/internal/domain/campaign"
)

// Settings reads what operators saved for appID, and false when they saved
// nothing.
func (s *Store) Settings(ctx context.Context, appID, env string) (campaign.SavedSettings, bool, error) {
	var out campaign.SavedSettings
	err := s.db(ctx).QueryRow(ctx, `SELECT body,revision,editor,updated_at FROM beacon_settings WHERE app=$1 AND env=$2`, appID, env).
		Scan(&out.Settings, &out.Revision, &out.UpdatedBy, &out.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return campaign.SavedSettings{}, false, nil
	}
	return out, err == nil, err
}

// LockSettings holds the settings of appID until the transaction ends: for a
// change, or else shared, so that they stay as they are meanwhile. The lock is
// not one of a row, as an app that saved nothing has none.
func (s *Store) LockSettings(ctx context.Context, appID, env string, change bool) error {
	lock := "pg_advisory_xact_lock_shared"
	if change {
		lock = "pg_advisory_xact_lock"
	}
	_, err := s.db(ctx).Exec(ctx, `SELECT `+lock+`(hashtextextended('beacon settings '||$1::text||' '||$2::text,0))`, appID, env)
	return err
}

// SaveSettings stores the settings of a change and records it. The caller holds
// the lock for a change.
func (s *Store) SaveSettings(ctx context.Context, appID, env string, c campaign.SettingsChange) error {
	_, err := s.db(ctx).Exec(ctx, `WITH recorded AS (
 INSERT INTO beacon_settings_changes(app,env,revision,actor,before,after) VALUES($1,$2,$3,$4,$5,$6)
 RETURNING changed_at)
 INSERT INTO beacon_settings(app,env,revision,body,editor,updated_at) SELECT $1,$2,$3,$6,$4,changed_at FROM recorded
 ON CONFLICT (app,env) DO UPDATE SET revision=excluded.revision,body=excluded.body,editor=excluded.editor,updated_at=excluded.updated_at`,
		appID, env, c.Revision, c.Actor, c.Before, c.After)
	return err
}

// SettingsChanges lists the saves of appID's settings before a revision, newest
// first.
func (s *Store) SettingsChanges(ctx context.Context, appID, env string, before int64, limit int) ([]campaign.SettingsChange, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT revision,actor,changed_at,before,after FROM beacon_settings_changes
 WHERE app=$1 AND env=$2 AND revision<$3 ORDER BY revision DESC LIMIT $4`, appID, env, before, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (campaign.SettingsChange, error) {
		var c campaign.SettingsChange
		err := row.Scan(&c.Revision, &c.Actor, &c.ChangedAt, &c.Before, &c.After)
		return c, err
	})
}

// CampaignsUsing returns some of the campaigns that lead to any of the
// destinations now or will once they start.
func (s *Store) CampaignsUsing(ctx context.Context, appID, env string, destinations []string) ([]campaign.Campaign, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT body FROM beacon_resources
 WHERE app=$1 AND env=$2 AND kind='campaigns' AND body->>'status'='active' AND body->>'destination'=ANY($3)
 AND coalesce(nullif(body->>'ends_at','')::timestamptz,'infinity')>now()
 ORDER BY created_at,id LIMIT 20`, appID, env, destinations)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[campaign.Campaign])
}
