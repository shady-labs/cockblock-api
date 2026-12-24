BEGIN;
-- No automatic promotion. Set owner_since once by verified user ID as database owner.
ALTER TABLE overline.platform_admins ADD COLUMN IF NOT EXISTS owner_since bigint;
CREATE UNIQUE INDEX IF NOT EXISTS single_platform_owner ON overline.platform_admins ((1))
  WHERE owner_since IS NOT NULL;

-- Only the restricted operation is callable by the application. Never accept an actor ID.
CREATE OR REPLACE FUNCTION overline.change_admin(p_session_hash text, p_target text, p_grant boolean)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
  actor_id text;
  subject overline.app_users%ROWTYPE;
  now_ms bigint := floor(extract(epoch FROM clock_timestamp()) * 1000);
BEGIN
  -- Match the seven-day passkey session and one-hour admin window in accounts/admin.mjs.
  SELECT a.user_id INTO actor_id FROM overline.platform_admins a
    JOIN overline.app_users u ON u.id=a.user_id
    JOIN overline.app_sessions s ON s.user_id=a.user_id
    WHERE s.token_hash=p_session_hash AND NOT u.suspended AND a.owner_since IS NOT NULL
      AND s.expires-604800000 >= greatest(a.owner_since,a.granted)
      AND s.expires-604800000 > now_ms-3600000 AND s.expires > now_ms
    FOR SHARE OF a,s;
  IF NOT FOUND OR actor_id=p_target OR p_grant IS NULL THEN RETURN 'denied'; END IF;
  SELECT * INTO subject FROM overline.app_users WHERE id=p_target FOR UPDATE;
  IF NOT FOUND THEN RETURN 'missing'; END IF;
  IF p_grant THEN
    IF subject.suspended THEN RETURN 'suspended'; END IF;
    INSERT INTO overline.platform_admins(user_id) VALUES (p_target) ON CONFLICT DO NOTHING;
  ELSE
    -- Visit records cascade on removal. Ordinary workspace membership stays intact.
    DELETE FROM overline.platform_admins WHERE user_id=p_target AND owner_since IS NULL;
  END IF;
  IF NOT FOUND THEN RETURN 'unchanged'; END IF;
  INSERT INTO overline.admin_audit(id,actor,action,target,detail,created)
    VALUES (gen_random_uuid()::text,actor_id,CASE WHEN p_grant THEN 'grant-admin' ELSE 'revoke-admin' END,
      p_target,subject.handle,now_ms);
  RETURN 'ok';
END;
$$;
REVOKE ALL ON FUNCTION overline.change_admin(text,text,boolean) FROM PUBLIC;
DO $permissions$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='overline_runtime') THEN
    GRANT EXECUTE ON FUNCTION overline.change_admin(text,text,boolean) TO overline_runtime;
  END IF;
END;
$permissions$;
COMMIT;
