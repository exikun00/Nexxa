package service

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/storage"
)

// ThumbnailCleaner removes persisted thumbnails when files are permanently purged.
type ThumbnailCleaner interface {
	DeleteForFiles(ctx context.Context, fileIDs []string, relPaths []string)
}

// TrashService manages the Recycle Bin (list, restore, permanent purge, empty, and retention expiry).
type TrashService struct {
	trash            *repository.TrashRepository
	users            *repository.UserRepository
	blobs            *storage.BlobStore
	thumbs           ThumbnailCleaner
	hub              *EventHub
	retentionDays    int
	maxTextEditBytes int64
	nowFn            func() time.Time
}

// SetThumbnailCleaner attaches a thumbnail cleaner invoked on permanent purge operations.
func (s *TrashService) SetThumbnailCleaner(tc ThumbnailCleaner) {
	if s != nil {
		s.thumbs = tc
	}
}

// SetUserRepository enables per-user trash retention days override lookup.
func (s *TrashService) SetUserRepository(users *repository.UserRepository) {
	if s != nil {
		s.users = users
	}
}

// SetEventHub attaches an EventHub for real-time restore/purge/storage broadcasts.
func (s *TrashService) SetEventHub(hub *EventHub) {
	if s != nil {
		s.hub = hub
	}
}

// NewTrashService creates a TrashService.
func NewTrashService(
	trash *repository.TrashRepository,
	blobs *storage.BlobStore,
	retentionDays int,
	maxTextEditBytes int64,
) *TrashService {
	return &TrashService{
		trash:            trash,
		blobs:            blobs,
		retentionDays:    retentionDays,
		maxTextEditBytes: maxTextEditBytes,
		nowFn:            time.Now,
	}
}

// List returns all recoverable top-level items in Trash using the user's effective retention period.
func (s *TrashService) List(ctx context.Context, ownerID string) ([]repository.TrashItem, error) {
	days := s.retentionDays
	if s.users != nil {
		userDays, err := s.users.GetTrashRetentionDays(ctx, ownerID, s.retentionDays)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil && userDays >= 1 {
			days = userDays
		}
	}
	return s.trash.List(ctx, ownerID, days)
}

func (s *TrashService) plainTextReader() repository.PlainTextReader {
	return func(f domain.File) (string, error) {
		if !f.IsPlainText || f.SizeBytes > s.maxTextEditBytes {
			if !s.blobs.Exists(f.BlobID) {
				return "", domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Contenido de archivo no encontrado.")
			}
			return "", nil
		}
		data, err := s.blobs.ReadAll(f.BlobID, s.maxTextEditBytes)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
}

// Restore restores a soft-deleted file, folder (with descendants), or note and re-indexes FTS5.
func (s *TrashService) Restore(ctx context.Context, ownerID, itemType, itemID string) error {
	now := s.nowFn().UTC()
	reader := s.plainTextReader()

	var (
		restoredFile   domain.File
		restoredFolder domain.Folder
		err            error
	)
	switch itemType {
	case "file":
		restoredFile, err = s.trash.RestoreFile(ctx, ownerID, itemID, now, reader)
	case "folder":
		restoredFolder, err = s.trash.RestoreFolder(ctx, ownerID, itemID, now, reader)
	case "note":
		err = s.trash.RestoreNote(ctx, ownerID, itemID, now)
	default:
		return domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "item_type debe ser file, folder o note.")
	}

	if errors.Is(err, sql.ErrNoRows) {
		return domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Elemento no encontrado en la papelera.")
	}
	if err != nil {
		return err
	}

	if s.hub != nil {
		origin := OriginSessionIDFromContext(ctx)
		switch itemType {
		case "file":
			s.hub.PublishUser(ownerID, "file.restored", attachOriginClientID(ctx, map[string]any{
				"file_id":           restoredFile.ID,
				"folder_id":         restoredFile.FolderID,
				"version":           restoredFile.Version,
				"item":              restoredFile,
				"origin_session_id": origin,
			}))
		case "folder":
			s.hub.PublishUser(ownerID, "folder.restored", attachOriginClientID(ctx, map[string]any{
				"folder_id":         restoredFolder.ID,
				"parent_id":         restoredFolder.ParentID,
				"origin_session_id": origin,
			}))
		case "note":
			s.hub.PublishUser(ownerID, "note.restored", attachOriginClientID(ctx, map[string]any{
				"note_id":           itemID,
				"origin_session_id": origin,
			}))
		}
	}
	return nil
}

// RestoreAll restores every soft-deleted folder, file, and note in Trash and notifies connected SSE clients.
func (s *TrashService) RestoreAll(ctx context.Context, ownerID string) (repository.RestoreAllResult, error) {
	now := s.nowFn().UTC()
	res, err := s.trash.RestoreAll(ctx, ownerID, now, s.plainTextReader())
	if err != nil {
		return repository.RestoreAllResult{}, err
	}

	if s.hub != nil && res.RestoredCount > 0 {
		origin := OriginSessionIDFromContext(ctx)
		if res.FoldersCount > 0 {
			s.hub.PublishUser(ownerID, "folder.restored", attachOriginClientID(ctx, map[string]any{
				"all_trash":         true,
				"count":             res.FoldersCount,
				"origin_session_id": origin,
			}))
		}
		if res.FilesCount > 0 {
			s.hub.PublishUser(ownerID, "file.restored", attachOriginClientID(ctx, map[string]any{
				"all_trash":         true,
				"count":             res.FilesCount,
				"origin_session_id": origin,
			}))
		}
		if res.NotesCount > 0 {
			s.hub.PublishUser(ownerID, "note.restored", attachOriginClientID(ctx, map[string]any{
				"all_trash":         true,
				"count":             res.NotesCount,
				"origin_session_id": origin,
			}))
		}
	}
	return res, nil
}

