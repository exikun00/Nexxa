package database

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/exikun00/Nexxa/internal/domain"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

const jwtSecretMetaKey = "jwt_secret"

// DB encapsulates SQLite writer (serialized) and reader (concurrent WAL) pools.
type DB struct {
	writer *sql.DB
	reader *sql.DB
	path   string
	closed atomic.Bool
}

// Open opens the SQLite database at dbPath, applies mandatory PRAGMAs on all connections,
// and configures separate writer and reader pools for safe WAL concurrency.
func Open(ctx context.Context, dbPath string) (*DB, error) {
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, fmt.Errorf("resolve db path: %w", err)
	}

	writerDSN := buildDSN(absPath, false)

	writer, err := sql.Open("sqlite", writerDSN)
	if err != nil {
		return nil, fmt.Errorf("open sqlite writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	writer.SetConnMaxLifetime(0)

	if err := writer.PingContext(ctx); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("ping sqlite writer: %w", err)
	}

	readerDSN := buildDSN(absPath, true)
	reader, err := sql.Open("sqlite", readerDSN)
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("open sqlite reader: %w", err)
	}
	maxReaders := max(4, runtime.NumCPU())
	reader.SetMaxOpenConns(maxReaders)
	reader.SetMaxIdleConns(maxReaders)
	reader.SetConnMaxLifetime(0)

	if err := reader.PingContext(ctx); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		return nil, fmt.Errorf("ping sqlite reader: %w", err)
	}

	return &DB{
		writer: writer,
		reader: reader,
		path:   absPath,
	}, nil
}

func buildDSN(absPath string, readOnly bool) string {
	u := url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(absPath),
	}
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "temp_store(MEMORY)")
	q.Add("_pragma", "cache_size(-16000)")
	if readOnly {
		q.Add("_pragma", "query_only(ON)")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// Writer returns the serialized single-connection SQLite pool for write transactions.
func (d *DB) Writer() *sql.DB {
	return d.writer
}

// Reader returns the concurrent SQLite pool for read-only queries under WAL mode.
func (d *DB) Reader() *sql.DB {
	return d.reader
}

// PingContext verifies connectivity to SQLite.
func (d *DB) PingContext(ctx context.Context) error {
	if err := d.reader.PingContext(ctx); err != nil {
		return err
	}
	return d.writer.PingContext(ctx)
}

// Close closes the reader pool, runs a bounded WAL truncate checkpoint on the writer,
// and closes the writer pool. Calling Close more than once is a safe no-op.
func (d *DB) Close() error {
	if d == nil {
		return nil
	}
	if !d.closed.CompareAndSwap(false, true) {
		return nil
	}

	var readerErr, checkpointErr, writerErr error
	if d.reader != nil {
		readerErr = d.reader.Close()
	}
	if d.writer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var busy, logFrames, checkpointed int
		if err := d.writer.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil && !errors.Is(err, sql.ErrNoRows) {
			checkpointErr = fmt.Errorf("wal_checkpoint(TRUNCATE): %w", err)
		}
		writerErr = d.writer.Close()
	}
	return errors.Join(readerErr, checkpointErr, writerErr)
}

type migrationFile struct {
	version int
	name    string
	sql     string
}

// Migrate executes all pending embedded SQL migrations in strict version order.
// It is idempotent and transactional per migration.
func (d *DB) Migrate(ctx context.Context) error {
	const createTableSQL = `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			applied_at TEXT NOT NULL
		);`
	if _, err := d.writer.ExecContext(ctx, createTableSQL); err != nil {
		return fmt.Errorf("ensure schema_migrations table: %w", err)
	}

	migrations, err := loadMigrations()
	if err != nil {
		return err
	}

	applied, err := d.appliedVersions(ctx)
	if err != nil {
		return err
	}

	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		if err := d.applyMigration(ctx, m); err != nil {
			return fmt.Errorf("apply migration %04d (%s): %w", m.version, m.name, err)
		}
	}

	return nil
}

func loadMigrations() ([]migrationFile, error) {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("read embedded migrations dir: %w", err)
	}

	var list []migrationFile
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		parts := strings.SplitN(entry.Name(), "_", 2)
		if len(parts) < 2 {
			return nil, fmt.Errorf("invalid migration filename %q: expected NNNN_name.sql", entry.Name())
		}
		ver, err := strconv.Atoi(parts[0])
		if err != nil || ver <= 0 {
			return nil, fmt.Errorf("invalid migration version in %q", entry.Name())
		}
		raw, err := migrationsFS.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", entry.Name(), err)
		}
		list = append(list, migrationFile{
			version: ver,
			name:    entry.Name(),
			sql:     string(raw),
		})
	}

	sort.Slice(list, func(i, j int) bool {
		return list[i].version < list[j].version
	})
	return list, nil
}

func (d *DB) appliedVersions(ctx context.Context) (map[int]bool, error) {
	rows, err := d.writer.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("query applied migrations: %w", err)
	}
	defer rows.Close()

	applied := make(map[int]bool)
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("scan migration version: %w", err)
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate applied migrations: %w", err)
	}
	return applied, nil
}

func (d *DB) applyMigration(ctx context.Context, m migrationFile) error {
	tx, err := d.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return err
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
		m.version,
		domain.FormatTime(time.Now()),
	); err != nil {
		return err
	}

	return tx.Commit()
}

// EnsureJWTSecret returns the explicitly configured secret if non-empty.
// Otherwise, it loads or atomically generates and persists a 32-byte random secret in app_meta.
func (d *DB) EnsureJWTSecret(ctx context.Context, configuredSecret string) (string, error) {
	if configuredSecret != "" {
		return configuredSecret, nil
	}

	tx, err := d.writer.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin jwt secret tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	var existing string
	err = tx.QueryRowContext(ctx, `SELECT value FROM app_meta WHERE key = ?`, jwtSecretMetaKey).Scan(&existing)
	if err == nil && existing != "" {
		return existing, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("query jwt_secret: %w", err)
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate jwt secret: %w", err)
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)

	if _, err := tx.ExecContext(
		ctx,
		`INSERT OR REPLACE INTO app_meta (key, value, updated_at) VALUES (?, ?, ?)`,
		jwtSecretMetaKey,
		secret,
		domain.FormatTime(time.Now()),
	); err != nil {
		return "", fmt.Errorf("persist jwt secret: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit jwt secret: %w", err)
	}
	return secret, nil
}
