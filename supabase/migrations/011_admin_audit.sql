-- Existing admin events are written only on authorization. Keep legacy writers
-- and the owner-only change_admin function compatible with the new column.
ALTER TABLE overline.admin_audit
  ADD COLUMN decision text NOT NULL DEFAULT 'allow'
  CHECK (decision IN ('allow', 'deny'));

-- Keep historical actor and target identifiers independent of user deletion.
-- Administrators can read the bounded activity view through the API. Only the
-- database owner handles retention beyond the dashboard window.
REVOKE UPDATE, DELETE, TRUNCATE ON overline.admin_audit FROM overline_runtime;
