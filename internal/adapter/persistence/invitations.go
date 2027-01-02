package persistence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/luminyra/beacon/internal/domain/campaign"
)

type scope = campaign.InvitationScope

// How long a hold keeps its use without a confirmation. A caller with a key
// confirms after its own commit and retries through outages, and gets its hold
// back when it asks again, so the hold can last. Without a key the confirmation
// follows within seconds, and a stranded hold blocks everyone.
const (
	keyedHold   = 24 * time.Hour
	unkeyedHold = 10 * time.Minute
)

func invitationError(err error) error {
	var e *pgconn.PgError
	if errors.As(err, &e) && e.Code == "23505" {
		return campaign.ErrInvitationConflict
	}
	return mapNotFound(err)
}

const inviteRows = `SELECT i.id,i.batch_id,i.inviter,i.admin,i.code_hint,i.max_uses,u.used,u.held,
 CASE WHEN i.revoked_at IS NOT NULL THEN 'revoked' WHEN i.expires_at<=statement_timestamp() THEN 'expired'
 WHEN u.used>=i.max_uses THEN 'exhausted' ELSE 'active' END,
 i.created_at,i.expires_at FROM beacon_invitations i CROSS JOIN LATERAL (
 SELECT count(confirmed_at) AS used,count(*) FILTER(WHERE confirmed_at IS NULL AND released_at IS NULL AND expires_at>statement_timestamp()) AS held
 FROM beacon_reservations r WHERE (r.app,r.env,r.invite_id)=(i.app,i.env,i.id)
 ) u WHERE i.app=$1 AND i.env=$2`

func scanInvite(row pgx.Row) (v campaign.Invitation, err error) {
	err = row.Scan(&v.ID, &v.BatchID, &v.InviterID, &v.Admin, &v.CodeHint, &v.MaxUses, &v.UsedCount, &v.ReservedCount, &v.Status, &v.CreatedAt, &v.ExpiresAt)
	return v, mapNotFound(err)
}
func (s *Store) CheckInvitation(ctx context.Context, k scope, hash string) (campaign.Invitation, error) {
	return scanInvite(s.db(ctx).QueryRow(ctx, inviteRows+" AND i.code_hash=$3", k.App, k.Env, hash))
}
func (s *Store) Invitations(ctx context.Context, k scope, f campaign.InviteFilter) (campaign.InvitationPage[campaign.Invitation], error) {
	page := campaign.InvitationPage[campaign.Invitation]{Items: []campaign.Invitation{}}
	rows, err := s.db(ctx).Query(ctx, inviteRows+` AND ($3='' OR i.inviter=$3) AND ($4='' OR i.batch_id=$4) AND i.id>$5 ORDER BY i.id LIMIT $6`, k.App, k.Env, f.InviterID, f.BatchID, f.Cursor, f.Limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Items) == f.Limit {
			page.NextCursor = page.Items[f.Limit-1].ID
			break
		}
		item, err := scanInvite(rows)
		if err != nil {
			return page, err
		}
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}
func (s *Store) Redemptions(ctx context.Context, k scope, id string, f campaign.InviteFilter) (campaign.InvitationPage[campaign.Redemption], error) {
	page := campaign.InvitationPage[campaign.Redemption]{Items: []campaign.Redemption{}}
	rows, err := s.db(ctx).Query(ctx, `SELECT id,coalesce(subject,''),CASE WHEN confirmed_at IS NOT NULL THEN 'confirmed'
 WHEN released_at IS NOT NULL THEN 'released' WHEN expires_at<=statement_timestamp() THEN 'expired' ELSE 'reserved' END,
 created_at,expires_at,confirmed_at FROM beacon_reservations WHERE app=$1 AND env=$2 AND invite_id=$3 AND id>$4 ORDER BY id LIMIT $5`, k.App, k.Env, id, f.Cursor, f.Limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Items) == f.Limit {
			page.NextCursor = page.Items[f.Limit-1].ReservationID
			break
		}
		var item campaign.Redemption
		if err := rows.Scan(&item.ReservationID, &item.UserID, &item.Status, &item.CreatedAt, &item.ExpiresAt, &item.ConfirmedAt); err != nil {
			return page, err
		}
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}

