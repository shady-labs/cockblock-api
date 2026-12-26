-- Keep the host's observations separate from the browser's desired state.
-- Existing installs have no updater. The default applies only after local opt-in.
ALTER TABLE overline.servers
 ADD COLUMN agent_build jsonb,
 ADD COLUMN updater_status jsonb,
 ADD COLUMN update_policy jsonb NOT NULL DEFAULT '{"automatic":true,"pin":"","windowUTC":"","checkId":0}'::jsonb;
