package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/textnorm"
)

func openMigratedTestDB(t *testing.T) (*DB, string) {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "nexxa.db")

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error: %v", err)
	}
	return db, dbPath
}

func TestOpenPragmasAndIdempotentMigrate(t *testing.T) {
	ctx := context.Background()
	db, _ := openMigratedTestDB(t)

	// Verify PRAGMAs on both writer and reader pools.
	for _, pool := range []struct {
		name string
		fn   func() (string, int, int)
	}{
		{
			name: "writer",
			fn: func() (string, int, int) {
				var mode string
				var fk, timeout int
				if err := db.Writer().QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil {
					t.Fatalf("writer journal_mode: %v", err)
				}
				if err := db.Writer().QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
					t.Fatalf("writer foreign_keys: %v", err)
				}
				if err := db.Writer().QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&timeout); err != nil {
					t.Fatalf("writer busy_timeout: %v", err)
				}
				return mode, fk, timeout
			},
		},
		{
			name: "reader",
			fn: func() (string, int, int) {
				var mode string
				var fk, timeout int
				if err := db.Reader().QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil {
					t.Fatalf("reader journal_mode: %v", err)
				}
				if err := db.Reader().QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
					t.Fatalf("reader foreign_keys: %v", err)
				}
				if err := db.Reader().QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&timeout); err != nil {
					t.Fatalf("reader busy_timeout: %v", err)
				}
				return mode, fk, timeout
			},
		},
	} {
		mode, fk, timeout := pool.fn()
		if strings.ToLower(mode) != "wal" {
			t.Errorf("%s journal_mode = %q, want wal", pool.name, mode)
		}
		if fk != 1 {
			t.Errorf("%s foreign_keys = %d, want 1", pool.name, fk)
		}
		if timeout != 5000 {
			t.Errorf("%s busy_timeout = %d, want 5000", pool.name, timeout)
		}
	}

	// Running Migrate a second time must be idempotent.
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate() error: %v", err)
	}

	var count int
	if err := db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("count schema_migrations: %v", err)
	}
	if count != 8 {
		t.Errorf("schema_migrations count = %d, want 8", count)
	}

	// Verify Reader pool enforces PRAGMA query_only = ON while Writer allows writes.
	var readerQueryOnly, writerQueryOnly int
	if err := db.Reader().QueryRowContext(ctx, `PRAGMA query_only`).Scan(&readerQueryOnly); err != nil {
		t.Fatalf("reader query_only: %v", err)
	}
	if readerQueryOnly != 1 {
		t.Errorf("reader query_only = %d, want 1", readerQueryOnly)
	}
	if err := db.Writer().QueryRowContext(ctx, `PRAGMA query_only`).Scan(&writerQueryOnly); err != nil {
		t.Fatalf("writer query_only: %v", err)
	}
	if writerQueryOnly != 0 {
		t.Errorf("writer query_only = %d, want 0", writerQueryOnly)
	}
	if _, err := db.Reader().ExecContext(ctx, `INSERT INTO app_meta (key, value, updated_at) VALUES ('ro_test', '1', '2026-01-01T00:00:00.000Z')`); err == nil {
		t.Fatalf("expected write on Reader pool to fail under PRAGMA query_only=ON")
	}
}

func TestFTS5AccentAndCaseInsensitiveSearch(t *testing.T) {
	ctx := context.Background()
	db, _ := openMigratedTestDB(t)

	entries := []struct {
		id         string
		entityType string
		title      string
		body       string
		tags       string
	}{
		{"id-1", "note", "Ángel López", "Reunión sobre diseño minimalista", "personal"},
		{"id-2", "file", "Documento técnico.txt", "Manual de pingüino y canción", ""},
		{"id-3", "note", "angel sin acento", "Apuntes diarios", "trabajo"},
	}

	for _, e := range entries {
		if _, err := db.Writer().ExecContext(
			ctx,
			`INSERT INTO search_index (entity_id, entity_type, title, body, tags) VALUES (?, ?, ?, ?, ?)`,
			e.id, e.entityType, e.title, e.body, e.tags,
		); err != nil {
			t.Fatalf("insert search_index %s: %v", e.id, err)
		}
	}

	queryIDs := func(rawQuery string) []string {
		fts := textnorm.BuildFTSQuery(rawQuery)
		rows, err := db.Reader().QueryContext(
			ctx,
			`SELECT entity_id FROM search_index WHERE search_index MATCH ? ORDER BY entity_id ASC`,
			fts,
		)
		if err != nil {
			t.Fatalf("MATCH %q (fts=%q) error: %v", rawQuery, fts, err)
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatalf("scan id: %v", err)
			}
			ids = append(ids, id)
		}
		return ids
	}

	// "angel" must match both "Ángel López" and "angel sin acento".
	if got := queryIDs("angel"); len(got) != 2 || got[0] != "id-1" || got[1] != "id-3" {
		t.Errorf("query 'angel' = %v, want [id-1 id-3]", got)
	}

	// "ÁNGEL" must match both "Ángel López" and "angel sin acento".
	if got := queryIDs("ÁNGEL"); len(got) != 2 || got[0] != "id-1" || got[1] != "id-3" {
		t.Errorf("query 'ÁNGEL' = %v, want [id-1 id-3]", got)
	}

	// "tecnico" matches "técnico", "cancion" matches "canción", "pinguino" matches "pingüino".
	for _, term := range []string{"tecnico", "TÉCNICO", "cancion", "pinguino", "diseno"} {
		got := queryIDs(term)
		if len(got) == 0 {
			t.Errorf("query %q returned 0 results, expected match", term)
		}
	}

	// Malicious FTS5 syntax must not error.
	if got := queryIDs(`foo" OR * (bar):^`); len(got) != 0 {
		t.Errorf("malicious query returned unexpected results: %v", got)
	}
}

