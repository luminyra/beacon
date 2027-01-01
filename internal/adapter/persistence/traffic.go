package persistence

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luminyra/beacon/internal/domain/campaign"
)

// RecordTouchAndRedirect inserts a visit touch and its initial redirect delivery.
func (s *Store) RecordTouchAndRedirect(ctx context.Context, touch, anon, appID, env string, dims map[string]string, inviter string) error {
	_, err := s.db(ctx).Exec(ctx, `WITH added AS (
 INSERT INTO beacon_touches(token,anon,app,env,dims,inviter) VALUES($1,$2,$3,$4,$5,$6)
 RETURNING app,env,token,occurred,anon)
 INSERT INTO beacon_delivery(app,env,id,touch,name,platform,occurred)
 SELECT app,env,anon||':redirect',token,'redirect','',occurred FROM added`,
		touch, anon, appID, env, dims, inviter)
	return err
}

// FindTouch returns the app of a touch and how long ago it was.
func (s *Store) FindTouch(ctx context.Context, env, touch string) (string, time.Duration, error) {
	var app string
	var milliseconds int64
	err := s.db(ctx).QueryRow(ctx, `SELECT app,(extract(epoch FROM now()-occurred)*1000)::bigint FROM beacon_touches WHERE token=$1 AND env=$2`,
		touch, env).Scan(&app, &milliseconds)
	return app, time.Duration(milliseconds) * time.Millisecond, mapNotFound(err)
}

// RecordEventDelivery enqueues an anonymous event once per touch and event name.
func (s *Store) RecordEventDelivery(ctx context.Context, env, touch, event, platform string) error {
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO beacon_delivery(app,env,id,touch,name,platform,occurred)
 SELECT app,env,anon||':'||$3,token,$3,$4,clock_timestamp() FROM beacon_touches
 WHERE token=$1 AND env=$2 ON CONFLICT DO NOTHING`, touch, env, event, platform)
	return err
}

// UpsertShare returns the stable referral code for (linkID, inviter).
func (s *Store) UpsertShare(ctx context.Context, code, linkID, inviter string) (string, error) {
	var token string
	err := s.db(ctx).QueryRow(ctx, `INSERT INTO beacon_shares(code,link,inviter) VALUES ($1,$2,$3)
 ON CONFLICT(link,inviter) DO UPDATE SET link=excluded.link RETURNING code`, code, linkID, inviter).Scan(&token)
	return token, err
}

// BindTouch claims an unbound non-self-invited touch within window and enqueues
// a login delivery.
func (s *Store) BindTouch(ctx context.Context, appID, env, touch, subject string, window time.Duration) error {
	_, err := s.db(ctx).Exec(ctx, `WITH claimed AS (
 UPDATE beacon_touches SET subject=$1,bound=clock_timestamp()
 WHERE token=$2 AND app=$3 AND env=$4 AND subject='' AND inviter<>$1 AND occurred>now()-$5::interval
 RETURNING app,env,anon,token,bound)
 INSERT INTO beacon_delivery(app,env,id,touch,name,platform,occurred)
 SELECT app,env,anon||':login',token,'login','',bound FROM claimed`, subject, touch, appID, env, window)
	return err
}

// ForgetUser deletes subject's touches (cascading pending deliveries) and
// personal shares, and clears inviter references on other touches.
func (s *Store) ForgetUser(ctx context.Context, appID, env, subject string) error {
	return s.erase(ctx, appID, env, subject,
		`DELETE FROM beacon_touches WHERE app=$1 AND env=$2 AND subject=$3`,
		`UPDATE beacon_touches SET inviter='' WHERE app=$1 AND env=$2 AND inviter=$3`,
		`DELETE FROM beacon_shares WHERE inviter=$3 AND link IN (SELECT id FROM beacon_resources WHERE app=$1 AND env=$2)`)
}

// DeleteUser is ForgetUser for an account that is gone: it also revokes the
// invitations subject issued and takes subject out of every invitation record.
// The uses themselves stay spent.
func (s *Store) DeleteUser(ctx context.Context, appID, env, subject string) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		if err := s.erase(ctx, appID, env, subject,
			`UPDATE beacon_invitations SET inviter='', revoked_at=coalesce(revoked_at,clock_timestamp()) WHERE app=$1 AND env=$2 AND inviter=$3`,
			`UPDATE beacon_invitations SET creator='' WHERE app=$1 AND env=$2 AND creator=$3`,
			`UPDATE beacon_invitations SET revoked_by='' WHERE app=$1 AND env=$2 AND revoked_by=$3`,
			`UPDATE beacon_reservations SET subject=NULL WHERE app=$1 AND env=$2 AND subject=$3`,
			`UPDATE beacon_reservations SET requests=array_remove(requests,$3) WHERE app=$1 AND env=$2 AND requests @> ARRAY[$3::text] AND confirmed_at IS NULL AND released_at IS NULL`); err != nil {
			return err
		}
		return s.ForgetUser(ctx, appID, env, subject)
	})
}

// erase runs statements that take the app, the environment and the user in one
// transaction.
func (s *Store) erase(ctx context.Context, appID, env, subject string, stmts ...string) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		for _, stmt := range stmts {
			if _, err := s.db(ctx).Exec(ctx, stmt, appID, env, subject); err != nil {
				return err
			}
		}
		return nil
	})
}

// RecordConversionDelivery attributes a business conversion fact to the
// subject's eligible first or last touch within the app's window before it. A
// fact that Mast would move to a later day is left out.
func (s *Store) RecordConversionDelivery(ctx context.Context, app campaign.App, env, deliveryID, event, subject string, occurred time.Time) error {
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO beacon_delivery(app,env,id,touch,name,platform,occurred)
 SELECT app,env,$1,token,$2,'',$3 FROM beacon_touches
 WHERE subject=$4 AND app=$5 AND env=$6 AND occurred<=$3::timestamptz
 AND occurred>$3::timestamptz-$8::interval AND occurred>now()-$9::interval
 AND $3::timestamptz>now()-make_interval(hours => $10)
 ORDER BY CASE WHEN $7='first' THEN occurred END ASC,occurred DESC,token LIMIT 1
 ON CONFLICT DO NOTHING`, deliveryID, event, occurred, subject, app.ID, env, app.Attribution,
		app.Window(), app.Retention(), campaign.RetentionDays*24)
	return err
}

