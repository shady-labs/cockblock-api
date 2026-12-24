BEGIN;
ALTER TABLE overline.app_users ADD COLUMN IF NOT EXISTS suspended boolean NOT NULL DEFAULT false;
ALTER TABLE overline.workspaces
  ADD COLUMN IF NOT EXISTS monitor_limit integer CHECK (monitor_limit BETWEEN 0 AND 100),
  ADD COLUMN IF NOT EXISTS hook_limit integer CHECK (hook_limit BETWEEN 0 AND 25),
  ADD COLUMN IF NOT EXISTS server_limit integer NOT NULL DEFAULT 20 CHECK (server_limit BETWEEN 0 AND 100),
  ADD COLUMN IF NOT EXISTS agent_signup boolean NOT NULL DEFAULT true,
  ADD COLUMN IF NOT EXISTS webhook_signup boolean NOT NULL DEFAULT true;

-- Only the database owner provisions roles. Never infer privilege from a handle or membership.
CREATE TABLE IF NOT EXISTS overline.platform_admins (
  user_id text PRIMARY KEY REFERENCES overline.app_users(id) ON DELETE CASCADE,
  granted bigint NOT NULL DEFAULT floor(extract(epoch FROM clock_timestamp()) * 1000)
);
CREATE TABLE IF NOT EXISTS overline.admin_visits (
  id text PRIMARY KEY,
  session_hash text NOT NULL REFERENCES overline.app_sessions(token_hash) ON DELETE CASCADE,
  actor text NOT NULL REFERENCES overline.platform_admins(user_id) ON DELETE CASCADE,
  workspace text NOT NULL REFERENCES overline.workspaces(slug) ON DELETE CASCADE,
  expires bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS admin_visits_session ON overline.admin_visits(session_hash);
CREATE TABLE IF NOT EXISTS overline.admin_audit (
  id text PRIMARY KEY,
  actor text NOT NULL,
  action text NOT NULL,
  target text NOT NULL,
  detail text NOT NULL,
  created bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS admin_audit_time ON overline.admin_audit(created DESC);
INSERT INTO overline.runtime(key,value) VALUES ('app_signup_gate',0),('account_limit',10)
  ON CONFLICT DO NOTHING;
REVOKE ALL ON overline.platform_admins, overline.admin_visits, overline.admin_audit FROM PUBLIC;
DO $grant$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='overline_runtime') THEN
    REVOKE ALL ON overline.platform_admins, overline.admin_visits, overline.admin_audit FROM overline_runtime;
    GRANT SELECT ON overline.platform_admins TO overline_runtime;
    GRANT SELECT, INSERT, DELETE ON overline.admin_visits TO overline_runtime;
    GRANT SELECT, INSERT ON overline.admin_audit TO overline_runtime;
  END IF;
END;
$grant$;
COMMIT;