func TestSchemaConstraintsAndPartialUniqueIndexes(t *testing.T) {
	ctx := context.Background()
	db, _ := openMigratedTestDB(t)
	now := domain.FormatTime(time.Now())

	// Insert valid user.
	_, err := db.Writer().ExecContext(
		ctx,
		`INSERT INTO users (id, username, password_hash, must_change_password, theme_color, theme_mode, created_at, updated_at)
		 VALUES ('u1', 'admin', 'hash', 1, 'periwinkle', 'light', ?, ?)`,
		now, now,
	)
	if err != nil {
		t.Fatalf("insert valid user: %v", err)
	}

	// Invalid theme_color must fail CHECK constraint.
	_, err = db.Writer().ExecContext(
		ctx,
		`INSERT INTO users (id, username, password_hash, must_change_password, theme_color, theme_mode, created_at, updated_at)
		 VALUES ('u2', 'other', 'hash', 0, 'neon_green', 'light', ?, ?)`,
		now, now,
	)
	if err == nil {
		t.Fatalf("expected CHECK constraint error for invalid theme_color, got nil")
	}

	// Two active folders with same name (case-insensitive) in root must fail.
	_, err = db.Writer().ExecContext(
		ctx,
		`INSERT INTO folders (id, owner_id, parent_id, name, name_normalized, created_at, updated_at)
		 VALUES ('f1', 'u1', NULL, 'Documentos', 'documentos', ?, ?)`,
		now, now,
	)
	if err != nil {
		t.Fatalf("insert first folder: %v", err)
	}

	_, err = db.Writer().ExecContext(
		ctx,
		`INSERT INTO folders (id, owner_id, parent_id, name, name_normalized, created_at, updated_at)
		 VALUES ('f2', 'u1', NULL, 'documentos', 'documentos', ?, ?)`,
		now, now,
	)
	if err == nil {
		t.Fatalf("expected UNIQUE constraint error for duplicate active root folder, got nil")
	}

	// Soft-deleting the first folder allows creating a new active folder with the same name.
	if _, err := db.Writer().ExecContext(ctx, `UPDATE folders SET deleted_at = ? WHERE id = 'f1'`, now); err != nil {
		t.Fatalf("soft-delete f1: %v", err)
	}
	_, err = db.Writer().ExecContext(
		ctx,
		`INSERT INTO folders (id, owner_id, parent_id, name, name_normalized, created_at, updated_at)
		 VALUES ('f2', 'u1', NULL, 'documentos', 'documentos', ?, ?)`,
		now, now,
	)
	if err != nil {
		t.Fatalf("expected insert after soft-delete to succeed, got: %v", err)
	}
}

