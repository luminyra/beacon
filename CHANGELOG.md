# Changelog

## [Unreleased]

### Added

- `/console/mcp` serves the admin API as MCP tools, so that an AI signed in as an operator can do what the operator can do in Deck. It takes the same access tokens and roles. Requests from tools are logged with the operator and the MCP client.

## [sdk/go 0.2.0] - 2027-01-02

Released as `sdk/go/v0.2.0`.

### Added

- clients: `Invitees` in the Go invitation client. It takes Beacon v0.9.0.

## [0.9.0] - 2027-01-02

Released as `v0.9.0`.

### Added

- The internal action `invitees` returns who registered with the invitations of an inviter, and when, for the application service key.

## [0.8.0] - 2027-01-01

Released as `v0.8.0`.

### Added

- Operators change the rules of an app at run time: its destinations, attribution, attribution window, events and conversions, with `GET` and `POST /v1/admin/settings`. A save is refused with 409 when someone else saved in between, or when it takes a destination away from an active campaign. `GET /v1/admin/settings/changes` lists who changed what.
- It takes the new role `beacon_settings`, or the app's `settings_role`, in addition to its `admin_role`. Nobody has it until it is granted.
- The attribution window can be 1 to 90 days. Touches are kept for the window, and for 30 days at least. Registrations in reports still count for 30 days, as Mast does.
- Migration `004_settings.sql` adds the tables `beacon_settings` and `beacon_settings_changes`. Save no settings until every replica runs this version: an older one goes by its configuration file, and deletes touches after 30 days.

### Changed

- An app without saved settings works by its configuration file and a window of 30 days, as before.
- A conversion is answered with 503 instead of 401 when the database fails while Beacon looks up the app.

## [0.7.0] - 2027-01-01

Released as `v0.7.0`.

### Added

- Catalog items have a `revision`. A save that sends it back is refused with 409 when someone else saved the item in between, instead of undoing their change. Saves without it work as before.
- Creating a campaign, channel, placement or link, or issuing invitation codes as an operator, takes an `Idempotency-Key` header, so that a retry after a lost reply does not create a second one.

## [sdk/typescript 0.1.1] - 2026-12-31

Released as `sdk/typescript/v0.1.1`.

### Added

- clients: The TypeScript client is on npm: `npm install @luminyra/beacon`.

## [sdk/kotlin 0.2.0] - 2026-12-31

Released as `sdk/kotlin/v0.2.0`.

### Added

- clients: The Kotlin client is a Kotlin Multiplatform library for the JVM, Android and iOS.

### Changed

- clients: **Breaking** in Kotlin: `httpClient` is a Ktor `HttpClient` instead of an `OkHttpClient`, network failures are `kotlinx.io.IOException` (still `java.io.IOException` on the JVM and Android), and Android needs API 26.
- clients: In Kotlin, `BeaconAttribution.track` reports the platform `ios` on iOS unless you name one. Elsewhere it stays `android`.

## [0.6.0] - 2026-12-31

Released as `v0.6.0`.

### Dependencies

- Require `ward/sdk v0.15.0`.

### Added

- `reserve` takes an `Idempotency-Key` header: a retry under the same key gets the same hold, which lasts 24 hours. Requests without the header keep their hold of ten minutes.
- `release` finds the hold by `userId` when the reply to `reserve` was lost.

### Changed

- Confirm a live hold even if its invitation expired or was revoked since, and a lapsed one while a use is free. Revoking an invitation stops new reservations and leaves the holds it granted.
- `redeemed` also returns the reservation that is held for a user and not yet confirmed.
- Migration `003_reservation_holders` adds two columns and an index. The previous version runs beside it.
- clients: A request takes at most 30 seconds, in Swift 30 seconds without data, plus the wait of a long poll. TypeScript waited without a limit; set `timeoutMs` for another one.
- clients: The clients are generated from `clients/openapi.json`, which a Go test compares with the handlers. Names and signatures stay.

### Fixed

- `POST /beacon/v1/forget` clears attribution data only. It also revoked every invitation the user had issued and blanked the one they redeemed, which only `user.deleted` from Ward does now.
- clients: Kotlin refuses an enrollment key with a service prefix, such as `berth_enroll_`, as TypeScript and Swift do.

## [0.4.0] - 2026-12-30

Released as `v0.4.0`.

### Added

- Manage app-scoped invitation batches, reservations, redemptions and legacy imports.
- Separate registration and referral service credentials.

## [0.3.0] - 2026-12-30

Released as `v0.3.0`.

### Changed

- Apply versioned Cask migrations to existing and new databases. Keep the migration table private to Beacon.
- Check TOML keys case-sensitively and redact parser errors.
- Limit JSON payloads and use shared Ward user checks.

## [0.2.1] - 2026-12-29

Released as `v0.2.1`.

### Dependencies

- [`beacon`](https://github.com/luminyra/beacon/compare/v0.2.0...v0.2.1) updates its Go module dependencies, including `seal v0.11.0`, `ward/event v0.6.0`, `ward/sdk v0.12.0`.

## [0.2.0] - 2026-12-29

Released as `v0.2.0`.

- Let Ward operators activate prepared apps and report campaign conversions through Mast.

## [0.1.0] - 2026-12-28

Released as `v0.1.0`.

- Manage campaigns, channels, placements, short links and personal referral links per Ward application.
- Attribute visits and trusted conversions through Mast. Report event counts, unique visitors and ordered funnel steps.
- Run as a native Go service with PostgreSQL, TOML configuration and readiness notification for tug and systemd.
