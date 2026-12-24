# Overline API handoff

## Native agents

The `windows-agent-service` branch registers **Down Bad Agent** with Windows Service Control Manager. It uses automatic startup, Local Service, a service SID with read and execute access to a protected ProgramData folder, and the Application event log. It collects native host metrics and optional private checks. macOS still uses its per-user LaunchAgent, and Linux keeps the Docker `/install.sh` flow. All three use the same one-time enrollment and report endpoints. See [agent installation and recovery](agent/README.md).

Go 1.25.12 tests and vet passed on Windows, including native counter collection and cancellation of in-flight reports on service stop and shutdown. Linux amd64 and both desktop architectures built. The Linux installer passed shell syntax verification. All six Node tests passed in a test copy with LF migration files. The original Windows checkout converts those files to CRLF, which fails the frozen SQL checksum check. The Go race build needs a C compiler, which is missing on this host.

The staged Windows x64 build was installed temporarily on Windows. It enrolled against a loopback receiver, started through Service Control Manager and delivered a valid Windows host metrics report. The Application log recorded start and stop, and uninstall removed the test service, event source and configuration. Follow-up testing covers the credential ACL from a standard account and reports through sign-out and reboot. Prepare `agent-v1.1.0` with the Windows x64 and ARM64 builds and their SHA-256 checksums. Publish it before shipping the web branch, and verify both downloads against its pins. macOS stays pinned to `agent-v1.0.0`. Keep the OS field in the pending Go ingestion port.

## Lakshay · Go takeover

The initial Go comparison work merged in PR #3. Start new work on a fresh branch from `master`. Production still runs the Node API and worker. The Go process is a PostgreSQL-backed comparison server on loopback port 4390. Use a disposable database because the Go heartbeat route updates monitor rows.

**Implemented in Go**

| Surface | Coverage |
| --- | --- |
| Service and readiness | `GET /` and `GET /health`, including the 30-second local and 90-second scheduled worker windows. |
| Public status | `GET /status/:slug` and `GET /status/:slug/data`, including published visibility, incident ordering, and full versus compact uptime history. |
| Monitor reads | List, detail, and check history via both `/v1/monitors` bearer keys and `/app/api/monitors` session cookies. |
| Browser identity | `GET /app/auth/session` reads the existing session, account, and workspace records. Issuing, signing out, and switching sessions still belong to Node. |
| Heartbeats | `POST /heartbeat/:token` checks the existing token digest, rejects paused monitors, updates heartbeat and due time, and clears obsolete check leases atomically. |
| Webhook outbox | Go claims, retries, and fences completion against PostgreSQL leases. Tests inject a sender. The Go HTTP binary starts no scheduler or webhook sender. |

**Take these next, in order**

1. **Monitor and workspace writes.** Port input validation and response mapping from `src/modules/monitors/routes.mjs`, tenant checks from `src/database/postgres/index.mjs`, and workspace selection and linking from `src/modules/workspaces/routes.mjs`. Keep quota locks, generated heartbeat capabilities, pause and public visibility settings, check-now cooldowns, and audit rules. Extend the same fixtures to check the resulting rows and errors through bearer and browser-session routes.
2. **Incidents, status settings, and alert writes.** Port `src/modules/{incidents,status-pages,alerts}/routes.mjs`. Preserve public incident visibility, component references, subscription rules, delivery history, test delivery behavior, and error messages. Keep changes that update multiple rows in one transaction.
3. **Monitoring worker and transport.** Port `src/workers/{worker,monitoring,notifications}.mjs`, the authoritative check-result transaction, and `src/network.mjs`. Start with injected probes and senders. Match address and redirect validation, lease fencing, incident transitions, webhook payloads, retry windows, worker heartbeat, and the protected `/internal/tick` contract. Keep the Node scheduler running until the Go scheduler is ready for an isolated rehearsal.
4. **Agent enrollment, reporting, and installer.** Port the installer response and claim/report handling in `api.mjs` and server storage in `src/database/postgres/registry.mjs`. Run the current agent against the Go API with disposable enrollment and existing-token fixtures. The agent itself is already Go.
5. **Passkey ceremonies and admin.** Port `src/modules/auth/{routes,service}.mjs`, admin routes and services, and audit writes. Test existing and freshly enrolled credentials, cookie behavior, session revocation, workspace switching, suspension, owner-only actions, and expiring audited visits on the same browser origin.
6. **Production build and cutover.** Preserve the production migration guard in `scripts/vercel-migrate.mjs` and advisory-lock ledger in `scripts/migrate.mjs`. Decide whether the guarded migration runner stays Node tooling or gets its own verified Go port. Then deploy an isolated Go candidate, run the same-origin and scheduler smoke suite, and switch the existing Vercel alias with the prior Node deployment available for rollback. Keep one production scheduler and the existing Supabase schema, cron URL, runtime role, and browser origin.

