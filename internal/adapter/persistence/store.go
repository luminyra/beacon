// Package persistence implements Beacon's PostgreSQL outbound adapters.
package persistence

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/cask/postgres"
)

//go:embed migrations/*.sql
var migrations embed.FS

type txKey struct{ pool *pgxpool.Pool }

type querier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Store implements Beacon's persistence ports over a pgxpool.Pool.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore wraps pool in a Store.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// EnsureSchema applies Beacon migrations once per schema, outside application transactions.
func (s *Store) EnsureSchema(ctx context.Context) error {
	if _, ok := ctx.Value(txKey{s.pool}).(pgx.Tx); ok {
		return errors.New("cannot migrate inside an application transaction")
	}
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	return postgres.MigratePool(ctx, s.pool, files)
}

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// Tx runs fn inside a PostgreSQL transaction carried on ctx, joining an active
// transaction if one is already present.
func (s *Store) Tx(ctx context.Context, fn func(context.Context) error) error {
	if _, ok := ctx.Value(txKey{s.pool}).(pgx.Tx); ok {
		return fn(ctx)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return fn(context.WithValue(ctx, txKey{s.pool}, tx))
	})
}

func (s *Store) db(ctx context.Context) querier {
	if tx, ok := ctx.Value(txKey{s.pool}).(pgx.Tx); ok {
		return tx
	}
	return s.pool
}

func mapNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return campaign.ErrUnavailable
	}
	return err
}
