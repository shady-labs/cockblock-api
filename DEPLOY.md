# down bad API deployment

Use a dedicated API project. For the live pilot follow [the current routing guide](RELEASING.md#live-pilot-routing). Point the web gateway to this API’s HTTPS origin. Set `OVERLINE_APP_ORIGIN` here to the exact stable **web** origin for browser cookies, passkeys and CSRF checks. Keep database logins and the scheduler token on the API only.

## 1. Set up the database

1. Create or select a Supabase project for down bad, preferably near the Vercel deployment region.
2. Apply **supabase/migrations/001_overline.sql** in the Supabase SQL Editor.
3. Apply **supabase/pilot.sql** to create the application login, scheduler secret, and Cron extensions. It saves the generated credentials in Supabase Vault. Then apply **supabase/migrations/002_self_service.sql** for the passkey account tables.
4. Apply **supabase/migrations/003_status_page_components.sql** before deploying the Status Pages update to either a new or an existing database. It adds manual components and incident associations while retaining existing monitors and incidents.
   Apply **supabase/migrations/004_status_page_theme.sql** next. Published pages keep Graphite and new pages default to Light.
   Then apply **supabase/migrations/005_infrastructure.sql** for private server registrations and metric history. Apply **supabase/migrations/006_infrastructure_alerts.sql** before deploying the new worker to store alert state per webhook. Apply **supabase/migrations/007_platform_admin.sql** before updating the API and worker, even if you plan to leave the administrator list empty. Then apply **supabase/migrations/008_admin_owner.sql** before deploying this version. Install the [agent](https://github.com/shady-labs/downbad-agent) on each monitored Linux host after deploying the API.
5. In **Connect → Transaction pooler**, copy the exact hostname. This endpoint uses port **6543**. Use **overline_runtime.&lt;project-ref&gt;** as the database username and the **overline_pilot_db_password** secret as its password when constructing **OVERLINE_DATABASE_URL** for Vercel Production.
6. Set **OVERLINE_DATABASE_CA** to the PEM contents of the official Supabase database CA certificate. Set **OVERLINE_TICK_SECRET** to the **overline_pilot_tick_secret** value and **OVERLINE_APP_ORIGIN** to the public HTTPS origin used for passkeys. Keep credentials in server-side environment settings. Passkeys are bound to this hostname, so choose a stable domain before onboarding customers.

The guarded production build applies migration 009 for numeric server history after the 001–008 baseline. Verify the migration ledger and runtime access before promotion. Existing agents keep reporting unchanged.

The migration creates an **overline** schema. The application uses a server-side database connection with TLS verification. Customer API keys and heartbeat tokens remain separate from the database credential. Use a dedicated Supabase project for this deployment.

[Supabase connection modes](https://supabase.com/docs/guides/database/connecting-to-postgres) · [Supabase TLS verification](https://supabase.com/docs/guides/platform/ssl-enforcement)

## 2. Deploy the API

Use the repository Go preset and custom build command. The Go build embeds the Linux installer and checks the migration ledger. See [Go runtime verification](docs/go-migration.md). See [release setup](RELEASING.md). Do not overwrite the existing combined project with the API alone. Deploy the compatible API before switching the frontend. Verify the web origin, operator login and API health together. Keep the previous project available for rollback. Route the existing scheduler to the protected API endpoint through the stable pilot hostname. Never run two Cron schedules on one database.

For a new installation, configure the production environment variables from step 1 and add its scheduler in the Supabase SQL Editor after the HTTPS deployment responds. Replace **your-project.vercel.app** with the exact production hostname.

    select cron.schedule('overline-pilot-worker', '30 seconds', $$
      select net.http_post(
        url := 'https://your-project.vercel.app/internal/tick',
        headers := jsonb_build_object(
          'Content-Type', 'application/json',
          'Authorization', 'Bearer ' || (select decrypted_secret from vault.decrypted_secrets where name = 'overline_pilot_tick_secret')
        ),
        body := '{}'::jsonb,
        timeout_milliseconds := 55000
      );
    $$);

Open the assigned HTTPS URL at **/health**. Wait for HTTP 200 with **api: online** and **worker: online**. An unavailable worker returns 503. Verify that the production URL is publicly reachable before sharing a status page, and check the project’s deployment protection settings if it requires a Vercel login.

[Vercel plan terms](https://vercel.com/legal/terms) · [Supabase Cron](https://supabase.com/docs/guides/cron/quickstart) · [Supabase pricing](https://supabase.com/pricing)

## 3. Exercise the deployed service

Run the read-only smoke checks against the API origin.

    RELEASE_ORIGIN=https://cockblock-api.vercel.app go run ./cmd/smoke

For a full rehearsal use an isolated HTTPS installation with a working scheduler. Set OVERLINE_DATABASE_URL and OVERLINE_DATABASE_CA for that installation and provision a dedicated empty test workspace.

    go run ./cmd/provision create deployment-check "Deployment check"

Store the returned key as OVERLINE_VERIFY_API_KEY in your shell. Set RELEASE_ORIGIN to the HTTPS origin without a trailing slash and run **go run ./cmd/verify**. It temporarily creates an HTTPS monitor, a private heartbeat and a webhook. It may publish the test status page. It restores visibility and removes test objects on normal completion or error. Check for leftovers after interruptions. Never run it against a customer workspace.
