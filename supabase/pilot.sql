
BEGIN;

CREATE EXTENSION IF NOT EXISTS pg_cron;
CREATE EXTENSION IF NOT EXISTS pg_net WITH SCHEMA extensions;

DO $setup$
DECLARE
  database_password text;
  scheduler_secret text;
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'overline_runtime') THEN
    CREATE ROLE overline_runtime LOGIN CONNECTION LIMIT 20;
  END IF;

  IF NOT EXISTS (SELECT 1 FROM vault.secrets WHERE name = 'overline_pilot_db_password') THEN
    database_password := replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', '');
    PERFORM vault.create_secret(database_password, 'overline_pilot_db_password', 'Database password for the Overline application role');
    EXECUTE format('ALTER ROLE overline_runtime PASSWORD %L', database_password);
  END IF;

  IF NOT EXISTS (SELECT 1 FROM vault.secrets WHERE name = 'overline_pilot_tick_secret') THEN
    scheduler_secret := replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', '');
    PERFORM vault.create_secret(scheduler_secret, 'overline_pilot_tick_secret', 'Bearer secret for the Overline scheduled worker');
  END IF;
END;
$setup$;

GRANT USAGE ON SCHEMA overline TO overline_runtime;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA overline TO overline_runtime;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA overline TO overline_runtime;

DO $permissions$
BEGIN
  IF to_regclass('overline.monitor_servers') IS NOT NULL THEN
    REVOKE UPDATE ON overline.monitor_servers FROM overline_runtime;
  END IF;
  IF to_regclass('overline.platform_admins') IS NOT NULL THEN
    REVOKE INSERT, UPDATE, DELETE ON overline.platform_admins FROM overline_runtime;
    REVOKE UPDATE, DELETE ON overline.admin_audit FROM overline_runtime;
    REVOKE UPDATE ON overline.admin_visits FROM overline_runtime;
  END IF;
  IF to_regprocedure('overline.change_admin(text,text,boolean)') IS NOT NULL THEN
    GRANT EXECUTE ON FUNCTION overline.change_admin(text,text,boolean) TO overline_runtime;
  END IF;
END;
$permissions$;

COMMIT;
