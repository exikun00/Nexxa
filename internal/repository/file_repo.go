package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/storage"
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

// CreateWithIndex inserts a file record and its FTS5 search_index entry in the same transaction.
func (r *FileRepository) CreateWithIndex(ctx context.Context, f domain.File, indexBody string) error {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin create file tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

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
		`INSERT INTO files (id, owner_id, folder_id, name, name_normalized, blob_id, mime_type, size_bytes, sha256, is_plain_text, version, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.ID, f.OwnerID, nullableString(f.FolderID), f.Name, f.NameNormalized,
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

	orderBy := "LOWER(f.name) ASC"
	switch filter.Sort {
	case "name_desc":
		orderBy = "LOWER(f.name) DESC"
	case "updated_desc":
		orderBy = "f.updated_at DESC, LOWER(f.name) ASC"
	case "created_desc":
		orderBy = "f.created_at DESC, LOWER(f.name) ASC"
	case "size_desc":
		orderBy = "f.size_bytes DESC, LOWER(f.name) ASC"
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

// UpdateMetadataWithIndex updates file name, folder_id, mime_type, is_plain_text, increments version,
// validates that any non-nil destination folder_id is active inside the same Writer transaction,
// and refreshes the FTS5 entry (replacing body if replaceBody is non-nil).
func (r *FileRepository) UpdateMetadataWithIndex(ctx context.Context, f domain.File, replaceBody *string) (domain.File, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return domain.File{}, fmt.Errorf("begin update file meta tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if f.FolderID != nil {
		active, err := isFolderActiveTx(ctx, tx, f.OwnerID, *f.FolderID)
		if err != nil {
			return domain.File{}, fmt.Errorf("check destination folder active: %w", err)
		}
		if !active {
			return domain.File{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta destino no encontrada.")
		}
	}

	plain := 0
	if f.IsPlainText {
		plain = 1
	}

	res, err := tx.ExecContext(
		ctx,
		`UPDATE files
		 SET name = ?, name_normalized = ?, folder_id = ?, mime_type = ?, is_plain_text = ?,
		     version = version + 1, updated_at = ?
		 WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		f.Name, f.NameNormalized, nullableString(f.FolderID), f.MimeType, plain,
		domain.FormatTime(f.UpdatedAt),
		f.ID, f.OwnerID,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return domain.File{}, domain.NewError(http.StatusConflict, domain.ErrCodeNameConflict, "Ya existe un archivo con ese nombre en la carpeta destino.")
		}
		return domain.File{}, fmt.Errorf("update file metadata: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return domain.File{}, err
	}
	if rows == 0 {
		return domain.File{}, sql.ErrNoRows
	}

	var indexBody string
	if replaceBody != nil {
		indexBody = *replaceBody
	} else {
		existingBody, err := GetSearchBodyTx(ctx, tx, f.ID)
		if err != nil {
			return domain.File{}, err
		}
		indexBody = existingBody
	}
	if err := UpsertSearchIndexTx(ctx, tx, f.ID, "file", f.Name, indexBody, ""); err != nil {
		return domain.File{}, err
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
		f.ID, f.OwnerID,
	)
	updated, err := scanFileWithThumb(row)
	if err != nil {
		return domain.File{}, err
	}

	if err := tx.Commit(); err != nil {
		return domain.File{}, err
	}
	return updated, nil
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

	if err := tx.Commit(); err != nil {
		return domain.File{}, "", err
	}

	updated, err = r.GetByID(ctx, ownerID, fileID)
	if err != nil {
		return domain.File{}, curBlobID, err
	}
	return updated, curBlobID, nil
}

// SoftDelete moves a single file into the Trash and removes it from FTS5.
func (r *FileRepository) SoftDelete(ctx context.Context, ownerID, fileID string, deletedAt time.Time) error {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin soft delete file tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	ts := domain.FormatTime(deletedAt)
	res, err := tx.ExecContext(
		ctx,
		`UPDATE files SET deleted_at = ?, updated_at = ? WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		ts, ts, fileID, ownerID,
	)
	if err != nil {
		return fmt.Errorf("soft delete file: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return sql.ErrNoRows
	}

	if err := DeleteSearchIndexTx(ctx, tx, fileID); err != nil {
		return err
	}

	return tx.Commit()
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
