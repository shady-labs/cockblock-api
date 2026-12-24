BEGIN;
CREATE TABLE IF NOT EXISTS overline.servers (
  workspace text NOT NULL REFERENCES overline.workspaces(slug) ON DELETE CASCADE,
  id text NOT NULL,
  name text NOT NULL,
  token_hash text NOT NULL UNIQUE,
  created bigint NOT NULL,
  history jsonb NOT NULL DEFAULT '[]'::jsonb,
  PRIMARY KEY (workspace, id)
);
REVOKE ALL ON overline.servers FROM PUBLIC;
DO $grant$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'overline_runtime') THEN
    GRANT SELECT, INSERT, UPDATE, DELETE ON overline.servers TO overline_runtime;
  END IF;
END;
$grant$;
COMMIT;
