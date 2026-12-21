package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/storage"
	"github.com/exikun00/Nexxa/internal/textnorm"
)

// FileListFilter configures filtering, sorting, and pagination for listing files.
type FileListFilter struct {
	FolderID      *string // if ExactFolder is true and FolderID == nil, matches root only
	ExactFolder   bool
	OnlyPlainText *bool
	DateField     string // "updated_at" | "created_at"
	DateFrom      *time.Time
	DateTo        *time.Time
	Sort          string // "name_asc" | "name_desc" | "updated_desc" | "created_desc" | "size_desc"
	Limit         int
	Offset        int
}

// FileRepository manages file metadata and transactional FTS5 index updates in SQLite.
type FileRepository struct {
	db *database.DB
}

// NewFileRepository creates a FileRepository.
func NewFileRepository(db *database.DB) *FileRepository {
	return &FileRepository{db: db}
}

// CreateWithIndex inserts a file record and its FTS5 search_index entry in the same transaction,
// atomically verifying destination folder liveness when f.FolderID != nil.
func (r *FileRepository) CreateWithIndex(ctx context.Context, f domain.File, indexBody string) error {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin create file tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if f.FolderID != nil {
		active, err := isFolderActiveTx(ctx, tx, f.OwnerID, *f.FolderID)
		if err != nil {
			return fmt.Errorf("check destination folder active: %w", err)
		}
		if !active {
			return domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta destino no encontrada.")
		}
	}

	plain := 0
	if f.IsPlainText {
		plain = 1
	}
	ver := f.Version
	if ver < 1 {
		ver = 1
	}

	_, err = tx.ExecContext(
		ctx,
		`INSERT INTO files (id, owner_id, folder_id, name, name_normalized, name_lower, blob_id, mime_type, size_bytes, sha256, is_plain_text, version, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.ID, f.OwnerID, nullableString(f.FolderID), f.Name, f.NameNormalized, strings.ToLower(f.Name),
		f.BlobID, f.MimeType, f.SizeBytes, f.SHA256, plain, ver,
		domain.FormatTime(f.CreatedAt), domain.FormatTime(f.UpdatedAt),
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return domain.NewError(http.StatusConflict, domain.ErrCodeNameConflict, "Ya existe un archivo con ese nombre en esta carpeta.")
		}
		return fmt.Errorf("insert file: %w", err)
	}

	if err := UpsertSearchIndexTx(ctx, tx, f.ID, "file", f.Name, indexBody, ""); err != nil {
		return err
	}

	return tx.Commit()
}

// GetByID retrieves an active (non-trashed) file owned by ownerID with thumbnail metadata.
func (r *FileRepository) GetByID(ctx context.Context, ownerID, id string) (domain.File, error) {
	row := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT f.id, f.owner_id, f.folder_id, f.name, f.name_normalized, f.blob_id, f.mime_type, f.size_bytes, f.sha256,
		        f.is_plain_text, f.version, f.created_at, f.updated_at, f.deleted_at, f.trashed_by_folder_id,
		        CASE WHEN ft.file_id IS NOT NULL THEN 1 ELSE 0 END,
		        COALESCE(ft.version, 0)
		 FROM files f
		 LEFT JOIN file_thumbnails ft ON ft.file_id = f.id AND ft.status = 'ready'
		 WHERE f.id = ? AND f.owner_id = ? AND f.deleted_at IS NULL`,
		id, ownerID,
	)
	return scanFileWithThumb(row)
}

// GetByIDIncludingTrashed retrieves a file owned by ownerID regardless of Trash status.
func (r *FileRepository) GetByIDIncludingTrashed(ctx context.Context, ownerID, id string) (domain.File, error) {
	row := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT f.id, f.owner_id, f.folder_id, f.name, f.name_normalized, f.blob_id, f.mime_type, f.size_bytes, f.sha256,
		        f.is_plain_text, f.version, f.created_at, f.updated_at, f.deleted_at, f.trashed_by_folder_id,
		        CASE WHEN ft.file_id IS NOT NULL THEN 1 ELSE 0 END,
		        COALESCE(ft.version, 0)
		 FROM files f
		 LEFT JOIN file_thumbnails ft ON ft.file_id = f.id AND ft.status = 'ready'
		 WHERE f.id = ? AND f.owner_id = ?`,
		id, ownerID,
	)
	return scanFileWithThumb(row)
}

// GetTrashedByID retrieves a soft-deleted file owned by ownerID (for read-only Trash preview).
func (r *FileRepository) GetTrashedByID(ctx context.Context, ownerID, id string) (domain.File, error) {
	row := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT f.id, f.owner_id, f.folder_id, f.name, f.name_normalized, f.blob_id, f.mime_type, f.size_bytes, f.sha256,
		        f.is_plain_text, f.version, f.created_at, f.updated_at, f.deleted_at, f.trashed_by_folder_id,
		        CASE WHEN ft.file_id IS NOT NULL THEN 1 ELSE 0 END,
		        COALESCE(ft.version, 0)
		 FROM files f
		 LEFT JOIN file_thumbnails ft ON ft.file_id = f.id AND ft.status = 'ready'
		 WHERE f.id = ? AND f.owner_id = ? AND f.deleted_at IS NOT NULL`,
		id, ownerID,
	)
	return scanFileWithThumb(row)
}