// Invitees lists who registered with an invitation of f.InviterID, the latest
// first. Deleted accounts are left out. The cursor holds the time and the
// reservation of the last row.
func (s *Store) Invitees(ctx context.Context, k scope, f campaign.InviteFilter) (campaign.InvitationPage[campaign.Invitee], error) {
	page := campaign.InvitationPage[campaign.Invitee]{Items: []campaign.Invitee{}}
	var before *time.Time
	var beforeID string
	if f.Cursor != "" {
		at, id, _ := strings.Cut(f.Cursor, ".")
		micros, err := strconv.ParseInt(at, 10, 64)
		if err != nil || id == "" {
			return page, campaign.ErrInvalid
		}
		t := time.UnixMicro(micros).UTC()
		before, beforeID = &t, id
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT r.id,r.invite_id,r.subject,r.confirmed_at FROM beacon_invitations i
 JOIN beacon_reservations r ON (r.app,r.env,r.invite_id)=(i.app,i.env,i.id)
 WHERE i.app=$1 AND i.env=$2 AND i.inviter=$3 AND r.confirmed_at IS NOT NULL AND r.subject IS NOT NULL
 AND ($4::timestamptz IS NULL OR (r.confirmed_at,r.id)<($4,$5)) ORDER BY r.confirmed_at DESC,r.id DESC LIMIT $6`,
		k.App, k.Env, f.InviterID, before, beforeID, f.Limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	var last string
	for rows.Next() {
		if len(page.Items) == f.Limit {
			page.NextCursor = last
			break
		}
		var id string
		var item campaign.Invitee
		if err := rows.Scan(&id, &item.InviteID, &item.UserID, &item.ConfirmedAt); err != nil {
			return page, err
		}
		page.Items = append(page.Items, item)
		last = strconv.FormatInt(item.ConfirmedAt.UnixMicro(), 10) + "." + id
	}
	return page, rows.Err()
}

// Redeemed also finds the live hold of a request named after the user. Ward
// confirms after it commits the account, so whoever hears of the account first
// must not be told that it came without an invitation.
func (s *Store) Redeemed(ctx context.Context, k scope, user string) (v campaign.Reservation, err error) {
	const row = `SELECT r.id,i.inviter,i.id,i.admin FROM beacon_reservations r JOIN beacon_invitations i
 ON (i.app,i.env,i.id)=(r.app,r.env,r.invite_id) WHERE r.app=$1 AND r.env=$2 AND `
	for _, match := range []string{
		`r.subject=$3 AND r.confirmed_at IS NOT NULL`,
		`r.requests @> ARRAY[$3::text] AND r.confirmed_at IS NULL AND r.released_at IS NULL AND r.expires_at>statement_timestamp() LIMIT 1`,
	} {
		err = s.db(ctx).QueryRow(ctx, row+match, k.App, k.Env, user).Scan(&v.ReservationID, &v.InviterID, &v.InviteID, &v.Admin)
		if !errors.Is(err, pgx.ErrNoRows) {
			break
		}
	}
	return v, mapNotFound(err)
}

// Writes join the command's transaction. Serialize quota checks per issuer,
// and reservation state transitions on the parent invitation row.
func (s *Store) OpenInvitations(ctx context.Context, k scope, inviter string) (int, error) {
	q := s.db(ctx)
	if _, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, k.Env+":"+k.App+":"+inviter); err != nil {
		return 0, err
	}
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM beacon_invitations i WHERE app=$1 AND env=$2 AND inviter=$3 AND revoked_at IS NULL AND expires_at>statement_timestamp()
 AND max_uses>(SELECT count(confirmed_at) FROM beacon_reservations r WHERE (r.app,r.env,r.invite_id)=(i.app,i.env,i.id))`, k.App, k.Env, inviter).Scan(&n)
	return n, err
}