func TestEnsureJWTSecretPersistsAcrossReopens(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "nexxa.db")

	db1, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 1: %v", err)
	}
	if err := db1.Migrate(ctx); err != nil {
		t.Fatalf("Migrate 1: %v", err)
	}

	secret1, err := db1.EnsureJWTSecret(ctx, "")
	if err != nil {
		t.Fatalf("EnsureJWTSecret 1: %v", err)
	}
	if len(secret1) < 32 {
		t.Fatalf("generated secret too short: len=%d", len(secret1))
	}
	if err := db1.Close(); err != nil {
		t.Fatalf("Close 1: %v", err)
	}

	// Reopen DB and confirm the same secret is loaded.
	db2, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 2: %v", err)
	}
	defer db2.Close()

	secret2, err := db2.EnsureJWTSecret(ctx, "")
	if err != nil {
		t.Fatalf("EnsureJWTSecret 2: %v", err)
	}
	if secret2 != secret1 {
		t.Errorf("secret across reopens mismatch: got %q, want %q", secret2, secret1)
	}

	// Explicit secret override must be returned verbatim.
	override := "0123456789abcdef0123456789abcdef"
	gotOverride, err := db2.EnsureJWTSecret(ctx, override)
	if err != nil {
		t.Fatalf("EnsureJWTSecret override: %v", err)
	}
	if gotOverride != override {
		t.Errorf("override = %q, want %q", gotOverride, override)
	}

	// Empty existing jwt_secret row must be replaced cleanly without UNIQUE constraint failure.
	if _, err := db2.Writer().ExecContext(ctx, `UPDATE app_meta SET value = '' WHERE key = 'jwt_secret'`); err != nil {
		t.Fatalf("clear jwt_secret value: %v", err)
	}
	regenerated, err := db2.EnsureJWTSecret(ctx, "")
	if err != nil {
		t.Fatalf("EnsureJWTSecret after empty value: %v", err)
	}
	if len(regenerated) < 32 {
		t.Errorf("regenerated secret too short: len=%d", len(regenerated))
	}
}

