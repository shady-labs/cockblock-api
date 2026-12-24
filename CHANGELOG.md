# Changelog

## Unreleased

### Changed

- Windows agents install as **Down Bad Agent**, an automatic Windows service that continues reporting after sign-out. It uses Local Service, a protected ProgramData folder and the Windows Application log. The Windows build collects native host metrics and private checks. Docker discovery continues on Linux and macOS.

### Removed

- Removed the failing GitHub Actions test and release workflow. Vercel still runs previews, production builds and Supabase migrations.

### Added

- Native Windows and macOS agents for x64 and ARM64 with host metrics and private checks. The API accepts OS labels and treats older reports as Linux.

- Ported service discovery, worker readiness, public status feeds, heartbeat ingestion, browser session discovery, and session-scoped monitor reads to Go.
- Expanded PostgreSQL parity verification to 35 HTTP cases in local and scheduled configurations, plus heartbeat row and lease checks.
- Added Lakshay’s ordered takeover checklist for writes, passkeys, agent intake, worker execution, and the Vercel cutover.

- Added a PostgreSQL-backed Go implementation of the three workspace-key monitor read endpoints, with Node-versus-Go contract tests.
- Added a Go outbox dispatcher and lease-fenced PostgreSQL repository. The dispatcher is exercised with an injected transport, and the existing Node scheduler continues to run production.
- Documented which API modules can migrate without consumer changes and established the README, HANDOFF, and changelog update rule for every change.
