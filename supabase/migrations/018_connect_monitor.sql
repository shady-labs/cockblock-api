-- Keep the reviewed endpoint and its one-shot outcome on the expiring device
-- request. A proposal alone (including approval by a pre-018 API) has no effect.
ALTER TABLE overline.device_requests
  ADD COLUMN monitor_target text,
  ADD COLUMN coverage_expected text,
  ADD COLUMN coverage_monitor text,
  ADD COLUMN coverage_created boolean,
  ADD COLUMN coverage_failure text,
  ADD CONSTRAINT machine_coverage_shape CHECK (
    (monitor_target IS NULL OR (client='machine' AND octet_length(monitor_target) BETWEEN 1 AND 300))
    AND (coverage_expected IS NULL OR (monitor_target IS NOT NULL AND state='approve' AND workspace IS NOT NULL AND issuer IS NOT NULL))
    AND (coverage_monitor IS NULL AND coverage_failure IS NULL OR
        (coverage_expected IS NOT NULL AND server_id IS NOT NULL AND num_nonnulls(coverage_monitor,coverage_failure)=1))
  );

CREATE INDEX pending_machine_coverage ON overline.device_requests (workspace, server_id)
  WHERE coverage_expected IS NOT NULL AND coverage_monitor IS NULL AND coverage_failure IS NULL;