**Verified locally:** 35 contract cases and heartbeat database effects matched Node on disposable PostgreSQL in both local HTTP-cookie and HTTPS-cookie configuration. Go vet, Go race tests including live outbox fixtures, a CGO-disabled Go build, and all six existing Node tests passed. The earlier Go agent race tests also passed. Production Vercel and Supabase configuration, the frontend repo, and the Linux agent are unchanged by this branch.

See [the Go migration guide](docs/go-migration.md) for entry points, local verification, database invariants, and cutover gates. See [the changelog](CHANGELOG.md) for the branch history.

This is [shady-labs/cockblock-api](https://github.com/shady-labs/cockblock-api), the public backend repository. The [web repository](https://github.com/shady-labs/cockblock) renders the site, dashboard and public status HTML. See the [repository tree](README.md#repository-structure) and [deployment guide](DEPLOY.md).

## What moved

- api.mjs dispatches workspace routes to src/modules. The auth module verifies passkeys against OVERLINE_APP_ORIGIN, which must be the browser origin. Admin and visit HTML gates return 204 on success. Keep ownership checks on the server and in the database. Workspace visits are one click, limited to 15 minutes and audited.
- src/database contains PostgreSQL and SQLite adapters. src/workers schedules checks and retries. The Go collector and one-line installer remain under agent/. Keep the installer inputs in the deployment bundle. Docker snapshots, private checks and host metrics are submitted through authenticated reports.
- Use Node 24 and Go 1.25. Run npm ci, npm test and go -C agent test -race ./... before release. npm start serves the local API and worker on 4388. The dashboard requires PostgreSQL.
- The combined pilot already has migrations 001–008 and one owner. Its native migration ledger is partial. Keep the frozen baseline, role grants and Vault bootstrap intact. Follow [release setup](RELEASING.md) for 009 onward. Never put secrets or per-user grants in Git.

## History, checks and rollout

- This master branch was filtered from the combined repo by path. Earlier commit IDs changed. The personal repository retains its original history. Start new branches here. Update the root README, HANDOFF, and CHANGELOG for each change set.
- Local tests passed in both repos. Chrome with a disposable database and a virtual passkey verified the two servers together, including sign-in, role changes, workspace visits, demo navigation, the landing page and public status visibility.

## Local verification and workflow changes

Six Node tests, agent vet and race checks, and installer syntax passed. The cleanup PR removes only workflow configuration and updates documentation. Verify the Vercel deployment after merge.

The former GitHub Actions test and optional release workflow was removed after GitHub blocked jobs before startup. Vercel handles previews and production through its Git integration. Check the preview before merge and verify the live commit and pilot health afterward.

Verified both GitHub repos by cloning master into separate local folders. Each history contained 15 filtered commits plus the split commit. Clean installs passed five web and five API tests, JavaScript syntax checks, the browser asset build, agent shell syntax, Go vet, race tests and Linux compilation. The pilot and personal GitHub repository were unchanged.

## Native Git deployments

Open a PR for each change. Verify local Node and agent tests, the preview validation log and the production migration check. The Node API remains live during the Go migration.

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
