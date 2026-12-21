-- ============================================================================
-- 0008_unicode_casefold_uniqueness.sql — Real Unicode case-insensitive uniqueness
-- Adds name_lower (populated with Unicode-aware strings.ToLower in Go) to folders
-- and files, and replaces ASCII-only LOWER(name) partial unique indexes.
-- ============================================================================

ALTER TABLE folders ADD COLUMN name_lower TEXT NOT NULL DEFAULT '';
ALTER TABLE files ADD COLUMN name_lower TEXT NOT NULL DEFAULT '';

UPDATE folders SET name_lower = LOWER(name) WHERE name_lower = '';
UPDATE files SET name_lower = LOWER(name) WHERE name_lower = '';

DROP INDEX IF EXISTS ux_folders_active_name;
CREATE UNIQUE INDEX IF NOT EXISTS ux_folders_active_name
    ON folders(owner_id, COALESCE(parent_id, '__ROOT__'), COALESCE(NULLIF(name_lower, ''), LOWER(name)))
    WHERE deleted_at IS NULL;

DROP INDEX IF EXISTS ux_files_active_name;
CREATE UNIQUE INDEX IF NOT EXISTS ux_files_active_name
    ON files(owner_id, COALESCE(folder_id, '__ROOT__'), COALESCE(NULLIF(name_lower, ''), LOWER(name)))
    WHERE deleted_at IS NULL;
