// Package beacon is the composition root that wires Beacon's domain,
// application commands and queries, infrastructure adapters and HTTP port.
package beacon

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/luminyra/beacon/internal/adapter/mast"
	"github.com/luminyra/beacon/internal/adapter/persistence"
	"github.com/luminyra/beacon/internal/adapter/ward"
	"github.com/luminyra/beacon/internal/application/campaigns"
	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/beacon/internal/port/api"
	"github.com/luminyra/srv"
)

// Domain types re-exported at the composition root for cmd/beacon configuration
// decoding and callers.
type (
	Config           = campaign.Config
	EnrollmentConfig = campaign.EnrollmentConfig
	App              = campaign.App
	Resource         = campaign.Resource
	Channel          = campaign.Channel
	Placement        = campaign.Placement
	Campaign         = campaign.Campaign
	Link             = campaign.Link
)

// Service composes Beacon's HTTP handler and background delivery worker.
type Service struct {
	cfg      Config
	db       *pgxpool.Pool
	commands *campaigns.Commands
	queries  *campaigns.Queries
	handler  http.Handler
	worker   *campaigns.DeliveryWorker
}

// New validates cfg, prepares the PostgreSQL schema, and wires all adapters,
// application use cases and inbound handlers.
func New(ctx context.Context, db *pgxpool.Pool, cfg Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, errors.New("invalid beacon configuration")
	}
	verifier, err := ward.NewVerifier(cfg.Issuer, cfg.JWKSURL, cfg.Audiences())
	if err != nil {
		return nil, err
	}
	store := persistence.NewStore(db)
	if err := store.EnsureSchema(ctx); err != nil {
		return nil, err
	}
	mastClient := mast.NewClient(cfg.Mast, nil)
	logger := slog.Default()

	queries := campaigns.NewQueries(campaigns.QueryDeps{
		Config:      cfg,
		Invitations: store,
		Resources:   store,
		Enrollments: store,
		Settings:    store,
		Health:      store,
		Analytics:   mastClient,
	})
	commands := campaigns.NewCommands(campaigns.CommandDeps{
		Config:      cfg,
		Invitations: store,
		Resources:   store,
		Enrollments: store,
		Settings:    store,
		Traffic:     store,
		Delivery:    store,
		Tx:          store,
		Analytics:   mastClient,
		Logger:      logger,
	})
	deletions, err := ward.NewDeletionWebhook(cfg.AllApps(), func(ctx context.Context, appID, userID string) error {
		_, err := commands.ForgetUser.Handle(ctx, campaigns.ForgetUserCmd{
			AppID:   appID,
			Subject: userID,
			Deleted: true,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	handler, err := api.NewHandler(commands, queries, verifier, deletions, srv.Version())
	if err != nil {
		return nil, err
	}
	return &Service{
		cfg:      cfg,
		db:       db,
		commands: commands,
		queries:  queries,
		handler:  handler,
		worker:   campaigns.NewDeliveryWorker(queries, commands, logger),
	}, nil
}

// Handler returns Beacon's inbound HTTP handler.
func (s *Service) Handler() http.Handler {
	return s.handler
}

// Run executes the background touch-expiry and Mast delivery worker until ctx is canceled.
func (s *Service) Run(ctx context.Context) {
	s.worker.Run(ctx)
}

func (s *Service) flush(ctx context.Context, a App) (bool, error) {
	return s.commands.FlushDelivery.Handle(ctx, campaigns.FlushDeliveryCmd{App: a})
}
