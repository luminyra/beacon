package campaigns

import (
	"log/slog"
	"slices"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/writ"
)

// CommandDeps wires all outbound ports needed by Beacon's write commands.
type CommandDeps struct {
	Invitations InvitationStore
	Config      campaign.Config
	Resources   ResourceStore
	Enrollments EnrollmentStore
	Settings    SettingsStore
	Traffic     TrafficStore
	Delivery    DeliveryStore
	Tx          Transactor
	Analytics   AnalyticsClient
	NewCode     func() string
	Now         func() time.Time
	Logger      *slog.Logger
	Layers      []writ.Layer
}

// Commands holds every state-mutating use case as a typed writ.Command handler.
type Commands struct {
	Invitation       writ.Command[InvitationRequest, any]
	SaveResource     writ.Command[SaveResourceCmd, any]
	SaveSettings     writ.Command[SaveSettingsCmd, AppSettings]
	EnrollApp        writ.Command[EnrollAppCmd, EnrollAppResult]
	RecordRedirect   writ.Command[RecordRedirectCmd, RecordRedirectResult]
	TrackEvent       writ.Command[TrackEventCmd, struct{}]
	CreateShare      writ.Command[CreateShareCmd, campaign.ShareLink]
	BindTouch        writ.Command[BindTouchCmd, struct{}]
	ForgetUser       writ.Command[ForgetUserCmd, struct{}]
	RecordConversion writ.Command[RecordConversionCmd, struct{}]
	FlushDelivery    writ.Command[FlushDeliveryCmd, bool]
	PurgeTouches     writ.Command[PurgeTouchesCmd, struct{}]
}

// NewCommands constructs all write commands sharing Beacon's writ middleware chain.
func NewCommands(deps CommandDeps) *Commands {
	newCode := deps.NewCode
	if newCode == nil {
		newCode = campaign.NewCode
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	resolver := appResolver{cfg: deps.Config, enrollments: deps.Enrollments, settings: deps.Settings}

	base := append(slices.Clone(deps.Layers),
		writ.Log(logger, writ.RefusedWhen(campaign.IsRefusal), writ.ErrorValue(safeLogError)),
		writ.Validate(),
	)
	txLayers := base
	if deps.Tx != nil {
		txLayers = append(slices.Clone(base), writ.Transaction(deps.Tx))
	}

	return &Commands{
		Invitation: writ.NewCommand("beacon.Invitation", invitationHandler{resolver, deps.Invitations, now}, txLayers...),
		SaveResource: writ.NewCommand("beacon.SaveResource",
			saveResourceHandler{resolver: resolver, resources: deps.Resources, newCode: newCode}, txLayers...),
		SaveSettings: writ.NewCommand("beacon.SaveSettings", saveSettingsHandler{resolver: resolver, now: now}, txLayers...),
		EnrollApp: writ.NewCommand("beacon.EnrollApp",
			enrollAppHandler{resolver: resolver, enrollments: deps.Enrollments}, base...),
		RecordRedirect: writ.NewCommand("beacon.RecordRedirect",
			recordRedirectHandler{resolver: resolver, resources: deps.Resources, traffic: deps.Traffic, newCode: newCode, now: now, logger: logger}, base...),
		TrackEvent: writ.NewCommand("beacon.TrackEvent",
			trackEventHandler{resolver: resolver, traffic: deps.Traffic}, base...),
		CreateShare: writ.NewCommand("beacon.CreateShare",
			createShareHandler{resolver: resolver, resources: deps.Resources, traffic: deps.Traffic, newCode: newCode, now: now}, base...),
		BindTouch: writ.NewCommand("beacon.BindTouch",
			bindTouchHandler{resolver: resolver, traffic: deps.Traffic}, base...),
		ForgetUser: writ.NewCommand("beacon.ForgetUser",
			forgetUserHandler{resolver: resolver, traffic: deps.Traffic}, txLayers...),
		RecordConversion: writ.NewCommand("beacon.RecordConversion",
			recordConversionHandler{resolver: resolver, traffic: deps.Traffic, now: now}, base...),
		FlushDelivery: writ.NewCommand("beacon.FlushDelivery",
			flushDeliveryHandler{env: deps.Config.Env, delivery: deps.Delivery, analytics: deps.Analytics}, base...),
		PurgeTouches: writ.NewCommand("beacon.PurgeTouches",
			purgeTouchesHandler{env: deps.Config.Env, delivery: deps.Delivery}, base...),
	}
}
