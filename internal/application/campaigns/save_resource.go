package campaigns

import (
	"context"

	"github.com/luminyra/beacon/internal/domain/campaign"
)

// SaveResourceCmd creates or updates a campaign, channel, placement or link.
type SaveResourceCmd struct {
	Identity  campaign.Identity
	AppID     string
	Env       string
	Kind      campaign.ResourceKind
	Campaign  *campaign.Campaign
	Channel   *campaign.Channel
	Placement *campaign.Placement
	Link      *campaign.Link
	// Key makes a create with the same content idempotent; see README.md.
	Key string
}

// Validate checks structural preconditions before opening a transaction.
func (c SaveResourceCmd) Validate() error {
	if !campaign.ValidKind(c.Kind) {
		return campaign.ErrUnavailable
	}
	if c.Key != "" && !validID(c.Key) {
		return campaign.ErrInvalid
	}
	switch c.Kind {
	case campaign.KindCampaigns:
		if c.Campaign == nil {
			return campaign.ErrInvalid
		}
	case campaign.KindChannels:
		if c.Channel == nil {
			return campaign.ErrInvalid
		}
	case campaign.KindPlacements:
		if c.Placement == nil {
			return campaign.ErrInvalid
		}
	case campaign.KindLinks:
		if c.Link == nil {
			return campaign.ErrInvalid
		}
	}
	return nil
}

type saveResourceHandler struct {
	resolver  appResolver
	resources ResourceStore
	newCode   func() string
}

func (h saveResourceHandler) Handle(ctx context.Context, cmd SaveResourceCmd) (any, error) {
	a, err := h.resolver.authorizeAdmin(ctx, cmd.Identity, cmd.AppID, cmd.Env)
	if err != nil {
		return nil, err
	}

	var id string
	switch cmd.Kind {
	case campaign.KindCampaigns:
		// Its destination stays allowed until the campaign is stored.
		if err := h.resolver.settings.LockSettings(ctx, a.ID, h.resolver.cfg.Env, false); err != nil {
			return nil, err
		}
		if a, err = h.resolver.authorizeAdmin(ctx, cmd.Identity, cmd.AppID, cmd.Env); err != nil {
			return nil, err
		}
		c := *cmd.Campaign
		if err := h.validatePreTx(&c.Name, c.Goal); err != nil {
			return nil, err
		}
		isCreate, existing, err := h.prepareID(ctx, a.ID, cmd, &c.Resource)
		if err != nil {
			return nil, err
		}
		if err := c.ValidateForSave(a, existing); err != nil {
			return nil, err
		}
		if err := h.persist(ctx, isCreate, a.ID, cmd.Kind, c.ID, cmd.Identity.UserID, c); err != nil {
			return nil, err
		}
		return c, nil

	case campaign.KindChannels:
		ch := *cmd.Channel
		if err := h.validatePreTx(&ch.Name, ""); err != nil {
			return nil, err
		}
		isCreate, _, err := h.prepareID(ctx, a.ID, cmd, &ch)
		if err != nil {
			return nil, err
		}
		if err := ch.ValidateForSave(); err != nil {
			return nil, err
		}
		if err := h.persist(ctx, isCreate, a.ID, cmd.Kind, ch.ID, cmd.Identity.UserID, ch); err != nil {
			return nil, err
		}
		return ch, nil

	case campaign.KindPlacements:
		p := *cmd.Placement
		if err := h.validatePreTx(&p.Name, ""); err != nil {
			return nil, err
		}
		isCreate, existing, err := h.prepareID(ctx, a.ID, cmd, &p.Resource)
		if err != nil {
			return nil, err
		}
		if err := p.ValidateForSave(isCreate, existing); err != nil {
			return nil, err
		}
		if err := h.resources.LockResourceForShare(ctx, a.ID, h.resolver.cfg.Env, campaign.KindChannels, p.Channel); err != nil {
			return nil, err
		}
		if err := h.persist(ctx, isCreate, a.ID, cmd.Kind, p.ID, cmd.Identity.UserID, p); err != nil {
			return nil, err
		}
		return p, nil

	case campaign.KindLinks:
		l := *cmd.Link
		if err := h.validatePreTx(&l.Name, ""); err != nil {
			return nil, err
		}
		isCreate, existing, err := h.prepareID(ctx, a.ID, cmd, &l.Resource)
		if err != nil {
			return nil, err
		}
		if err := l.ValidateForSave(isCreate, existing); err != nil {
			return nil, err
		}
		if err := h.resources.LockResourceForShare(ctx, a.ID, h.resolver.cfg.Env, campaign.KindCampaigns, l.Campaign); err != nil {
			return nil, err
		}
		if err := h.resources.LockResourceForShare(ctx, a.ID, h.resolver.cfg.Env, campaign.KindPlacements, l.Placement); err != nil {
			return nil, err
		}
		l.Code, l.URL = l.ID, a.ShortURL(l.ID)
		id = l.ID
		if err := h.persist(ctx, isCreate, a.ID, cmd.Kind, id, cmd.Identity.UserID, l); err != nil {
			return nil, err
		}
		return l, nil
	default:
		return nil, campaign.ErrUnavailable
	}
}

func (h saveResourceHandler) validatePreTx(name *string, goal string) error {
	trimmed, err := campaign.NormalizeName(*name)
	if err != nil || len(goal) > 500 {
		return campaign.ErrInvalid
	}
	*name = trimmed
	return nil
}

func (h saveResourceHandler) prepareID(ctx context.Context, appID string, cmd SaveResourceCmd, r *campaign.Resource) (bool, campaign.ExistingResource, error) {
	read := r.Revision
	r.Revision = ""
	if r.ID == "" {
		r.ID = h.newCode()
		if cmd.Key != "" {
			r.ID = campaign.CodeOf(string(cmd.Kind), h.resolver.cfg.Env, appID, cmd.Identity.UserID, cmd.Key)
		}
		return true, campaign.ExistingResource{}, nil
	}
	existing, err := h.resources.LockResourceForUpdate(ctx, appID, h.resolver.cfg.Env, cmd.Kind, r.ID)
	if err != nil {
		return false, campaign.ExistingResource{}, err
	}
	if read != "" && read != existing.Revision {
		return false, campaign.ExistingResource{}, campaign.ErrChanged
	}
	return false, existing, nil
}

func (h saveResourceHandler) persist(ctx context.Context, isCreate bool, appID string, kind campaign.ResourceKind, id, actor string, body any) error {
	if isCreate {
		return h.resources.InsertResource(ctx, appID, h.resolver.cfg.Env, kind, id, actor, body)
	}
	return h.resources.UpdateResource(ctx, appID, h.resolver.cfg.Env, id, actor, body)
}
