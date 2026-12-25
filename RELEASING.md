# Releasing down bad API

Vercel builds merges into `master` for production in `team-shady/cockblock-api`. Other branches get preview URLs. Run the [local checks](CONTRIBUTING.md) before merging. Vercel builds do not run the full test suite. The [Go build](docs/go-migration.md) checks migrations and runs the compiled service in read-only preflight mode before publishing the API. The scheduler stays in place. Configure a separate preview database and app origin before testing authenticated requests.

Follow the [release safeguards](docs/release-safeguards.md) for every candidate.

## Supabase migrations on master

The pilot role and production secrets are configured. Run the one-time setup only for a new environment.

Add the next file under `supabase/migrations/`, starting with `011_short_description.sql`. Keep numbers contiguous and applied files immutable. Leave transaction control to the runner. Use backward-compatible SQL so the previous API can run during deployment. Grant only the runtime privileges needed for new objects. Run `go test -race ./...` before pushing. Preview builds validate file names and the frozen baseline without connecting to production.

On every production Git build, `cmd/build` checks repository, branch and deployment context. It uses the TLS session pooler on port 5432, acquires a transaction lock, checks the schema and verifies the hashes in `overline_release.applied`. Files 001–008 are already installed. Only pending SQL runs. A failure stops the build. A subsequent Vercel failure or application rollback cannot undo a committed migration. Fix forward with another file. Never run a second migration pipeline alongside this one.

For a new environment review `supabase/setup-migrator.sql` after installing 001–008. The bootstrap changes ownership of application tables and the admin function. Assign the role a generated login securely. Configure production-only SUPABASE_PROJECT_REF, SUPABASE_MIGRATION_URL (overline_migrator.<ref> session pooler), and OVERLINE_DATABASE_CA on the API project. Vercel project secrets are also available to server functions. Keep deploy access restricted. Application queries continue using OVERLINE_DATABASE_URL and the restricted runtime role.

## Live pilot routing

Use [overline-pilot.vercel.app](https://overline-pilot.vercel.app) for sign-in, agents, webhooks and public links. The personal Vercel project now serves only routing rules. It sends API, auth, installer, heartbeat, health and internal requests directly to the team API and other requests to the team web project. Production pushes to either master affect the live pilot. Use a branch for review.

The existing Supabase database and the single 30-second Cron job are unchanged. Cron still posts to the pilot's /internal/tick. Keep the original pilot origin for passkeys. The restricted database connection, CA and worker token are configured on the production API. Never put them in previews. After a release check /health for both services online, /app, /demo, /status/pilot and /install.sh. Verify the worker heartbeat advances.

For a service regression restore its previous working team deployment. For a routing failure promote the last compatible combined deployment from the personal project's history after checking schema compatibility. Keep one scheduler. The router source is in [the web repository](https://github.com/shady-labs/cockblock/blob/master/deploy/pilot/config.json). To rebuild it, copy only that file to .vercel/output/config.json in an empty directory linked to the personal pilot, set .vercel/output/builds.json to `{"target":"production"}`, stage with `vercel deploy --prebuilt --prod --skip-domain`, test the candidate, then promote it. No router deployment is needed for normal releases.
