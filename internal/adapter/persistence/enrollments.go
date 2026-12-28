package persistence

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/luminyra/beacon/internal/domain/campaign"
)

// Enrollment fetches the stored management binding for an enrolled target app.
func (s *Store) Enrollment(ctx context.Context, issuer, env, appID string) (campaign.EnrollmentBinding, bool, error) {
	var b campaign.EnrollmentBinding
	err := s.db(ctx).QueryRow(ctx, `SELECT admin_app,admin_role FROM beacon_enrollments WHERE issuer=$1 AND env=$2 AND app=$3`,
		issuer, env, appID).Scan(&b.AdminApp, &b.AdminRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return campaign.EnrollmentBinding{}, false, nil
	}
	if err != nil {
		return campaign.EnrollmentBinding{}, false, err
	}
	return b, true, nil
}

// Enrollments lists all stored enrollment bindings for issuer and env.
func (s *Store) Enrollments(ctx context.Context, issuer, env string) (map[string]campaign.EnrollmentBinding, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT app,admin_app,admin_role FROM beacon_enrollments WHERE issuer=$1 AND env=$2`, issuer, env)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]campaign.EnrollmentBinding{}
	for rows.Next() {
		var id string
		var b campaign.EnrollmentBinding
		if err := rows.Scan(&id, &b.AdminApp, &b.AdminRole); err != nil {
			return nil, err
		}
		out[id] = b
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateEnrollment idempotently records activation of a prepared target app.
func (s *Store) CreateEnrollment(ctx context.Context, issuer, env string, e campaign.Enrollment) error {
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO beacon_enrollments(issuer,env,app,admin_app,admin_role,enrolled_by)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (issuer,env,app) DO NOTHING`,
		issuer, env, e.AppID, e.AdminApp, e.AdminRole, e.EnrolledBy)
	return err
}
