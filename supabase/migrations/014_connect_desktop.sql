-- Existing code-based clients and a previous API can leave all fields null.
ALTER TABLE overline.device_requests
  ADD COLUMN callback_port integer,
  ADD COLUMN desktop_challenge text,
  ADD COLUMN ticket_hash text,
  ADD COLUMN machine_progress text,
  ADD CONSTRAINT desktop_request_shape CHECK (
    (callback_port IS NULL AND desktop_challenge IS NULL)
    OR (client='machine' AND callback_port IS NOT NULL AND callback_port BETWEEN 1024 AND 65535
        AND desktop_challenge IS NOT NULL AND desktop_challenge ~ '^[A-Za-z0-9_-]{43}$')
  ),
  ADD CONSTRAINT machine_progress_shape CHECK (
    (ticket_hash IS NULL AND machine_progress IS NULL)
    OR (client='machine' AND state='approve' AND
        (ticket_hash IS NULL OR (server_id IS NOT NULL AND ticket_hash ~ '^[a-f0-9]{64}$')) AND
        (machine_progress IS NULL OR machine_progress='failed' OR
         (machine_progress='running' AND server_id IS NOT NULL)))
  );
