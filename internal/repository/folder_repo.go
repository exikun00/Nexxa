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
	"github.com/exikun00/Nexxa/internal/textnorm"
)

// MaxFolderDepth is the maximum permitted nesting depth for folders (1 = root folder, 64 = deepest allowed).
// Enforced atomically inside SQLite Writer transactions on create, move, copy, and restore so recursive
// CTE queries (bounded at 128 = 2x MaxFolderDepth for legacy safety) can never silently truncate active trees.
const MaxFolderDepth = 64

func folderDepthLimitError() error {
	return domain.NewError(
		http.StatusBadRequest,
		domain.ErrCodeValidation,
		"Se alcanzó la profundidad máxima permitida de carpetas (64 niveles).",
	)
}

func folderDepthTx(ctx context.Context, tx *sql.Tx, ownerID, folderID string) (int, error) {
	var depth int
	err := tx.QueryRowContext(
		ctx,
		`WITH RECURSIVE anc(id, parent_id, depth) AS (
			SELECT id, parent_id, 1
			FROM folders
			WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
			UNION ALL
			SELECT f.id, f.parent_id, a.depth + 1
			FROM folders f
			JOIN anc a ON f.id = a.parent_id
			WHERE f.owner_id = ? AND f.deleted_at IS NULL AND a.depth < 128
		)
		SELECT COALESCE(MAX(depth), 0) FROM anc`,
		folderID, ownerID, ownerID,
	).Scan(&depth)
	if err != nil {
		return 0, fmt.Errorf("compute folder depth: %w", err)
	}
	return depth, nil
}

func activeSubtreeHeightTx(ctx context.Context, tx *sql.Tx, ownerID, rootFolderID string) (int, error) {
	var height int
	err := tx.QueryRowContext(
		ctx,
		`WITH RECURSIVE sub(id, depth) AS (
			SELECT id, 0 FROM folders WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
			UNION ALL
			SELECT f.id, s.depth + 1
			FROM folders f
			JOIN sub s ON f.parent_id = s.id
			WHERE f.owner_id = ? AND f.deleted_at IS NULL AND s.depth < 128
		)
		SELECT COALESCE(MAX(depth), 0) FROM sub`,
		rootFolderID, ownerID, ownerID,
	).Scan(&height)
	if err != nil {
		return 0, fmt.Errorf("compute active subtree height: %w", err)
	}
	return height, nil
}

func clonedSubtreeHeight(folders []domain.Folder) int {
	if len(folders) <= 1 {
		return 0
	}
	depthByID := make(map[string]int, len(folders))
	depthByID[folders[0].ID] = 0
	maxHeight := 0
	for i := 1; i < len(folders); i++ {
		f := folders[i]
		d := 0
		if f.ParentID != nil {
			if pd, ok := depthByID[*f.ParentID]; ok {
				d = pd + 1
			}
		}
		depthByID[f.ID] = d
		if d > maxHeight {
			maxHeight = d
		}
	}
	return maxHeight
}

// BreadcrumbItem represents one ancestor segment in a folder path.
type BreadcrumbItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// FolderListFilter filters and sorts folders within a parent.
type FolderListFilter struct {
	DateField string // "updated_at" | "created_at"
	DateFrom  *time.Time
	DateTo    *time.Time
	Sort      string // "name_asc" | "name_desc" | "updated_desc" | "created_desc"
}

// FolderRepository manages virtual folders in SQLite.
type FolderRepository struct {
	db *database.DB
}

// NewFolderRepository creates a FolderRepository.
func NewFolderRepository(db *database.DB) *FolderRepository {
	return &FolderRepository{db: db}
}

// SubtreeFileClone pairs a cloned file record with its pre-read FTS5 index body.
type SubtreeFileClone struct {
	File      domain.File
	IndexBody string
}

