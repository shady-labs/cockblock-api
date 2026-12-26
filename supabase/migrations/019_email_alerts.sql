-- Separate private recipients from API-key visible webhook destinations.
CREATE TABLE overline.email_recipients (
  workspace text NOT NULL REFERENCES overline.workspaces(slug) ON DELETE CASCADE,
  id text NOT NULL, email text NOT NULL, verified boolean NOT NULL DEFAULT false,
  token_hash text UNIQUE, expires bigint, created bigint NOT NULL,
  PRIMARY KEY(workspace,id), UNIQUE(workspace,email),
  CHECK (NOT verified OR (token_hash IS NULL AND expires IS NULL))
);
CREATE TABLE overline.email_rules (
  workspace text NOT NULL REFERENCES overline.workspaces(slug) ON DELETE CASCADE,
  id text NOT NULL, name text NOT NULL, source text NOT NULL,
  server text, monitor text, settings jsonb NOT NULL, enabled boolean NOT NULL DEFAULT true, created bigint NOT NULL,
  PRIMARY KEY(workspace,id),
  CHECK ((source='servers' AND monitor IS NULL) OR (source='monitors' AND server IS NULL)),
  FOREIGN KEY (workspace,server) REFERENCES overline.servers(workspace,id) ON DELETE CASCADE,
  FOREIGN KEY (workspace,monitor) REFERENCES overline.monitors(workspace,id) ON DELETE CASCADE
);
CREATE TABLE overline.email_targets (
  workspace text NOT NULL, rule text NOT NULL, recipient text NOT NULL,
  PRIMARY KEY(workspace,rule,recipient),
  FOREIGN KEY(workspace,rule) REFERENCES overline.email_rules(workspace,id) ON DELETE CASCADE,
  FOREIGN KEY(workspace,recipient) REFERENCES overline.email_recipients(workspace,id) ON DELETE CASCADE
);
CREATE TABLE overline.email_state (
  workspace text NOT NULL, rule text NOT NULL, resource text NOT NULL, state jsonb NOT NULL,
  PRIMARY KEY(workspace,rule,resource),
  FOREIGN KEY(workspace,rule) REFERENCES overline.email_rules(workspace,id) ON DELETE CASCADE
);
CREATE TABLE overline.email_outbox (
  workspace text NOT NULL, id text NOT NULL, recipient text NOT NULL, rule text,
  event text NOT NULL, payload jsonb NOT NULL DEFAULT '{}', created bigint NOT NULL, due bigint NOT NULL,
  state text NOT NULL DEFAULT 'queued', attempts integer NOT NULL DEFAULT 0,
  lease text, lease_until bigint, detail text NOT NULL DEFAULT '',
  PRIMARY KEY(workspace,id),
  CHECK ((event='verify') = (rule IS NULL)),
  FOREIGN KEY(workspace,recipient) REFERENCES overline.email_recipients(workspace,id) ON DELETE CASCADE,
  FOREIGN KEY(workspace,rule,recipient) REFERENCES overline.email_targets(workspace,rule,recipient) ON DELETE CASCADE
);
CREATE INDEX email_queue_due ON overline.email_outbox(workspace,due) WHERE state='queued';
CREATE INDEX email_queue_history ON overline.email_outbox(workspace,created DESC);
CREATE TABLE overline.email_quota (day text PRIMARY KEY, used integer NOT NULL CHECK (used>=0));
-- Short-lived request limits survive deletion and recreation of recipients.
CREATE TABLE overline.email_limits (bucket text PRIMARY KEY, started bigint NOT NULL, used integer NOT NULL);
CREATE INDEX email_limit_expiry ON overline.email_limits(started);

REVOKE ALL ON overline.email_recipients,overline.email_rules,overline.email_targets,
 overline.email_state,overline.email_outbox,overline.email_quota,overline.email_limits FROM PUBLIC;
GRANT SELECT,INSERT,UPDATE,DELETE ON overline.email_recipients,overline.email_rules,overline.email_targets,
 overline.email_state,overline.email_outbox,overline.email_quota,overline.email_limits TO overline_runtime;
