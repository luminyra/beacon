// Command beacon serves promotion links, app events and the Deck admin API.
package main

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luminyra/beacon/internal/beacon"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	"github.com/luminyra/srv"
)

// Config keeps loading separate from the domain validation and normalization
// performed by beacon.New. conf.Load calls promoted Validate methods.
type Config beacon.Config

type settings struct {
	Config
	Database struct {
		URL string `toml:"url" env:"BEACON_DATABASE_URL" required:"true" secret:"true"`
	} `toml:"database"`
	HTTP struct {
		Addr string `toml:"addr" default:"127.0.0.1:18094" required:"true"`
	} `toml:"http"`
}

func main() {
	path := flag.String("config", "beacon.toml", "private TOML configuration")
	flag.Parse()
	srv.Main(func(ctx context.Context) error { return run(ctx, *path) })
}

func readConfig(path string) (settings, error) {
	// Only a nonempty BEACON_DATABASE_URL overrides the private file.
	cfg, err := conf.Load[settings](conf.File(path, toml.Unmarshal), conf.Lookup("", func(key string) (string, bool) {
		value := os.Getenv(key)
		return value, key == "BEACON_DATABASE_URL" && value != ""
	}))
	if err != nil {
		if field, ok := errors.AsType[*conf.FieldError](err); ok && field.Source == "required" {
			return settings{}, errors.New("database URL and HTTP listen address are required")
		}
		// Do not expose file paths, credentials or untrusted configuration keys.
		return settings{}, errors.New("cannot read Beacon TOML configuration")
	}
	return cfg, nil
}

func run(ctx context.Context, path string) error {
	cfg, err := readConfig(path)
	if err != nil {
		return srv.UsageError(err)
	}
	db, err := pgxpool.New(ctx, cfg.Database.URL)
	if err != nil {
		return srv.UsageError(errors.New("invalid database settings"))
	}
	defer db.Close()
	svc, err := beacon.New(ctx, db, beacon.Config(cfg.Config))
	// Connection errors can contain the DSN. Keep the startup log secret-free.
	if err != nil {
		return errors.New("cannot initialize Beacon: check app configuration, database access and schema permissions")
	}
	app, err := srv.New(srv.Config{ShutdownTimeout: 10 * time.Second})
	if err != nil {
		return err
	}
	server := &http.Server{Handler: svc.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: time.Minute}
	app.Add(srv.Worker("delivery", func(ctx context.Context) error { svc.Run(ctx); return nil }), srv.Serve("http", srv.HTTP(cfg.HTTP.Addr, server)))
	return app.Run(ctx)
}
