-- ============================================================================
-- 0005_notes_perf_and_versioning.sql — Precomputed note excerpts, integer
-- optimistic-locking versions on notes/files, and O(1) FTS5 rowid mapping.
-- ============================================================================

ALTER TABLE notes ADD COLUMN excerpt TEXT NOT NULL DEFAULT '';
ALTER TABLE notes ADD COLUMN version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE files ADD COLUMN version INTEGER NOT NULL DEFAULT 1;

CREATE TABLE IF NOT EXISTS search_index_map (
    entity_id TEXT PRIMARY KEY,
    fts_rowid INTEGER NOT NULL UNIQUE
);

INSERT OR REPLACE INTO search_index_map (entity_id, fts_rowid)
SELECT entity_id, rowid FROM search_index;
