
BEGIN;

ALTER TABLE overline.workspaces ADD COLUMN IF NOT EXISTS self_serve boolean NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS overline.app_users (
  id text PRIMARY KEY,
  handle text NOT NULL UNIQUE,
  name text NOT NULL,
  created bigint NOT NULL
);

CREATE TABLE IF NOT EXISTS overline.app_passkeys (
  id text PRIMARY KEY,
  user_id text NOT NULL REFERENCES overline.app_users(id) ON DELETE CASCADE,
  public_key bytea NOT NULL,
  counter bigint NOT NULL CHECK (counter >= 0),
  transports jsonb NOT NULL DEFAULT '[]'::jsonb
);

CREATE TABLE IF NOT EXISTS overline.app_members (
  user_id text NOT NULL REFERENCES overline.app_users(id) ON DELETE CASCADE,
  workspace text NOT NULL UNIQUE REFERENCES overline.workspaces(slug) ON DELETE CASCADE,
  joined bigint NOT NULL,
  PRIMARY KEY (user_id, workspace)
);

CREATE TABLE IF NOT EXISTS overline.app_sessions (
  token_hash text PRIMARY KEY,
  user_id text NOT NULL,
  workspace text NOT NULL,
  expires bigint NOT NULL,
  FOREIGN KEY (user_id, workspace) REFERENCES overline.app_members(user_id, workspace) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS overline_app_session_expiry ON overline.app_sessions (expires);

CREATE TABLE IF NOT EXISTS overline.app_challenges (
  token_hash text PRIMARY KEY,
  kind text NOT NULL CHECK (kind IN ('register', 'login')),
  challenge text NOT NULL,
  client_hash text NOT NULL,
  context jsonb NOT NULL,
  expires bigint NOT NULL
);
CREATE INDEX IF NOT EXISTS overline_app_challenge_expiry ON overline.app_challenges (expires);
CREATE INDEX IF NOT EXISTS overline_app_challenge_client ON overline.app_challenges (client_hash, expires);

DO $grant$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'overline_runtime') THEN
    GRANT SELECT, INSERT, UPDATE, DELETE ON overline.app_users, overline.app_passkeys, overline.app_members,
      overline.app_sessions, overline.app_challenges TO overline_runtime;
  END IF;
END;
$grant$;

REVOKE ALL ON ALL TABLES IN SCHEMA overline FROM PUBLIC;
COMMIT;
