-- Links are private workspace metadata. Existing enrollments and checks stay independent.
CREATE TABLE overline.monitor_servers (
  workspace text NOT NULL,
  monitor text NOT NULL,
  server text NOT NULL,
  PRIMARY KEY (workspace, monitor, server),
  FOREIGN KEY (workspace, monitor) REFERENCES overline.monitors(workspace, id) ON DELETE CASCADE,
  FOREIGN KEY (workspace, server) REFERENCES overline.servers(workspace, id) ON DELETE CASCADE
);
CREATE INDEX monitor_servers_by_server ON overline.monitor_servers(workspace, server);
REVOKE ALL ON overline.monitor_servers FROM PUBLIC;
GRANT SELECT, INSERT, DELETE ON overline.monitor_servers TO overline_runtime;
