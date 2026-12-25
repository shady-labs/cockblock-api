-- Existing manual developer keys keep their original scope and behavior.
ALTER TABLE overline.developer_keys ADD COLUMN client text NOT NULL DEFAULT 'key'
  CHECK (client IN ('key','cli','mcp'));

CREATE TABLE overline.device_requests (
  id text PRIMARY KEY,
  client text NOT NULL CHECK (client IN ('cli','mcp')),
  scopes text[] NOT NULL,
  verifier_hash text NOT NULL,
  code_hash text NOT NULL,
  attempts integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 5),
  expires bigint NOT NULL,
  state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','approve','deny')),
  issuer text,
  workspace text,
  FOREIGN KEY (issuer,workspace) REFERENCES overline.app_members(user_id,workspace) ON DELETE CASCADE
);
CREATE INDEX device_expiry ON overline.device_requests(expires);

-- Only bounded enumerations and resource identifiers. No raw payloads.
CREATE TABLE overline.assistant_events (
  workspace text NOT NULL,
  id text NOT NULL,
  key_id text NOT NULL,
  tool text NOT NULL,
  decision text NOT NULL,
  outcome text NOT NULL,
  created bigint NOT NULL,
  plan_id text,
  PRIMARY KEY (workspace,id),
  FOREIGN KEY (workspace,key_id) REFERENCES overline.developer_keys(workspace,id) ON DELETE CASCADE
);
CREATE INDEX assistant_history ON overline.assistant_events(workspace,created DESC,id DESC);

CREATE TABLE overline.assistant_plans (
  workspace text NOT NULL,
  id text NOT NULL,
  key_id text NOT NULL,
  action text NOT NULL CHECK(action IN ('monitor.slowMs','alert.enabled','status.theme')),
  target text NOT NULL,
  prior text NOT NULL,
  proposed text NOT NULL,
  visibility text NOT NULL,
  fingerprint text NOT NULL,
  digest text NOT NULL,
  expires bigint NOT NULL,
  state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','applied','cancelled','expired','stale','revoked')),
  PRIMARY KEY (workspace,id),
  FOREIGN KEY (workspace,key_id) REFERENCES overline.developer_keys(workspace,id) ON DELETE CASCADE
);
CREATE INDEX assistant_pending ON overline.assistant_plans(workspace,expires) WHERE state='pending';

REVOKE ALL ON overline.device_requests,overline.assistant_events,overline.assistant_plans FROM PUBLIC;
GRANT SELECT,INSERT,UPDATE,DELETE ON overline.device_requests,overline.assistant_plans TO overline_runtime;
GRANT SELECT,INSERT,DELETE ON overline.assistant_events TO overline_runtime;
