# Releasing Overline API

Vercel builds `master` pushes and merges for production in `team-shady/cockblock-api`. Other branches get preview URLs. Keep `OVERLINE_API_CD` unset to avoid duplicate releases. GitHub Actions checks run independently and do not gate native builds. The native production build checks migrations before publishing the API. The scheduler stays in place. Configure a separate preview database and app origin before testing authenticated requests.

## Supabase migrations on master

Activation requires the one-time role setup and Vercel production secrets below before merging this branch.

Add the next file under `supabase/migrations/`, starting with `009_short_description.sql`. Keep numbers contiguous and applied files immutable. Leave transaction control to the runner. Use backward-compatible SQL so the previous API can run during deployment. Grant only the runtime privileges needed for new objects. Run `npm test` before pushing. Preview builds validate file names and the frozen baseline without connecting to production.

On every production Git build, `scripts/vercel-migrate.mjs` checks repository, branch and deployment context. It uses the TLS session pooler on port 5432, acquires a transaction lock, checks the schema and verifies the hashes in `overline_release.applied`. Files 001–008 are already installed. Only pending SQL runs. A failure stops the build. A subsequent Vercel failure or application rollback cannot undo a committed migration. Fix forward with another file. Never run a second migration pipeline alongside this one.

For a new environment review `supabase/setup-migrator.sql` after installing 001–008. The bootstrap changes ownership of application tables and the admin function. Assign the role a generated login securely. Configure production-only SUPABASE_PROJECT_REF, SUPABASE_MIGRATION_URL (overline_migrator.<ref> session pooler), and OVERLINE_DATABASE_CA on the API project. Vercel project secrets are also available to server functions. Keep deploy access restricted. Application queries continue using OVERLINE_DATABASE_URL and the restricted runtime role.

## Live pilot routing

Use [overline-pilot.vercel.app](https://overline-pilot.vercel.app) for sign-in, agents, webhooks and public links. The personal Vercel project now serves only routing rules. It sends API, auth, installer, heartbeat, health and internal requests directly to the team API and other requests to the team web project. Production pushes to either master affect the live pilot. Use a branch for review.

The existing Supabase database and the single 30-second Cron job are unchanged. Cron still posts to the pilot's /internal/tick. Keep the original pilot origin for passkeys. The restricted database connection, CA and worker token are configured on the production API. Never put them in previews. After a release check /health for both services online, /app, /demo, /status/pilot and /install.sh. Verify the worker heartbeat advances.

For a service regression restore its previous working team deployment. For a routing failure promote the last compatible combined deployment from the personal project's history after checking schema compatibility. Keep one scheduler. The router source is in [the web repository](https://github.com/shady-labs/cockblock/blob/master/deploy/pilot/config.json). To rebuild it, copy only that file to .vercel/output/config.json in an empty directory linked to the personal pilot, set .vercel/output/builds.json to `{"target":"production"}`, stage with `vercel deploy --prebuilt --prod --skip-domain`, test the candidate, then promote it. No router deployment is needed for normal releases.

## Alternative release through GitHub Actions

Use these instructions only if switching away from native Git deployments. The [workflow](.github/workflows/overline.yml) runs **API, database and agent** on each branch push and PR. No production secrets are required by checks. Only successful master pushes or manual Actions runs on master can release. Keep `OVERLINE_API_CD` unset until ready.

1. Use a separate Vercel project for this repository. Disable parallel automatic Git deployments. Follow [DEPLOY.md](DEPLOY.md) to configure PostgreSQL, the frontend origin and the scheduler. Verify the existing 001–008 baseline before turning on automated migrations.
2. Restrict write access and protect master with the CI check. Restrict the GitHub `production` environment to master. If the organization plan lacks these controls, leave CD off. Review inherited permissions before storing any secrets.
3. Set environment variables `VERCEL_ORG_ID`, `VERCEL_PROJECT_ID` and `RELEASE_ORIGIN` (exact HTTPS origin of this project without a trailing slash). Add an expiring, dedicated `VERCEL_TOKEN` environment secret. Set `SUPABASE_PROJECT_REF`. Add environment secrets `OVERLINE_DATABASE_CA` (PEM) and `SUPABASE_MIGRATION_URL` (owner session pooler URL, `postgresql://postgres.<ref>:<encoded-password>@<host>.pooler.supabase.com:5432/postgres`). Keep the migration credential separate from runtime access.
4. Set repository variable `OVERLINE_API_CD` to `enabled`. Run the workflow on master. Unset it to pause future releases.

A candidate is built from the tested commit without changing aliases. The job checks that master still matches. The migration runner skips the frozen 001–008 baseline and tracks later SQL hashes in overline_release.applied. It holds a transaction lock and rolls back failed migrations. Never blindly run Supabase db push against the manually bootstrapped pilot. Promotion follows successful SQL, then health and anonymous access checks run. Check the production alias if a release fails. Restore the last compatible deployment on Vercel when needed. Committed database changes require a forward fix. Coordinate API changes with the other repository.
