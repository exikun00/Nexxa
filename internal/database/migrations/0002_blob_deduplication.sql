-- ============================================================================
-- 0002_blob_deduplication.sql — Content-Addressable Storage (SHA-256 dedup)
-- Removes UNIQUE constraint on files.blob_id so multiple files can reference
-- the same physical blob, and adds fast lookup indexes on blob_id and sha256.
-- ============================================================================

CREATE TABLE files_dedup_new (
    id                   TEXT PRIMARY KEY,
    owner_id             TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    folder_id            TEXT REFERENCES folders(id) ON DELETE CASCADE,
    name                 TEXT NOT NULL,
    name_normalized      TEXT NOT NULL,
    blob_id              TEXT NOT NULL,
    mime_type            TEXT NOT NULL,
    size_bytes           INTEGER NOT NULL CHECK (size_bytes >= 0),
    sha256               TEXT NOT NULL,
    is_plain_text        INTEGER NOT NULL DEFAULT 0 CHECK (is_plain_text IN (0, 1)),
    created_at           TEXT NOT NULL,
    updated_at           TEXT NOT NULL,
    deleted_at           TEXT,
    trashed_by_folder_id TEXT
);

INSERT INTO files_dedup_new (
    id, owner_id, folder_id, name, name_normalized, blob_id, mime_type,
    size_bytes, sha256, is_plain_text, created_at, updated_at, deleted_at, trashed_by_folder_id
)
SELECT
    id, owner_id, folder_id, name, name_normalized, blob_id, mime_type,
    size_bytes, sha256, is_plain_text, created_at, updated_at, deleted_at, trashed_by_folder_id
FROM files;

DROP TABLE files;
ALTER TABLE files_dedup_new RENAME TO files;

CREATE UNIQUE INDEX IF NOT EXISTS ux_files_active_name
    ON files(owner_id, COALESCE(folder_id, '__ROOT__'), LOWER(name))
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_files_folder_active ON files(folder_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_files_created_at ON files(created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_files_updated_at ON files(updated_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_files_deleted_at ON files(deleted_at) WHERE deleted_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_files_name_norm ON files(name_normalized) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_files_blob_id ON files(blob_id);
CREATE INDEX IF NOT EXISTS idx_files_sha256 ON files(sha256);
