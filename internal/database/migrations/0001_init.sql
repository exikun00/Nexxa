-- ============================================================================
-- 0001_init.sql — Esquema inicial de Nexxa
-- ============================================================================

-- 1. Configuración interna persistida (ej. secreto JWT autogenerado, versión)
CREATE TABLE IF NOT EXISTS app_meta (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

-- 2. Usuarios (monousuario personal con esquema listo para escalar)
CREATE TABLE IF NOT EXISTS users (
    id                   TEXT PRIMARY KEY,
    username             TEXT NOT NULL UNIQUE COLLATE NOCASE,
    password_hash        TEXT NOT NULL,
    must_change_password INTEGER NOT NULL DEFAULT 1 CHECK (must_change_password IN (0, 1)),
    theme_color          TEXT NOT NULL DEFAULT 'periwinkle'
                         CHECK (theme_color IN ('rose', 'sakura', 'mint', 'sky', 'periwinkle')),
    theme_mode           TEXT NOT NULL DEFAULT 'light'
                         CHECK (theme_mode IN ('light', 'dark')),
    created_at           TEXT NOT NULL,
    updated_at           TEXT NOT NULL
);

-- 3. Sesiones / Refresh Tokens (Web + Mobile)
CREATE TABLE IF NOT EXISTS sessions (
    id                 TEXT PRIMARY KEY,
    user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    family_id          TEXT NOT NULL,
    refresh_token_hash TEXT NOT NULL UNIQUE,
    client_type        TEXT NOT NULL CHECK (client_type IN ('web', 'mobile')),
    device_name        TEXT NOT NULL DEFAULT '',
    ip_address         TEXT NOT NULL DEFAULT '',
    is_revoked         INTEGER NOT NULL DEFAULT 0 CHECK (is_revoked IN (0, 1)),
    expires_at         TEXT NOT NULL,
    last_used_at       TEXT NOT NULL,
    created_at         TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_sessions_user_id ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_family_id ON sessions(family_id);
CREATE INDEX IF NOT EXISTS idx_sessions_expires_at ON sessions(expires_at);

-- 4. Carpetas virtuales
CREATE TABLE IF NOT EXISTS folders (
    id                   TEXT PRIMARY KEY,
    owner_id             TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    parent_id            TEXT REFERENCES folders(id) ON DELETE CASCADE,
    name                 TEXT NOT NULL,
    name_normalized      TEXT NOT NULL,
    created_at           TEXT NOT NULL,
    updated_at           TEXT NOT NULL,
    deleted_at           TEXT,
    trashed_by_folder_id TEXT
);

CREATE UNIQUE INDEX IF NOT EXISTS ux_folders_active_name
    ON folders(owner_id, COALESCE(parent_id, '__ROOT__'), LOWER(name))
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_folders_parent_active ON folders(parent_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_folders_deleted_at ON folders(deleted_at) WHERE deleted_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_folders_name_norm ON folders(name_normalized) WHERE deleted_at IS NULL;

-- 5. Archivos (metadatos; los bytes viven en blobs/<shard>/<blob_id>)
CREATE TABLE IF NOT EXISTS files (
    id                   TEXT PRIMARY KEY,
    owner_id             TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    folder_id            TEXT REFERENCES folders(id) ON DELETE CASCADE,
    name                 TEXT NOT NULL,
    name_normalized      TEXT NOT NULL,
    blob_id              TEXT NOT NULL UNIQUE,
    mime_type            TEXT NOT NULL,
    size_bytes           INTEGER NOT NULL CHECK (size_bytes >= 0),
    sha256               TEXT NOT NULL,
    is_plain_text        INTEGER NOT NULL DEFAULT 0 CHECK (is_plain_text IN (0, 1)),
    created_at           TEXT NOT NULL,
    updated_at           TEXT NOT NULL,
    deleted_at           TEXT,
    trashed_by_folder_id TEXT
);

CREATE UNIQUE INDEX IF NOT EXISTS ux_files_active_name
    ON files(owner_id, COALESCE(folder_id, '__ROOT__'), LOWER(name))
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_files_folder_active ON files(folder_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_files_created_at ON files(created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_files_updated_at ON files(updated_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_files_deleted_at ON files(deleted_at) WHERE deleted_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_files_name_norm ON files(name_normalized) WHERE deleted_at IS NULL;

-- 6. Notas Markdown
CREATE TABLE IF NOT EXISTS notes (
    id               TEXT PRIMARY KEY,
    owner_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title            TEXT NOT NULL,
    title_normalized TEXT NOT NULL,
    content          TEXT NOT NULL DEFAULT '',
    is_pinned        INTEGER NOT NULL DEFAULT 0 CHECK (is_pinned IN (0, 1)),
    tags_json        TEXT NOT NULL DEFAULT '[]',
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL,
    deleted_at       TEXT
);

CREATE INDEX IF NOT EXISTS idx_notes_active_order ON notes(is_pinned DESC, updated_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_notes_created_at ON notes(created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_notes_updated_at ON notes(updated_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_notes_deleted_at ON notes(deleted_at) WHERE deleted_at IS NOT NULL;

-- 7. Enlaces públicos de descarga (archivos y carpetas ZIP)
CREATE TABLE IF NOT EXISTS share_links (
    id             TEXT PRIMARY KEY,
    owner_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token          TEXT NOT NULL UNIQUE,
    target_type    TEXT NOT NULL CHECK (target_type IN ('file', 'folder')),
    target_id      TEXT NOT NULL,
    password_hash  TEXT,
    max_downloads  INTEGER CHECK (max_downloads IS NULL OR max_downloads > 0),
    download_count INTEGER NOT NULL DEFAULT 0 CHECK (download_count >= 0),
    expires_at     TEXT,
    is_revoked     INTEGER NOT NULL DEFAULT 0 CHECK (is_revoked IN (0, 1)),
    created_at     TEXT NOT NULL,
    updated_at     TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_share_links_target ON share_links(target_type, target_id);
CREATE INDEX IF NOT EXISTS idx_share_links_owner ON share_links(owner_id, created_at DESC);

-- 8. Índice Unificado de Búsqueda FTS5 (sin acentos y case-insensitive)
CREATE VIRTUAL TABLE IF NOT EXISTS search_index USING fts5(
    entity_id   UNINDEXED,
    entity_type UNINDEXED,
    title,
    body,
    tags,
    tokenize = "unicode61 remove_diacritics 2 tokenchars '_-'"
);
