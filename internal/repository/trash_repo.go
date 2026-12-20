package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/storage"
	"github.com/exikun00/Nexxa/internal/textnorm"
)

// TrashItem represents a top-level recoverable item in the Recycle Bin.
type TrashItem struct {
	ItemType         string    `json:"item_type"` // "file" | "folder" | "note"
	ItemID           string    `json:"item_id"`
	Name             string    `json:"name"`
	MimeType         string    `json:"mime_type,omitempty"`
	IsPlainText      bool      `json:"is_plain_text"`
	IsPreviewable    bool      `json:"is_previewable"`
	SizeBytes        *int64    `json:"size_bytes"`
	HasThumbnail     bool      `json:"has_thumbnail"`
	ThumbnailVersion int       `json:"thumbnail_version"`
	DeletedAt        time.Time `json:"deleted_at"`
	PurgeAt          time.Time `json:"purge_at"`
}

// RestoreAllResult summarizes all top-level items restored by RestoreAll.
type RestoreAllResult struct {
	RestoredCount int             `json:"restored_count"`
	FoldersCount  int             `json:"folders_count"`
	FilesCount    int             `json:"files_count"`
	NotesCount    int             `json:"notes_count"`
	Folders       []domain.Folder `json:"-"`
	Files         []domain.File   `json:"-"`
	NoteIDs       []string        `json:"-"`
}

// OwnerPurgeSummary tracks purged items for a single owner during batch purges such as PurgeExpired.
type OwnerPurgeSummary struct {
	OwnerID        string
	FileIDs        []string
	FolderIDs      []string
	NoteIDs        []string
	StorageChanged bool
}

// PurgeResult carries physical blob IDs, purged file IDs, thumbnail relative paths,
// deleted share link tokens, and per-owner purge summaries collected before database deletion.
type PurgeResult struct {
	BlobIDs            []string
	FileIDs            []string
	ThumbnailRelPaths  []string
	RevokedShareTokens []string
	OwnerSummaries     []OwnerPurgeSummary
}

// PlainTextReader reads a file's UTF-8 body for re-indexing on restore (returns empty if non-text or too large,
// and returns a non-nil error if the underlying physical blob is missing or unreadable).
type PlainTextReader func(f domain.File) (string, error)

// TrashRepository handles listing, restoring, and permanently purging soft-deleted items.
type TrashRepository struct {
	db *database.DB
}

// NewTrashRepository creates a TrashRepository.
func NewTrashRepository(db *database.DB) *TrashRepository {
	return &TrashRepository{db: db}
}

// List returns top-level trashed folders, files, and notes ordered by deleted_at DESC.
func (r *TrashRepository) List(ctx context.Context, ownerID string, retentionDays int) ([]TrashItem, error) {
	retention := time.Duration(retentionDays) * 24 * time.Hour
	items := make([]TrashItem, 0)

	// 1. Top-level trashed folders
	fRows, err := r.db.Reader().QueryContext(
		ctx,
		`SELECT id, name, deleted_at FROM folders
		 WHERE owner_id = ? AND deleted_at IS NOT NULL AND trashed_by_folder_id IS NULL`,
		ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("list trashed folders: %w", err)
	}
	for fRows.Next() {
		var id, name, delStr string
		if err := fRows.Scan(&id, &name, &delStr); err != nil {
			fRows.Close()
			return nil, err
		}
		delAt, err := parseDBTime(delStr)
		if err != nil {
			fRows.Close()
			return nil, err
		}
		items = append(items, TrashItem{
			ItemType:  "folder",
			ItemID:    id,
			Name:      name,
			DeletedAt: delAt,
			PurgeAt:   delAt.Add(retention),
		})
	}
	fRows.Close()
	if err := fRows.Err(); err != nil {
		return nil, err
	}

	// 2. Independently trashed files
	fiRows, err := r.db.Reader().QueryContext(
		ctx,
		`SELECT f.id, f.name, f.mime_type, f.is_plain_text, f.size_bytes, f.deleted_at,
		        CASE WHEN ft.file_id IS NOT NULL THEN 1 ELSE 0 END,
		        COALESCE(ft.version, 0)
		 FROM files f
		 LEFT JOIN file_thumbnails ft ON ft.file_id = f.id AND ft.status = 'ready'
		 WHERE f.owner_id = ? AND f.deleted_at IS NOT NULL AND f.trashed_by_folder_id IS NULL`,
		ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("list trashed files: %w", err)
	}
	for fiRows.Next() {
		var (
			id, name, mimeType, delStr string
			isPlain                    int
			sz                         int64
			hasThumb                   int
			thumbVer                   int
		)
		if err := fiRows.Scan(&id, &name, &mimeType, &isPlain, &sz, &delStr, &hasThumb, &thumbVer); err != nil {
			fiRows.Close()
			return nil, err
		}
		delAt, err := parseDBTime(delStr)
		if err != nil {
			fiRows.Close()
			return nil, err
		}
		szCopy := sz
		items = append(items, TrashItem{
			ItemType:         "file",
			ItemID:           id,
			Name:             name,
			MimeType:         mimeType,
			IsPlainText:      isPlain == 1,
			IsPreviewable:    storage.IsPreviewableMIME(mimeType),
			SizeBytes:        &szCopy,
			HasThumbnail:     hasThumb == 1,
			ThumbnailVersion: thumbVer,
			DeletedAt:        delAt,
			PurgeAt:          delAt.Add(retention),
		})
	}
	fiRows.Close()
	if err := fiRows.Err(); err != nil {
		return nil, err
	}

	// 3. Trashed notes
	nRows, err := r.db.Reader().QueryContext(
		ctx,
		`SELECT id, title, deleted_at FROM notes
		 WHERE owner_id = ? AND deleted_at IS NOT NULL`,
		ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("list trashed notes: %w", err)
	}
	for nRows.Next() {
		var id, title, delStr string
		if err := nRows.Scan(&id, &title, &delStr); err != nil {
			nRows.Close()
			return nil, err
		}
		delAt, err := parseDBTime(delStr)
		if err != nil {
			nRows.Close()
			return nil, err
		}
		items = append(items, TrashItem{
			ItemType:  "note",
			ItemID:    id,
			Name:      title,
			DeletedAt: delAt,
			PurgeAt:   delAt.Add(retention),
		})
	}
	nRows.Close()
	if err := nRows.Err(); err != nil {
		return nil, err
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].DeletedAt.After(items[j].DeletedAt)
	})
	return items, nil
}

