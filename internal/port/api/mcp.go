package api

import (
	"context"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/dock"
	"github.com/luminyra/dock/httptools"
)

// mcpPath is where an AI that signed in as an operator finds the admin API as
// tools. A call is a request to the same routes that Deck calls, with the
// operator's token, so that roles and validation are the same.
const mcpPath = "/console/mcp"

// mcpTimeout ends a call before the server of cmd/beacon stops writing its
// answer.
const mcpTimeout = 12 * time.Second

const mcpInstructions = `Beacon makes the short links and QR codes of campaigns and tells what visitors did after them. It also issues the invitation codes that registration takes.
A link belongs to one campaign, which says where it leads, and to one placement in a channel. Create a channel, a placement, a campaign and then the link.
Almost every tool takes app_id and env: read both from get_operator.
Times are RFC 3339.`

// newMCP serves the operator's tools as requests to admin.
func newMCP(admin http.Handler, version string) (http.Handler, error) {
	return httptools.New(httptools.Config{
		Handler: admin,
		Tools:   tools(),
		Probe:   "GET /v1/admin/operator",
		Server:  dock.Options{Name: "beacon", Version: version, Instructions: mcpInstructions, Timeout: mcpTimeout},
	})
}

// callerKey is the context key of the operator of a request from a tool.
type callerKey struct{}

// notingAuth remembers the operator of a request, for logAssisted.
type notingAuth struct{ Authenticator }

func (a notingAuth) Authenticate(r *http.Request) (campaign.Identity, error) {
	id, err := a.Authenticator.Authenticate(r)
	if caller, ok := r.Context().Value(callerKey{}).(*campaign.Identity); ok && err == nil {
		*caller = id
	}
	return id, err
}

// logAssisted logs a request that an AI sent in the name of an operator, which
// the records of who changed what do not tell. next answers with the status.
func logAssisted(r *http.Request, route string, next func(*http.Request) int) {
	if r.Header.Get(httptools.HeaderVia) == "" || !strings.Contains(route, " /v1/admin/") {
		next(r)
		return
	}
	var caller campaign.Identity
	status := next(r.WithContext(context.WithValue(r.Context(), callerKey{}, &caller)))
	level := slog.LevelInfo
	if r.Method == http.MethodGet {
		level = slog.LevelDebug
	}
	// One route stands for the kinds of the catalog and the funnel.
	route = strings.Replace(route, "{action}", r.PathValue("action"), 1)
	slog.Log(r.Context(), level, "console request by an AI", "route", route, "status", status, "operator", caller.UserID,
		"via", r.Header.Get(httptools.HeaderVia), "client", r.Header.Get(httptools.HeaderClient))
}

