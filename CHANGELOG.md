# Changelog

## Unreleased

### Added

- Added a PostgreSQL-backed Go implementation of the three workspace-key monitor read endpoints, with Node-versus-Go contract tests.
- Added a Go outbox dispatcher and lease-fenced PostgreSQL repository. The dispatcher is exercised with an injected transport, and the existing Node scheduler continues to run production.
- Documented which API modules can migrate without consumer changes and established the README, HANDOFF, and changelog update rule for every change.
