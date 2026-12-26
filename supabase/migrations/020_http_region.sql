ALTER TABLE overline.monitors
  ADD COLUMN region text NOT NULL DEFAULT 'iad1',
  ADD COLUMN coverage_gap bigint,
  ADD CONSTRAINT http_region CHECK (region='iad1' OR
    (kind='http' AND region IN ('bom1','sin1') AND period>=300 AND timeout BETWEEN 1 AND 8));

-- Conservative initial Hobby capacity, including paused reservations.
CREATE UNIQUE INDEX one_remote_monitor_per_region ON overline.monitors(region) WHERE region<>'iad1';

-- Historical provenance is intentionally unknown. Never infer it from settings.
ALTER TABLE overline.checks ADD COLUMN probe_region text,
  ADD COLUMN slow_ms integer, ADD COLUMN http_status integer, ADD COLUMN duration_ms integer;