// RestoreFile restores a soft-deleted file (falling back to root if its parent folder is missing/trashed,
// auto-renaming on active name conflict, and re-indexing in FTS5).
func (r *TrashRepository) RestoreFile(ctx context.Context, ownerID, fileID string, now time.Time, readText PlainTextReader) (domain.File, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return domain.File{}, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(
		ctx,
		`SELECT f.id, f.owner_id, f.folder_id, f.name, f.name_normalized, f.blob_id, f.mime_type, f.size_bytes, f.sha256,
		        f.is_plain_text, f.version, f.created_at, f.updated_at, f.deleted_at, f.trashed_by_folder_id,
		        CASE WHEN ft.file_id IS NOT NULL THEN 1 ELSE 0 END,
		        COALESCE(ft.version, 0)
		 FROM files f
		 LEFT JOIN file_thumbnails ft ON ft.file_id = f.id AND ft.status = 'ready'
		 WHERE f.id = ? AND f.owner_id = ? AND f.deleted_at IS NOT NULL AND f.trashed_by_folder_id IS NULL`,
		fileID, ownerID,
	)
	f, err := scanFileWithThumb(row)
	if err != nil {
		return domain.File{}, err
	}

	targetFolderID := f.FolderID
	if targetFolderID != nil {
		active, err := isFolderActiveTx(ctx, tx, ownerID, *targetFolderID)
		if err != nil {
			return domain.File{}, err
		}
		if !active {
			targetFolderID = nil
		}
	}

	finalName, err := resolveUniqueFileNameTx(ctx, tx, ownerID, targetFolderID, f.Name, "restaurado")
	if err != nil {
		return domain.File{}, err
	}

	ts := domain.FormatTime(now)
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE files
		 SET folder_id = ?, name = ?, name_normalized = ?, deleted_at = NULL, trashed_by_folder_id = NULL, updated_at = ?
		 WHERE id = ? AND owner_id = ?`,
		nullableString(targetFolderID), finalName, textnorm.Normalize(finalName), ts, f.ID, ownerID,
	); err != nil {
		return domain.File{}, fmt.Errorf("restore file row: %w", err)
	}

	f.FolderID = targetFolderID
	f.Name = finalName
	f.NameNormalized = textnorm.Normalize(finalName)
	f.DeletedAt = nil
	f.UpdatedAt = now

	body := ""
	if readText != nil {
		body, err = readText(f)
		if err != nil {
			return domain.File{}, err
		}
	}
	if err := UpsertSearchIndexTx(ctx, tx, f.ID, "file", f.Name, body, ""); err != nil {
		return domain.File{}, err
	}

	if err := tx.Commit(); err != nil {
		return domain.File{}, err
	}
	return f, nil
}

// RestoreFolder restores a top-level trashed folder and all descendant folders/files trashed with it.
func (r *TrashRepository) RestoreFolder(ctx context.Context, ownerID, folderID string, now time.Time, readText PlainTextReader) (domain.Folder, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return domain.Folder{}, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(
		ctx,
		`SELECT id, owner_id, parent_id, name, name_normalized, created_at, updated_at, deleted_at, trashed_by_folder_id
		 FROM folders WHERE id = ? AND owner_id = ? AND deleted_at IS NOT NULL AND trashed_by_folder_id IS NULL`,
		folderID, ownerID,
	)
	f, err := scanFolder(row)
	if err != nil {
		return domain.Folder{}, err
	}

	targetParentID := f.ParentID
	if targetParentID != nil {
		active, err := isFolderActiveTx(ctx, tx, ownerID, *targetParentID)
		if err != nil {
			return domain.Folder{}, err
		}
		if !active {
			targetParentID = nil
		}
	}

	finalName, err := resolveUniqueFolderNameTx(ctx, tx, ownerID, targetParentID, f.Name, "restaurado")
	if err != nil {
		return domain.Folder{}, err
	}

	ts := domain.FormatTime(now)
	// Restore root folder.
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE folders
		 SET parent_id = ?, name = ?, name_normalized = ?, deleted_at = NULL, trashed_by_folder_id = NULL, updated_at = ?
		 WHERE id = ? AND owner_id = ?`,
		nullableString(targetParentID), finalName, textnorm.Normalize(finalName), ts, f.ID, ownerID,
	); err != nil {
		return domain.Folder{}, fmt.Errorf("restore root folder: %w", err)
	}

	// Restore descendant folders trashed together with this folder.
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE folders
		 SET deleted_at = NULL, trashed_by_folder_id = NULL, updated_at = ?
		 WHERE owner_id = ? AND trashed_by_folder_id = ?`,
		ts, ownerID, f.ID,
	); err != nil {
		return domain.Folder{}, fmt.Errorf("restore child folders: %w", err)
	}

	// Collect files trashed together with this folder so we can re-index them in FTS5.
	fileRows, err := tx.QueryContext(
		ctx,
		`SELECT id, owner_id, folder_id, name, name_normalized, blob_id, mime_type, size_bytes, sha256,
		        is_plain_text, version, created_at, updated_at, deleted_at, trashed_by_folder_id
		 FROM files WHERE owner_id = ? AND trashed_by_folder_id = ?`,
		ownerID, f.ID,
	)
	if err != nil {
		return domain.Folder{}, fmt.Errorf("list files to restore: %w", err)
	}
	var restoredFiles []domain.File
	for fileRows.Next() {
		fi, err := scanFileFrom(fileRows)
		if err != nil {
			fileRows.Close()
			return domain.Folder{}, err
		}
		restoredFiles = append(restoredFiles, fi)
	}
	fileRows.Close()
	if err := fileRows.Err(); err != nil {
		return domain.Folder{}, err
	}

	// Restore those files.
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE files
		 SET deleted_at = NULL, trashed_by_folder_id = NULL, updated_at = ?
		 WHERE owner_id = ? AND trashed_by_folder_id = ?`,
		ts, ownerID, f.ID,
	); err != nil {
		return domain.Folder{}, fmt.Errorf("restore child files: %w", err)
	}

	for _, fi := range restoredFiles {
		body := ""
		if readText != nil {
			var rerr error
			body, rerr = readText(fi)
			if rerr != nil {
				return domain.Folder{}, rerr
			}
		}
		if err := UpsertSearchIndexTx(ctx, tx, fi.ID, "file", fi.Name, body, ""); err != nil {
			return domain.Folder{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return domain.Folder{}, err
	}

	f.ParentID = targetParentID
	f.Name = finalName
	f.NameNormalized = textnorm.Normalize(finalName)
	f.DeletedAt = nil
	f.UpdatedAt = now
	return f, nil
}

// RestoreNote restores a soft-deleted note and re-indexes it in FTS5.
func (r *TrashRepository) RestoreNote(ctx context.Context, ownerID, noteID string, now time.Time) error {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var title, content, tagsJSON string
	err = tx.QueryRowContext(
		ctx,
		`SELECT title, content, tags_json FROM notes WHERE id = ? AND owner_id = ? AND deleted_at IS NOT NULL`,
		noteID, ownerID,
	).Scan(&title, &content, &tagsJSON)
	if err != nil {
		return err
	}

	ts := domain.FormatTime(now)
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE notes SET deleted_at = NULL, updated_at = ? WHERE id = ? AND owner_id = ?`,
		ts, noteID, ownerID,
	); err != nil {
		return err
	}

	var tags []string
	_ = json.Unmarshal([]byte(tagsJSON), &tags)
	if err := UpsertSearchIndexTx(ctx, tx, noteID, "note", title, content, strings.Join(tags, " ")); err != nil {
		return err
	}

	return tx.Commit()
}

// RestoreAll restores every soft-deleted folder (respecting parent-before-child depth order),
// file, and note for ownerID in a single transaction, resolving name collisions and re-indexing FTS5.
func (r *TrashRepository) RestoreAll(ctx context.Context, ownerID string, now time.Time, readText PlainTextReader) (RestoreAllResult, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return RestoreAllResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	ts := domain.FormatTime(now)
	res := RestoreAllResult{}

	// 1. Collect top-level trashed folders ordered by ancestor depth ascending so parents restore before children.
	folderRows, err := tx.QueryContext(
		ctx,
		`WITH RECURSIVE tree(id, depth) AS (
			SELECT id, 0 FROM folders WHERE owner_id = ? AND parent_id IS NULL
			UNION ALL
			SELECT f.id, t.depth + 1
			FROM folders f
			JOIN tree t ON f.parent_id = t.id
			WHERE f.owner_id = ? AND t.depth < 128
		)
		SELECT f.id, f.owner_id, f.parent_id, f.name, f.name_normalized, f.created_at, f.updated_at, f.deleted_at, f.trashed_by_folder_id
		FROM folders f
		LEFT JOIN tree t ON t.id = f.id
		WHERE f.owner_id = ? AND f.deleted_at IS NOT NULL AND f.trashed_by_folder_id IS NULL
		ORDER BY COALESCE(t.depth, 999) ASC, f.deleted_at ASC, f.id ASC`,
		ownerID, ownerID, ownerID,
	)
	if err != nil {
		return RestoreAllResult{}, fmt.Errorf("list trashed folders for restore all: %w", err)
	}
	var trashedFolders []domain.Folder
	for folderRows.Next() {
		f, err := scanFolderFrom(folderRows)
		if err != nil {
			folderRows.Close()
			return RestoreAllResult{}, err
		}
		trashedFolders = append(trashedFolders, f)
	}
	folderRows.Close()
	if err := folderRows.Err(); err != nil {
		return RestoreAllResult{}, err
	}

	for _, f := range trashedFolders {
		targetParentID := f.ParentID
		if targetParentID != nil {
			active, err := isFolderActiveTx(ctx, tx, ownerID, *targetParentID)
			if err != nil {
				return RestoreAllResult{}, err
			}
			if !active {
				targetParentID = nil
			}
		}

		finalName, err := resolveUniqueFolderNameTx(ctx, tx, ownerID, targetParentID, f.Name, "restaurado")
		if err != nil {
			return RestoreAllResult{}, err
		}

		if _, err := tx.ExecContext(
			ctx,
			`UPDATE folders
			 SET parent_id = ?, name = ?, name_normalized = ?, deleted_at = NULL, trashed_by_folder_id = NULL, updated_at = ?
			 WHERE id = ? AND owner_id = ?`,
			nullableString(targetParentID), finalName, textnorm.Normalize(finalName), ts, f.ID, ownerID,
		); err != nil {
			return RestoreAllResult{}, fmt.Errorf("restore folder %s: %w", f.ID, err)
		}

		// Restore descendant folders trashed together with this folder.
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE folders
			 SET deleted_at = NULL, trashed_by_folder_id = NULL, updated_at = ?
			 WHERE owner_id = ? AND trashed_by_folder_id = ?`,
			ts, ownerID, f.ID,
		); err != nil {
			return RestoreAllResult{}, fmt.Errorf("restore child folders of %s: %w", f.ID, err)
		}

		// Collect cascaded files trashed together with this folder for FTS5 re-indexing.
		cFileRows, err := tx.QueryContext(
			ctx,
			`SELECT id, owner_id, folder_id, name, name_normalized, blob_id, mime_type, size_bytes, sha256,
			        is_plain_text, version, created_at, updated_at, deleted_at, trashed_by_folder_id
			 FROM files WHERE owner_id = ? AND trashed_by_folder_id = ?`,
			ownerID, f.ID,
		)
		if err != nil {
			return RestoreAllResult{}, fmt.Errorf("list cascaded files for folder %s: %w", f.ID, err)
		}
		var cascadedFiles []domain.File
		for cFileRows.Next() {
			fi, err := scanFileFrom(cFileRows)
			if err != nil {
				cFileRows.Close()
				return RestoreAllResult{}, err
			}
			cascadedFiles = append(cascadedFiles, fi)
		}
		cFileRows.Close()
		if err := cFileRows.Err(); err != nil {
			return RestoreAllResult{}, err
		}

		if _, err := tx.ExecContext(
			ctx,
			`UPDATE files
			 SET deleted_at = NULL, trashed_by_folder_id = NULL, updated_at = ?
			 WHERE owner_id = ? AND trashed_by_folder_id = ?`,
			ts, ownerID, f.ID,
		); err != nil {
			return RestoreAllResult{}, fmt.Errorf("restore child files of %s: %w", f.ID, err)
		}

		for _, fi := range cascadedFiles {
			body := ""
			if readText != nil {
				var rerr error
				body, rerr = readText(fi)
				if rerr != nil {
					return RestoreAllResult{}, rerr
				}
			}
			if err := UpsertSearchIndexTx(ctx, tx, fi.ID, "file", fi.Name, body, ""); err != nil {
				return RestoreAllResult{}, err
			}
		}

		f.ParentID = targetParentID
		f.Name = finalName
		f.NameNormalized = textnorm.Normalize(finalName)
		f.DeletedAt = nil
		f.UpdatedAt = now
		res.Folders = append(res.Folders, f)
	}

	// 2. Collect independently trashed files and restore them (now that parent folders are active).
	fileRows, err := tx.QueryContext(
		ctx,
		`SELECT f.id, f.owner_id, f.folder_id, f.name, f.name_normalized, f.blob_id, f.mime_type, f.size_bytes, f.sha256,
		        f.is_plain_text, f.version, f.created_at, f.updated_at, f.deleted_at, f.trashed_by_folder_id,
		        CASE WHEN ft.file_id IS NOT NULL THEN 1 ELSE 0 END,
		        COALESCE(ft.version, 0)
		 FROM files f
		 LEFT JOIN file_thumbnails ft ON ft.file_id = f.id AND ft.status = 'ready'
		 WHERE f.owner_id = ? AND f.deleted_at IS NOT NULL AND f.trashed_by_folder_id IS NULL
		 ORDER BY f.deleted_at ASC, f.id ASC`,
		ownerID,
	)
	if err != nil {
		return RestoreAllResult{}, fmt.Errorf("list trashed files for restore all: %w", err)
	}
	var trashedFiles []domain.File
	for fileRows.Next() {
		fi, err := scanFileWithThumbFrom(fileRows)
		if err != nil {
			fileRows.Close()
			return RestoreAllResult{}, err
		}
		trashedFiles = append(trashedFiles, fi)
	}
	fileRows.Close()
	if err := fileRows.Err(); err != nil {
		return RestoreAllResult{}, err
	}

	for _, fi := range trashedFiles {
		targetFolderID := fi.FolderID
		if targetFolderID != nil {
			active, err := isFolderActiveTx(ctx, tx, ownerID, *targetFolderID)
			if err != nil {
				return RestoreAllResult{}, err
			}
			if !active {
				targetFolderID = nil
			}
		}

		finalName, err := resolveUniqueFileNameTx(ctx, tx, ownerID, targetFolderID, fi.Name, "restaurado")
		if err != nil {
			return RestoreAllResult{}, err
		}

		if _, err := tx.ExecContext(
			ctx,
			`UPDATE files
			 SET folder_id = ?, name = ?, name_normalized = ?, deleted_at = NULL, trashed_by_folder_id = NULL, updated_at = ?
			 WHERE id = ? AND owner_id = ?`,
			nullableString(targetFolderID), finalName, textnorm.Normalize(finalName), ts, fi.ID, ownerID,
		); err != nil {
			return RestoreAllResult{}, fmt.Errorf("restore file %s: %w", fi.ID, err)
		}

		fi.FolderID = targetFolderID
		fi.Name = finalName
		fi.NameNormalized = textnorm.Normalize(finalName)
		fi.DeletedAt = nil
		fi.UpdatedAt = now

		body := ""
		if readText != nil {
			var rerr error
			body, rerr = readText(fi)
			if rerr != nil {
				return RestoreAllResult{}, rerr
			}
		}
		if err := UpsertSearchIndexTx(ctx, tx, fi.ID, "file", fi.Name, body, ""); err != nil {
			return RestoreAllResult{}, err
		}
		res.Files = append(res.Files, fi)
	}

	// 3. Collect trashed notes and restore them with FTS5 re-indexing.
	type trashedNoteRow struct {
		id       string
		title    string
		content  string
		tagsJSON string
	}
	noteRows, err := tx.QueryContext(
		ctx,
		`SELECT id, title, content, tags_json
		 FROM notes
		 WHERE owner_id = ? AND deleted_at IS NOT NULL
		 ORDER BY deleted_at ASC, id ASC`,
		ownerID,
	)
	if err != nil {
		return RestoreAllResult{}, fmt.Errorf("list trashed notes for restore all: %w", err)
	}
	var trashedNotes []trashedNoteRow
	for noteRows.Next() {
		var nr trashedNoteRow
		if err := noteRows.Scan(&nr.id, &nr.title, &nr.content, &nr.tagsJSON); err != nil {
			noteRows.Close()
			return RestoreAllResult{}, err
		}
		trashedNotes = append(trashedNotes, nr)
	}
	noteRows.Close()
	if err := noteRows.Err(); err != nil {
		return RestoreAllResult{}, err
	}

	for _, nr := range trashedNotes {
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE notes SET deleted_at = NULL, updated_at = ? WHERE id = ? AND owner_id = ?`,
			ts, nr.id, ownerID,
		); err != nil {
			return RestoreAllResult{}, fmt.Errorf("restore note %s: %w", nr.id, err)
		}
		var tags []string
		_ = json.Unmarshal([]byte(nr.tagsJSON), &tags)
		if err := UpsertSearchIndexTx(ctx, tx, nr.id, "note", nr.title, nr.content, strings.Join(tags, " ")); err != nil {
			return RestoreAllResult{}, err
		}
		res.NoteIDs = append(res.NoteIDs, nr.id)
	}

	if err := tx.Commit(); err != nil {
		return RestoreAllResult{}, err
	}

	res.FoldersCount = len(res.Folders)
	res.FilesCount = len(res.Files)
	res.NotesCount = len(res.NoteIDs)
	res.RestoredCount = res.FoldersCount + res.FilesCount + res.NotesCount
	return res, nil
}

// PurgeFile permanently deletes a trashed file row and returns its blob/thumbnail references for disk removal.
func (r *TrashRepository) PurgeFile(ctx context.Context, ownerID, fileID string) (PurgeResult, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return PurgeResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		blobID       string
		thumbRelPath sql.NullString
	)
	err = tx.QueryRowContext(
		ctx,
		`SELECT f.blob_id, ft.rel_path
		 FROM files f
		 LEFT JOIN file_thumbnails ft ON ft.file_id = f.id
		 WHERE f.id = ? AND f.owner_id = ? AND f.deleted_at IS NOT NULL AND f.trashed_by_folder_id IS NULL`,
		fileID, ownerID,
	).Scan(&blobID, &thumbRelPath)
	if err != nil {
		return PurgeResult{}, err
	}

	revokedTokens, err := collectStringsTx(
		ctx, tx,
		`SELECT token FROM share_links WHERE owner_id = ? AND target_type = 'file' AND target_id = ?`,
		ownerID, fileID,
	)
	if err != nil {
		return PurgeResult{}, err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM share_links WHERE owner_id = ? AND target_type = 'file' AND target_id = ?`, ownerID, fileID); err != nil {
		return PurgeResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM files WHERE id = ? AND owner_id = ?`, fileID, ownerID); err != nil {
		return PurgeResult{}, err
	}
	if err := DeleteSearchIndexTx(ctx, tx, fileID); err != nil {
		return PurgeResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return PurgeResult{}, err
	}

	res := PurgeResult{
		FileIDs:            []string{fileID},
		RevokedShareTokens: revokedTokens,
	}
	if blobID != "" {
		res.BlobIDs = []string{blobID}
	}
	if thumbRelPath.Valid && thumbRelPath.String != "" {
		res.ThumbnailRelPaths = []string{thumbRelPath.String}
	}
	return res, nil
}

// PurgeFolder permanently deletes a trashed folder and all descendants, returning all blob/thumbnail refs to delete.
func (r *TrashRepository) PurgeFolder(ctx context.Context, ownerID, folderID string) (PurgeResult, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return PurgeResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT 1 FROM folders WHERE id = ? AND owner_id = ? AND deleted_at IS NOT NULL AND trashed_by_folder_id IS NULL`,
		folderID, ownerID,
	).Scan(&exists); err != nil {
		return PurgeResult{}, err
	}

	// Collect all subfolder IDs under this folder (including root) for share cleanup.
	folderRows, err := tx.QueryContext(
		ctx,
		`WITH RECURSIVE sub(id, depth) AS (
			SELECT id, 0 FROM folders WHERE id = ? AND owner_id = ?
			UNION ALL
			SELECT f.id, s.depth + 1
			FROM folders f
			JOIN sub s ON f.parent_id = s.id
			WHERE f.owner_id = ? AND s.depth < 128
		)
		SELECT id FROM sub`,
		folderID, ownerID, ownerID,
	)
	if err != nil {
		return PurgeResult{}, err
	}
	var folderIDs []string
	for folderRows.Next() {
		var fid string
		if err := folderRows.Scan(&fid); err != nil {
			folderRows.Close()
			return PurgeResult{}, err
		}
		folderIDs = append(folderIDs, fid)
	}
	folderRows.Close()
	if err := folderRows.Err(); err != nil {
		return PurgeResult{}, err
	}

	// Collect all file IDs, blob IDs, and thumbnail paths under this folder (including cascades).
	rows, err := tx.QueryContext(
		ctx,
		`WITH RECURSIVE sub(id, depth) AS (
			SELECT id, 0 FROM folders WHERE id = ? AND owner_id = ?
			UNION ALL
			SELECT f.id, s.depth + 1
			FROM folders f
			JOIN sub s ON f.parent_id = s.id
			WHERE f.owner_id = ? AND s.depth < 128
		)
		SELECT fi.id, fi.blob_id, ft.rel_path
		FROM files fi
		JOIN sub s ON fi.folder_id = s.id
		LEFT JOIN file_thumbnails ft ON ft.file_id = fi.id
		WHERE fi.owner_id = ?`,
		folderID, ownerID, ownerID, ownerID,
	)
	if err != nil {
		return PurgeResult{}, err
	}
	var fileIDs, blobIDs, thumbRelPaths []string
	for rows.Next() {
		var (
			fid, bid string
			rel      sql.NullString
		)
		if err := rows.Scan(&fid, &bid, &rel); err != nil {
			rows.Close()
			return PurgeResult{}, err
		}
		fileIDs = append(fileIDs, fid)
		blobIDs = append(blobIDs, bid)
		if rel.Valid && rel.String != "" {
			thumbRelPaths = append(thumbRelPaths, rel.String)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return PurgeResult{}, err
	}

	var revokedTokens []string
	for _, fid := range folderIDs {
		tokens, err := collectStringsTx(
			ctx, tx,
			`SELECT token FROM share_links WHERE owner_id = ? AND target_type = 'folder' AND target_id = ?`,
			ownerID, fid,
		)
		if err != nil {
			return PurgeResult{}, err
		}
		revokedTokens = append(revokedTokens, tokens...)
		if _, err := tx.ExecContext(ctx, `DELETE FROM share_links WHERE owner_id = ? AND target_type = 'folder' AND target_id = ?`, ownerID, fid); err != nil {
			return PurgeResult{}, err
		}
	}
	for _, fid := range fileIDs {
		tokens, err := collectStringsTx(
			ctx, tx,
			`SELECT token FROM share_links WHERE owner_id = ? AND target_type = 'file' AND target_id = ?`,
			ownerID, fid,
		)
		if err != nil {
			return PurgeResult{}, err
		}
		revokedTokens = append(revokedTokens, tokens...)
		if _, err := tx.ExecContext(ctx, `DELETE FROM share_links WHERE owner_id = ? AND target_type = 'file' AND target_id = ?`, ownerID, fid); err != nil {
			return PurgeResult{}, err
		}
	}

	// ON DELETE CASCADE deletes descendant folders, files, and file_thumbnails automatically.
	if _, err := tx.ExecContext(ctx, `DELETE FROM folders WHERE id = ? AND owner_id = ?`, folderID, ownerID); err != nil {
		return PurgeResult{}, err
	}
	if err := DeleteSearchIndexTx(ctx, tx, fileIDs...); err != nil {
		return PurgeResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return PurgeResult{}, err
	}
	return PurgeResult{
		BlobIDs:            blobIDs,
		FileIDs:            fileIDs,
		ThumbnailRelPaths:  thumbRelPaths,
		RevokedShareTokens: revokedTokens,
	}, nil
}

