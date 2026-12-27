// Command beacon serves promotion links, app events and the Deck admin API.
package main

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"os"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luminyra/beacon/internal/beacon"
	"github.com/luminyra/srv"
)

type settings struct {
	beacon.Config
	Database struct {
		URL string `toml:"url"`
	} `toml:"database"`
	HTTP struct {
		Addr string `toml:"addr"`
	} `toml:"http"`
}

func main() {
	path := flag.String("config", "beacon.toml", "private TOML configuration")
	flag.Parse()
	srv.Main(func(ctx context.Context) error { return run(ctx, *path) })
}

func readConfig(path string) (settings, error) {
	var cfg settings
	cfg.HTTP.Addr = "127.0.0.1:18094"
	info, err := toml.DecodeFile(path, &cfg)
	// Parser diagnostics can contain the source line, including a credential.
	if err != nil {
		return cfg, errors.New("cannot read Beacon TOML configuration")
	}
	if len(info.Undecoded()) != 0 {
		return cfg, errors.New("unknown Beacon configuration field")
	}
	if url := os.Getenv("BEACON_DATABASE_URL"); url != "" {
		cfg.Database.URL = url
	}
	if cfg.Database.URL == "" || cfg.HTTP.Addr == "" {
		return cfg, errors.New("database URL and HTTP listen address are required")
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
	svc, err := beacon.New(ctx, db, cfg.Config)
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
