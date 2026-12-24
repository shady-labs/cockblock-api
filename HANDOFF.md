# Overline API handoff

## Go migration branch

- Added a Go implementation of the three workspace-key monitor reads, with a scoped read-only PostgreSQL snapshot and verified TLS. The existing Node app still owns deployment, writes, passkeys, admin, agent endpoints, and the worker.
- The Go race tests, Go vet, Linux agent race tests, and six Node tests passed. The local PostgreSQL contract harness matched 13 requests, including tenant isolation, errors, recent checks, and history cursor behavior.
- Ported the Go outbox dispatcher and PostgreSQL lease repository. Verified concurrent claims, expired lease recovery, fenced completions, and retry IDs with an injected sender. The Go command starts no scheduler.
- Next in Go are health and public status reads, followed by session-scoped workspace routes. The [compatibility map](docs/go-migration.md#migration-order-with-stable-consumers) records the contracts for the frontend, agent, and scheduler.
- This branch adds no migrations and leaves Vercel runtime configuration in place. See [the migration notes](docs/go-migration.md) for the event-driven write-side design, compatibility gates, and production cutover.

This is [shady-labs/cockblock-api](https://github.com/shady-labs/cockblock-api), the public backend repository. The [web repository](https://github.com/shady-labs/cockblock) renders the site, dashboard and public status HTML. See the [repository tree](README.md#repository-structure) and [deployment guide](DEPLOY.md).

## What moved

- api.mjs dispatches workspace routes to src/modules. The auth module verifies passkeys against OVERLINE_APP_ORIGIN, which must be the browser origin. Admin and visit HTML gates return 204 on success. Keep ownership checks on the server and in the database. Workspace visits are one click, limited to 15 minutes and audited.
- src/database contains PostgreSQL and SQLite adapters. src/workers schedules checks and retries. The Go collector and one-line installer remain under agent/. Keep the installer inputs in the deployment bundle. Docker snapshots, private checks and host metrics are submitted through authenticated reports.
- Use Node 24 and Go 1.25. Run npm ci, npm test and go -C agent test -race ./... before release. npm start serves the local API and worker on 4388. The dashboard requires PostgreSQL.
- The combined pilot already has migrations 001–008 and one owner. Its native migration ledger is partial. Keep the frozen baseline, role grants and Vault bootstrap intact. Follow [release setup](RELEASING.md) for 009 onward. OVERLINE_API_CD is opt-in. Never put secrets or per-user grants in Git.

## History, checks and rollout

- This master branch was filtered from the combined repo by path. Earlier commit IDs changed. The personal repository retains its original history. Start new branches here. Update the root README, HANDOFF, and CHANGELOG for each change set.
- Local tests passed in both repos. Chrome with a disposable database and a virtual passkey verified the two servers together, including sign-in, role changes, workspace visits, demo navigation, the landing page and public status visibility. Both Actions workflows passed Actionlint. Check the [Actions runs](https://github.com/shady-labs/cockblock-api/actions) for hosted CI results.

## First GitHub verification

The [initial push run](https://github.com/shady-labs/cockblock-api/actions/runs/51629585045) returned `startup_failure` with zero runner jobs. GitHub-generated Dependabot runs failed at startup in both repositories too. There were no check annotations or job logs from the API. Check the latest run summary and organization Actions settings before enabling production releases. The cause is unconfirmed.

Verified both GitHub repos by cloning master into separate local folders. Each history contained 15 filtered commits plus the split commit. Clean installs passed five web and five API tests, JavaScript syntax checks, the browser asset build, agent shell syntax, Go vet, race tests and Linux compilation. The pilot and personal GitHub repository were unchanged.

## Native Git deployments

Vercel builds `master` pushes and merges for production in `team-shady/cockblock-api`. Other branches get preview URLs. Keep `OVERLINE_API_CD` unset to avoid duplicate releases. GitHub Actions checks run independently and do not gate native builds. Native production builds run pending migrations. The existing scheduler stays in place. Configure a separate preview database and app origin before testing authenticated requests. Keep pilot credentials out of previews.

## Live pilot routing

Use [overline-pilot.vercel.app](https://overline-pilot.vercel.app) for sign-in, agents, webhooks and public links. The personal Vercel project now serves only routing rules. It sends API, auth, installer, heartbeat, health and internal requests directly to the team API and other requests to the team web project. Production pushes to either master affect the live pilot. Use a branch for review.

The existing Supabase database and the single 30-second Cron job are unchanged. Cron still posts to the pilot's /internal/tick. Keep the original pilot origin for passkeys. The restricted database connection, CA and worker token are configured on the production API. Never put them in previews. After a release check /health for both services online, /app, /demo, /status/pilot and /install.sh. Verify the worker heartbeat advances.

For a service regression restore its previous working team deployment. For a routing failure promote the last compatible combined deployment from the personal project's history after checking schema compatibility. Keep one scheduler. The router source is in [the web repository](https://github.com/shady-labs/cockblock/blob/master/deploy/pilot/config.json). To rebuild it, copy only that file to .vercel/output/config.json in an empty directory linked to the personal pilot, set .vercel/output/builds.json to `{"target":"production"}`, stage with `vercel deploy --prebuilt --prod --skip-domain`, test the candidate, then promote it. No router deployment is needed for normal releases.

The [README directory tree](README.md#repository-structure) was checked against tracked paths. Update it when moving components. This documentation update requires no deployment.

## Supabase migration automation

Backend master builds use Vercel's npm run build to check and apply pending migrations before the API publishes. The GitHub Actions release flag stays off. Preview builds validate files only. See [release instructions](RELEASING.md#supabase-migrations-on-master).

The pilot already has 001–008. Start with 009 and never replay the baseline. The one-time setup transferred the 20 application tables and change_admin function to overline_migrator. Its credentials are scoped to the production API project, including server functions. Keep master access limited to trusted contributors. The runtime role remains separate. A transactional write probe rolled back cleanly and the runtime role cannot access overline_release.applied or insert admin grants.

Check Vercel logs for “Migration checks complete: production” and the applied file list. Verify /health after a release. If a build fails after SQL commits, use a backward-compatible forward migration. Do not rerun setup-migrator.sql on the pilot.
