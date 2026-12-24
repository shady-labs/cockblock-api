BEGIN;

ALTER TABLE overline.workspaces
  ADD COLUMN IF NOT EXISTS page_theme text CHECK (page_theme IN ('light', 'graphite'));

-- Preserve the appearance of existing public pages.
UPDATE overline.workspaces
SET page_theme = CASE WHEN page_enabled THEN 'graphite' ELSE 'light' END
WHERE page_theme IS NULL;

ALTER TABLE overline.workspaces
  ALTER COLUMN page_theme SET DEFAULT 'light',
  ALTER COLUMN page_theme SET NOT NULL;

COMMIT;
