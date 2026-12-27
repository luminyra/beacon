package beacon

import (
	"context"
	"net/http"

	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk"
)

// Each signing secret is scoped to the app in the verified envelope.
func (s *Service) deletionHook() (http.Handler, error) {
	secrets := map[string][]string{}
	for _, a := range s.cfg.Apps {
		if len(a.WardWebhookSecrets) > 0 {
			secrets[a.ID] = a.WardWebhookSecrets
		}
	}
	if len(secrets) == 0 {
		return nil, nil
	}
	return ward.Webhook{AppSecrets: secrets, Events: ward.Events{
		User: func(ctx context.Context, m event.Message[event.UserData]) error {
			if m.Type != event.UserDeleted || m.Data.User.UserID == "" {
				return nil
			}
			return s.forget(ctx, m.Data.AppID, m.Data.User.UserID)
		},
	}}.Handler()
}

// Forget removes pending deliveries via the foreign key on touch. The
// inviter's departure does not remove the invitee's own consented events.
func (s *Service) forget(ctx context.Context, app, subject string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, q := range []string{
		`DELETE FROM beacon_touches WHERE app=$1 AND env=$2 AND subject=$3`,
		`UPDATE beacon_touches SET inviter='' WHERE app=$1 AND env=$2 AND inviter=$3`,
		`DELETE FROM beacon_shares WHERE inviter=$3 AND link IN (SELECT id FROM beacon_resources WHERE app=$1 AND env=$2)`,
	} {
		if _, err = tx.Exec(ctx, q, app, s.cfg.Env, subject); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
