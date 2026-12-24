
BEGIN;

CREATE SCHEMA IF NOT EXISTS overline;
REVOKE ALL ON SCHEMA overline FROM PUBLIC;

CREATE TABLE IF NOT EXISTS overline.workspaces (
  slug text PRIMARY KEY,
  token_hash text NOT NULL UNIQUE,
  name text NOT NULL,
  created bigint NOT NULL,
  page_title text,
  page_description text NOT NULL DEFAULT '',
  page_enabled boolean NOT NULL DEFAULT false
);

CREATE TABLE IF NOT EXISTS overline.runtime (
  key text PRIMARY KEY,
  value bigint NOT NULL
);

CREATE TABLE IF NOT EXISTS overline.monitors (
  workspace text NOT NULL REFERENCES overline.workspaces(slug),
  id text NOT NULL,
  name text NOT NULL,
  kind text NOT NULL CHECK (kind IN ('http', 'tcp', 'heartbeat')),
  target text,
  period integer NOT NULL,
  timeout integer NOT NULL,
  slow integer NOT NULL,
  threshold integer NOT NULL,
  published boolean NOT NULL,
  paused boolean NOT NULL DEFAULT false,
  state text NOT NULL DEFAULT 'pending',
  failures integer NOT NULL DEFAULT 0,
  created bigint NOT NULL,
  due bigint NOT NULL,
  checked bigint,
  heartbeat bigint,
  heartbeat_hash text UNIQUE,
  lease text,
  lease_until bigint,
  PRIMARY KEY (workspace, id)
);
CREATE INDEX IF NOT EXISTS overline_monitor_due ON overline.monitors (workspace, due) WHERE NOT paused;

CREATE TABLE IF NOT EXISTS overline.checks (
  workspace text NOT NULL,
  monitor text NOT NULL,
  time bigint NOT NULL,
  state text NOT NULL,
  latency integer,
  detail text NOT NULL,
  FOREIGN KEY (workspace, monitor) REFERENCES overline.monitors (workspace, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS overline_check_monitor_time ON overline.checks (workspace, monitor, time DESC);
CREATE INDEX IF NOT EXISTS overline_check_retention ON overline.checks (workspace, time);

CREATE TABLE IF NOT EXISTS overline.incidents (
  workspace text NOT NULL REFERENCES overline.workspaces(slug),
  id text NOT NULL,
  monitor text,
  title text NOT NULL,
  impact text NOT NULL,
  state text NOT NULL,
  published boolean NOT NULL,
  automatic boolean NOT NULL,
  opened bigint NOT NULL,
  resolved bigint,
  PRIMARY KEY (workspace, id),
  FOREIGN KEY (workspace, monitor) REFERENCES overline.monitors (workspace, id) ON DELETE SET NULL (monitor)
);
CREATE INDEX IF NOT EXISTS overline_incident_open ON overline.incidents (workspace, monitor) WHERE automatic AND resolved IS NULL;

CREATE TABLE IF NOT EXISTS overline.incident_updates (
  workspace text NOT NULL,
  incident text NOT NULL,
  ordinal bigint GENERATED ALWAYS AS IDENTITY,
  time bigint NOT NULL,
  state text NOT NULL,
  message text NOT NULL,
  FOREIGN KEY (workspace, incident) REFERENCES overline.incidents (workspace, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS overline_incident_updates ON overline.incident_updates (workspace, incident, time DESC, ordinal DESC);

CREATE TABLE IF NOT EXISTS overline.subscriptions (
  workspace text NOT NULL REFERENCES overline.workspaces(slug),
  id text NOT NULL,
  monitor text,
  name text NOT NULL,
  url text NOT NULL,
  event text NOT NULL,
  enabled boolean NOT NULL DEFAULT true,
  created bigint NOT NULL,
  PRIMARY KEY (workspace, id),
  FOREIGN KEY (workspace, monitor) REFERENCES overline.monitors (workspace, id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS overline.outbox (
  workspace text NOT NULL,
  id text NOT NULL,
  subscription text NOT NULL,
  event text NOT NULL,
  payload text NOT NULL,
  state text NOT NULL DEFAULT 'queued',
  attempts integer NOT NULL DEFAULT 0,
  due bigint NOT NULL,
  created bigint NOT NULL,
  detail text,
  lease text,
  lease_until bigint,
  PRIMARY KEY (workspace, id),
  FOREIGN KEY (workspace, subscription) REFERENCES overline.subscriptions (workspace, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS overline_outbox_due ON overline.outbox (workspace, due) WHERE state='queued';

REVOKE ALL ON ALL TABLES IN SCHEMA overline FROM PUBLIC;
COMMIT;