// List returns active files matching filter along with total count.
func (r *FileRepository) List(ctx context.Context, ownerID string, filter FileListFilter) ([]domain.File, int, error) {
	var (
		where []string
		args  []any
	)
	where = append(where, "f.owner_id = ?", "f.deleted_at IS NULL")
	args = append(args, ownerID)

	if filter.ExactFolder {
		if filter.FolderID == nil {
			where = append(where, "f.folder_id IS NULL")
		} else {
			where = append(where, "f.folder_id = ?")
			args = append(args, *filter.FolderID)
		}
	} else if filter.FolderID != nil {
		where = append(where, "f.folder_id = ?")
		args = append(args, *filter.FolderID)
	}

	if filter.OnlyPlainText != nil {
		if *filter.OnlyPlainText {
			where = append(where, "f.is_plain_text = 1")
		} else {
			where = append(where, "f.is_plain_text = 0")
		}
	}

	dateCol := "f.updated_at"
	if filter.DateField == "created_at" {
		dateCol = "f.created_at"
	}
	if filter.DateFrom != nil {
		where = append(where, dateCol+" >= ?")
		args = append(args, domain.FormatTime(*filter.DateFrom))
	}
	if filter.DateTo != nil {
		where = append(where, dateCol+" <= ?")
		args = append(args, domain.FormatTime(*filter.DateTo))
	}

	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := r.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM files f WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count files: %w", err)
	}

	orderBy := "COALESCE(NULLIF(f.name_lower, ''), LOWER(f.name)) ASC"
	switch filter.Sort {
	case "name_desc":
		orderBy = "COALESCE(NULLIF(f.name_lower, ''), LOWER(f.name)) DESC"
	case "updated_desc":
		orderBy = "f.updated_at DESC, COALESCE(NULLIF(f.name_lower, ''), LOWER(f.name)) ASC"
	case "created_desc":
		orderBy = "f.created_at DESC, COALESCE(NULLIF(f.name_lower, ''), LOWER(f.name)) ASC"
	case "size_desc":
		orderBy = "f.size_bytes DESC, COALESCE(NULLIF(f.name_lower, ''), LOWER(f.name)) ASC"
	}

	query := `SELECT f.id, f.owner_id, f.folder_id, f.name, f.name_normalized, f.blob_id, f.mime_type, f.size_bytes, f.sha256,
	                 f.is_plain_text, f.version, f.created_at, f.updated_at, f.deleted_at, f.trashed_by_folder_id,
	                 CASE WHEN ft.file_id IS NOT NULL THEN 1 ELSE 0 END,
	                 COALESCE(ft.version, 0)
	          FROM files f
	          LEFT JOIN file_thumbnails ft ON ft.file_id = f.id AND ft.status = 'ready'
	          WHERE ` + whereSQL + ` ORDER BY ` + orderBy

	queryArgs := append([]any(nil), args...)
	if filter.Limit > 0 {
		query += ` LIMIT ? OFFSET ?`
		queryArgs = append(queryArgs, filter.Limit, filter.Offset)
	}

	rows, err := r.db.Reader().QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list files: %w", err)
	}
	defer rows.Close()

	items := make([]domain.File, 0)
	for rows.Next() {
		f, err := scanFileWithThumbFrom(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, f)
	}
	return items, total, rows.Err()
}

// ErrFileReclassificationStale indicates that the file's blob_id or version changed concurrently
// between pre-transaction blob inspection and the Writer transaction commit.
var ErrFileReclassificationStale = errors.New("file reclassification stale due to concurrent modification")

