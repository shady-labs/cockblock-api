BEGIN;

CREATE TABLE IF NOT EXISTS overline.status_components (
  workspace text NOT NULL REFERENCES overline.workspaces(slug) ON DELETE CASCADE,
  id text NOT NULL,
  name text NOT NULL,
  state text NOT NULL CHECK (state IN ('operational', 'degraded', 'down', 'maintenance')),
  created bigint NOT NULL,
  PRIMARY KEY (workspace, id)
);

CREATE TABLE IF NOT EXISTS overline.incident_components (
  workspace text NOT NULL,
  incident text NOT NULL,
  component text NOT NULL,
  PRIMARY KEY (workspace, incident),
  FOREIGN KEY (workspace, incident) REFERENCES overline.incidents (workspace, id) ON DELETE CASCADE,
  FOREIGN KEY (workspace, component) REFERENCES overline.status_components (workspace, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS overline_incident_component ON overline.incident_components (workspace, component);

DO $grant$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'overline_runtime') THEN
    GRANT SELECT, INSERT, UPDATE, DELETE ON overline.status_components, overline.incident_components TO overline_runtime;
  END IF;
END;
$grant$;

REVOKE ALL ON overline.status_components, overline.incident_components FROM PUBLIC;
COMMIT;
