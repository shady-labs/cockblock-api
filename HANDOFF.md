# Overline API handoff

## Native agents

The Windows installer registers **Down Bad Agent** with Windows Service Control Manager. It uses automatic startup, Local Service, a service SID with read and execute access to a protected ProgramData folder, and the Application event log. It collects native host metrics and optional private checks. macOS still uses its per-user LaunchAgent, and Linux keeps the Docker `/install.sh` flow. All three use the same one-time enrollment and report endpoints. Go ingestion keeps the OS field and defaults older reports to Linux. See [agent installation and recovery](agent/README.md).

Go 1.25.12 tests and vet passed on Windows, including native counter collection and cancellation of in-flight reports on service stop and shutdown. Linux amd64 and both desktop architectures built. The Linux installer passed shell syntax verification. All six Node tests passed in a test copy with LF migration files. The original Windows checkout converts those files to CRLF, which fails the frozen SQL checksum check. The Go race build needs a C compiler, which is missing on this host.

The Windows x64 build enrolled against a loopback receiver, started through Service Control Manager and delivered a valid Windows host metrics report. The Application log recorded start and stop, and uninstall removed the test service, event source and configuration. Follow-up testing covers the credential ACL from a standard account and reports through sign-out and reboot. Both public Windows downloads from [agent-v1.1.0](https://github.com/shady-labs/cockblock-api/releases/tag/agent-v1.1.0) match the web installer's pins. macOS stays pinned to `agent-v1.0.0`.

## Go API and worker release

The [migration guide](docs/go-migration.md) covers service ownership, test prerequisites and cutover. This branch replaces the hosted Express entry point with Go while preserving the existing database, domains, single Cron and agent contracts. Keep Node as a reference for parity, local SQLite, provisioning and the guarded migration runner. No new migration or account grant is required.

Node and Go matched 35 API checks in both cookie modes plus 39 feature cases. PostgreSQL fixtures exercised tenant isolation, quota races, transactions, leases, webhook retries and admin roles. Chrome virtual authenticators verified Node and Go registration and login across a cutover, including ML-DSA-44 and ES256. A real macOS agent reported to an isolated listener. Windows and Linux payloads were exercised with fixtures. Go vet, race suites, Node tests and Linux compilation passed.

The initial preview lost its Git metadata through .vercelignore. The build now disables VCS stamping. Verify the new Vercel preview using the deployment SHA. On merge confirm the production commit, guarded migrations and read-only runtime preflight. Check worker freshness beyond the 90-second window. The prior Node deployment at commit `0622116` is the rollback target. The local tests never use the pilot database.

## History, checks and rollout

- This master branch was filtered from the combined repo by path. Earlier commit IDs changed. The personal repository retains its original history. Start new branches here. Update the root README, HANDOFF, and CHANGELOG for each change set.
- Local tests passed in both repos. Chrome with a disposable database and a virtual passkey verified the two servers together, including sign-in, role changes, workspace visits, demo navigation, the landing page and public status visibility.

## Native Git deployments

Open a PR for each change. Verify local Node and agent tests, the preview validation log and the production migration check. Retain the prior deployment for rollback.

Vercel builds merges into `master` for production in `team-shady/cockblock-api`. Other branches get preview URLs. Run the [local checks](CONTRIBUTING.md) before merging. Vercel builds do not run the full test suite. Native production builds run pending migrations. The existing scheduler stays in place. Configure a separate preview database and app origin before testing authenticated requests. Keep pilot credentials out of previews.

## Live pilot routing

Use [overline-pilot.vercel.app](https://overline-pilot.vercel.app) for sign-in, agents, webhooks and public links. The personal Vercel project now serves only routing rules. It sends API, auth, installer, heartbeat, health and internal requests directly to the team API and other requests to the team web project. Merges into either repository’s `master` affect the live pilot.

The existing Supabase database and the single 30-second Cron job are unchanged. Cron still posts to the pilot's /internal/tick. Keep the original pilot origin for passkeys. The restricted database connection, CA and worker token are configured on the production API. Never put them in previews. After a release check /health for both services online, /app, /demo, /status/pilot and /install.sh. Verify the worker heartbeat advances.

For a service regression restore its previous working team deployment. For a routing failure promote the last compatible combined deployment from the personal project's history after checking schema compatibility. Keep one scheduler. The router source is in [the web repository](https://github.com/shady-labs/cockblock/blob/master/deploy/pilot/config.json). To rebuild it, copy only that file to .vercel/output/config.json in an empty directory linked to the personal pilot, set .vercel/output/builds.json to `{"target":"production"}`, stage with `vercel deploy --prebuilt --prod --skip-domain`, test the candidate, then promote it. No router deployment is needed for normal releases.

The [README directory tree](README.md#repository-structure) was checked against tracked paths. Update it when moving components. This documentation update requires no deployment.

## Supabase migration automation

Backend master builds use Vercel's npm run build to check and apply pending migrations before the API publishes. Preview builds validate files only. See [release instructions](RELEASING.md#supabase-migrations-on-master).

The pilot already has 001–008. Start with 009 and never replay the baseline. The one-time setup transferred the 20 application tables and change_admin function to overline_migrator. Its credentials are scoped to the production API project, including server functions. Keep master access limited to trusted contributors. The runtime role remains separate. A transactional write probe rolled back cleanly and the runtime role cannot access overline_release.applied or insert admin grants.

Check Vercel logs for “Migration checks complete: production” and the applied file list. Verify /health after a release. If a build fails after SQL commits, use a backward-compatible forward migration. Do not rerun setup-migrator.sql on the pilot.