// CreateSubtreeAtomic inserts cloned folders, cloned files, and pre-read FTS5 entries inside a single
// SQLite Writer transaction (with zero disk I/O inside the transaction) so CopyFolder never leaves behind
// partial trees on error or collision.
// Atomically enforces destination liveness, ancestor cycle freedom, and MaxFolderDepth (64).
func (r *FolderRepository) CreateSubtreeAtomic(
	ctx context.Context,
	folders []domain.Folder,
	files []SubtreeFileClone,
	sourceRootFolderID string,
) error {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin create folder subtree tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if len(folders) > 0 {
		subtreeHeight := clonedSubtreeHeight(folders)
		if folders[0].ParentID != nil {
			destParent := *folders[0].ParentID
			ownerID := folders[0].OwnerID
			active, err := isFolderActiveTx(ctx, tx, ownerID, destParent)
			if err != nil {
				return fmt.Errorf("check destination folder active: %w", err)
			}
			if !active {
				return domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta destino no encontrada.")
			}
			if sourceRootFolderID != "" {
				isCycle, err := isDescendantTx(ctx, tx, ownerID, destParent, sourceRootFolderID)
				if err != nil {
					return err
				}
				if isCycle {
					return domain.NewError(
						http.StatusBadRequest,
						domain.ErrCodeInvalidMoveCycle,
						"No puedes copiar una carpeta dentro de sí misma o de una de sus subcarpetas.",
					)
				}
			}
			destDepth, err := folderDepthTx(ctx, tx, ownerID, destParent)
			if err != nil {
				return err
			}
			if destDepth+1+subtreeHeight > MaxFolderDepth {
				return folderDepthLimitError()
			}
		} else if 1+subtreeHeight > MaxFolderDepth {
			return folderDepthLimitError()
		}
	}

	for _, f := range folders {
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO folders (id, owner_id, parent_id, name, name_normalized, name_lower, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			f.ID, f.OwnerID, nullableString(f.ParentID), f.Name, f.NameNormalized, strings.ToLower(f.Name),
			domain.FormatTime(f.CreatedAt), domain.FormatTime(f.UpdatedAt),
		); err != nil {
			if isUniqueConstraintErr(err) {
				return domain.NewError(http.StatusConflict, domain.ErrCodeNameConflict, "Ya existe una carpeta con ese nombre en esta ubicación.")
			}
			return fmt.Errorf("insert cloned folder: %w", err)
		}
	}

	for _, item := range files {
		fi := item.File
		plain := 0
		if fi.IsPlainText {
			plain = 1
		}
		ver := fi.Version
		if ver < 1 {
			ver = 1
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO files (id, owner_id, folder_id, name, name_normalized, name_lower, blob_id, mime_type, size_bytes, sha256, is_plain_text, version, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			fi.ID, fi.OwnerID, nullableString(fi.FolderID), fi.Name, fi.NameNormalized, strings.ToLower(fi.Name),
			fi.BlobID, fi.MimeType, fi.SizeBytes, fi.SHA256, plain, ver,
			domain.FormatTime(fi.CreatedAt), domain.FormatTime(fi.UpdatedAt),
		); err != nil {
			if isUniqueConstraintErr(err) {
				return domain.NewError(http.StatusConflict, domain.ErrCodeNameConflict, "Ya existe un archivo con ese nombre en esta carpeta.")
			}
			return fmt.Errorf("insert cloned file: %w", err)
		}
		if err := UpsertSearchIndexTx(ctx, tx, fi.ID, "file", fi.Name, item.IndexBody, ""); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// Create inserts a new active folder, atomically verifying parent folder liveness and MaxFolderDepth (64)
// inside a Writer transaction when f.ParentID != nil.
func (r *FolderRepository) Create(ctx context.Context, f domain.Folder) error {
	if f.ParentID == nil {
		_, err := r.db.Writer().ExecContext(
			ctx,
			`INSERT INTO folders (id, owner_id, parent_id, name, name_normalized, name_lower, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			f.ID, f.OwnerID, nil, f.Name, f.NameNormalized, strings.ToLower(f.Name),
			domain.FormatTime(f.CreatedAt), domain.FormatTime(f.UpdatedAt),
		)
		if err != nil {
			if isUniqueConstraintErr(err) {
				return domain.NewError(http.StatusConflict, domain.ErrCodeNameConflict, "Ya existe una carpeta con ese nombre en esta ubicación.")
			}
			return fmt.Errorf("create folder: %w", err)
		}
		return nil
	}

	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin create folder tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	active, err := isFolderActiveTx(ctx, tx, f.OwnerID, *f.ParentID)
	if err != nil {
		return fmt.Errorf("check parent folder active: %w", err)
	}
	if !active {
		return domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta padre no encontrada.")
	}
	parentDepth, err := folderDepthTx(ctx, tx, f.OwnerID, *f.ParentID)
	if err != nil {
		return err
	}
	if parentDepth+1 > MaxFolderDepth {
		return folderDepthLimitError()
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO folders (id, owner_id, parent_id, name, name_normalized, name_lower, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		f.ID, f.OwnerID, *f.ParentID, f.Name, f.NameNormalized, strings.ToLower(f.Name),
		domain.FormatTime(f.CreatedAt), domain.FormatTime(f.UpdatedAt),
	); err != nil {
		if isUniqueConstraintErr(err) {
			return domain.NewError(http.StatusConflict, domain.ErrCodeNameConflict, "Ya existe una carpeta con ese nombre en esta ubicación.")
		}
		return fmt.Errorf("create folder: %w", err)
	}
	return tx.Commit()
}

// GetByID retrieves an active (non-trashed) folder owned by ownerID.
func (r *FolderRepository) GetByID(ctx context.Context, ownerID, id string) (domain.Folder, error) {
	row := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT id, owner_id, parent_id, name, name_normalized, created_at, updated_at, deleted_at, trashed_by_folder_id
		 FROM folders WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		id, ownerID,
	)
	return scanFolder(row)
}

// ListChildren returns active subfolders directly under parentID (nil = root).
func (r *FolderRepository) ListChildren(ctx context.Context, ownerID string, parentID *string, filter FolderListFilter) ([]domain.Folder, error) {
	var (
		args  []any
		where []string
	)
	where = append(where, "owner_id = ?", "deleted_at IS NULL")
	args = append(args, ownerID)

	if parentID == nil {
		where = append(where, "parent_id IS NULL")
	} else {
		where = append(where, "parent_id = ?")
		args = append(args, *parentID)
	}

	dateCol := "updated_at"
	if filter.DateField == "created_at" {
		dateCol = "created_at"
	}
	if filter.DateFrom != nil {
		where = append(where, dateCol+" >= ?")
		args = append(args, domain.FormatTime(*filter.DateFrom))
	}
	if filter.DateTo != nil {
		where = append(where, dateCol+" <= ?")
		args = append(args, domain.FormatTime(*filter.DateTo))
	}

	orderBy := "COALESCE(NULLIF(name_lower, ''), LOWER(name)) ASC"
	switch filter.Sort {
	case "name_desc":
		orderBy = "COALESCE(NULLIF(name_lower, ''), LOWER(name)) DESC"
	case "updated_desc":
		orderBy = "updated_at DESC, COALESCE(NULLIF(name_lower, ''), LOWER(name)) ASC"
	case "created_desc":
		orderBy = "created_at DESC, COALESCE(NULLIF(name_lower, ''), LOWER(name)) ASC"
	}

	query := `SELECT id, owner_id, parent_id, name, name_normalized, created_at, updated_at, deleted_at, trashed_by_folder_id
	          FROM folders WHERE ` + strings.Join(where, " AND ") + ` ORDER BY ` + orderBy

	rows, err := r.db.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list child folders: %w", err)
	}
	defer rows.Close()

	out := make([]domain.Folder, 0)
	for rows.Next() {
		f, err := scanFolderFrom(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ListAllActive returns all active folders for ownerID ordered by name (used for /folders/tree).
func (r *FolderRepository) ListAllActive(ctx context.Context, ownerID string) ([]domain.Folder, error) {
	rows, err := r.db.Reader().QueryContext(
		ctx,
		`SELECT id, owner_id, parent_id, name, name_normalized, created_at, updated_at, deleted_at, trashed_by_folder_id
		 FROM folders WHERE owner_id = ? AND deleted_at IS NULL
		 ORDER BY COALESCE(NULLIF(name_lower, ''), LOWER(name)) ASC`,
		ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("list all active folders: %w", err)
	}
	defer rows.Close()

	out := make([]domain.Folder, 0)
	for rows.Next() {
		f, err := scanFolderFrom(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetBreadcrumbs walks up parent_id from folderID to root and returns ordered breadcrumbs (root-most first).
func (r *FolderRepository) GetBreadcrumbs(ctx context.Context, ownerID, folderID string) ([]BreadcrumbItem, error) {
	rows, err := r.db.Reader().QueryContext(
		ctx,
		`WITH RECURSIVE anc(id, name, parent_id, depth) AS (
			SELECT id, name, parent_id, 0
			FROM folders
			WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
			UNION ALL
			SELECT f.id, f.name, f.parent_id, a.depth + 1
			FROM folders f
			JOIN anc a ON f.id = a.parent_id
			WHERE f.owner_id = ? AND f.deleted_at IS NULL AND a.depth < 128
		)
		SELECT id, name FROM anc ORDER BY depth DESC`,
		folderID, ownerID, ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("get folder breadcrumbs: %w", err)
	}
	defer rows.Close()

	out := make([]BreadcrumbItem, 0)
	for rows.Next() {
		var item BreadcrumbItem
		if err := rows.Scan(&item.ID, &item.Name); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// FolderUpdateParams holds validated fields for an atomic folder rename/move.
type FolderUpdateParams struct {
	Name       *string
	ParentID   *string
	MoveToRoot bool
	UpdatedAt  time.Time
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// IsDescendant reports whether candidateID is equal to ancestorID or lies anywhere under ancestorID.
func (r *FolderRepository) IsDescendant(ctx context.Context, ownerID, candidateID, ancestorID string) (bool, error) {
	return isDescendantQuery(ctx, r.db.Reader(), ownerID, candidateID, ancestorID)
}

func isDescendantTx(ctx context.Context, tx *sql.Tx, ownerID, candidateID, ancestorID string) (bool, error) {
	return isDescendantQuery(ctx, tx, ownerID, candidateID, ancestorID)
}

func isDescendantQuery(ctx context.Context, q queryRower, ownerID, candidateID, ancestorID string) (bool, error) {
	if candidateID == ancestorID {
		return true, nil
	}
	var found int
	err := q.QueryRowContext(
		ctx,
		`WITH RECURSIVE sub(id, depth) AS (
			SELECT id, 0 FROM folders WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
			UNION ALL
			SELECT f.id, s.depth + 1
			FROM folders f
			JOIN sub s ON f.parent_id = s.id
			WHERE f.owner_id = ? AND f.deleted_at IS NULL AND s.depth < 128
		)
		SELECT 1 FROM sub WHERE id = ? LIMIT 1`,
		ancestorID, ownerID, ownerID, candidateID,
	).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check descendant cycle: %w", err)
	}
	return found == 1, nil
}

// UpdateAtomic renames and/or moves a folder inside a single SQLite Writer transaction,
// verifying active existence, destination folder validity, and ancestor cycle freedom atomically.
func (r *FolderRepository) UpdateAtomic(ctx context.Context, ownerID, folderID string, update FolderUpdateParams) (domain.Folder, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return domain.Folder{}, fmt.Errorf("begin update folder atomic tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(
		ctx,
		`SELECT id, owner_id, parent_id, name, name_normalized, created_at, updated_at, deleted_at, trashed_by_folder_id
		 FROM folders WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		folderID, ownerID,
	)
	existing, err := scanFolder(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Folder{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta no encontrada.")
		}
		return domain.Folder{}, fmt.Errorf("load folder for atomic update: %w", err)
	}

	if update.Name != nil {
		existing.Name = *update.Name
		existing.NameNormalized = textnorm.Normalize(*update.Name)
	}

	if update.MoveToRoot {
		existing.ParentID = nil
	} else if update.ParentID != nil {
		targetID := *update.ParentID
		active, err := isFolderActiveTx(ctx, tx, ownerID, targetID)
		if err != nil {
			return domain.Folder{}, fmt.Errorf("check destination folder active: %w", err)
		}
		if !active {
			return domain.Folder{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta destino no encontrada.")
		}
		isCycle, err := isDescendantTx(ctx, tx, ownerID, targetID, folderID)
		if err != nil {
			return domain.Folder{}, err
		}
		if isCycle {
			return domain.Folder{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeInvalidMoveCycle,
				"No puedes mover una carpeta dentro de sí misma o de una de sus subcarpetas.",
			)
		}
		newParentDepth, err := folderDepthTx(ctx, tx, ownerID, targetID)
		if err != nil {
			return domain.Folder{}, err
		}
		subtreeHeight, err := activeSubtreeHeightTx(ctx, tx, ownerID, folderID)
		if err != nil {
			return domain.Folder{}, err
		}
		if newParentDepth+1+subtreeHeight > MaxFolderDepth {
			return domain.Folder{}, folderDepthLimitError()
		}
		existing.ParentID = &targetID
	}

	existing.UpdatedAt = update.UpdatedAt
	res, err := tx.ExecContext(
		ctx,
		`UPDATE folders
		 SET name = ?, name_normalized = ?, name_lower = ?, parent_id = ?, updated_at = ?
		 WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		existing.Name, existing.NameNormalized, strings.ToLower(existing.Name), nullableString(existing.ParentID), domain.FormatTime(existing.UpdatedAt),
		existing.ID, existing.OwnerID,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return domain.Folder{}, domain.NewError(http.StatusConflict, domain.ErrCodeNameConflict, "Ya existe una carpeta con ese nombre en la carpeta destino.")
		}
		return domain.Folder{}, fmt.Errorf("update folder: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return domain.Folder{}, err
	}
	if rows == 0 {
		return domain.Folder{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta no encontrada.")
	}

	updatedRow := tx.QueryRowContext(
		ctx,
		`SELECT id, owner_id, parent_id, name, name_normalized, created_at, updated_at, deleted_at, trashed_by_folder_id
		 FROM folders WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		existing.ID, existing.OwnerID,
	)
	updated, err := scanFolder(updatedRow)
	if err != nil {
		return domain.Folder{}, fmt.Errorf("reload updated folder: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return domain.Folder{}, fmt.Errorf("commit update folder atomic tx: %w", err)
	}
	return updated, nil
}

// Update modifies a folder's name and/or parent_id.
func (r *FolderRepository) Update(ctx context.Context, f domain.Folder) (domain.Folder, error) {
	res, err := r.db.Writer().ExecContext(
		ctx,
		`UPDATE folders
		 SET name = ?, name_normalized = ?, name_lower = ?, parent_id = ?, updated_at = ?
		 WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		f.Name, f.NameNormalized, strings.ToLower(f.Name), nullableString(f.ParentID), domain.FormatTime(f.UpdatedAt),
		f.ID, f.OwnerID,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return domain.Folder{}, domain.NewError(http.StatusConflict, domain.ErrCodeNameConflict, "Ya existe una carpeta con ese nombre en la carpeta destino.")
		}
		return domain.Folder{}, fmt.Errorf("update folder: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return domain.Folder{}, err
	}
	if rows == 0 {
		return domain.Folder{}, sql.ErrNoRows
	}
	return r.GetByID(ctx, f.OwnerID, f.ID)
}

// ListSubtreeActive returns all active folders (root first, breadth-first by depth) and active files
// under rootFolderID (inclusive).
func (r *FolderRepository) ListSubtreeActive(ctx context.Context, ownerID, rootFolderID string) ([]domain.Folder, []domain.File, error) {
	fRows, err := r.db.Reader().QueryContext(
		ctx,
		`WITH RECURSIVE sub(id, depth) AS (
			SELECT id, 0 FROM folders WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
			UNION ALL
			SELECT f.id, s.depth + 1
			FROM folders f
			JOIN sub s ON f.parent_id = s.id
			WHERE f.owner_id = ? AND f.deleted_at IS NULL AND s.depth < 128
		)
		SELECT f.id, f.owner_id, f.parent_id, f.name, f.name_normalized, f.created_at, f.updated_at, f.deleted_at, f.trashed_by_folder_id
		FROM folders f
		JOIN sub s ON f.id = s.id
		ORDER BY s.depth ASC, COALESCE(NULLIF(f.name_lower, ''), LOWER(f.name)) ASC`,
		rootFolderID, ownerID, ownerID,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("list subtree folders: %w", err)
	}
	defer fRows.Close()

	var folders []domain.Folder
	for fRows.Next() {
		f, err := scanFolderFrom(fRows)
		if err != nil {
			return nil, nil, err
		}
		folders = append(folders, f)
	}
	if err := fRows.Err(); err != nil {
		return nil, nil, err
	}

	fileRows, err := r.db.Reader().QueryContext(
		ctx,
		`WITH RECURSIVE sub(id, depth) AS (
			SELECT id, 0 FROM folders WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
			UNION ALL
			SELECT f.id, s.depth + 1
			FROM folders f
			JOIN sub s ON f.parent_id = s.id
			WHERE f.owner_id = ? AND f.deleted_at IS NULL AND s.depth < 128
		)
		SELECT fi.id, fi.owner_id, fi.folder_id, fi.name, fi.name_normalized, fi.blob_id, fi.mime_type,
		       fi.size_bytes, fi.sha256, fi.is_plain_text, fi.version, fi.created_at, fi.updated_at, fi.deleted_at, fi.trashed_by_folder_id
		FROM files fi
		JOIN sub s ON fi.folder_id = s.id
		WHERE fi.owner_id = ? AND fi.deleted_at IS NULL
		ORDER BY COALESCE(NULLIF(fi.name_lower, ''), LOWER(fi.name)) ASC`,
		rootFolderID, ownerID, ownerID, ownerID,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("list subtree files: %w", err)
	}
	defer fileRows.Close()

	var files []domain.File
	for fileRows.Next() {
		fi, err := scanFileFrom(fileRows)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, fi)
	}
	if err := fileRows.Err(); err != nil {
		return nil, nil, err
	}

	return folders, files, nil
}

// SoftDeleteSubtree marks rootFolderID and all currently active descendant folders & files as trashed,
// removes all affected files from search_index, and permanently deletes all share_links targeting any
// folder or file in that subtree within a single Writer transaction, returning the revoked tokens.
func (r *FolderRepository) SoftDeleteSubtree(ctx context.Context, ownerID, rootFolderID string, deletedAt time.Time) ([]string, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin soft delete folder tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Collect all active folder IDs in subtree.
	rows, err := tx.QueryContext(
		ctx,
		`WITH RECURSIVE sub(id, depth) AS (
			SELECT id, 0 FROM folders WHERE id = ? AND owner_id = ? AND deleted_at IS NULL
			UNION ALL
			SELECT f.id, s.depth + 1
			FROM folders f
			JOIN sub s ON f.parent_id = s.id
			WHERE f.owner_id = ? AND f.deleted_at IS NULL AND s.depth < 128
		)
		SELECT id FROM sub`,
		rootFolderID, ownerID, ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("collect subtree folder ids: %w", err)
	}
	var folderIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		folderIDs = append(folderIDs, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(folderIDs) == 0 {
		return nil, sql.ErrNoRows
	}

	ts := domain.FormatTime(deletedAt)

	// Mark root folder (trashed_by_folder_id stays NULL so it appears as top-level trash item).
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE folders SET deleted_at = ?, updated_at = ? WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		ts, ts, rootFolderID, ownerID,
	); err != nil {
		return nil, fmt.Errorf("soft delete root folder: %w", err)
	}

	// Mark descendant folders with trashed_by_folder_id = rootFolderID.
	for _, fid := range folderIDs {
		if fid == rootFolderID {
			continue
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE folders SET deleted_at = ?, trashed_by_folder_id = ?, updated_at = ?
			 WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
			ts, rootFolderID, ts, fid, ownerID,
		); err != nil {
			return nil, fmt.Errorf("soft delete descendant folder %s: %w", fid, err)
		}
	}

	// Find active files in those folders, soft-delete them, and remove them from FTS5.
	var fileIDs []string
	for _, fid := range folderIDs {
		frows, err := tx.QueryContext(
			ctx,
			`SELECT id FROM files WHERE folder_id = ? AND owner_id = ? AND deleted_at IS NULL`,
			fid, ownerID,
		)
		if err != nil {
			return nil, err
		}
		for frows.Next() {
			var id string
			if err := frows.Scan(&id); err != nil {
				frows.Close()
				return nil, err
			}
			fileIDs = append(fileIDs, id)
		}
		if err := frows.Close(); err != nil {
			return nil, err
		}
		if err := frows.Err(); err != nil {
			return nil, err
		}

		if _, err := tx.ExecContext(
			ctx,
			`UPDATE files SET deleted_at = ?, trashed_by_folder_id = ?, updated_at = ?
			 WHERE folder_id = ? AND owner_id = ? AND deleted_at IS NULL`,
			ts, rootFolderID, ts, fid, ownerID,
		); err != nil {
			return nil, fmt.Errorf("soft delete files in folder %s: %w", fid, err)
		}
	}

	if err := DeleteSearchIndexTx(ctx, tx, fileIDs...); err != nil {
		return nil, err
	}

	// Select and delete all share links targeting any folder or file in the subtree atomically.
	srows, err := tx.QueryContext(
		ctx,
		`WITH RECURSIVE sub(id, depth) AS (
			SELECT id, 0 FROM folders WHERE id = ? AND owner_id = ?
			UNION ALL
			SELECT f.id, s.depth + 1
			FROM folders f
			JOIN sub s ON f.parent_id = s.id
			WHERE f.owner_id = ? AND s.depth < 128
		)
		SELECT id, token FROM share_links
		WHERE owner_id = ?
		  AND (
			(target_type = 'folder' AND target_id IN (SELECT id FROM sub))
			OR (target_type = 'file' AND target_id IN (
				SELECT id FROM files
				WHERE owner_id = ?
				  AND (folder_id IN (SELECT id FROM sub) OR trashed_by_folder_id = ?)
			))
		  )`,
		rootFolderID, ownerID, ownerID, ownerID, ownerID, rootFolderID,
	)
	if err != nil {
		return nil, fmt.Errorf("query shares for soft-deleted folder subtree: %w", err)
	}
	var (
		shareIDs      []string
		revokedTokens []string
	)
	for srows.Next() {
		var sid, tok string
		if err := srows.Scan(&sid, &tok); err != nil {
			srows.Close()
			return nil, err
		}
		shareIDs = append(shareIDs, sid)
		revokedTokens = append(revokedTokens, tok)
	}
	if err := srows.Close(); err != nil {
		return nil, err
	}
	if err := srows.Err(); err != nil {
		return nil, err
	}

	for _, sid := range shareIDs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM share_links WHERE id = ? AND owner_id = ?`, sid, ownerID); err != nil {
			return nil, fmt.Errorf("delete share link %s for soft-deleted folder subtree: %w", sid, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return revokedTokens, nil
}

func scanFolder(row *sql.Row) (domain.Folder, error) {
	return scanFolderFrom(row)
}

func scanFolderFrom(sc rowScanner) (domain.Folder, error) {
	var (
		f         domain.Folder
		parentID  sql.NullString
		createdAt string
		updatedAt string
		deletedAt sql.NullString
		trashedBy sql.NullString
	)
	if err := sc.Scan(
		&f.ID, &f.OwnerID, &parentID, &f.Name, &f.NameNormalized,
		&createdAt, &updatedAt, &deletedAt, &trashedBy,
	); err != nil {
		return domain.Folder{}, err
	}
	if parentID.Valid {
		s := parentID.String
		f.ParentID = &s
	}
	if trashedBy.Valid {
		s := trashedBy.String
		f.TrashedByFolderID = &s
	}
	var err error
	if f.CreatedAt, err = parseDBTime(createdAt); err != nil {
		return domain.Folder{}, err
	}
	if f.UpdatedAt, err = parseDBTime(updatedAt); err != nil {
		return domain.Folder{}, err
	}
	if deletedAt.Valid {
		t, err := parseDBTime(deletedAt.String)
		if err != nil {
			return domain.Folder{}, err
		}
		f.DeletedAt = &t
	}
	return f, nil
}

func nullableString(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}
