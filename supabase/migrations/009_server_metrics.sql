-- Numeric telemetry only. Existing server inventory remains the live source.
CREATE TABLE overline.server_metrics (
  workspace text NOT NULL,
  server text NOT NULL,
  resolution integer NOT NULL CHECK (resolution IN (0,300,3600,86400)),
  bucket bigint NOT NULL,
  samples integer NOT NULL CHECK (samples > 0),
  cpu double precision NOT NULL,
  memory double precision NOT NULL,
  disk double precision NOT NULL,
  rx double precision NOT NULL,
  tx double precision NOT NULL,
  cpu_peak double precision NOT NULL,
  memory_peak double precision NOT NULL,
  disk_peak double precision NOT NULL,
  rx_peak double precision NOT NULL,
  tx_peak double precision NOT NULL,
  PRIMARY KEY (workspace, server, resolution, bucket),
  FOREIGN KEY (workspace, server) REFERENCES overline.servers(workspace, id) ON DELETE CASCADE
);
CREATE INDEX server_metrics_retention ON overline.server_metrics(workspace, resolution, bucket);
REVOKE ALL ON overline.server_metrics FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON overline.server_metrics TO overline_runtime;