// PurgeItem permanently deletes a single trashed item and removes any physical blobs
// that are no longer referenced by any file record, along with its thumbnails.
func (s *TrashService) PurgeItem(ctx context.Context, ownerID, itemType, itemID string) error {
	s.blobs.Lock()

	var (
		res repository.PurgeResult
		err error
	)

	switch itemType {
	case "file":
		res, err = s.trash.PurgeFile(ctx, ownerID, itemID)
	case "folder":
		res, err = s.trash.PurgeFolder(ctx, ownerID, itemID)
	case "note":
		err = s.trash.PurgeNote(ctx, ownerID, itemID)
	default:
		s.blobs.Unlock()
		return domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "type debe ser file, folder o note.")
	}

	if errors.Is(err, sql.ErrNoRows) {
		s.blobs.Unlock()
		return domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Elemento no encontrado en la papelera.")
	}
	if err != nil {
		s.blobs.Unlock()
		return err
	}

	s.deleteUnreferencedBlobs(ctx, res.BlobIDs)
	s.blobs.Unlock()

	if s.thumbs != nil && (len(res.FileIDs) > 0 || len(res.ThumbnailRelPaths) > 0) {
		s.thumbs.DeleteForFiles(ctx, res.FileIDs, res.ThumbnailRelPaths)
	}
	if s.hub != nil {
		if len(res.RevokedShareTokens) > 0 {
			s.hub.PublishShareRevoked(res.RevokedShareTokens...)
		}
		origin := OriginSessionIDFromContext(ctx)
		switch itemType {
		case "file":
			s.hub.PublishUser(ownerID, "file.purged", attachOriginClientID(ctx, map[string]any{"file_id": itemID, "origin_session_id": origin}))
			s.hub.PublishUser(ownerID, "storage.updated", map[string]any{})
		case "folder":
			s.hub.PublishUser(ownerID, "folder.purged", attachOriginClientID(ctx, map[string]any{"folder_id": itemID, "origin_session_id": origin}))
			s.hub.PublishUser(ownerID, "storage.updated", map[string]any{})
		case "note":
			s.hub.PublishUser(ownerID, "note.purged", attachOriginClientID(ctx, map[string]any{"note_id": itemID, "origin_session_id": origin}))
		}
	}
	return nil
}

// EmptyTrash permanently deletes all items in Trash and removes any unreferenced physical blobs and thumbnails.
func (s *TrashService) EmptyTrash(ctx context.Context, ownerID string) error {
	s.blobs.Lock()
	res, err := s.trash.EmptyTrash(ctx, ownerID)
	if err != nil {
		s.blobs.Unlock()
		return err
	}
	s.deleteUnreferencedBlobs(ctx, res.BlobIDs)
	s.blobs.Unlock()

	if s.thumbs != nil && (len(res.FileIDs) > 0 || len(res.ThumbnailRelPaths) > 0) {
		s.thumbs.DeleteForFiles(ctx, res.FileIDs, res.ThumbnailRelPaths)
	}
	if s.hub != nil {
		if len(res.RevokedShareTokens) > 0 {
			s.hub.PublishShareRevoked(res.RevokedShareTokens...)
		}
		s.hub.PublishUser(ownerID, "storage.updated", map[string]any{})
		s.hub.PublishUser(ownerID, "file.purged", attachOriginClientID(ctx, map[string]any{"all_trash": true, "origin_session_id": OriginSessionIDFromContext(ctx)}))
	}
	return nil
}

// PurgeExpired permanently deletes all trashed items older than each user's configured retention
// period and returns the count of deleted physical blobs.
func (s *TrashService) PurgeExpired(ctx context.Context) (int, error) {
	s.blobs.Lock()
	res, err := s.trash.PurgeExpired(ctx, s.nowFn().UTC(), s.retentionDays)
	if err != nil {
		s.blobs.Unlock()
		return 0, err
	}
	deleted := s.deleteUnreferencedBlobs(ctx, res.BlobIDs)
	s.blobs.Unlock()

	if s.thumbs != nil && (len(res.FileIDs) > 0 || len(res.ThumbnailRelPaths) > 0) {
		s.thumbs.DeleteForFiles(ctx, res.FileIDs, res.ThumbnailRelPaths)
	}
	if s.hub != nil {
		if len(res.RevokedShareTokens) > 0 {
			s.hub.PublishShareRevoked(res.RevokedShareTokens...)
		}
		for _, summary := range res.OwnerSummaries {
			for _, fid := range summary.FileIDs {
				s.hub.PublishUser(summary.OwnerID, "file.purged", map[string]any{"file_id": fid})
			}
			for _, dirID := range summary.FolderIDs {
				s.hub.PublishUser(summary.OwnerID, "folder.purged", map[string]any{"folder_id": dirID})
			}
			for _, nid := range summary.NoteIDs {
				s.hub.PublishUser(summary.OwnerID, "note.purged", map[string]any{"note_id": nid})
			}
			if summary.StorageChanged {
				s.hub.PublishUser(summary.OwnerID, "storage.updated", map[string]any{})
			}
		}
	}
	return deleted, nil
}

func (s *TrashService) deleteUnreferencedBlobs(ctx context.Context, candidateBlobIDs []string) int {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	seen := make(map[string]struct{}, len(candidateBlobIDs))
	deleted := 0
	for _, bid := range candidateBlobIDs {
		if bid == "" {
			continue
		}
		if _, dup := seen[bid]; dup {
			continue
		}
		seen[bid] = struct{}{}
		refs, err := s.trash.CountBlobReferences(cleanupCtx, bid)
		if err == nil && refs == 0 {
			if derr := s.blobs.Delete(bid); derr == nil {
				deleted++
			}
		}
	}
	return deleted
}
