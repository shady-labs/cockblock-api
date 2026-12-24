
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

COMMIT;
