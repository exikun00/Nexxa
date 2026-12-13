-- ============================================================================
-- 0006_user_preferences.sql — Regional locale, 12h/24h time format, GMT offset,
-- and per-user trash retention override.
-- ============================================================================

ALTER TABLE users ADD COLUMN locale TEXT;
ALTER TABLE users ADD COLUMN time_format TEXT NOT NULL DEFAULT '12h' CHECK (time_format IN ('12h', '24h'));
ALTER TABLE users ADD COLUMN timezone_offset_min INTEGER NOT NULL DEFAULT -240;
ALTER TABLE users ADD COLUMN trash_retention_days INTEGER;
