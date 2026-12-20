-- ============================================================================
-- 0007_session_rotation_grace.sql — Track legitimate refresh-token rotation
-- timestamps and successor session IDs for bounded multi-tab grace windows.
-- ============================================================================

ALTER TABLE sessions ADD COLUMN rotated_at TEXT;
ALTER TABLE sessions ADD COLUMN replaced_by_session_id TEXT;

CREATE INDEX IF NOT EXISTS idx_sessions_replaced_by
    ON sessions(replaced_by_session_id)
    WHERE replaced_by_session_id IS NOT NULL;