func TestCloseRunsWALTruncateCheckpoint(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "wal_close.db")

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	// Write enough data in WAL mode so the -wal file grows non-empty before Close().
	now := domain.FormatTime(time.Now().UTC())
	payload := strings.Repeat("x", 1024)
	const totalRows = 200
	for i := 0; i < totalRows; i++ {
		if _, err := db.Writer().ExecContext(
			ctx,
			`INSERT INTO app_meta (key, value, updated_at) VALUES (?, ?, ?)`,
			fmt.Sprintf("wal-test-%03d", i), payload, now,
		); err != nil {
			t.Fatalf("insert row %d: %v", i, err)
		}
	}

	walPath := dbPath + "-wal"
	if info, err := os.Stat(walPath); err != nil {
		t.Fatalf("expected -wal file to exist before Close(): %v", err)
	} else if info.Size() == 0 {
		t.Fatalf("expected non-empty -wal file before Close(), got 0 bytes")
	}

	if err := db.Close(); err != nil {
		t.Fatalf("Close() returned error: %v", err)
	}
	// Second Close() must be a safe idempotent no-op.
	if err := db.Close(); err != nil {
		t.Fatalf("second Close() returned error: %v", err)
	}

	// After TRUNCATE checkpoint + writer close, -wal is either removed or truncated to 0 bytes.
	if info, err := os.Stat(walPath); err == nil {
		if info.Size() != 0 {
			t.Fatalf("expected -wal file to be truncated to 0 bytes after Close(), got %d bytes", info.Size())
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat -wal after Close(): %v", err)
	}

	// Reopen DB and verify all committed rows survived the checkpoint intact.
	reopened, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen DB: %v", err)
	}
	defer reopened.Close()

	var count int
	if err := reopened.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM app_meta WHERE key LIKE 'wal-test-%'`).Scan(&count); err != nil {
		t.Fatalf("count rows after reopen: %v", err)
	}
	if count != totalRows {
		t.Fatalf("row count after reopen = %d, want %d", count, totalRows)
	}
}

func TestMigration0008UnicodeCasefoldUniquenessFreshAndUpgrade(t *testing.T) {
	ctx := context.Background()

	// 1. Fresh DB: Unicode case-folding uniqueness via name_lower on folders & files (root and child).
	db, _ := openMigratedTestDB(t)
	now := domain.FormatTime(time.Now().UTC())

	if _, err := db.Writer().ExecContext(
		ctx,
		`INSERT INTO users (id, username, password_hash, must_change_password, theme_color, theme_mode, created_at, updated_at)
		 VALUES ('u1', 'admin', 'hash', 0, 'periwinkle', 'light', ?, ?)`,
		now, now,
	); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	// Root folders: "Año" and "año" collide via Unicode name_lower.
	if _, err := db.Writer().ExecContext(
		ctx,
		`INSERT INTO folders (id, owner_id, parent_id, name, name_normalized, name_lower, created_at, updated_at)
		 VALUES ('dir1', 'u1', NULL, 'Año', 'ano', ?, ?, ?)`,
		strings.ToLower("Año"), now, now,
	); err != nil {
		t.Fatalf("insert folder Año: %v", err)
	}
	if _, err := db.Writer().ExecContext(
		ctx,
		`INSERT INTO folders (id, owner_id, parent_id, name, name_normalized, name_lower, created_at, updated_at)
		 VALUES ('dir2', 'u1', NULL, 'año', 'ano', ?, ?, ?)`,
		strings.ToLower("año"), now, now,
	); err == nil {
		t.Fatalf("expected UNIQUE constraint error for Unicode-equivalent root folders Año/año")
	}

	// Child files inside dir1: "Árbol.txt" and "árbol.txt" collide via Unicode name_lower.
	if _, err := db.Writer().ExecContext(
		ctx,
		`INSERT INTO files (id, owner_id, folder_id, name, name_normalized, name_lower, blob_id, mime_type, size_bytes, sha256, is_plain_text, version, created_at, updated_at)
		 VALUES ('file1', 'u1', 'dir1', 'Árbol.txt', 'arbol.txt', ?, 'b1', 'text/plain', 4, 'aa', 1, 1, ?, ?)`,
		strings.ToLower("Árbol.txt"), now, now,
	); err != nil {
		t.Fatalf("insert file Árbol.txt: %v", err)
	}
	if _, err := db.Writer().ExecContext(
		ctx,
		`INSERT INTO files (id, owner_id, folder_id, name, name_normalized, name_lower, blob_id, mime_type, size_bytes, sha256, is_plain_text, version, created_at, updated_at)
		 VALUES ('file2', 'u1', 'dir1', 'árbol.txt', 'arbol.txt', ?, 'b2', 'text/plain', 4, 'bb', 1, 1, ?, ?)`,
		strings.ToLower("árbol.txt"), now, now,
	); err == nil {
		t.Fatalf("expected UNIQUE constraint error for Unicode-equivalent files Árbol.txt/árbol.txt")
	}

	// 2. Upgrade path: apply migrations 1..7, insert pre-existing folders and files, then apply migration 8.
	upgradePath := filepath.Join(t.TempDir(), "upgrade.db")
	udb, err := Open(ctx, upgradePath)
	if err != nil {
		t.Fatalf("Open upgrade db: %v", err)
	}
	defer udb.Close()

	if _, err := udb.Writer().ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	migs, err := loadMigrations()
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	for _, m := range migs {
		if m.version >= 8 {
			continue
		}
		if err := udb.applyMigration(ctx, m); err != nil {
			t.Fatalf("apply pre-0008 migration %d: %v", m.version, err)
		}
	}

	if _, err := udb.Writer().ExecContext(
		ctx,
		`INSERT INTO users (id, username, password_hash, must_change_password, theme_color, theme_mode, created_at, updated_at)
		 VALUES ('u1', 'admin', 'hash', 0, 'periwinkle', 'light', ?, ?)`,
		now, now,
	); err != nil {
		t.Fatalf("insert upgrade user: %v", err)
	}
	if _, err := udb.Writer().ExecContext(
		ctx,
		`INSERT INTO folders (id, owner_id, parent_id, name, name_normalized, created_at, updated_at)
		 VALUES ('old-dir', 'u1', NULL, 'Proyectos', 'proyectos', ?, ?)`,
		now, now,
	); err != nil {
		t.Fatalf("insert pre-existing folder: %v", err)
	}
	if _, err := udb.Writer().ExecContext(
		ctx,
		`INSERT INTO files (id, owner_id, folder_id, name, name_normalized, blob_id, mime_type, size_bytes, sha256, is_plain_text, version, created_at, updated_at)
		 VALUES ('old-file', 'u1', 'old-dir', 'Notas.TXT', 'notas.txt', 'b-old', 'text/plain', 10, 'cc', 1, 1, ?, ?)`,
		now, now,
	); err != nil {
		t.Fatalf("insert pre-existing file: %v", err)
	}

	// Run Migrate() to apply 0008 on top of existing rows.
	if err := udb.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() applying 0008 on existing rows failed: %v", err)
	}

	var dirLower, fileLower string
	if err := udb.Reader().QueryRowContext(ctx, `SELECT name_lower FROM folders WHERE id = 'old-dir'`).Scan(&dirLower); err != nil {
		t.Fatalf("read old-dir name_lower: %v", err)
	}
	if err := udb.Reader().QueryRowContext(ctx, `SELECT name_lower FROM files WHERE id = 'old-file'`).Scan(&fileLower); err != nil {
		t.Fatalf("read old-file name_lower: %v", err)
	}
	if dirLower != "proyectos" || fileLower != "notas.txt" {
		t.Fatalf("backfilled name_lower = (%q, %q), want (proyectos, notas.txt)", dirLower, fileLower)
	}
}
