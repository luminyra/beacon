<img align="right" src="https://images.luminyra.dev/luminyra/github/beacon/logo-v5.webp" alt="Beacon" width="96" height="96">

# Beacon

Beacon issues short links for campaigns, tracks opt-in visits and attributes
verified outcomes. It serves multiple Ward apps in one environment. Each
app supplies its own event vocabulary, credentials, destinations and role.
Deck renders and exports QR codes locally. Mast owns identity aliases and
aggregate reports. The destination service still authorizes every resource.

[Documentation](https://luminyra.dev/en/docs/beacon/) · [Go SDK](sdk/go/README.md)

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/beacon/cover.webp" alt="A red and white lighthouse above the waves." width="640"></p>

**Client SDKs** · [TypeScript](sdk/typescript) · [Swift](sdk/swift) · [Kotlin](sdk/kotlin)

Use these clients for redirects, attribution events and user binding. Obtain consent before tracking or binding a visit.

## Run

Use Go 1.27 and a dedicated PostgreSQL database. Copy
[the example](deploy/beacon.example.toml) outside the checkout, restrict its
permissions and supply real values. Match the case of the TOML keys in the
example. Unknown keys and malformed TOML produce the same redacted error.
Each app needs a Mast publish key and an
independent high-entropy conversion secret of at least 32 bytes. Do not put
either in Deck or a client. Keep the config readable only by the operator and service account. Use a different
credential set per environment.

```sh
GOWORK=off go build -o bin/beacon ./cmd/beacon
# Set BEACON_DATABASE_URL in the service environment.
bin/beacon -config /etc/beacon/beacon.toml
```

From the Luminyra workspace, use `tug up beacon` for local development. On a systemd host, install the private config in `/etc/beacon/beacon.toml` and optional environment settings in `/etc/beacon/beacon.env`. After publication, `tug deploy beacon <revision> <host>` previews the native binary deployment. The revision must be available on origin/main. The service uses srv to notify the supervisor after the database schema is ready and HTTP has bound its port.

Startup applies [versioned migrations](internal/adapter/persistence/migrations)
through Cask. The first migration also works on an existing Beacon database.
The database user needs permission to create objects in the target schema.
Keep `cask_migrations` private to Beacon. Subsequent starts check the migration
history and stop on a conflict. Health checks use `GET /readyz`. Restrict the
admin and internal APIs to the console and trusted services respectively.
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
   placement, then a campaign and link. Only allowed HTTPS pages without
   credentials, query or fragment are allowed. Never authorize a redirector
   or a page that grants private access. Keep `public_url` stable.
4. Distribute the QR or short link. A link belongs to one campaign and one
   placement for life. Edit a campaign destination to update all its links.
   Pause is reversible. Revocation is final. Personal links inherit status,
   dates and shareability. A paused link rejects new redirects, while
   already acquired touches retain their attribution window.

### Change the rules of an app

The destinations, the attribution, the events and the conversions of an app in
the configuration file hold until an operator saves settings for it, in Deck or
with POST /v1/admin/settings. Saved settings replace all of them, take effect on
every replica at once and survive restarts. From then on those of the file no
longer count, so a page removed from the file alone stays allowed. To go by the
file again, delete the app's row in `beacon_settings`. IDs, keys, webhook
secrets, `public_url` and the management roles stay in the file.

Changing settings takes the role `beacon_settings` besides the app's
`admin_role`, in the same audience. Name another one with `settings_role`. The
destinations are what keeps links from leading anywhere, so give the role to
those you would let edit the file. Naming the `admin_role` itself lets every
campaign manager change them.

| Setting | Bounds | Without one |
| --- | --- | --- |
| `destinations` | 1 to 50 HTTPS pages without credentials, query or fragment, up to 2000 bytes each | The file's |
| `attribution` | `first` or `last` | The file's, or `last` |
| `window_days` | 1 to 90 | 30 |
| `events` | Up to 50 names that anyone may report. `redirect` and `login` are Beacon's own | The file's |
| `conversions` | Up to 50 names that only the app's backend may report, none of them in `events` | The file's |

- **A destination in use.** A save that removes the destination of an active
  campaign which has not ended is refused with 409, and the answer lists up to 20
  such `campaigns`. Give them another page, or pause them, which stops their
  links at once. A paused, ended or revoked campaign does not hold its page, and
  needs an allowed one to run again.
- **The window** is how long after a visit the app's events, a sign-in and the
  outcomes that its backend reports count for the visit. A change applies to the
  visits there are. Registrations in reports are matched by Mast, always within
  30 days.
- **How long visits are kept** is the window, and 30 days at least. A longer
  window finds only the visits that were not deleted yet, and after a shorter one
  those past it are deleted within the hour. Visits kept longer are personal data
  kept longer: check that your privacy policy allows it.
- **A removed event** is refused from then on. What was counted stays in Mast.
  Update the apps and backends that send it first. Do not turn a conversion into
  an event: anyone could then report it under the name.

Every save is recorded with the user ID of its operator and the settings before
and after it. Saved settings that cannot be read stop the app rather than bring
back those of the file.

### Activate a prepared app from Deck

Existing `[[apps]]` entries stay active. To let operators activate additional
apps at runtime, use the optional enrollment section in the [example TOML](deploy/beacon.example.toml).
Set `enrollment.admin_app` to a dedicated Ward operator sign-in audience and
`enrollment.role` to its application-level provisioning role. Grant that role
to the people who should activate prepared apps. A tenant app cannot be the
provisioning audience. Campaign management remains a separate role. A signed
machine token or a bearer for a different audience cannot activate an app.

Prepare one `[[enrollment.targets]]` per eligible Ward app. The deployment
administrator verifies the app ID and supplies its own Mast publisher key,
conversion secret, management delegation, stable public URL and allowed
destinations. These profiles use the same validation as static apps. Target
IDs, Mast keys and conversion keys cannot be reused. A prepared target’s Ward webhook secrets must also be unique to that app. Do not copy a profile's
keys from another app. New installations can start with prepared targets
alone. Without this optional section no caller has provisioning authority.

Deploy the same private configuration to every replica. Preparing a new target
or rotating credentials requires reloading the configuration by restarting
Beacon. Activating an already prepared target from Deck is immediate across
replicas and survives restarts. PostgreSQL stores the issuer, environment,
target app ID, management audience/role, approving user and activation time.
No secrets or URLs enter this record. A stale activation cannot enable a
profile with a changed management audience or role. In that case a deployment
administrator must review the change and remove the old enrollment record
before activating again. Removing the target from configuration stops serving
it. Removing the corresponding database row additionally requires fresh
approval if the same profile is reintroduced. A static app is managed solely
by its deployment configuration.

## HTTP contract

<p align="center"><a href="https://images.luminyra.dev/luminyra/github/beacon/demo.webp"><img src="https://images.luminyra.dev/luminyra/github/beacon/demo.webp" alt="A Spring launch short link connects an opt-in visit to a registration verified by Ward." width="840"></a></p>

| Method and path | Caller and result |
| --- | --- |
| GET /r/{code} | Public, 302 to a fixed destination with a random bc touch. DNT, GPC and HEAD receive no touch. |
| POST /beacon/v1/events | Public JSON with touch, event and platform. The app allowlist limits anonymous events. Once per touch and name. |
| POST /beacon/v1/share | Ward user, JSON with code of a shareable parent. Returns code and url, stable per inviter and link. |
| POST /beacon/v1/bind | Ward user, JSON with touch. The first non-inviter user claims it once. The reply never reveals who claimed it. |
| POST /beacon/v1/forget | Ward user. Deletes own touches, pending deliveries and personal links, and removes inviter references. Leaves the [invitations](#registration-invitations) the user issued and the one they redeemed alone. Mast history is separate. |
| POST /internal/v1/apps/{app}/conversions | Private bearer credential. JSON with id, subject, event and occurred_at in RFC3339. Supply a stable app-wide fact ID per event name. Returns 204 even without a matching touch. |
| GET /v1/admin/operator | Ward operator. Returns allowed apps, environment, destinations, events, attribution and window_days. Pass app_id to select an app. A human provisioner also sees can_enroll=true and may have an empty apps list. Provisioning alone exposes no campaigns, destinations or events. |
| GET /v1/admin/enrollments?app_id={id} | Human provisioner receives enabled and can_enroll for that exact target. Its campaign operator can read enabled status only after activation. Other callers receive 403. |
| POST /v1/admin/enrollments | Human provisioner. Body contains only app_id. Optional query app_id must match. Activates the corresponding prepared profile and returns enabled=true. Repeating activation is idempotent. Unknown or static targets cannot be written. Conflicting stored delegation returns 409. |
| GET /v1/admin/settings | The [rules of an app](#change-the-rules-of-an-app) for app_id and env, with `revision`, `saved` (false while those of the file hold), `editable` (whether the caller may save), `updated_by` and `updated_at`. |
| POST /v1/admin/settings | Operator with the settings role. Body contains destinations, attribution, window_days, events, conversions and the `revision` that was read, which is required. Returns 409 if the settings were saved in between, or an active campaign uses a removed destination. |
| GET /v1/admin/settings/changes | Saves for app_id and env, newest first, 20 a page: `revision`, `actor`, `changed_at`, `before` and `after`. Pass `next_cursor` as `cursor`. |
| GET /v1/admin/state | Catalog for app_id and env. Personal links and identities are never listed. |
| GET /v1/admin/summary | Counts of campaigns, channels, placements and links for app_id and env, plus eligible_campaigns (campaigns available for new links). |
| GET /v1/admin/catalog | One page of the requested kind in app_id and env, with related campaigns, placements and channels referenced by the page. |
| POST /v1/admin/{kind} | Full object for campaigns, channels, placements or links. Omit id to create. Requires app_id and env. See [saving](#saving-catalog-objects) for retries and concurrent changes. |
| POST /v1/admin/funnel | Report for app_id and env. Body contains startTime, endTime, steps, optional campaign, channel, placement, link, referral and attribution. |
| POST /console/mcp | The admin operations as [tools for an AI](#operate-from-an-ai). |

For catalog pages, pass `kind` (campaigns, channels, placements or links) and
optionally `q` for a case-insensitive substring of the name or ID. The ID
of a link is its short code. Pass `id` for an exact lookup. Placements and
links accept `channel`. Links also accept `campaign` and `placement`. Use
`eligible=true` on campaigns to exclude revoked ones, or `active=true` on
links to select codes whose link and campaign are active and in their time
windows. Each links page includes `active_count` over all matching pages.
The default `limit` is 20 (maximum 100). Results are ordered by creation
time, then ID. Send `next_cursor` as `cursor` with the same scope and filters
to continue. The final page omits `next_cursor`.

### Saving catalog objects

Every catalog item has a `revision`. Send it back with a save, and Beacon
answers 409 when the item was saved by anyone in between, so that nobody's
change is undone unseen. Read the item again then. A save without `revision`
overwrites the item, and the answer to a save has none.

Send an `Idempotency-Key` header with a create to make a retry safe. The same
key, kind and content from the same operator return the item created first; the
same key with other content returns 409.

The reporting interval is half-open and at most 93 days. The 1–12 ordered
steps return event count, distinct visitors and visitors reaching the step
in sequence. Unbound visitors are distinct touches, not device identities.
A redirect may be an automated preview. Login counts a successful binding.
A registration must originate in Ward. Attribution selects the first or
last eligible touch in the preceding 720 hours, or in the app's window for what
its backend reports. The report override affects
Ward registrations only. Other conversions use the configured rule when
received. Unmatched conversions leave no stored identity. A delayed client
binding can therefore miss an earlier business outcome. Do not add these
figures to an independent analytics system.

The durable delivery queue retries with backoff. Replicas lease rows using
SKIP LOCKED. Mast deduplicates stable event IDs. Check pending age with
`SELECT app, env, count(*), min(occurred) FROM beacon_delivery WHERE due IS NOT NULL GROUP BY app, env`.
The hourly expiry job deletes touches and their queue records after 30 days, or
after the app's window if that is longer. Undelivered records are given up after
30 days in any case, as Mast would move them to a later day. Monitor delayed delivery before expiry.
Personal links persist until cleared. To clean them up on account deletion,
subscribe each app to Ward user.deleted on the private POST /internal/v1/ward
endpoint. Supply its ward_webhook_secrets array of whsec_ values. The endpoint
is disabled when no app has a secret. During rotation provide both secrets.
A deletion clears everything `POST /beacon/v1/forget` does. It also revokes the
invitations the user issued and removes the user from them and from the record
of the invitation they redeemed, whose use stays spent.
Delivery is signature verified and idempotent. Enable Mast's Ward deletion
consumer separately for historical events.

### Operate from an AI

`/console/mcp` serves what Deck does here as tools of the
[Model Context Protocol](https://modelcontextprotocol.io) (Streamable HTTP,
without sessions), such as `save_link`, `query_funnel` and `issue_invitations`.
Deck's [MCP endpoint](https://github.com/luminyra/deck#mcp-operate-deck-from-an-ai)
calls it at the address of the admin API, so restrict it in the same way. Every
request, `tools/list` among them, needs the access token of an operator. A call
is a request to the admin route, with the same roles, checks and errors.

Beacon logs each of them as `console request by an AI`, with the route, the
status, the operator and the name of the client, and never with arguments or
results. Requests that only read with `GET` are logged at the debug level.

## Test

Run `GOWORK=off go test -race ./...`. Set BEACON_TEST_DATABASE_URL for an
isolated PostgreSQL schema. A live integration run also accepts
BEACON_TEST_MAST, BEACON_TEST_KEY (a private file for test app demo) and
BEACON_TEST_WARD (a fixture executable taking a subject and timestamp).
These fixtures write only to disposable installations. Tests use a local
signer and real Ward verification, and cover replay, scope, link lifecycle,
referral filters and ordered outcomes.

## Registration invitations

Registration eligibility is separate from referral links and attribution.
Beacon stores capacity and redemptions per deployment environment and app.
Ward owns account creation. Application backends own contact relationships,
private invitee hints and user-facing policy. No public Beacon route accepts
a registration code.

Configure separate high-entropy Bearer secrets of at least 32 bytes for each
app and environment. Ward uses `invitation_key`. Only the trusted application
backend receives `invitation_service_key`. An empty key disables that class of
internal requests. Keep internal routes private, protect transport and
rate-limit public registration and preview attempts upstream. Never expose
service keys to clients, log request bodies or put codes in query strings.

Codes default to twelve symbols. For an existing five-symbol deployment set
`invitation_prefix = "AHA"` before importing or issuing codes. Keep this
setting stable. Beacon normalizes case and separators, accepts the suffix alone,
and stores the lowercase SHA-256 hex digest of the full canonical code and its
last two symbols. Short legacy codes have limited entropy. Protect database
backups accordingly.

### Operators

Use the existing Ward admin audience and role with `app_id` and `env` query
parameters on each route. Times are RFC 3339. Pages have `items` and
`nextCursor`. Pass the latter back as `cursor` until empty. Pages use
lexicographic ID order, with a default limit of 50 and maximum of 100.

- POST `/v1/admin/invitations` accepts `count` (1–100), optional `maxUses`
  (1–10000), `expiresAt` (up to 90 days) and `inviterId`. The atomic batch
  returns `batchId` and `items` with plaintext `code` only on issuance. With an
  `Idempotency-Key` header, a retry under the same key by the same operator
  replaces the batch: it returns new codes under the same `batchId`, and those
  of the lost reply stop working. Once one of them was used or revoked, it
  returns 409. Use a new key for each batch.
- GET `/v1/admin/invitations` optionally filters by `batchId`. Item fields
  include `id`, `batchId`, `inviterId`, `admin`, `codeHint`, `maxUses`,
  `usedCount`, `reservedCount`, `createdAt`, `expiresAt` and `status`
  (active, expired, exhausted or revoked). Temporary holds reduce available
  capacity without increasing the confirmed count.
- POST `/v1/admin/invitations/{id}/revoke` stops new reservations. One made
  before can still be confirmed, as its account may already exist.
- GET `/v1/admin/invitations/{id}/redemptions` returns reserved, released,
  expired and confirmed attempts, including confirmation timestamps.

### Internal POST /internal/v1/apps/{app}/invitations/{action}

Ward actions use the admission key.

- `reserve` takes `code` and a stable opaque `requestId` unique to one signup,
  which Ward makes the ID of the user. Returns `reservationId`, `inviteId`,
  `inviterId` and `admin`. Retry with the same request and code. Start a new
  request after release or timeout.
  - With an `Idempotency-Key` header, the hold belongs to the holder of that
    key and lasts 24 hours from the last such request. A later request with the
    same key and code gets the same hold, so a caller who lost the reply is not
    refused its own code. Any other key counts as somebody else. Derive the key
    from who signs up, such as an HMAC of the address, never from the code alone.
  - Without the header, the hold belongs to one request and lasts ten minutes.
- `confirm` takes `reservationId` and `userId`. A user may redeem once per
  scope and cannot redeem their own invitation. Same-user retries succeed.
- `release` takes `reservationId` for an unconfirmed hold. Supply `userId`
  only for an account that is known not to exist, as a matching confirmation
  will also be undone. A shared hold ends when each of its requests released it.
  With `userId` alone it releases the open hold of the request of that name, for
  a caller who lost the reply to `reserve`.

The confirmed uses and live holds of a code together never exceed `maxUses`:

- A live hold counts as a use, so it can be confirmed even if the invitation
  was revoked or expired since. Neither admits anyone new.
- A hold that lapsed counts no more. A late confirmation still succeeds while
  a use is free, and is refused with 409 once others took them all.
- A released hold can never be confirmed.

A hold that is neither confirmed nor released lapses by itself, so there is
nothing for an operator to clean up. Issue another code to whoever cannot wait.

The following actions require the application service key. Derive actor
and admin privileges from authenticated server state.

- `issue` takes `inviterId`, optional `admin`, `maxUses` and `ttlSeconds`.
  Defaults are one use and 72 hours, with a one-hour minimum. Standard
  issuers have at most 20 open invitations, 10 uses each and seven days.
- `list` takes `inviterId`, optional `limit` and `cursor`.
- `invitees` takes `inviterId`, optional `limit` and `cursor`. It returns
  `inviteId`, `userId` and `confirmedAt` of each account that registered with an
  invitation of that inviter, the latest first. Deleted accounts are left out,
  so there can be fewer than `usedCount` says.
- `check` takes `code` and returns metadata even for inactive codes. Only
  a successful Ward reservation and confirmation grant admission.
- `redeemed` takes `userId` and returns the reservation identity, confirmed or
  still held for that user, as Ward confirms just after it creates the account.
- `revoke` takes `id`, `inviterId` and optional `admin`. `revokeAll` takes
  `inviterId`. Configure Ward deletion webhooks for subject erasure.
- `import` takes one legacy snapshot with `id`, `inviterId`, `admin`,
  `codeHash`, `codeHint`, `maxUses`, `createdAt`, `expiresAt`, `revoked`
  and `redemptions` containing `userId` and `confirmedAt`. Freeze old writes,
  import in a stable order, compare counts and switch all writers together.
  Identical retries succeed. Conflicting snapshots fail without replacement.

Success returns HTTP 200. Invalid input, missing credentials, forbidden
scope, missing records and state conflicts use 400, 401, 403, 404 and 409
respectively. For errors and outages, keep registration closed.
