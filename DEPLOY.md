# Overline API deployment

Use a dedicated API project. For the live pilot follow [the current routing guide](RELEASING.md#live-pilot-routing). Point the web gateway to this API’s HTTPS origin. Set `OVERLINE_APP_ORIGIN` here to the exact stable **web** origin for browser cookies, passkeys and CSRF checks. Keep database logins and the scheduler token on the API only.

## 1. Set up the database

1. Create or select a Supabase project for Overline, preferably near the Vercel deployment region.
2. Apply **supabase/migrations/001_overline.sql** in the Supabase SQL Editor.
3. Apply **supabase/pilot.sql** to create the application login, scheduler secret, and Cron extensions. It saves the generated credentials in Supabase Vault. Then apply **supabase/migrations/002_self_service.sql** for the passkey account tables.
4. Apply **supabase/migrations/003_status_page_components.sql** before deploying the Status Pages update to either a new or an existing database. It adds manual components and incident associations while retaining existing monitors and incidents.
   Apply **supabase/migrations/004_status_page_theme.sql** next. Published pages keep Graphite and new pages default to Light.
   Then apply **supabase/migrations/005_infrastructure.sql** for private server registrations and metric history. Apply **supabase/migrations/006_infrastructure_alerts.sql** before deploying the new worker to store alert state per webhook. Apply **supabase/migrations/007_platform_admin.sql** before updating the API and worker, even if you plan to leave the administrator list empty. Then apply **supabase/migrations/008_admin_owner.sql** before deploying this version. Install the [agent](agent/README.md) on each monitored Linux host after deploying the API.
5. In **Connect → Transaction pooler**, copy the exact hostname. This endpoint uses port **6543**. Use **overline_runtime.&lt;project-ref&gt;** as the database username and the **overline_pilot_db_password** secret as its password when constructing **OVERLINE_DATABASE_URL** for Vercel Production.
6. Set **OVERLINE_DATABASE_CA** to the PEM contents of the official Supabase database CA certificate. Set **OVERLINE_TICK_SECRET** to the **overline_pilot_tick_secret** value and **OVERLINE_APP_ORIGIN** to the public HTTPS origin used for passkeys. Keep credentials in server-side environment settings. Passkeys are bound to this hostname, so choose a stable domain before onboarding customers.

The migration creates an **overline** schema. The application uses a server-side database connection with TLS verification. Customer API keys and heartbeat tokens remain separate from the database credential. Use a dedicated Supabase project for this deployment.

[Supabase connection modes](https://supabase.com/docs/guides/database/connecting-to-postgres) · [Supabase TLS verification](https://supabase.com/docs/guides/platform/ssl-enforcement)

## 2. Deploy the API

Use Node.js 24 and the Express preset in a new Vercel project. See [release setup](RELEASING.md). Do not overwrite the existing combined project with the API alone. Deploy the compatible API before switching the frontend. Verify the web origin, operator login and API health together. Keep the previous project available for rollback. Route the existing scheduler to the protected API endpoint through the stable pilot hostname. Never run two Cron schedules on one database.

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

On an operator machine, install dependencies with **npm ci** and configure **OVERLINE_DATABASE_URL** securely. Provision a test workspace:

    node provision.mjs create deployment-check "Deployment check"

Set **OVERLINE_VERIFY_API_KEY** securely to the returned workspace key. Run the smoke test against your production hostname:

    node verify.mjs https://your-project.vercel.app

The test checks worker readiness, a real HTTPS probe, a real webhook POST to a temporary test heartbeat, and the published status data. It removes the temporary monitors and webhook and restores the prior page visibility.

## 4. Onboard customers

For a customer rollout, use a hosting plan that permits commercial use. The same Supabase database can serve the new deployment. To switch from Cron to a continuously running Vercel worker, use **vercel.daemon.json** as **vercel.json**, disable the Cron job after the daemon is healthy, and remove the pilot scheduler secret from the new Vercel configuration.

Provision a workspace with **node provision.mjs create &lt;slug&gt; "&lt;name&gt;"** against the same database. Transfer the key through your usual private channel. Use the dashboard or the API routes in **README.md** to set up monitors, alerts, or a status page at **/status/&lt;slug&gt;**.

The service retains check history for 90 days and completed delivery history for 30 days. Supabase database backups, retention, and resource limits follow the selected Supabase plan.

## Platform administration

Run migrations 007 and 008 after 006 as the database owner. A fresh install starts with no administrators. The second migration preserves existing roles and selects no owner automatically. Keep the application on the restricted `overline_runtime` role. Verify that this role can only read `platform_admins` and can only read and insert into `admin_audit`. Avoid blanket grants. The pilot setup script reapplies restrictions when run again.

Confirm the exact account ID and handle independently. As the database owner, replace both placeholders and check that the grant returns one row. Never infer authority from a username, workspace key or membership.

```sql
INSERT INTO overline.platform_admins(user_id)
SELECT id FROM overline.app_users
WHERE id = '<verified-id>' AND handle = '<confirmed-handle>' AND NOT suspended
ON CONFLICT DO NOTHING RETURNING user_id;
```

Bind the single platform owner using the independently verified active administrator ID and handle. Check that one row is returned. Keep real IDs outside Git.

```sql
UPDATE overline.platform_admins a
SET owner_since = coalesce(a.owner_since, floor(extract(epoch FROM clock_timestamp())*1000)::bigint)
FROM overline.app_users u
WHERE u.id = a.user_id AND u.id = '<verified-id>' AND u.handle = '<confirmed-handle>'
  AND NOT u.suspended
RETURNING a.user_id;
```

After signing in again, only the owner can use **Users → Grant God Mode** and **Revoke God Mode**. The database function checks the live owner session and records each change atomically. Keep its seven-day session and one-hour admin windows synchronized with the server. The runtime needs execute permission on `overline.change_admin(text,text,boolean)` and no direct writes to the roles table.

Deploy the API and worker together. Open `/admin` on the web origin and sign in with the account passkey after the grant. A session can administer for its first hour. Selecting **Enter** opens the workspace immediately and replaces any earlier visit in that session. Visits end after 15 minutes or when admin access expires, whichever comes first. Use **Exit workspace** to end a visit early. **Exit admin** returns to the dashboard. Sign out to invalidate the session.

For verification, use a disposable workspace. Confirm a regular account receives 403 at `/admin/overview`, check the visit banner, exit, and confirm the old visit is denied. Admin activity includes workspace entries, explicit exits, policy and account changes, and workspace write attempts. A request record does not prove a write succeeded. The console shows the latest 100 events.

Suspending an account ends dashboard sessions and blocks sign-in. It leaves monitoring, API keys, agent reports, public pages and webhook delivery running. Workspace settings gate new resources only. Setting account capacity to zero pauses registration.

For emergency revocation of a non-owner account, run as the database owner.

```sql
DELETE FROM overline.platform_admins WHERE user_id = '<verified-id>' AND owner_since IS NULL RETURNING user_id;
```