// PurgeNote permanently deletes a trashed note.
func (r *TrashRepository) PurgeNote(ctx context.Context, ownerID, noteID string) error {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(
		ctx,
		`DELETE FROM notes WHERE id = ? AND owner_id = ? AND deleted_at IS NOT NULL`,
		noteID, ownerID,
	)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return sql.ErrNoRows
	}
	if err := DeleteSearchIndexTx(ctx, tx, noteID); err != nil {
		return err
	}
	return tx.Commit()
}

// EmptyTrash permanently deletes all trashed folders, files, and notes for ownerID, returning blob/thumbnail refs to remove.
func (r *TrashRepository) EmptyTrash(ctx context.Context, ownerID string) (PurgeResult, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return PurgeResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// Collect all blobs and thumbnail paths of trashed files.
	rows, err := tx.QueryContext(
		ctx,
		`SELECT f.id, f.blob_id, ft.rel_path
		 FROM files f
		 LEFT JOIN file_thumbnails ft ON ft.file_id = f.id
		 WHERE f.owner_id = ? AND f.deleted_at IS NOT NULL`,
		ownerID,
	)
	if err != nil {
		return PurgeResult{}, err
	}
	var entityIDs, blobIDs, thumbRelPaths []string
	for rows.Next() {
		var (
			id, bid string
			rel     sql.NullString
		)
		if err := rows.Scan(&id, &bid, &rel); err != nil {
			rows.Close()
			return PurgeResult{}, err
		}
		entityIDs = append(entityIDs, id)
		blobIDs = append(blobIDs, bid)
		if rel.Valid && rel.String != "" {
			thumbRelPaths = append(thumbRelPaths, rel.String)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return PurgeResult{}, err
	}

	var revokedTokens []string
	fileShareTokens, err := collectStringsTx(
		ctx, tx,
		`SELECT token FROM share_links WHERE owner_id = ? AND target_type = 'file' AND target_id IN (SELECT id FROM files WHERE owner_id = ? AND deleted_at IS NOT NULL)`,
		ownerID, ownerID,
	)
	if err != nil {
		return PurgeResult{}, err
	}
	revokedTokens = append(revokedTokens, fileShareTokens...)

	folderShareTokens, err := collectStringsTx(
		ctx, tx,
		`SELECT token FROM share_links WHERE owner_id = ? AND target_type = 'folder' AND target_id IN (SELECT id FROM folders WHERE owner_id = ? AND deleted_at IS NOT NULL)`,
		ownerID, ownerID,
	)
	if err != nil {
		return PurgeResult{}, err
	}
	revokedTokens = append(revokedTokens, folderShareTokens...)

	if _, err := tx.ExecContext(ctx, `DELETE FROM share_links WHERE owner_id = ? AND target_type = 'file' AND target_id IN (SELECT id FROM files WHERE owner_id = ? AND deleted_at IS NOT NULL)`, ownerID, ownerID); err != nil {
		return PurgeResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM share_links WHERE owner_id = ? AND target_type = 'folder' AND target_id IN (SELECT id FROM folders WHERE owner_id = ? AND deleted_at IS NOT NULL)`, ownerID, ownerID); err != nil {
		return PurgeResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM files WHERE owner_id = ? AND deleted_at IS NOT NULL`, ownerID); err != nil {
		return PurgeResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM folders WHERE owner_id = ? AND deleted_at IS NOT NULL`, ownerID); err != nil {
		return PurgeResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM notes WHERE owner_id = ? AND deleted_at IS NOT NULL`, ownerID); err != nil {
		return PurgeResult{}, err
	}
	if err := DeleteSearchIndexTx(ctx, tx, entityIDs...); err != nil {
		return PurgeResult{}, err
	}

	if err := tx.Commit(); err != nil {
		return PurgeResult{}, err
	}
	return PurgeResult{
		BlobIDs:            blobIDs,
		FileIDs:            entityIDs,
		ThumbnailRelPaths:  thumbRelPaths,
		RevokedShareTokens: revokedTokens,
	}, nil
}

// PurgeExpired permanently deletes all trashed items older than each user's configured
// COALESCE(users.trash_retention_days, defaultRetentionDays) and returns blob/thumbnail refs.
func (r *TrashRepository) PurgeExpired(ctx context.Context, now time.Time, defaultRetentionDays int) (PurgeResult, error) {
	if defaultRetentionDays < 1 {
		defaultRetentionDays = 30
	}
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return PurgeResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	type userPolicy struct {
		id     string
		cutoff string
	}
	uRows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(trash_retention_days, ?) FROM users`, defaultRetentionDays)
	if err != nil {
		return PurgeResult{}, err
	}
	var policies []userPolicy
	for uRows.Next() {
		var uid string
		var days int
		if err := uRows.Scan(&uid, &days); err != nil {
			uRows.Close()
			return PurgeResult{}, err
		}
		if days < 1 {
			days = defaultRetentionDays
		}
		policies = append(policies, userPolicy{
			id:     uid,
			cutoff: domain.FormatTime(now.UTC().Add(-time.Duration(days) * 24 * time.Hour)),
		})
	}
	uRows.Close()
	if err := uRows.Err(); err != nil {
		return PurgeResult{}, err
	}

	var (
		fileIDs, searchDeleteIDs, blobIDs, thumbRelPaths, revokedTokens []string
		ownerSummaries                                                  []OwnerPurgeSummary
	)
	for _, pol := range policies {
		summary := OwnerPurgeSummary{OwnerID: pol.id}
		var (
			ownerFileIDs   []string
			ownerFolderIDs []string
		)

		// Expand all expired folders recursively so ON DELETE CASCADE descendants are accounted for
		// before executing any DELETE (preventing orphan blobs, thumbnails, shares, or search_index rows).
		ownerFolderIDs, err = collectStringsTx(
			ctx, tx,
			`WITH RECURSIVE expired_folders(id, depth) AS (
				SELECT id, 0
				FROM folders
				WHERE owner_id = ? AND deleted_at IS NOT NULL AND deleted_at < ?
				UNION
				SELECT f.id, ef.depth + 1
				FROM folders f
				JOIN expired_folders ef ON f.parent_id = ef.id
				WHERE f.owner_id = ? AND ef.depth < 128
			)
			SELECT id FROM expired_folders`,
			pol.id, pol.cutoff, pol.id,
		)
		if err != nil {
			return PurgeResult{}, err
		}

		rows, err := tx.QueryContext(
			ctx,
			`WITH RECURSIVE expired_folders(id, depth) AS (
				SELECT id, 0
				FROM folders
				WHERE owner_id = ? AND deleted_at IS NOT NULL AND deleted_at < ?
				UNION
				SELECT f.id, ef.depth + 1
				FROM folders f
				JOIN expired_folders ef ON f.parent_id = ef.id
				WHERE f.owner_id = ? AND ef.depth < 128
			)
			SELECT f.id, f.blob_id, ft.rel_path, f.trashed_by_folder_id
			FROM files f
			LEFT JOIN file_thumbnails ft ON ft.file_id = f.id
			WHERE f.owner_id = ?
			  AND (
				(f.deleted_at IS NOT NULL AND f.deleted_at < ?)
				OR f.folder_id IN (SELECT id FROM expired_folders)
			  )`,
			pol.id, pol.cutoff, pol.id, pol.id, pol.cutoff,
		)
		if err != nil {
			return PurgeResult{}, err
		}
		for rows.Next() {
			var (
				id, bid   string
				rel       sql.NullString
				trashedBy sql.NullString
			)
			if err := rows.Scan(&id, &bid, &rel, &trashedBy); err != nil {
				rows.Close()
				return PurgeResult{}, err
			}
			ownerFileIDs = append(ownerFileIDs, id)
			fileIDs = append(fileIDs, id)
			searchDeleteIDs = append(searchDeleteIDs, id)
			blobIDs = append(blobIDs, bid)
			if rel.Valid && rel.String != "" {
				thumbRelPaths = append(thumbRelPaths, rel.String)
			}
			if !trashedBy.Valid {
				summary.FileIDs = append(summary.FileIDs, id)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return PurgeResult{}, err
		}

		expiredFolders, err := collectStringsTx(
			ctx, tx,
			`SELECT id FROM folders WHERE owner_id = ? AND deleted_at IS NOT NULL AND deleted_at < ? AND trashed_by_folder_id IS NULL`,
			pol.id, pol.cutoff,
		)
		if err != nil {
			return PurgeResult{}, err
		}
		summary.FolderIDs = expiredFolders

		expiredNotes, err := collectStringsTx(
			ctx, tx,
			`SELECT id FROM notes WHERE owner_id = ? AND deleted_at IS NOT NULL AND deleted_at < ?`,
			pol.id, pol.cutoff,
		)
		if err != nil {
			return PurgeResult{}, err
		}
		summary.NoteIDs = expiredNotes
		searchDeleteIDs = append(searchDeleteIDs, expiredNotes...)
		summary.StorageChanged = len(ownerFileIDs) > 0 || len(expiredFolders) > 0 || len(ownerFolderIDs) > 0

		for _, fid := range ownerFileIDs {
			tokens, err := collectStringsTx(
				ctx, tx,
				`SELECT token FROM share_links WHERE owner_id = ? AND target_type = 'file' AND target_id = ?`,
				pol.id, fid,
			)
			if err != nil {
				return PurgeResult{}, err
			}
			revokedTokens = append(revokedTokens, tokens...)
			if _, err := tx.ExecContext(ctx, `DELETE FROM share_links WHERE owner_id = ? AND target_type = 'file' AND target_id = ?`, pol.id, fid); err != nil {
				return PurgeResult{}, err
			}
		}
		for _, fid := range ownerFolderIDs {
			tokens, err := collectStringsTx(
				ctx, tx,
				`SELECT token FROM share_links WHERE owner_id = ? AND target_type = 'folder' AND target_id = ?`,
				pol.id, fid,
			)
			if err != nil {
				return PurgeResult{}, err
			}
			revokedTokens = append(revokedTokens, tokens...)
			if _, err := tx.ExecContext(ctx, `DELETE FROM share_links WHERE owner_id = ? AND target_type = 'folder' AND target_id = ?`, pol.id, fid); err != nil {
				return PurgeResult{}, err
			}
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM files WHERE owner_id = ? AND deleted_at IS NOT NULL AND deleted_at < ?`, pol.id, pol.cutoff); err != nil {
			return PurgeResult{}, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM folders WHERE owner_id = ? AND deleted_at IS NOT NULL AND deleted_at < ?`, pol.id, pol.cutoff); err != nil {
			return PurgeResult{}, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM notes WHERE owner_id = ? AND deleted_at IS NOT NULL AND deleted_at < ?`, pol.id, pol.cutoff); err != nil {
			return PurgeResult{}, err
		}

		if len(summary.FileIDs) > 0 || len(summary.FolderIDs) > 0 || len(summary.NoteIDs) > 0 || summary.StorageChanged {
			ownerSummaries = append(ownerSummaries, summary)
		}
	}

	if err := DeleteSearchIndexTx(ctx, tx, searchDeleteIDs...); err != nil {
		return PurgeResult{}, err
	}

	if err := tx.Commit(); err != nil {
		return PurgeResult{}, err
	}
	return PurgeResult{
		BlobIDs:            blobIDs,
		FileIDs:            fileIDs,
		ThumbnailRelPaths:  thumbRelPaths,
		RevokedShareTokens: revokedTokens,
		OwnerSummaries:     ownerSummaries,
	}, nil
}