// tools are the operations of the admin API that Deck calls. The test has the
// reasons for the routes without one.
func tools() []httptools.Tool {
	type tool = httptools.Tool
	type params = map[string]httptools.Param
	text, number, flag := dock.String, dock.Integer, dock.Boolean
	moment := func() dock.Schema { return dock.String().With("format", "date-time") }
	texts := func(about string) dock.Schema { return dock.Array(dock.String()).Describe(about) }

	app := dock.Required("app_id", text().Describe("The app, one of apps in get_operator."))
	env := dock.Required("env", text().Describe("The environment of this Beacon: env in get_operator."))
	// scoped are the arguments of an operation in an app and environment, which
	// are in the query whatever its method is.
	scoped := func(more ...dock.Property) dock.Schema {
		return dock.Object(append([]dock.Property{app, env}, more...)...)
	}
	scope := func(more params) params {
		out := params{"app_id": {In: httptools.InQuery}, "env": {In: httptools.InQuery}}
		maps.Copy(out, more)
		return out
	}
	keyed := params{"idempotency_key": {In: httptools.InHeader, Name: "Idempotency-Key"}}

	status := dock.Required("status", dock.Enum("active", "paused", "revoked").Describe("active, or paused, which stops it for now. revoked stops it for good: it can never be active again."))
	// item are the arguments that saving any kind of item has in common.
	item := func(kind string, more ...dock.Property) dock.Schema {
		return scoped(append([]dock.Property{
			dock.Optional("id", text().Describe("The ID of the "+kind+" to replace, from list_catalog. Leave it out to create one.")),
			dock.Optional("revision", text().Describe("With id: the revision that list_catalog returned. When someone saved it since then, the call fails with \"changed by someone else since it was read\": read it again. Without revision, their change is overwritten.")),
			dock.Required("name", text().Describe("A name for operators, up to 200 bytes.")),
			dock.Optional("idempotency_key", text().Describe("Without id: a new value of your own, such as a UUID, for each item that you create. Repeating a call whose outcome you do not know with the same value returns the item that it created and creates no second one. With other arguments the same value fails with \"already created with other content\". Up to 256 characters.")),
		}, more...)...)
	}
	const replaces = " With an id it replaces the whole item, so send every value that is to stay."

	page := dock.Optional("limit", number().With("minimum", 1).With("maximum", 100).Describe("How many to return, 50 by default."))
	cursor := dock.Optional("cursor", text().Describe("nextCursor of the page before."))
	invitation := dock.Required("id", text().Describe("The invitation's ID, from list_invitations. It is not the code."))

	// Saving a campaign or a link may revoke it, which cannot be undone.
	return []tool{
		{
			Name: "get_operator", Route: "GET /v1/admin/operator",
			Description: "Reads who is signed in, the apps they may manage and the env of this Beacon, which the other tools need, and for one app its destinations, the events " +
				"that reports can count and the attribution. can_enroll true means that they may turn prepared apps on.",
			Input: dock.Object(dock.Optional("app_id", text().Describe("The app to read, by its ID. Without it, the first of apps."))),
		},
		{
			Name: "get_enrollment", Route: "GET /v1/admin/enrollments",
			Description: "Reads whether Beacon is turned on for an app, and whether you can turn it on with enroll_app.",
			Input:       dock.Object(dock.Required("app_id", text().Describe("The app's ID at ward."))),
		},
		{
			Name: "enroll_app", Route: "POST /v1/admin/enrollments", Annotations: httptools.Write(),
			Description: "Turns Beacon on for an app that its deployment has prepared, at once and for good: no tool turns it off. Fails with \"forbidden\" for an app that is not prepared. Repeating it does no harm.",
			Input:       dock.Object(dock.Required("app_id", text().Describe("The app's ID at ward. get_enrollment says can_enroll when it can be turned on."))),
		},
		{
			Name: "get_summary", Route: "GET /v1/admin/summary",
			Description: "Counts the campaigns, channels, placements and links of an app. eligible_campaigns are those that can take new links.",
			Input:       scoped(),
		},
		{
			Name: "list_catalog", Route: "GET /v1/admin/catalog",
			Description: "Lists the campaigns, channels, placements or links of an app, with the items they refer to under related. The items have the revision that saving one again takes. " +
				"The id of a link is its short code and url the address to publish.",
			Input: scoped(
				dock.Required("kind", dock.Enum("campaigns", "channels", "placements", "links").Describe("What to list. Some of the filters are for one kind and are refused with another.")),
				dock.Optional("q", text().Describe("Only items whose name or ID contains this.")),
				dock.Optional("id", text().Describe("Only the item with this exact ID.")),
				dock.Optional("channel", text().Describe("For placements and links: only those in this channel, by its ID.")),
				dock.Optional("campaign", text().Describe("For links: only those of this campaign, by its ID.")),
				dock.Optional("placement", text().Describe("For links: only those of this placement, by its ID.")),
				dock.Optional("active", flag().Describe("For links: true for only those that work now, as their campaign does.")),
				dock.Optional("eligible", flag().Describe("For campaigns: true to leave the revoked ones out.")),
				dock.Optional("limit", number().With("minimum", 1).With("maximum", 100).Describe("How many to return, 20 by default.")),
				dock.Optional("cursor", text().Describe("next_cursor of the page before, with the same filters."))),
		},
		{
			Name: "save_campaign", Route: "POST /v1/admin/campaigns", Annotations: httptools.Destroy(), Params: scope(keyed),
			Description: "Creates a campaign, or changes one and so where all its links lead, at once." + replaces +
				" Pausing it stops its links until it is active again, and revoking it stops them for good.",
			Input: item("campaign",
				dock.Required("destination", text().Describe("The page its links lead to: exactly one of destinations in get_settings.")), status,
				dock.Optional("goal", text().Describe("What it is for, a note of up to 500 bytes. Left out, it is empty.")),
				dock.Optional("starts_at", moment().Describe("When its links begin to work. Left out, at once.")),
				dock.Optional("ends_at", moment().Describe("When its links stop working. Left out, never."))),
		},
		{
			Name: "save_channel", Route: "POST /v1/admin/channels", Annotations: httptools.Write(), Params: scope(keyed),
			Description: "Creates a channel, such as a social network or a print campaign, or renames one.",
			Input:       item("channel"),
		},
		{
			Name: "save_placement", Route: "POST /v1/admin/placements", Annotations: httptools.Write(), Params: scope(keyed),
			Description: "Creates a placement, a spot in a channel where a link is shown, or renames one. It stays in its channel for life.",
			Input:       item("placement", dock.Required("channel", text().Describe("The ID of its channel, from list_catalog. That of an existing placement cannot change."))),
		},
		{
			Name: "save_link", Route: "POST /v1/admin/links", Annotations: httptools.Destroy(), Params: scope(keyed),
			Description: "Creates a short link, whose url is in the answer, or changes one." + replaces +
				" It keeps its campaign and placement for life. Revoking it stops it for good, wherever it is printed or shared.",
			Input: item("link",
				dock.Required("campaign", text().Describe("The ID of its campaign, which cannot change.")),
				dock.Required("placement", text().Describe("The ID of its placement, which cannot change.")), status,
				dock.Optional("expires_at", moment().Describe("When it stops working. Left out, never.")),
				dock.Optional("shareable", flag().Describe("True lets signed-in users of the app make personal links from it. Left out, false, which also stops those already made."))),
		},
		{
			Name: "query_funnel", Route: "POST /v1/admin/funnel", Annotations: httptools.Read(), Params: scope(nil),
			Description: "Reports how many visitors of the links went through steps in this order. For each step: count is the events, unique the visitors with one, and reached those who came through all steps before it. " +
				"A visit may be an automated preview, and a visitor is not a person.",
			Input: scoped(
				dock.Required("steps", texts("1 to 12 event names in order, from events in get_operator. The first is usually redirect, a visit of a link.").With("minItems", 1).With("maxItems", 12)),
				dock.Required("startTime", moment().Describe("The start of the time to report, at most 93 days before endTime.")),
				dock.Required("endTime", moment().Describe("The end of the time to report, which is not part of it.")),
				dock.Optional("campaign", text().Describe("Only visits of this campaign, by its ID.")),
				dock.Optional("channel", text().Describe("Only visits by this channel, by its ID.")),
				dock.Optional("placement", text().Describe("Only visits by this placement, by its ID.")),
				dock.Optional("link", text().Describe("Only visits of this link, by its ID.")),
				dock.Optional("referral", dock.Enum("true").Describe("\"true\" for only visits of users' personal links.")),
				dock.Optional("attribution", dock.Enum("first", "last").Describe("Whether a registration counts for the first or the last visit before it. The app's own rule by default."))),
		},
		{
			Name: "get_settings", Route: "GET /v1/admin/settings",
			Description: "Reads the rules of an app: the destinations that links may lead to, the attribution and its window, and the names of events and conversions. editable says whether you may save them.",
			Input:       scoped(),
		},
		{
			Name: "save_settings", Route: "POST /v1/admin/settings", Annotations: httptools.Write(), Params: scope(nil),
			Description: "Replaces all the rules of an app, at once. It takes the settings role. Read get_settings first and send every value back that is to stay. A destination that an active campaign uses cannot be " +
				"taken away: the answer names the campaigns. Fails with \"changed by someone else since it was read\" when the rules changed since then. From the first save on, those in the configuration file no longer count.",
			Input: scoped(
				dock.Required("revision", text().Describe("The revision that get_settings returned, a string such as \"0\".")),
				dock.Required("destinations", texts("The only pages that links may lead to: 1 to 50 https addresses without a query or fragment.")),
				dock.Required("attribution", dock.Enum("first", "last").Describe("Whether an outcome counts for the first or the last visit before it.")),
				dock.Required("window_days", number().With("minimum", 1).With("maximum", campaign.MaxWindowDays).Describe("For how many days after a visit an outcome counts for it. Visits are deleted after it, 30 days at least.")),
				dock.Required("events", texts("Up to 50 names that anyone may report, in lower case. One that is left out is refused from then on.")),
				dock.Required("conversions", texts("Up to 50 names that only the app's backend may report. None may be in events too."))),
		},
		{
			Name: "list_settings_changes", Route: "GET /v1/admin/settings/changes",
			Description: "Lists who changed the rules of an app, when, and the rules before and after, newest first, 20 at a time.",
			Input:       scoped(dock.Optional("cursor", text().Describe("next_cursor of the page before."))),
		},
		{
			Name: "list_invitations", Route: "GET /v1/admin/invitations",
			Description: "Lists the invitations to register with an app: how often each may be used and was, and whether it is active. Codes are not kept: codeHint is the end of one.",
			Input:       scoped(dock.Optional("batchId", text().Describe("Only those that were issued together, by the batchId.")), page, cursor),
		},
		{
			Name: "issue_invitations", Route: "POST /v1/admin/invitations", Annotations: httptools.Write(), Params: scope(keyed),
			Description: "Makes invitation codes and returns them, this once: they cannot be read again. Whoever has one can register with the app.",
			Input: scoped(
				dock.Required("count", number().With("minimum", 1).With("maximum", 100).Describe("How many codes to make.")),
				dock.Optional("maxUses", number().With("minimum", 1).With("maximum", 10000).Describe("How many people may register with each code, 1 by default.")),
				dock.Optional("expiresAt", moment().Describe("When they stop working, at most 90 days from now. 72 hours from now by default.")),
				dock.Optional("inviterId", text().Describe("The ID of the user who invites. Left out, nobody does.")),
				dock.Optional("idempotency_key", text().Describe("A new value of your own, such as a UUID, for each batch. Repeating a call whose answer was lost with the same value makes new codes in place of those, which stop working. "+
					"It fails with \"invitation conflict\" once one of them was used or revoked. Up to 256 characters."))),
		},
		{
			Name: "revoke_invitation", Route: "POST /v1/admin/invitations/{id}/revoke", Annotations: httptools.Destroy(), Params: scope(nil),
			Description: "Stops an invitation for good, for everybody who has its code. Those who registered with it stay, and a registration that is under way may still finish.",
			Input:       scoped(invitation),
		},
		{
			Name: "list_redemptions", Route: "GET /v1/admin/invitations/{id}/redemptions",
			Description: "Lists the attempts to register with an invitation: the user, when, and whether the registration was confirmed, is reserved, was released or expired.",
			Input:       scoped(invitation, page, cursor),
		},
	}
}
