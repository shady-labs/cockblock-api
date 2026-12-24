BEGIN;
CREATE TABLE IF NOT EXISTS overline.infrastructure_alerts (
  workspace text NOT NULL,
  subscription text NOT NULL,
  active jsonb NOT NULL DEFAULT '{}',
  PRIMARY KEY (workspace, subscription),
  FOREIGN KEY (workspace, subscription) REFERENCES overline.subscriptions(workspace,id) ON DELETE CASCADE
);
REVOKE ALL ON overline.infrastructure_alerts FROM PUBLIC;
DO $grant$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='overline_runtime') THEN
    GRANT SELECT, INSERT, UPDATE, DELETE ON overline.infrastructure_alerts TO overline_runtime;
  END IF;
END;
$grant$;
COMMIT;