func collectStringsTx(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CountBlobReferences returns the total number of file rows (active or in Trash)
// still referencing blobID. Physical deletion is only permitted when count == 0.
func (r *TrashRepository) CountBlobReferences(ctx context.Context, blobID string) (int, error) {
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

func isFolderActiveTx(ctx context.Context, tx *sql.Tx, ownerID, folderID string) (bool, error) {
	var found int
	err := tx.QueryRowContext(
		ctx,
		`SELECT 1 FROM folders WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		folderID, ownerID,
	).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return found == 1, nil
}

func resolveUniqueFileNameTx(ctx context.Context, tx *sql.Tx, ownerID string, folderID *string, baseName, suffix string) (string, error) {
	exists := func(candidate string) (bool, error) {
		var found int
		var err error
		if folderID == nil {
			err = tx.QueryRowContext(
				ctx,
				`SELECT 1 FROM files WHERE owner_id = ? AND folder_id IS NULL AND LOWER(name) = LOWER(?) AND deleted_at IS NULL LIMIT 1`,
				ownerID, candidate,
			).Scan(&found)
		} else {
			err = tx.QueryRowContext(
				ctx,
				`SELECT 1 FROM files WHERE owner_id = ? AND folder_id = ? AND LOWER(name) = LOWER(?) AND deleted_at IS NULL LIMIT 1`,
				ownerID, *folderID, candidate,
			).Scan(&found)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return found == 1, err
	}

	taken, err := exists(baseName)
	if err != nil || !taken {
		return baseName, err
	}
	for i := 1; i <= 1000; i++ {
		cand := FormatNameCollision(baseName, suffix, i, true)
		taken, err := exists(cand)
		if err != nil {
			return "", err
		}
		if !taken {
			return cand, nil
		}
	}
	return baseName, errors.New("could not resolve unique file name")
}

func resolveUniqueFolderNameTx(ctx context.Context, tx *sql.Tx, ownerID string, parentID *string, baseName, suffix string) (string, error) {
	exists := func(candidate string) (bool, error) {
		var found int
		var err error
		if parentID == nil {
			err = tx.QueryRowContext(
				ctx,
				`SELECT 1 FROM folders WHERE owner_id = ? AND parent_id IS NULL AND LOWER(name) = LOWER(?) AND deleted_at IS NULL LIMIT 1`,
				ownerID, candidate,
			).Scan(&found)
		} else {
			err = tx.QueryRowContext(
				ctx,
				`SELECT 1 FROM folders WHERE owner_id = ? AND parent_id = ? AND LOWER(name) = LOWER(?) AND deleted_at IS NULL LIMIT 1`,
				ownerID, *parentID, candidate,
			).Scan(&found)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return found == 1, err
	}

	taken, err := exists(baseName)
	if err != nil || !taken {
		return baseName, err
	}
	for i := 1; i <= 1000; i++ {
		cand := FormatNameCollision(baseName, suffix, i, false)
		taken, err := exists(cand)
		if err != nil {
			return "", err
		}
		if !taken {
			return cand, nil
		}
	}
	return baseName, errors.New("could not resolve unique folder name")
}
