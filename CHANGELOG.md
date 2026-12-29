# Changelog

## [Unreleased]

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
