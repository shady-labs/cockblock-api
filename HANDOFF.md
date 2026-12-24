# Overline API handoff

This is [shady-labs/cockblock-api](https://github.com/shady-labs/cockblock-api), the public backend repository. The [web repository](https://github.com/shady-labs/cockblock) renders the site, dashboard and public status HTML. See the [repository tree](README.md#repository-structure) and [deployment guide](DEPLOY.md).

## What moved

- api.mjs dispatches workspace routes to src/modules. The auth module verifies passkeys against OVERLINE_APP_ORIGIN, which must be the browser origin. Admin and visit HTML gates return 204 on success. Keep ownership checks on the server and in the database. Workspace visits are one click, limited to 15 minutes and audited.
- src/database contains PostgreSQL and SQLite adapters. src/workers schedules checks and retries. The Go collector and one-line installer remain under agent/. Keep the installer inputs in the deployment bundle. Docker snapshots, private checks and host metrics are submitted through authenticated reports.
- Use Node 24 and Go 1.25. Run npm ci, npm test and go -C agent test -race ./... before release. npm start serves the local API and worker on 4388. The dashboard requires PostgreSQL.
- The combined pilot already has migrations 001–008 and one owner. Its native migration ledger is partial. Keep the frozen baseline, role grants and Vault bootstrap intact. Follow [release setup](RELEASING.md) for 009 onward. OVERLINE_API_CD is opt-in. Never put secrets or per-user grants in Git.
- Use a dedicated API project. Keep existing Cron pointed at the combined deployment until the controlled cutover. At cutover update the single scheduler to the new API and verify /health. Never duplicate production workers.

## History, checks and rollout

- This master branch was filtered from the combined repo by path. Earlier commit IDs changed. The personal repository retains its original history. Start new branches here and update this file before every push.
- Local tests passed in both repos. Chrome with a disposable database and a virtual passkey verified the two servers together, including sign-in, role changes, workspace visits, demo navigation, the landing page and public status visibility. Both Actions workflows passed Actionlint. Check the [Actions runs](https://github.com/shady-labs/cockblock-api/actions) for hosted CI results.
- No hosted cutover was made in this split. The live pilot remains the combined build from 2b26605. The split services still need runtime configuration before cutover. Review the organization's default admin membership before adding deployment credentials.

## First GitHub verification

The [initial push run](https://github.com/shady-labs/cockblock-api/actions/runs/51629585045) returned `startup_failure` with zero runner jobs. GitHub-generated Dependabot runs failed at startup in both repositories too. There were no check annotations or job logs from the API. Check the latest run summary and organization Actions settings before enabling production releases. The cause is unconfirmed.

Verified both GitHub repos by cloning master into separate local folders. Each history contained 15 filtered commits plus the split commit. Clean installs passed five web and five API tests, JavaScript syntax checks, the browser asset build, agent shell syntax, Go vet, race tests and Linux compilation. The pilot and personal GitHub repository were unchanged.

## Native Git deployments

Vercel builds `master` pushes and merges for production in `team-shady/cockblock-api`. Other branches get preview URLs. Keep `OVERLINE_API_CD` unset to avoid duplicate releases. GitHub Actions checks run independently and do not gate native builds. Native builds do not run migrations or move the scheduler. Configure a separate preview database and app origin before testing authenticated requests. Keep pilot credentials out of previews.

The split deployments are separate from the live [personal pilot](https://overline-pilot.vercel.app). Preserve its links, passkey origin and single scheduler until a planned cutover. The split API requires its own runtime configuration. Verify /health before directing users to it.

The [README directory tree](README.md#repository-structure) was checked against tracked paths. Update it when moving components. This documentation update requires no deployment.

Git pushes triggered builds independently of Actions. A ready API build still requires a successful /health check against configured PostgreSQL before cutover. The first branch build on the empty project targeted production, so verify the target before relying on preview isolation.
