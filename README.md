# Beacon

Beacon issues short links for campaigns, tracks opt-in visits and attributes
verified outcomes. It serves multiple Ward apps in one environment. Each
app supplies its own event vocabulary, credentials, destinations and role.
Deck renders and exports QR codes locally. Mast owns identity aliases and
aggregate reports. The destination service still authorizes every resource.

## Run

Use Go 1.27 and a dedicated PostgreSQL database. Copy
[the example](deploy/beacon.example.toml) outside the checkout, restrict its
permissions and supply real values. Each app needs a Mast publish key and an
independent high-entropy conversion secret of at least 32 bytes. Do not put
either in Deck or a client. Keep the config readable only by the operator and service account. Use a different
credential set per environment.

```sh
GOWORK=off go build -o bin/beacon ./cmd/beacon
# Set BEACON_DATABASE_URL in the service environment.
bin/beacon -config /etc/beacon/beacon.toml
```

From the Luminyra workspace, use `tug up beacon` for local development. On a systemd host, install the private config in `/etc/beacon/beacon.toml` and optional environment settings in `/etc/beacon/beacon.env`. After publication, `tug deploy beacon <revision> <host>` previews the native binary deployment. The revision must be available on origin/main. The service uses srv to notify the supervisor after the database schema is ready and HTTP has bound its port.

Startup applies the additive [schema](internal/beacon/schema.sql). The
database user needs schema creation privileges for bootstrap. Health checks
use GET /readyz. Restrict
the admin and internal APIs to the console and trusted services respectively.
The public gateway must forward the original Authorization header on user
requests. Apply per-IP limits and CORS for approved origins there. Keep full
paths, query strings, tokens and request bodies out of logs.

## Operate

1. Configure Ward issuer and app audience. jwks_url can override key discovery.
   A manager needs the app role beacon_admin by default. For a central admin
   audience, set admin_app and a distinct admin_role per delegated app. Reusing
   both explicitly grants that role access to all matching apps.
2. Configure Mast with the same app and environment. Enable the Ward platform
   stream for verified user creation. The Mast server must support
   POST /v1/apps/{app}/metrics:funnel. If archiving, keep the reporting
   period plus 30 days of raw events online.
3. Enable the Beacon entry in Deck's static config.json and forward only its admin prefix to this service, as described in Deck's Beacon setup. Create a channel and
   placement, then a campaign and link. Only configured HTTPS pages without
   credentials, query or fragment are allowed. Never authorize a redirector
   or a page that grants private access. Keep `public_url` stable.
4. Distribute the QR or short link. A link belongs to one campaign and one
   placement for life. Edit a campaign destination to update all its links.
   Pause is reversible. Revocation is final. Personal links inherit status,
   dates and shareability. A paused link rejects new redirects, while
   already acquired touches retain their attribution window.

## HTTP contract

| Method and path | Caller and result |
| --- | --- |
| GET /r/{code} | Public, 302 to a fixed destination with a random bc touch. DNT, GPC and HEAD receive no touch. |
| POST /beacon/v1/events | Public JSON with touch, event and platform. The app allowlist limits anonymous events. Once per touch and name. |
| POST /beacon/v1/share | Ward user, JSON with code of a shareable parent. Returns code and url, stable per inviter and link. |
| POST /beacon/v1/bind | Ward user, JSON with touch. The first non-inviter user claims it once. The reply never reveals who claimed it. |
| POST /beacon/v1/forget | Ward user. Deletes own touches, pending deliveries and personal links, and removes inviter references. Mast history is separate. |
| POST /internal/v1/apps/{app}/conversions | Private bearer credential. JSON with id, subject, event and occurred_at in RFC3339. Supply a stable app-wide fact ID per event name. Returns 204 even without a matching touch. |
| GET /v1/admin/operator | Ward operator. Returns allowed apps, environment, destinations and configured events. Pass app_id to select an app. |
| GET /v1/admin/state | Catalog for app_id and env. Personal links and identities are never listed. |
| POST /v1/admin/{kind} | Full object for campaigns, channels, placements or links. Omit id to create. Requires app_id and env. |
| POST /v1/admin/funnel | Report for app_id and env. Body contains startTime, endTime, steps, optional campaign, channel, placement, link, referral and attribution. |

The reporting interval is half-open and at most 93 days. The 1–12 ordered
steps return event count, distinct visitors and visitors reaching the step
in sequence. Unbound visitors are distinct touches, not device identities.
A redirect may be an automated preview. Login counts a successful binding.
A registration must originate in Ward. Attribution selects the first or
last eligible touch in the preceding 720 hours. The report override affects
Ward registrations only. Other conversions use the configured rule when
received. Unmatched conversions leave no stored identity. A delayed client
binding can therefore miss an earlier business outcome. Do not add these
figures to an independent analytics system.

The durable delivery queue retries with backoff. Replicas lease rows using
SKIP LOCKED. Mast deduplicates stable event IDs. Check pending age with
`SELECT app, env, count(*), min(occurred) FROM beacon_delivery WHERE due IS NOT NULL GROUP BY app, env`.
The hourly expiry job deletes touches and their queue records after 30 days,
including undelivered records. Monitor delayed delivery before expiry.
Personal links persist until cleared. To clean them up on account deletion,
subscribe each app to Ward user.deleted on the private POST /internal/v1/ward
endpoint. Supply its ward_webhook_secrets array of whsec_ values. The endpoint
is disabled when no app has a secret. During rotation provide both secrets.
Delivery is signature verified and idempotent. Enable Mast's Ward deletion
consumer separately for historical events.

## Test

Run `GOWORK=off go test -race ./...`. Set BEACON_TEST_DATABASE_URL for an
isolated PostgreSQL schema. A live integration run also accepts
BEACON_TEST_MAST, BEACON_TEST_KEY (a private file for test app demo) and
BEACON_TEST_WARD (a fixture executable taking a subject and timestamp).
These fixtures write only to disposable installations. Tests use a local
signer and real Ward verification, and cover replay, scope, link lifecycle,
referral filters and ordered outcomes.
