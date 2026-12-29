package persistence

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
)

func TestUpgradeLegacySchema(t *testing.T) {
	const env = "BEACON_TEST_DATABASE_URL"
	if os.Getenv(env) == "" {
		t.Skip("set " + env + " to a disposable PostgreSQL database")
	}
	ctx := t.Context()
	url := casktest.URL(t, env)
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewStore(pool)

	// Existing installations have the tables and application data but no migration history.
	schema, err := migrations.ReadFile("migrations/001_beacon.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, string(schema)); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO beacon_resources(app,env,kind,id,body,creator,editor) VALUES ('a','prod','x','old','{}','u','u')`); err != nil {
		t.Fatal(err)
	}

	errs := make(chan error, 3)
	for range cap(errs) {
		go func() { errs <- store.EnsureSchema(ctx) }()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM cask_migrations WHERE version=1 AND finished_at IS NOT NULL").Scan(&count); err != nil || count != 1 {
		t.Fatalf("completed migrations = %d, err = %v", count, err)
	}

	other, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	checkRow := func(ctx context.Context, reader *Store) {
		t.Helper()
		var exists bool
		if err := reader.db(ctx).QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM beacon_resources WHERE id='old')").Scan(&exists); err != nil || !exists {
			t.Fatalf("legacy row exists = %t, err = %v", exists, err)
		}
	}
	rollback := errors.New("rollback")
	err = store.Tx(ctx, func(tx context.Context) error {
		if err := store.EnsureSchema(tx); err == nil {
			t.Fatal("migration joined application transaction")
		}
		if _, err := store.db(tx).Exec(tx, "DELETE FROM beacon_resources WHERE id='old'"); err != nil {
			return err
		}
		// The transaction must not leak to a store backed by another pool.
		checkRow(tx, NewStore(other))
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	checkRow(ctx, store)

	if _, err := pool.Exec(ctx, "UPDATE cask_migrations SET name='001_foreign.sql' WHERE version=1"); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureSchema(ctx); !errors.Is(err, cask.ErrChecksum) {
		t.Fatalf("foreign migration history: %v", err)
	}
}
