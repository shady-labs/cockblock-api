-- Old agents and server rows stay compatible. Recovery requires a known ticket digest.
ALTER TABLE overline.servers ADD COLUMN enrollment_digest text;
UPDATE overline.servers s SET enrollment_digest=d.ticket_hash
FROM overline.device_requests d WHERE s.workspace=d.workspace AND s.id=d.server_id
 AND d.client='machine' AND d.ticket_hash=s.token_hash;
ALTER TABLE overline.app_passkeys ADD COLUMN created bigint;
ALTER TABLE overline.app_challenges DROP CONSTRAINT app_challenges_kind_check,
 ADD CONSTRAINT app_challenges_kind_check CHECK (kind IN ('register','login','backup_proof','backup_create'));

-- A disable retires outstanding automatic deliveries even if re-enabled immediately.
CREATE FUNCTION overline.cancel_disabled_deliveries() RETURNS trigger
 LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 UPDATE overline.outbox SET state='cancelled',detail='Subscription disabled',lease=NULL,lease_until=NULL
 WHERE workspace=NEW.workspace AND subscription=NEW.id AND event<>'test' AND state='queued';
 RETURN NEW;
END
$$;
REVOKE ALL ON FUNCTION overline.cancel_disabled_deliveries() FROM PUBLIC;
CREATE TRIGGER cancel_disabled_deliveries AFTER UPDATE OF enabled ON overline.subscriptions
 FOR EACH ROW WHEN (OLD.enabled AND NOT NEW.enabled) EXECUTE FUNCTION overline.cancel_disabled_deliveries();
UPDATE overline.outbox o SET state='cancelled',detail='Subscription disabled',lease=NULL,lease_until=NULL
 FROM overline.subscriptions s WHERE s.workspace=o.workspace AND s.id=o.subscription
 AND NOT s.enabled AND o.event<>'test' AND o.state='queued';

-- Monotonic ordering for simultaneous transitions. Old rows sort by their original timestamps.
ALTER TABLE overline.outbox ADD COLUMN transition_order bigint GENERATED ALWAYS AS IDENTITY;
CREATE INDEX outbox_subscription_pending ON overline.outbox(workspace,subscription,created,transition_order) WHERE state='queued';
