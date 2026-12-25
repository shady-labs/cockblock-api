-- Keep enrollment separate from developer keys. Only a server ID survives exchange.
ALTER TABLE overline.device_requests
  DROP CONSTRAINT device_requests_client_check,
  ADD CONSTRAINT device_requests_client_check CHECK (client IN ('cli','mcp','machine')),
  ADD COLUMN machine_name text,
  ADD COLUMN platform text,
  ADD COLUMN server_id text,
  ADD CONSTRAINT machine_request_shape CHECK (
    (client = 'machine' AND machine_name IS NOT NULL AND platform IS NOT NULL
      AND platform IN ('linux','darwin','windows') AND scopes = ARRAY['agent:enroll'])
    OR (client <> 'machine' AND machine_name IS NULL AND platform IS NULL AND server_id IS NULL)
  );