// WithdrawBatch deletes the codes of a batch whose reply was lost, so that new
// ones can take their place. It is for codes that nobody has seen: one that was
// used or revoked is a conflict. Calls for the same batch wait for each other.
func (s *Store) WithdrawBatch(ctx context.Context, k scope, batch string) error {
	q := s.db(ctx)
	if _, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, k.Env+":"+k.App+":batch:"+batch); err != nil {
		return err
	}
	// Reserving a code locks its row too.
	if _, err := q.Exec(ctx, `SELECT FROM beacon_invitations WHERE app=$1 AND env=$2 AND batch_id=$3 ORDER BY id FOR UPDATE`, k.App, k.Env, batch); err != nil {
		return err
	}
	var seen bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM beacon_invitations i WHERE app=$1 AND env=$2 AND batch_id=$3 AND (revoked_at IS NOT NULL
 OR EXISTS(SELECT FROM beacon_reservations r WHERE (r.app,r.env,r.invite_id)=(i.app,i.env,i.id))))`, k.App, k.Env, batch).Scan(&seen)
	if err != nil {
		return err
	}
	if seen {
		return campaign.ErrInvitationConflict
	}
	_, err = q.Exec(ctx, `DELETE FROM beacon_invitations WHERE app=$1 AND env=$2 AND batch_id=$3`, k.App, k.Env, batch)
	return err
}

func (s *Store) AddInvitation(ctx context.Context, k scope, i campaign.Invitation, hash, creator string) (bool, error) {
	tag, err := s.db(ctx).Exec(ctx, `INSERT INTO beacon_invitations(app,env,id,batch_id,inviter,admin,creator,code_hash,code_hint,max_uses,created_at,expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT DO NOTHING`, k.App, k.Env, i.ID, i.BatchID, i.InviterID, i.Admin, creator, hash, i.CodeHint, i.MaxUses, i.CreatedAt, i.ExpiresAt)
	return tag.RowsAffected() == 1, err
}
func (s *Store) ImportInvitation(ctx context.Context, k scope, i campaign.LegacyInvitation) error {
	q := s.db(ctx)
	data, err := json.Marshal(i)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	tag, err := q.Exec(ctx, `INSERT INTO beacon_invitations(app,env,id,batch_id,inviter,admin,creator,code_hash,code_hint,max_uses,created_at,expires_at,revoked_at,import_digest)
 VALUES($1,$2,$3,'legacy',$4,$5,$4,$6,$7,$8,$9,$10,CASE WHEN $11 THEN clock_timestamp() END,$12) ON CONFLICT DO NOTHING`, k.App, k.Env, i.ID, i.InviterID, i.Admin, strings.ToLower(i.CodeHash), i.CodeHint, i.MaxUses, i.CreatedAt, i.ExpiresAt, i.Revoked, digest)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var same bool
		if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM beacon_invitations WHERE app=$1 AND env=$2 AND id=$3 AND import_digest=$4)`, k.App, k.Env, i.ID, digest).Scan(&same); err != nil {
			return err
		}
		if !same {
			return campaign.ErrInvitationConflict
		}
		return nil
	}
	for _, r := range i.Redemptions {
		if _, err := q.Exec(ctx, `INSERT INTO beacon_reservations(app,env,id,invite_id,created_at,expires_at,confirmed_at,subject) VALUES($1,$2,$3,$4,$5,$6,$5,$7)`, k.App, k.Env, campaign.NewCode(), i.ID, r.ConfirmedAt, i.ExpiresAt, r.UserID); err != nil {
			return invitationError(err)
		}
	}
	return nil
}

// RevokeInvitation admits no one new. The holds it granted stay, as the
// account of one may be committed with its confirmation still on the way.
func (s *Store) RevokeInvitation(ctx context.Context, k scope, id, owner, actor string) error {
	tag, err := s.db(ctx).Exec(ctx, `UPDATE beacon_invitations SET revoked_at=coalesce(revoked_at,clock_timestamp()),revoked_by=coalesce(revoked_by,$5)
 WHERE app=$1 AND env=$2 AND id=$3 AND ($4='' OR inviter=$4)`, k.App, k.Env, id, owner, actor)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return campaign.ErrUnavailable
	}
	return nil
}

// ReserveInvitation holds one use. Requests with the same key share a hold, so
// that a caller who lost the reply gets it back under a new request.
func (s *Store) ReserveInvitation(ctx context.Context, k scope, hash, request, key string) (v campaign.Reservation, err error) {
	q := s.db(ctx)
	err = q.QueryRow(ctx, `SELECT id,inviter,admin FROM beacon_invitations WHERE app=$1 AND env=$2 AND code_hash=$3 FOR UPDATE`, k.App, k.Env, hash).Scan(&v.InviteID, &v.InviterID, &v.Admin)
	if err != nil {
		return v, mapNotFound(err)
	}
	var valid bool
	err = q.QueryRow(ctx, `SELECT id,invite_id=$4 AND released_at IS NULL AND (confirmed_at IS NOT NULL OR expires_at>clock_timestamp()) FROM beacon_reservations WHERE app=$1 AND env=$2 AND request_id=$3`, k.App, k.Env, request, v.InviteID).Scan(&v.ReservationID, &valid)
	if err == nil {
		if !valid {
			return v, campaign.ErrInvitationConflict
		}
		return v, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return v, err
	}
	i, err := s.CheckInvitation(ctx, k, hash)
	if err != nil {
		return v, err
	}
	if i.Status != "active" {
		return v, campaign.ErrInvitationConflict
	}
	hold := unkeyedHold
	if key != "" {
		hold = keyedHold
		err = q.QueryRow(ctx, `UPDATE beacon_reservations SET requests=array_append(array_remove(requests,$5),$5),expires_at=greatest(expires_at,clock_timestamp()+$6::interval)
 WHERE app=$1 AND env=$2 AND invite_id=$3 AND holder=$4 AND confirmed_at IS NULL AND released_at IS NULL AND expires_at>clock_timestamp() RETURNING id`, k.App, k.Env, i.ID, key, request, hold).Scan(&v.ReservationID)
		if !errors.Is(err, pgx.ErrNoRows) {
			return v, err
		}
	}
	if i.UsedCount+i.ReservedCount >= i.MaxUses {
		return v, campaign.ErrInvitationConflict
	}
	v.ReservationID = campaign.NewCode()
	_, err = q.Exec(ctx, `INSERT INTO beacon_reservations(app,env,id,invite_id,request_id,created_at,expires_at,holder,requests)
 VALUES($1,$2,$3,$4,$5,statement_timestamp(),statement_timestamp()+$6::interval,nullif($7,''),CASE WHEN $7<>'' THEN ARRAY[$5] END)`, k.App, k.Env, v.ReservationID, i.ID, request, hold, key)
	return v, invitationError(err)
}

