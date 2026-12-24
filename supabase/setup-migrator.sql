-- One-time bootstrap after 001-008. Review as database owner.
-- Rehearse with ROLLBACK before committing. The role starts without a login.
-- Provision a unique login separately via a secure channel.
BEGIN;
SET LOCAL lock_timeout = '3s';
CREATE ROLE overline_migrator NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
GRANT overline_migrator TO postgres;
CREATE SCHEMA overline_release AUTHORIZATION overline_migrator;
REVOKE ALL ON SCHEMA overline_release FROM PUBLIC;
GRANT USAGE, CREATE ON SCHEMA overline TO overline_migrator;
DO $setup$
DECLARE t record;
BEGIN
  FOR t IN SELECT tablename FROM pg_tables WHERE schemaname='overline' ORDER BY tablename LOOP
    EXECUTE format('ALTER TABLE overline.%I OWNER TO overline_migrator',t.tablename);
  END LOOP;
END;
$setup$;
ALTER FUNCTION overline.change_admin(text,text,boolean) OWNER TO overline_migrator;
SET LOCAL ROLE overline_migrator;
CREATE TABLE overline_release.applied (name text PRIMARY KEY, hash text NOT NULL, applied_at timestamptz DEFAULT now());
REVOKE ALL ON TABLE overline_release.applied FROM PUBLIC;
ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;
RESET ROLE;
DO $check$
BEGIN
  IF has_table_privilege('overline_runtime','overline.platform_admins','INSERT') OR
     has_schema_privilege('overline_runtime','overline_release','USAGE') OR
     NOT has_function_privilege('overline_runtime','overline.change_admin(text,text,boolean)','EXECUTE') OR
     pg_has_role('overline_runtime','overline_migrator','MEMBER') OR
     EXISTS (SELECT 1 FROM pg_tables WHERE schemaname='overline' AND (tableowner <> 'overline_migrator' OR NOT has_table_privilege('overline_runtime',format('%I.%I',schemaname,tablename),'SELECT'))) THEN
     RAISE EXCEPTION 'Unexpected migration grants';
  END IF;
END;
$check$;
COMMIT;
