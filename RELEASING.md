# Releasing Overline API

Vercel builds `master` pushes and merges for production in `team-shady/cockblock-api`. Other branches get preview URLs. Keep `OVERLINE_API_CD` unset to avoid duplicate releases. GitHub Actions checks run independently and do not gate native builds. Native builds do not run migrations or move the scheduler. Configure a separate preview database and app origin before testing authenticated requests.

The split deployments are separate from the live [personal pilot](https://overline-pilot.vercel.app). Preserve its links, passkey origin and single scheduler until a planned cutover. The split API requires its own runtime configuration. Verify /health before directing users to it.

## Alternative release through GitHub Actions

Use these instructions only if switching away from native Git deployments. The [workflow](.github/workflows/overline.yml) runs **API, database and agent** on each branch push and PR. No production secrets are required by checks. Only successful master pushes or manual Actions runs on master can release. Keep `OVERLINE_API_CD` unset until ready.

1. Use a separate Vercel project for this repository. Disable parallel automatic Git deployments. Follow [DEPLOY.md](DEPLOY.md) to configure PostgreSQL, the frontend origin and the scheduler. Verify the existing 001–008 baseline before turning on automated migrations.
2. Restrict write access and protect master with the CI check. Restrict the GitHub `production` environment to master. If the organization plan lacks these controls, leave CD off. Review inherited permissions before storing any secrets.
3. Set environment variables `VERCEL_ORG_ID`, `VERCEL_PROJECT_ID` and `RELEASE_ORIGIN` (exact HTTPS origin of this project without a trailing slash). Add an expiring, dedicated `VERCEL_TOKEN` environment secret. Set `SUPABASE_PROJECT_REF`. Add environment secrets `OVERLINE_DATABASE_CA` (PEM) and `SUPABASE_MIGRATION_URL` (owner session pooler URL, `postgresql://postgres.<ref>:<encoded-password>@<host>.pooler.supabase.com:5432/postgres`). Keep the migration credential separate from runtime access.
4. Set repository variable `OVERLINE_API_CD` to `enabled`. Run the workflow on master. Unset it to pause future releases.

A candidate is built from the tested commit without changing aliases. The job checks that master still matches. The migration runner skips the frozen 001–008 baseline and tracks later SQL hashes in overline_release.applied. It holds a transaction lock and rolls back failed migrations. Never blindly run Supabase db push against the manually bootstrapped pilot. Promotion follows successful SQL, then health and anonymous access checks run. Check the production alias if a release fails. Restore the last compatible deployment on Vercel when needed. Committed database changes require a forward fix. Coordinate API changes with the other repository.
