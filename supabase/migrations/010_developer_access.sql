-- Keys are subordinate to the issuing human's membership. Never store bearer plaintext.
CREATE TABLE overline.developer_keys (
  workspace text NOT NULL,
  issuer text NOT NULL,
  id text NOT NULL,
  name text NOT NULL,
  token_hash text NOT NULL UNIQUE,
  scopes text[] NOT NULL CHECK (cardinality(scopes) > 0),
  created bigint NOT NULL,
  expires bigint NOT NULL CHECK (expires > created),
  last_used bigint,
  revoked bigint,
  window_start bigint NOT NULL DEFAULT 0,
  requests integer NOT NULL DEFAULT 0,
  PRIMARY KEY (workspace,id),
  FOREIGN KEY (issuer,workspace) REFERENCES overline.app_members(user_id,workspace) ON DELETE CASCADE
);
CREATE INDEX developer_key_history ON overline.developer_keys(workspace,created DESC);

CREATE TABLE overline.developer_audit (
  workspace text NOT NULL,
  id text NOT NULL,
  key_id text NOT NULL,
  action text NOT NULL,
  created bigint NOT NULL,
  PRIMARY KEY (workspace,id),
  FOREIGN KEY (workspace,key_id) REFERENCES overline.developer_keys(workspace,id) ON DELETE CASCADE
);
CREATE INDEX developer_audit_history ON overline.developer_audit(workspace,created DESC,id);

CREATE TABLE overline.deployments (
  workspace text REFERENCES overline.workspaces(slug) ON DELETE CASCADE,
  id text NOT NULL,
  environment text NOT NULL,
  commit_ref text NOT NULL,
  created bigint NOT NULL,
  PRIMARY KEY (workspace,id)
);
CREATE INDEX deployment_history ON overline.deployments(workspace,created DESC,id);

REVOKE ALL ON overline.developer_keys,overline.developer_audit,overline.deployments FROM PUBLIC;
GRANT SELECT,INSERT,UPDATE ON overline.developer_keys TO overline_runtime;
GRANT SELECT,INSERT,DELETE ON overline.developer_audit,overline.deployments TO overline_runtime;
