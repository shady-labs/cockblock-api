# Releasing Overline API

The personal Vercel project at https://overline-pilot.vercel.app remains the live combined deployment. Keep its hostname, passkey origin and single scheduler intact. Both split projects passed native production and preview build checks before their Git connections were disconnected. Pushes to this repository currently leave the pilot unchanged. Keep `OVERLINE_API_CD` unset and keep live credentials out of previews. Never deploy this repository alone over the combined pilot.

## Alternative release through GitHub Actions

Use these instructions only if switching away from native Git deployments. The [workflow](.github/workflows/overline.yml) runs **API, database and agent** on each branch push and PR. No production secrets are required by checks. Only successful master pushes or manual Actions runs on master can release. Keep `OVERLINE_API_CD` unset until ready.

1. Use a separate Vercel project for this repository. Disable parallel automatic Git deployments. Follow [DEPLOY.md](DEPLOY.md) to configure PostgreSQL, the frontend origin and the scheduler. Verify the existing 001–008 baseline before turning on automated migrations.
2. Restrict write access and protect master with the CI check. Restrict the GitHub `production` environment to master. If the organization plan lacks these controls, leave CD off. Review inherited permissions before storing any secrets.
3. Set environment variables `VERCEL_ORG_ID`, `VERCEL_PROJECT_ID` and `RELEASE_ORIGIN` (exact HTTPS origin of this project without a trailing slash). Add an expiring, dedicated `VERCEL_TOKEN` environment secret. Set `SUPABASE_PROJECT_REF`. Add environment secrets `OVERLINE_DATABASE_CA` (PEM) and `SUPABASE_MIGRATION_URL` (owner session pooler URL, `postgresql://postgres.<ref>:<encoded-password>@<host>.pooler.supabase.com:5432/postgres`). Keep the migration credential separate from runtime access.
4. Set repository variable `OVERLINE_API_CD` to `enabled`. Run the workflow on master. Unset it to pause future releases.

A candidate is built from the tested commit without changing aliases. The job checks that master still matches. The migration runner skips the frozen 001–008 baseline and tracks later SQL hashes in overline_release.applied. It holds a transaction lock and rolls back failed migrations. Never blindly run Supabase db push against the manually bootstrapped pilot. Promotion follows successful SQL, then health and anonymous access checks run. Check the production alias if a release fails. Restore the last compatible deployment on Vercel when needed. Committed database changes require a forward fix. Coordinate API changes with the other repository.
