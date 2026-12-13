-- ============================================================================
-- 0003_storage_and_shares_cleanup.sql — Hard-delete revoked/orphaned share links
-- and add covering indexes for physical storage quota accounting.
-- ============================================================================

DELETE FROM share_links WHERE is_revoked = 1;

DELETE FROM share_links
WHERE (target_type = 'file' AND target_id NOT IN (SELECT id FROM files))
   OR (target_type = 'folder' AND target_id NOT IN (SELECT id FROM folders));

CREATE INDEX IF NOT EXISTS idx_share_links_target
    ON share_links(target_type, target_id);

CREATE INDEX IF NOT EXISTS idx_files_quota_lookup
    ON files(blob_id, size_bytes, mime_type, is_plain_text, name);
