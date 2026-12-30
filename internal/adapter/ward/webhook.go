package ward

import (
	"context"
	"net/http"

	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/ward/event"
	wardsdk "github.com/luminyra/ward/sdk/go"
)

// NewDeletionWebhook builds the signed Ward user.deleted webhook handler.
// Each signing secret is scoped to the app in the verified envelope. Returns
// (nil, nil) when no app configures webhook secrets.
func NewDeletionWebhook(apps []campaign.App, onUserDeleted func(ctx context.Context, appID, userID string) error) (http.Handler, error) {
	secrets := map[string][]string{}
	for _, a := range apps {
		if len(a.WardWebhookSecrets) > 0 {
			secrets[a.ID] = a.WardWebhookSecrets
		}
	}
	if len(secrets) == 0 {
		return nil, nil
	}
	return wardsdk.Webhook{
		AppSecrets: secrets,
		Events: wardsdk.Events{
			User: func(ctx context.Context, m event.Message[event.UserData]) error {
				if m.Type != event.UserDeleted || m.Data.User.UserID == "" {
					return nil
				}
				return onUserDeleted(ctx, m.Data.AppID, m.Data.User.UserID)
			},
		},
	}.Handler()
}