// FinishInvitation confirms or releases a hold. Every transition of an
// invitation's reservations happens under its row lock, and each of them keeps
// the confirmed uses and live holds within max_uses:
//   - a live hold already counts, so it is confirmed whatever became of the
//     invitation since;
//   - a hold that lapsed no longer counts, so it is confirmed only while a use
//     is free;
//   - a hold that every request released stays released, so that a delayed
//     confirmation cannot spend a use on an account that was rolled back.
func (s *Store) FinishInvitation(ctx context.Context, k scope, id, user string, release bool) error {
	q := s.db(ctx)
	if release && id == "" {
		err := q.QueryRow(ctx, `SELECT id FROM beacon_reservations WHERE app=$1 AND env=$2 AND requests @> ARRAY[$3::text] AND confirmed_at IS NULL AND released_at IS NULL LIMIT 1`, k.App, k.Env, user).Scan(&id)
		if err != nil {
			return mapNotFound(err)
		}
	}
	var locked bool
	err := q.QueryRow(ctx, `SELECT true FROM beacon_invitations i JOIN beacon_reservations r ON (i.app,i.env,i.id)=(r.app,r.env,r.invite_id)
 WHERE r.app=$1 AND r.env=$2 AND r.id=$3 FOR UPDATE OF i`, k.App, k.Env, id).Scan(&locked)
	if err != nil {
		return mapNotFound(err)
	}
	var tag pgconn.CommandTag
	if release && user != "" {
		tag, err = q.Exec(ctx, `UPDATE beacon_reservations SET subject=NULL,confirmed_at=NULL,requests=array_remove(requests,$4),
 released_at=CASE WHEN coalesce(array_remove(requests,$4),'{}')='{}' THEN coalesce(released_at,clock_timestamp()) ELSE released_at END
 WHERE app=$1 AND env=$2 AND id=$3 AND (confirmed_at IS NULL OR subject=$4)`, k.App, k.Env, id, user)
	} else if release {
		tag, err = q.Exec(ctx, `UPDATE beacon_reservations SET released_at=coalesce(released_at,clock_timestamp()) WHERE app=$1 AND env=$2 AND id=$3 AND confirmed_at IS NULL`, k.App, k.Env, id)
	} else {
		tag, err = q.Exec(ctx, `UPDATE beacon_reservations r SET subject=$4,confirmed_at=coalesce(r.confirmed_at,clock_timestamp()),requests=NULL
 FROM beacon_invitations i WHERE (i.app,i.env,i.id)=(r.app,r.env,r.invite_id) AND r.app=$1 AND r.env=$2 AND r.id=$3
 AND (r.subject=$4 OR (r.confirmed_at IS NULL AND r.released_at IS NULL AND i.inviter<>$4 AND (
  r.expires_at>clock_timestamp() OR i.max_uses>(
   SELECT count(*) FROM beacon_reservations o WHERE (o.app,o.env,o.invite_id)=(i.app,i.env,i.id) AND o.id<>r.id
   AND (o.confirmed_at IS NOT NULL OR (o.released_at IS NULL AND o.expires_at>statement_timestamp()))))))`, k.App, k.Env, id, user)
	}
	if err != nil {
		return invitationError(err)
	}
	if tag.RowsAffected() == 0 {
		return campaign.ErrInvitationConflict
	}
	return nil
}

func (s *Store) RevokeAllInvitations(ctx context.Context, k scope, owner string) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE beacon_invitations SET revoked_at=clock_timestamp(),revoked_by=$3 WHERE app=$1 AND env=$2 AND inviter=$3 AND revoked_at IS NULL`, k.App, k.Env, owner)
	return err
}