// PrecomputedFileClassification holds MIME/plain-text/FTS5 results computed outside any SQLite Writer
// transaction (so large blob UTF-8 scans never block concurrent SQLite writers).
type PrecomputedFileClassification struct {
	ExpectedBlobID  string
	ExpectedVersion int
	MimeType        string
	IsPlainText     bool
	IndexBody       string
}

// FileMetadataUpdateParams configures an atomic partial file rename/move inside a Writer transaction.
type FileMetadataUpdateParams struct {
	ID         string
	OwnerID    string
	Name       *string
	FolderID   *string
	MoveToRoot bool
	UpdatedAt  time.Time
	// Precomputed carries blob classification performed outside the Writer tx when Name changes extension.
	Precomputed *PrecomputedFileClassification
}

// FileMetadataUpdateResult returns the updated file along with pre-update state for event/thumbnail decisions.
type FileMetadataUpdateResult struct {
	Previous   domain.File
	Updated    domain.File
	ExtChanged bool
}

// UpdateMetadataWithIndex reads the live file row inside the Writer transaction, merges only the
// fields explicitly provided in params, validates any non-nil destination folder_id is active,
// verifies any precomputed extension reclassification against the live blob_id/version (zero disk I/O
// inside the Writer tx), and persists atomically.
func (r *FileRepository) UpdateMetadataWithIndex(ctx context.Context, params FileMetadataUpdateParams) (FileMetadataUpdateResult, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return FileMetadataUpdateResult{}, fmt.Errorf("begin update file meta tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	curRow := tx.QueryRowContext(
		ctx,
		`SELECT f.id, f.owner_id, f.folder_id, f.name, f.name_normalized, f.blob_id, f.mime_type, f.size_bytes, f.sha256,
		        f.is_plain_text, f.version, f.created_at, f.updated_at, f.deleted_at, f.trashed_by_folder_id,
		        CASE WHEN ft.file_id IS NOT NULL THEN 1 ELSE 0 END,
		        COALESCE(ft.version, 0)
		 FROM files f
		 LEFT JOIN file_thumbnails ft ON ft.file_id = f.id AND ft.status = 'ready'
		 WHERE f.id = ? AND f.owner_id = ? AND f.deleted_at IS NULL`,
		params.ID, params.OwnerID,
	)
	cur, err := scanFileWithThumb(curRow)
	if err != nil {
		return FileMetadataUpdateResult{}, err
	}

	next := cur
	var (
		extChanged  bool
		replaceBody *string
	)
	if params.Name != nil {
		oldExt := strings.ToLower(filepath.Ext(cur.Name))
		newExt := strings.ToLower(filepath.Ext(*params.Name))
		if oldExt != newExt {
			extChanged = true
		}
		next.Name = *params.Name
		next.NameNormalized = textnorm.Normalize(*params.Name)
	}

	if extChanged {
		if params.Precomputed == nil ||
			params.Precomputed.ExpectedBlobID != cur.BlobID ||
			params.Precomputed.ExpectedVersion != cur.Version {
			return FileMetadataUpdateResult{}, ErrFileReclassificationStale
		}
		next.MimeType = params.Precomputed.MimeType
		next.IsPlainText = params.Precomputed.IsPlainText
		next.IsPreviewable = storage.IsPreviewableMIME(params.Precomputed.MimeType)
		body := params.Precomputed.IndexBody
		replaceBody = &body
	}

	if params.MoveToRoot {
		next.FolderID = nil
	} else if params.FolderID != nil {
		targetID := *params.FolderID
		active, err := isFolderActiveTx(ctx, tx, params.OwnerID, targetID)
		if err != nil {
			return FileMetadataUpdateResult{}, fmt.Errorf("check destination folder active: %w", err)
		}
		if !active {
			return FileMetadataUpdateResult{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta destino no encontrada.")
		}
		next.FolderID = &targetID
	}

	updatedAt := params.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	next.UpdatedAt = updatedAt

	plain := 0
	if next.IsPlainText {
		plain = 1
	}

	res, err := tx.ExecContext(
		ctx,
		`UPDATE files
		 SET name = ?, name_normalized = ?, name_lower = ?, folder_id = ?, mime_type = ?, is_plain_text = ?,
		     version = version + 1, updated_at = ?
		 WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		next.Name, next.NameNormalized, strings.ToLower(next.Name), nullableString(next.FolderID), next.MimeType, plain,
		domain.FormatTime(next.UpdatedAt),
		next.ID, next.OwnerID,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return FileMetadataUpdateResult{}, domain.NewError(http.StatusConflict, domain.ErrCodeNameConflict, "Ya existe un archivo con ese nombre en la carpeta destino.")
		}
		return FileMetadataUpdateResult{}, fmt.Errorf("update file metadata: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return FileMetadataUpdateResult{}, err
	}
	if rows == 0 {
		return FileMetadataUpdateResult{}, sql.ErrNoRows
	}

	if replaceBody != nil {
		if err := UpsertSearchIndexTx(ctx, tx, next.ID, "file", next.Name, *replaceBody, ""); err != nil {
			return FileMetadataUpdateResult{}, err
		}
	} else if next.Name != cur.Name {
		existingBody, err := GetSearchBodyTx(ctx, tx, next.ID)
		if err != nil {
			return FileMetadataUpdateResult{}, err
		}
		if err := UpsertSearchIndexTx(ctx, tx, next.ID, "file", next.Name, existingBody, ""); err != nil {
			return FileMetadataUpdateResult{}, err
		}
	}

	row := tx.QueryRowContext(
		ctx,
		`SELECT f.id, f.owner_id, f.folder_id, f.name, f.name_normalized, f.blob_id, f.mime_type, f.size_bytes, f.sha256,
		        f.is_plain_text, f.version, f.created_at, f.updated_at, f.deleted_at, f.trashed_by_folder_id,
		        CASE WHEN ft.file_id IS NOT NULL THEN 1 ELSE 0 END,
		        COALESCE(ft.version, 0)
		 FROM files f
		 LEFT JOIN file_thumbnails ft ON ft.file_id = f.id AND ft.status = 'ready'
		 WHERE f.id = ? AND f.owner_id = ? AND f.deleted_at IS NULL`,
		next.ID, next.OwnerID,
	)
	updated, err := scanFileWithThumb(row)
	if err != nil {
		return FileMetadataUpdateResult{}, err
	}

	if err := tx.Commit(); err != nil {
		return FileMetadataUpdateResult{}, err
	}
	return FileMetadataUpdateResult{
		Previous:   cur,
		Updated:    updated,
		ExtChanged: extChanged,
	}, nil
}

// UpdateContentWithIndex atomically swaps a plain-text file's blob metadata, increments version,
// and updates FTS5. Enforces integer version or updated_at optimistic concurrency inside the Writer tx.
// Returns the updated file and the previous blobID so the caller can delete it after commit.
func (r *FileRepository) UpdateContentWithIndex(
	ctx context.Context,
	ownerID, fileID string,
	newBlobID string,
	newSize int64,
	newSHA256 string,
	newUpdatedAt time.Time,
	expectedVersion *int,
	expectedUpdatedAt *time.Time,
	indexBody string,
) (updated domain.File, oldBlobID string, err error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return domain.File{}, "", fmt.Errorf("begin update file content tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		curName      string
		curBlobID    string
		curUpdatedAt string
		curVersion   int
		isPlain      int
	)
	err = tx.QueryRowContext(
		ctx,
		`SELECT name, blob_id, updated_at, version, is_plain_text
		 FROM files WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		fileID, ownerID,
	).Scan(&curName, &curBlobID, &curUpdatedAt, &curVersion, &isPlain)
	if err != nil {
		return domain.File{}, "", err
	}
	if isPlain != 1 {
		return domain.File{}, "", domain.NewError(
			http.StatusUnsupportedMediaType,
			domain.ErrCodeBinaryFileNotEditable,
			"Los archivos binarios no pueden ser modificados en el editor de texto.",
		)
	}

	conflictErr := func() error {
		return domain.NewError(
			http.StatusConflict,
			domain.ErrCodeConflictModified,
			"El archivo fue modificado desde otro dispositivo.",
			map[string]any{
				"current_version":    curVersion,
				"current_updated_at": curUpdatedAt,
			},
		)
	}

	if expectedVersion != nil && curVersion != *expectedVersion {
		return domain.File{}, "", conflictErr()
	}
	if expectedUpdatedAt != nil {
		curTime, perr := parseDBTime(curUpdatedAt)
		if perr != nil {
			return domain.File{}, "", fmt.Errorf("parse file updated_at %q: %w", curUpdatedAt, perr)
		}
		if !curTime.Equal(expectedUpdatedAt.UTC().Truncate(time.Millisecond)) {
			return domain.File{}, "", conflictErr()
		}
	}

	res, err := tx.ExecContext(
		ctx,
		`UPDATE files
		 SET blob_id = ?, size_bytes = ?, sha256 = ?, version = version + 1, updated_at = ?
		 WHERE id = ? AND owner_id = ? AND deleted_at IS NULL AND version = ?`,
		newBlobID, newSize, newSHA256, domain.FormatTime(newUpdatedAt),
		fileID, ownerID, curVersion,
	)
	if err != nil {
		return domain.File{}, "", fmt.Errorf("update file content row: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return domain.File{}, "", err
	}
	if affected == 0 {
		return domain.File{}, "", conflictErr()
	}

	if err := UpsertSearchIndexTx(ctx, tx, fileID, "file", curName, indexBody, ""); err != nil {
		return domain.File{}, "", err
	}

	row := tx.QueryRowContext(
		ctx,
		`SELECT f.id, f.owner_id, f.folder_id, f.name, f.name_normalized, f.blob_id, f.mime_type, f.size_bytes, f.sha256,
		        f.is_plain_text, f.version, f.created_at, f.updated_at, f.deleted_at, f.trashed_by_folder_id,
		        CASE WHEN ft.file_id IS NOT NULL THEN 1 ELSE 0 END,
		        COALESCE(ft.version, 0)
		 FROM files f
		 LEFT JOIN file_thumbnails ft ON ft.file_id = f.id AND ft.status = 'ready'
		 WHERE f.id = ? AND f.owner_id = ? AND f.deleted_at IS NULL`,
		fileID, ownerID,
	)
	updated, err = scanFileWithThumb(row)
	if err != nil {
		return domain.File{}, "", err
	}

	if err := tx.Commit(); err != nil {
		return domain.File{}, "", err
	}

	return updated, curBlobID, nil
}

// SoftDelete moves a single file into the Trash, removes it from FTS5, and permanently deletes
// any associated share_links inside the same Writer transaction, returning the revoked tokens.
func (r *FileRepository) SoftDelete(ctx context.Context, ownerID, fileID string, deletedAt time.Time) ([]string, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin soft delete file tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	ts := domain.FormatTime(deletedAt)
	res, err := tx.ExecContext(
		ctx,
		`UPDATE files SET deleted_at = ?, updated_at = ? WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		ts, ts, fileID, ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("soft delete file: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if rows == 0 {
		return nil, sql.ErrNoRows
	}

	if err := DeleteSearchIndexTx(ctx, tx, fileID); err != nil {
		return nil, err
	}

	srows, err := tx.QueryContext(
		ctx,
		`SELECT token FROM share_links WHERE owner_id = ? AND target_type = 'file' AND target_id = ?`,
		ownerID, fileID,
	)
	if err != nil {
		return nil, fmt.Errorf("query share links for soft-deleted file: %w", err)
	}
	var revokedTokens []string
	for srows.Next() {
		var tok string
		if err := srows.Scan(&tok); err != nil {
			srows.Close()
			return nil, err
		}
		revokedTokens = append(revokedTokens, tok)
	}
	if err := srows.Close(); err != nil {
		return nil, err
	}
	if err := srows.Err(); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM share_links WHERE owner_id = ? AND target_type = 'file' AND target_id = ?`,
		ownerID, fileID,
	); err != nil {
		return nil, fmt.Errorf("delete share links for soft-deleted file: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return revokedTokens, nil
}

// FindExistingBlobBySHA256 returns an existing blob_id referencing identical SHA-256 content
// (across active or trashed files) so duplicate content shares a single physical blob.
func (r *FileRepository) FindExistingBlobBySHA256(ctx context.Context, sha256Hex string) (string, bool, error) {
	var blobID string
	err := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT blob_id FROM files WHERE sha256 = ? LIMIT 1`,
		sha256Hex,
	).Scan(&blobID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("find existing blob by sha256: %w", err)
	}
	return blobID, blobID != "", nil
}

// CountBlobReferences returns the total number of file records (active or in Trash)
// currently referencing blobID. A physical blob may only be deleted when this returns 0.
func (r *FileRepository) CountBlobReferences(ctx context.Context, blobID string) (int, error) {
	var count int
	err := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM files WHERE blob_id = ?`,
		blobID,
	).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count blob references for %s: %w", blobID, err)
	}
	return count, nil
}

// BlobUsageRecord represents one unique physical blob referenced by active or trashed files.
type BlobUsageRecord struct {
	BlobID      string
	Name        string
	MimeType    string
	SizeBytes   int64
	IsPlainText bool
}

// ListUniqueBlobsForQuota returns one deterministic record per unique blob_id referenced across
// all active and trashed rows in files.
func (r *FileRepository) ListUniqueBlobsForQuota(ctx context.Context) ([]BlobUsageRecord, error) {
	rows, err := r.db.Reader().QueryContext(
		ctx,
		`SELECT blob_id, name, mime_type, size_bytes, is_plain_text
		 FROM (
			SELECT blob_id, name, mime_type, size_bytes, is_plain_text,
			       ROW_NUMBER() OVER (PARTITION BY blob_id ORDER BY created_at ASC, id ASC) AS rn
			FROM files
		 )
		 WHERE rn = 1
		 ORDER BY blob_id ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list unique blobs for quota: %w", err)
	}
	defer rows.Close()

	out := make([]BlobUsageRecord, 0)
	for rows.Next() {
		var (
			rec     BlobUsageRecord
			isPlain int
		)
		if err := rows.Scan(&rec.BlobID, &rec.Name, &rec.MimeType, &rec.SizeBytes, &isPlain); err != nil {
			return nil, fmt.Errorf("scan blob usage record: %w", err)
		}
		rec.IsPlainText = isPlain == 1
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func scanFileWithThumb(row *sql.Row) (domain.File, error) {
	return scanFileWithThumbFrom(row)
}

func scanFileWithThumbFrom(sc rowScanner) (domain.File, error) {
	var (
		f         domain.File
		folderID  sql.NullString
		isPlain   int
		createdAt string
		updatedAt string
		deletedAt sql.NullString
		trashedBy sql.NullString
		hasThumb  int
		thumbVer  int
	)
	if err := sc.Scan(
		&f.ID, &f.OwnerID, &folderID, &f.Name, &f.NameNormalized,
		&f.BlobID, &f.MimeType, &f.SizeBytes, &f.SHA256, &isPlain, &f.Version,
		&createdAt, &updatedAt, &deletedAt, &trashedBy,
		&hasThumb, &thumbVer,
	); err != nil {
		return domain.File{}, err
	}
	if f.Version < 1 {
		f.Version = 1
	}
	if folderID.Valid {
		s := folderID.String
		f.FolderID = &s
	}
	if trashedBy.Valid {
		s := trashedBy.String
		f.TrashedByFolderID = &s
	}
	f.IsPlainText = isPlain == 1
	f.IsPreviewable = storage.IsPreviewableMIME(f.MimeType)
	f.HasThumbnail = hasThumb == 1
	f.ThumbnailVersion = thumbVer

	var err error
	if f.CreatedAt, err = parseDBTime(createdAt); err != nil {
		return domain.File{}, err
	}
	if f.UpdatedAt, err = parseDBTime(updatedAt); err != nil {
		return domain.File{}, err
	}
	if deletedAt.Valid {
		t, err := parseDBTime(deletedAt.String)
		if err != nil {
			return domain.File{}, err
		}
		f.DeletedAt = &t
	}
	return f, nil
}

func scanFileFrom(sc rowScanner) (domain.File, error) {
	var (
		f         domain.File
		folderID  sql.NullString
		isPlain   int
		createdAt string
		updatedAt string
		deletedAt sql.NullString
		trashedBy sql.NullString
	)
	if err := sc.Scan(
		&f.ID, &f.OwnerID, &folderID, &f.Name, &f.NameNormalized,
		&f.BlobID, &f.MimeType, &f.SizeBytes, &f.SHA256, &isPlain, &f.Version,
		&createdAt, &updatedAt, &deletedAt, &trashedBy,
	); err != nil {
		return domain.File{}, err
	}
	if f.Version < 1 {
		f.Version = 1
	}
	if folderID.Valid {
		s := folderID.String
		f.FolderID = &s
	}
	if trashedBy.Valid {
		s := trashedBy.String
		f.TrashedByFolderID = &s
	}
	f.IsPlainText = isPlain == 1
	f.IsPreviewable = storage.IsPreviewableMIME(f.MimeType)

	var err error
	if f.CreatedAt, err = parseDBTime(createdAt); err != nil {
		return domain.File{}, err
	}
	if f.UpdatedAt, err = parseDBTime(updatedAt); err != nil {
		return domain.File{}, err
	}
	if deletedAt.Valid {
		t, err := parseDBTime(deletedAt.String)
		if err != nil {
			return domain.File{}, err
		}
		f.DeletedAt = &t
	}
	return f, nil
}