// LeaseDelivery atomically claims one due delivery row using SKIP LOCKED and
// schedules exponential backoff for retries.
func (s *Store) LeaseDelivery(ctx context.Context, appID, env string) (campaign.Delivery, bool, error) {
	var d campaign.Delivery
	err := s.db(ctx).QueryRow(ctx, `WITH picked AS (
 SELECT app,env,id FROM beacon_delivery WHERE app=$1 AND env=$2 AND due<=now()
 ORDER BY due,occurred LIMIT 1 FOR UPDATE SKIP LOCKED)
 UPDATE beacon_delivery d SET attempts=attempts+1,due=now()+interval '30 seconds' * (1 << least(d.attempts,6))
 FROM picked p,beacon_touches t WHERE (d.app,d.env,d.id)=(p.app,p.env,p.id) AND d.touch=t.token
 RETURNING d.id,d.name,d.platform,d.occurred,t.anon,t.subject,t.dims`, appID, env).
		Scan(&d.ID, &d.Name, &d.Platform, &d.Occurred, &d.Anon, &d.Subject, &d.Dims)
	if errors.Is(err, pgx.ErrNoRows) {
		return campaign.Delivery{}, false, nil
	}
	if err != nil {
		return campaign.Delivery{}, false, err
	}
	return d, true, nil
}

// CompleteDelivery marks a leased delivery record as sent.
func (s *Store) CompleteDelivery(ctx context.Context, appID, env, id string) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE beacon_delivery SET due=NULL WHERE app=$1 AND env=$2 AND id=$3`, appID, env, id)
	return err
}

// PurgeExpiredTouches removes touches past the longer of RetentionDays and their
// app's window (cascading their deliveries), and gives up deliveries that are
// older than RetentionDays, whose touch a longer window may keep.
func (s *Store) PurgeExpiredTouches(ctx context.Context, env string) error {
	least := campaign.RetentionDays * 24
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM beacon_touches t WHERE t.env=$1 AND t.occurred<=now()-make_interval(hours => $2)
 AND t.occurred<=now()-make_interval(hours => coalesce(
 (SELECT (s.body->>'window_days')::int*24 FROM beacon_settings s WHERE s.app=t.app AND s.env=t.env),$2))`, env, least)
	if err != nil {
		return err
	}
	_, err = s.db(ctx).Exec(ctx, `UPDATE beacon_delivery SET due=NULL WHERE env=$1 AND due IS NOT NULL AND occurred<=now()-make_interval(hours => $2)`, env, least)
	return err
}
