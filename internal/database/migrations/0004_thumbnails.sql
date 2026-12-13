-- ============================================================================
-- 0004_thumbnails.sql — Persistent thumbnail metadata, versioning, and size index
-- ============================================================================

CREATE TABLE IF NOT EXISTS file_thumbnails (
    file_id TEXT PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN ('pending', 'ready', 'failed', 'unsupported')),
    rel_path TEXT NOT NULL DEFAULT '',
    mime_type TEXT NOT NULL DEFAULT '',
    size_bytes INTEGER NOT NULL DEFAULT 0,
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    version INTEGER NOT NULL DEFAULT 1,
    updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_file_thumbnails_size
    ON file_thumbnails(size_bytes DESC)
    WHERE status = 'ready';
