package service

import (
	"archive/zip"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/storage"
	"github.com/exikun00/Nexxa/internal/textnorm"
)

// FolderContents represents the directory listing response for GET /api/v1/folders.
type FolderContents struct {
	Folder      *domain.Folder              `json:"folder"`
	Breadcrumbs []repository.BreadcrumbItem `json:"breadcrumbs"`
	Folders     []domain.Folder             `json:"folders"`
	Files       []domain.File               `json:"files"`
}

// FolderDetail represents metadata + breadcrumbs for GET /api/v1/folders/{id}.
type FolderDetail struct {
	Folder      domain.Folder               `json:"folder"`
	Breadcrumbs []repository.BreadcrumbItem `json:"breadcrumbs"`
}

// UpdateFolderInput holds rename/move fields for PATCH /api/v1/folders/{id}.
type UpdateFolderInput struct {
	Name       *string
	ParentID   *string
	MoveToRoot bool
}

// UpdateFileInput holds rename/move fields for PATCH /api/v1/files/{id}.
type UpdateFileInput struct {
	Name       *string
	FolderID   *string
	MoveToRoot bool
}

// ThumbnailScheduler schedules non-blocking background thumbnail generation for files.
type ThumbnailScheduler interface {
	Enqueue(file domain.File)
}

const (
	// DefaultMaxConcurrentUploads bounds simultaneous streaming uploads writing temp files to disk.
	DefaultMaxConcurrentUploads = 8
	defaultUploadSlotTimeout    = 2 * time.Second
)

// FileService implements business logic for virtual folders, binary/plain-text files,
// strict plain-text editing, copy/move, and blob streaming.
type FileService struct {
	folders           *repository.FolderRepository
	files             *repository.FileRepository
	blobs             *storage.BlobStore
	storage           *StorageService
	shares            *repository.ShareRepository
	thumbs            ThumbnailScheduler
	hub               *EventHub
	maxUploadBytes    int64
	maxTextEditBytes  int64
	uploadSem         chan struct{}
	uploadSlotTimeout time.Duration
	nowFn             func() time.Time
}

// NewFileService creates a FileService.
func NewFileService(
	folders *repository.FolderRepository,
	files *repository.FileRepository,
	blobs *storage.BlobStore,
	maxUploadBytes int64,
	maxTextEditBytes int64,
) *FileService {
	return &FileService{
		folders:           folders,
		files:             files,
		blobs:             blobs,
		maxUploadBytes:    maxUploadBytes,
		maxTextEditBytes:  maxTextEditBytes,
		uploadSem:         make(chan struct{}, DefaultMaxConcurrentUploads),
		uploadSlotTimeout: defaultUploadSlotTimeout,
		nowFn:             time.Now,
	}
}

// SetMaxConcurrentUploads configures the upload concurrency semaphore and wait timeout.
func (s *FileService) SetMaxConcurrentUploads(maxConcurrent int, waitTimeout time.Duration) {
	if s == nil {
		return
	}
	if maxConcurrent > 0 {
		s.uploadSem = make(chan struct{}, maxConcurrent)
	}
	if waitTimeout > 0 {
		s.uploadSlotTimeout = waitTimeout
	}
}

// AcquireUploadSlot acquires a bounded concurrency slot for streaming an upload to disk.
// Returns 503 SERVICE_UNAVAILABLE if all upload slots remain busy past the short timeout.
func (s *FileService) AcquireUploadSlot(ctx context.Context) (func(), error) {
	if s == nil || s.uploadSem == nil {
		return func() {}, nil
	}
	timeout := s.uploadSlotTimeout
	if timeout <= 0 {
		timeout = defaultUploadSlotTimeout
	}

	// Fast non-blocking acquire first.
	select {
	case s.uploadSem <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() { <-s.uploadSem })
		}, nil
	default:
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case s.uploadSem <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() { <-s.uploadSem })
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, domain.NewError(
			http.StatusServiceUnavailable,
			domain.ErrCodeServiceUnavailable,
			"El servidor está procesando demasiadas subidas simultáneas. Inténtalo de nuevo en unos segundos.",
		)
	}
}

// SetStorageService attaches a StorageService to enforce physical storage quotas on uploads and edits.
func (s *FileService) SetStorageService(st *StorageService) {
	if s != nil {
		s.storage = st
	}
}

// SetThumbnailScheduler attaches a background thumbnail scheduler for upload, edit, and copy events.
func (s *FileService) SetThumbnailScheduler(ts ThumbnailScheduler) {
	if s != nil {
		s.thumbs = ts
	}
}

// SetEventHub attaches an EventHub for real-time file, folder, and storage broadcasts.
func (s *FileService) SetEventHub(hub *EventHub) {
	if s != nil {
		s.hub = hub
	}
}

// SetShareRepository attaches a ShareRepository so moving files or folders to Trash
// immediately revokes their active public share links and notifies SSE listeners.
func (s *FileService) SetShareRepository(shares *repository.ShareRepository) {
	if s != nil {
		s.shares = shares
	}
}

func (s *FileService) enqueueThumbnail(file domain.File) {
	if s != nil && s.thumbs != nil {
		s.thumbs.Enqueue(file)
	}
}

// PreCheckUpload runs an early storage quota check before streaming an upload to disk.
func (s *FileService) PreCheckUpload(ctx context.Context, estimatedPayloadBytes int64) error {
	if s == nil || s.storage == nil {
		return nil
	}
	return s.storage.PreCheckUpload(ctx, estimatedPayloadBytes)
}

// StageUpload streams r into a temporary staged file while hashing and sniffing a sample.
func (s *FileService) StageUpload(r io.Reader) (*storage.StagedBlob, error) {
	return s.StageUploadContext(context.Background(), r)
}

// StageUploadContext streams r into a temporary staged file bounded by min(maxUploadBytes, remainingQuota)
// while tracking in-flight staging bytes in StorageService so concurrent uploads cannot exhaust disk quota.
func (s *FileService) StageUploadContext(ctx context.Context, r io.Reader) (*storage.StagedBlob, error) {
	limit := s.maxUploadBytes
	cappedByQuota := false

	var (
		reserveChunk func(delta int64) error
		releaseAll   func()
	)
	if s.storage != nil {
		remaining, chunkFn, relFn, err := s.storage.StartStreamingReservation(ctx)
		if err != nil {
			return nil, err
		}
		reserveChunk = chunkFn
		releaseAll = relFn
		if remaining >= 0 && (limit <= 0 || remaining < limit) {
			limit = remaining
			cappedByQuota = true
		}
	}

	staged, err := s.blobs.StageStreamBounded(r, limit, reserveChunk)
	if err != nil {
		if releaseAll != nil {
			releaseAll()
		}
		if cappedByQuota {
			var appErr *domain.AppError
			if errors.As(err, &appErr) && appErr.Code == domain.ErrCodePayloadTooLarge {
				return nil, storageQuotaExceededError()
			}
		}
		return nil, err
	}
	if releaseAll != nil {
		staged.SetOnRelease(releaseAll)
	}
	return staged, nil
}

// MaxUploadBytes returns the configured maximum upload size in bytes.
func (s *FileService) MaxUploadBytes() int64 {
	if s == nil {
		return 0
	}
	return s.maxUploadBytes
}

// MaxTextEditBytes returns the configured maximum editable plain-text file size in bytes.
func (s *FileService) MaxTextEditBytes() int64 {
	if s == nil {
		return 0
	}
	return s.maxTextEditBytes
}

// resolveOrCommitStagedBlob reuses an existing physical blob for the same SHA-256 when available
// or commits the staged temp file into Content-Addressable Storage after enforcing storage quota.
// Caller MUST hold s.blobs.Lock().
func (s *FileService) resolveOrCommitStagedBlob(ctx context.Context, staged *storage.StagedBlob, reclaimableBytes int64) (string, error) {
	existingBlobID, found, err := s.files.FindExistingBlobBySHA256(ctx, staged.SHA256)
	if err != nil {
		return "", err
	}
	deduplicated := found && s.blobs.Exists(existingBlobID)
	if s.storage != nil {
		if err := s.storage.CheckCommitQuota(ctx, staged.SizeBytes, deduplicated, reclaimableBytes); err != nil {
			staged.Discard()
			return "", err
		}
	}
	if deduplicated {
		staged.Discard()
		return existingBlobID, nil
	}
	blobID, _, err := staged.CommitCAS()
	return blobID, err
}

// deleteBlobIfUnreferenced removes blobID from disk only when zero rows in files reference it.
// Uses a detached context so client disconnects cannot leak orphan CAS blobs.
// Caller MUST hold s.blobs.Lock().
func (s *FileService) deleteBlobIfUnreferenced(ctx context.Context, blobID string) {
	if blobID == "" {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	refs, err := s.files.CountBlobReferences(cleanupCtx, blobID)
	if err == nil && refs == 0 {
		_ = s.blobs.Delete(blobID)
	}
}

// CreateFolder validates and creates a virtual folder.
func (s *FileService) CreateFolder(ctx context.Context, ownerID, rawName string, parentID *string) (domain.Folder, error) {
	name, err := storage.ValidateItemName(rawName)
	if err != nil {
		return domain.Folder{}, err
	}
	if parentID != nil {
		if _, err := s.folders.GetByID(ctx, ownerID, *parentID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.Folder{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta padre no encontrada.")
			}
			return domain.Folder{}, err
		}
	}

	now := s.nowFn().UTC()
	folder := domain.Folder{
		ID:             uuid.NewString(),
		OwnerID:        ownerID,
		ParentID:       parentID,
		Name:           name,
		NameNormalized: textnorm.Normalize(name),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := s.folders.Create(ctx, folder); err != nil {
		return domain.Folder{}, err
	}
	if s.hub != nil {
		s.hub.PublishUser(ownerID, "folder.created", attachOriginClientID(ctx, map[string]any{
			"folder_id":         folder.ID,
			"parent_id":         folder.ParentID,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
	}
	return folder, nil
}

// GetFolder retrieves folder metadata and breadcrumbs.
func (s *FileService) GetFolder(ctx context.Context, ownerID, folderID string) (FolderDetail, error) {
	f, err := s.folders.GetByID(ctx, ownerID, folderID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return FolderDetail{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta no encontrada.")
		}
		return FolderDetail{}, err
	}
	bc, err := s.folders.GetBreadcrumbs(ctx, ownerID, folderID)
	if err != nil {
		return FolderDetail{}, err
	}
	return FolderDetail{Folder: f, Breadcrumbs: bc}, nil
}

// ListFolderContents lists subfolders and files inside parentID (nil = root).
func (s *FileService) ListFolderContents(ctx context.Context, ownerID string, parentID *string, filter repository.FolderListFilter) (FolderContents, error) {
	var (
		folderPtr   *domain.Folder
		breadcrumbs = make([]repository.BreadcrumbItem, 0)
	)
	if parentID != nil {
		f, err := s.folders.GetByID(ctx, ownerID, *parentID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return FolderContents{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta no encontrada.")
			}
			return FolderContents{}, err
		}
		folderPtr = &f
		breadcrumbs, err = s.folders.GetBreadcrumbs(ctx, ownerID, *parentID)
		if err != nil {
			return FolderContents{}, err
		}
	}

	subfolders, err := s.folders.ListChildren(ctx, ownerID, parentID, filter)
	if err != nil {
		return FolderContents{}, err
	}

	files, _, err := s.files.List(ctx, ownerID, repository.FileListFilter{
		FolderID:    parentID,
		ExactFolder: true,
		DateField:   filter.DateField,
		DateFrom:    filter.DateFrom,
		DateTo:      filter.DateTo,
		Sort:        filter.Sort,
	})
	if err != nil {
		return FolderContents{}, err
	}

	return FolderContents{
		Folder:      folderPtr,
		Breadcrumbs: breadcrumbs,
		Folders:     subfolders,
		Files:       files,
	}, nil
}

// ListFolderTree returns all active folders for move/copy picker UIs.
func (s *FileService) ListFolderTree(ctx context.Context, ownerID string) ([]domain.Folder, error) {
	return s.folders.ListAllActive(ctx, ownerID)
}

// UpdateFolder renames and/or moves a folder atomically inside a Writer transaction while preventing ancestor cycles.
func (s *FileService) UpdateFolder(ctx context.Context, ownerID, folderID string, in UpdateFolderInput) (domain.Folder, error) {
	var cleanName *string
	if in.Name != nil {
		clean, err := storage.ValidateItemName(*in.Name)
		if err != nil {
			return domain.Folder{}, err
		}
		cleanName = &clean
	}

	updated, err := s.folders.UpdateAtomic(ctx, ownerID, folderID, repository.FolderUpdateParams{
		Name:       cleanName,
		ParentID:   in.ParentID,
		MoveToRoot: in.MoveToRoot,
		UpdatedAt:  s.nowFn().UTC(),
	})
	if err != nil {
		return domain.Folder{}, err
	}
	if s.hub != nil {
		s.hub.PublishUser(ownerID, "folder.updated", attachOriginClientID(ctx, map[string]any{
			"folder_id":         updated.ID,
			"parent_id":         updated.ParentID,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
	}
	return updated, nil
}

// CopyFolder recursively duplicates a folder and all active subfolders/files inside a single
// atomic SQLite transaction with race-safe collision retry.
func (s *FileService) CopyFolder(ctx context.Context, ownerID, folderID string, targetParentID *string, hasTarget bool) (domain.Folder, error) {
	src, err := s.folders.GetByID(ctx, ownerID, folderID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Folder{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta no encontrada.")
		}
		return domain.Folder{}, err
	}

	destParent := src.ParentID
	if hasTarget {
		destParent = targetParentID
	}

	if destParent != nil {
		if _, err := s.folders.GetByID(ctx, ownerID, *destParent); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.Folder{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta destino no encontrada.")
			}
			return domain.Folder{}, err
		}
		isCycle, err := s.folders.IsDescendant(ctx, ownerID, *destParent, folderID)
		if err != nil {
			return domain.Folder{}, err
		}
		if isCycle {
			return domain.Folder{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeInvalidMoveCycle,
				"No puedes copiar una carpeta dentro de sí misma o de una de sus subcarpetas.",
			)
		}
	}

	srcFolders, srcFiles, err := s.folders.ListSubtreeActive(ctx, ownerID, folderID)
	if err != nil {
		return domain.Folder{}, err
	}
	if len(srcFolders) == 0 {
		return domain.Folder{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta no encontrada.")
	}

	now := s.nowFn().UTC()
	idMap := make(map[string]string, len(srcFolders))
	clonedFolders := make([]domain.Folder, 0, len(srcFolders))

	for i, sf := range srcFolders {
		newID := uuid.NewString()
		idMap[sf.ID] = newID

		var newParent *string
		if i == 0 {
			newParent = destParent
		} else if sf.ParentID != nil {
			mapped := idMap[*sf.ParentID]
			newParent = &mapped
		}

		clonedFolders = append(clonedFolders, domain.Folder{
			ID:             newID,
			OwnerID:        ownerID,
			ParentID:       newParent,
			Name:           sf.Name,
			NameNormalized: textnorm.Normalize(sf.Name),
			CreatedAt:      now,
			UpdatedAt:      now,
		})
	}

	// Pre-read unique plain-text blobs for FTS5 indexing OUTSIDE both blobs.Lock() and the SQLite Writer tx.
	blobTextCache := make(map[string]string)
	for _, sf := range srcFiles {
		if _, cached := blobTextCache[sf.BlobID]; cached {
			continue
		}
		if !s.blobs.Exists(sf.BlobID) {
			return domain.Folder{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Contenido de archivo no encontrado.")
		}
		if sf.IsPlainText && sf.SizeBytes <= s.maxTextEditBytes {
			data, rerr := s.blobs.ReadAll(sf.BlobID, s.maxTextEditBytes)
			if rerr != nil {
				return domain.Folder{}, rerr
			}
			blobTextCache[sf.BlobID] = string(data)
		} else {
			blobTextCache[sf.BlobID] = ""
		}
	}

	clonedFiles := make([]repository.SubtreeFileClone, 0, len(srcFiles))
	for _, sf := range srcFiles {
		var targetFID *string
		if sf.FolderID != nil {
			mapped := idMap[*sf.FolderID]
			targetFID = &mapped
		}

		clonedFiles = append(clonedFiles, repository.SubtreeFileClone{
			File: domain.File{
				ID:             uuid.NewString(),
				OwnerID:        ownerID,
				FolderID:       targetFID,
				Name:           sf.Name,
				NameNormalized: sf.NameNormalized,
				BlobID:         sf.BlobID,
				MimeType:       sf.MimeType,
				SizeBytes:      sf.SizeBytes,
				SHA256:         sf.SHA256,
				IsPlainText:    sf.IsPlainText,
				IsPreviewable:  sf.IsPreviewable,
				Version:        1,
				CreatedAt:      now,
				UpdatedAt:      now,
			},
			IndexBody: blobTextCache[sf.BlobID],
		})
	}

	s.blobs.Lock()
	for _, item := range clonedFiles {
		if !s.blobs.Exists(item.File.BlobID) {
			s.blobs.Unlock()
			return domain.Folder{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Contenido de archivo no encontrado.")
		}
	}

	var createErr error
	for attempt := 0; attempt <= 500; attempt++ {
		rootName := src.Name
		if attempt > 0 {
			rootName = repository.FormatNameCollision(src.Name, "copia", attempt, false)
		}
		clonedFolders[0].Name = rootName
		clonedFolders[0].NameNormalized = textnorm.Normalize(rootName)

		createErr = s.folders.CreateSubtreeAtomic(ctx, clonedFolders, clonedFiles, folderID)
		if createErr == nil {
			break
		}
		if !isNameConflictErr(createErr) {
			s.blobs.Unlock()
			return domain.Folder{}, createErr
		}
	}
	s.blobs.Unlock()

	if createErr != nil {
		return domain.Folder{}, domain.NewError(http.StatusConflict, domain.ErrCodeNameConflict, "Demasiadas copias con el mismo nombre en esta ubicación.")
	}

	for _, item := range clonedFiles {
		s.enqueueThumbnail(item.File)
	}
	createdRoot := clonedFolders[0]
	if s.hub != nil {
		s.hub.PublishUser(ownerID, "folder.created", attachOriginClientID(ctx, map[string]any{
			"folder_id":         createdRoot.ID,
			"parent_id":         createdRoot.ParentID,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
	}
	return createdRoot, nil
}

// DeleteFolder soft-deletes a folder and all active descendants into the Trash,
// revoking any active public share links in that subtree atomically within the same Writer tx
// and notifying SSE listeners after commit.
func (s *FileService) DeleteFolder(ctx context.Context, ownerID, folderID string) error {
	now := s.nowFn().UTC()
	revokedTokens, err := s.folders.SoftDeleteSubtree(ctx, ownerID, folderID, now)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta no encontrada.")
	}
	if err != nil {
		return err
	}

	if s.hub != nil {
		if len(revokedTokens) > 0 {
			s.hub.PublishShareRevoked(revokedTokens...)
		}
		s.hub.PublishUser(ownerID, "folder.deleted", attachOriginClientID(ctx, map[string]any{
			"folder_id":         folderID,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
	}
	return nil
}

// UploadFile streams an uploaded file to disk into CAS, enforces storage quotas, detects MIME & plain-text
// eligibility, and indexes it in SQLite/FTS5 atomically. Cleans up the blob if persistence fails.
func (s *FileService) UploadFile(ctx context.Context, ownerID string, folderID *string, rawName string, r io.Reader) (domain.File, error) {
	if err := s.PreCheckUpload(ctx, 0); err != nil {
		return domain.File{}, err
	}
	if _, err := storage.ValidateItemName(rawName); err != nil {
		return domain.File{}, err
	}
	if folderID != nil {
		if _, err := s.folders.GetByID(ctx, ownerID, *folderID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.File{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta destino no encontrada.")
			}
			return domain.File{}, err
		}
	}

	releaseSlot, err := s.AcquireUploadSlot(ctx)
	if err != nil {
		return domain.File{}, err
	}
	defer releaseSlot()

	staged, err := s.StageUploadContext(ctx, r)
	if err != nil {
		return domain.File{}, err
	}
	defer staged.Discard()

	return s.CommitStagedUpload(ctx, ownerID, folderID, rawName, staged)
}

// CommitStagedUpload validates destination/name/plain-text safety outside the blob lock, then
// atomically verifies storage quota, commits into CAS, and inserts metadata into SQLite/FTS5.
func (s *FileService) CommitStagedUpload(ctx context.Context, ownerID string, folderID *string, rawName string, staged *storage.StagedBlob) (domain.File, error) {
	if staged != nil {
		defer staged.ReleaseReservation()
	}
	name, err := storage.ValidateItemName(rawName)
	if err != nil {
		return domain.File{}, err
	}
	if folderID != nil {
		if _, err := s.folders.GetByID(ctx, ownerID, *folderID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.File{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta destino no encontrada.")
			}
			return domain.File{}, err
		}
	}

	isCompleteSample := staged.SizeBytes <= int64(len(staged.Sample))
	mimeType, isPlainText := storage.DetectMIMEAndPlainText(name, staged.Sample, isCompleteSample)

	// Verify full UTF-8/NUL safety and build FTS5 index body from staged temp file outside blobs.Lock().
	indexBody := ""
	if isPlainText {
		if staged.SizeBytes <= s.maxTextEditBytes {
			fullData, rerr := staged.ReadAll(s.maxTextEditBytes)
			if rerr != nil {
				return domain.File{}, rerr
			}
			if verr := storage.ValidatePlainTextPayload(name, fullData); verr != nil {
				isPlainText = false
			} else {
				indexBody = string(fullData)
			}
		} else {
			validUTF8, verr := staged.IsValidUTF8Stream()
			if verr != nil {
				return domain.File{}, verr
			}
			if !validUTF8 {
				isPlainText = false
			}
		}
	}

	s.blobs.Lock()
	defer s.blobs.Unlock()

	blobID, err := s.resolveOrCommitStagedBlob(ctx, staged, 0)
	if err != nil {
		return domain.File{}, err
	}

	now := s.nowFn().UTC()
	file := domain.File{
		ID:            uuid.NewString(),
		OwnerID:       ownerID,
		FolderID:      folderID,
		BlobID:        blobID,
		MimeType:      mimeType,
		SizeBytes:     staged.SizeBytes,
		SHA256:        staged.SHA256,
		IsPlainText:   isPlainText,
		IsPreviewable: storage.IsPreviewableMIME(mimeType),
		Version:       1,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	// Atomic server-side auto-rename loop: concurrent uploads with the same name resolve
	// cleanly to "archivo (1).ext", "archivo (2).ext", ... without failing with 409.
	var createErr error
	for attempt := 0; attempt <= 500; attempt++ {
		candidate := name
		if attempt > 0 {
			candidate = repository.FormatUploadCollision(name, attempt)
		}
		file.Name = candidate
		file.NameNormalized = textnorm.Normalize(candidate)

		createErr = s.files.CreateWithIndex(ctx, file, indexBody)
		if createErr == nil {
			break
		}
		if !isNameConflictErr(createErr) {
			s.deleteBlobIfUnreferenced(ctx, blobID)
			return domain.File{}, createErr
		}
	}
	if createErr != nil {
		s.deleteBlobIfUnreferenced(ctx, blobID)
		return domain.File{}, domain.NewError(http.StatusConflict, domain.ErrCodeNameConflict, "Demasiados archivos con el mismo nombre en esta carpeta.")
	}

	s.enqueueThumbnail(file)
	if s.hub != nil {
		s.hub.PublishUser(ownerID, "file.created", attachOriginClientID(ctx, map[string]any{
			"file_id":           file.ID,
			"folder_id":         file.FolderID,
			"version":           file.Version,
			"item":              file,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
		s.hub.PublishUser(ownerID, "storage.updated", map[string]any{})
	}
	return file, nil
}

// CreateTextFile creates a brand-new editable plain-text file and indexes its content in FTS5.
func (s *FileService) CreateTextFile(ctx context.Context, ownerID string, folderID *string, rawName, content string) (domain.File, error) {
	rawBytes := []byte(content)
	if err := s.PreCheckUpload(ctx, int64(len(rawBytes))); err != nil {
		return domain.File{}, err
	}
	name, err := storage.ValidateItemName(rawName)
	if err != nil {
		return domain.File{}, err
	}
	if folderID != nil {
		if _, err := s.folders.GetByID(ctx, ownerID, *folderID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.File{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta destino no encontrada.")
			}
			return domain.File{}, err
		}
	}

	if int64(len(rawBytes)) > s.maxTextEditBytes {
		return domain.File{}, domain.NewError(
			http.StatusRequestEntityTooLarge,
			domain.ErrCodePayloadTooLarge,
			"El documento de texto excede el tamaño máximo editable.",
		)
	}
	if err := storage.ValidatePlainTextPayload(name, rawBytes); err != nil {
		return domain.File{}, err
	}

	mimeType, _ := storage.DetectMIMEAndPlainText(name, rawBytes, true)
	staged, err := s.blobs.StageBytes(rawBytes, s.maxTextEditBytes)
	if err != nil {
		return domain.File{}, err
	}
	defer staged.Discard()

	s.blobs.Lock()
	defer s.blobs.Unlock()

	blobID, err := s.resolveOrCommitStagedBlob(ctx, staged, 0)
	if err != nil {
		return domain.File{}, err
	}

	now := s.nowFn().UTC()
	file := domain.File{
		ID:             uuid.NewString(),
		OwnerID:        ownerID,
		FolderID:       folderID,
		Name:           name,
		NameNormalized: textnorm.Normalize(name),
		BlobID:         blobID,
		MimeType:       mimeType,
		SizeBytes:      staged.SizeBytes,
		SHA256:         staged.SHA256,
		IsPlainText:    true,
		IsPreviewable:  storage.IsPreviewableMIME(mimeType),
		Version:        1,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	if err := s.files.CreateWithIndex(ctx, file, content); err != nil {
		s.deleteBlobIfUnreferenced(ctx, blobID)
		return domain.File{}, err
	}
	s.enqueueThumbnail(file)
	if s.hub != nil {
		s.hub.PublishUser(ownerID, "file.created", attachOriginClientID(ctx, map[string]any{
			"file_id":           file.ID,
			"folder_id":         file.FolderID,
			"version":           file.Version,
			"item":              file,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
		s.hub.PublishUser(ownerID, "storage.updated", map[string]any{})
	}
	return file, nil
}

// GetFile returns metadata for an active file.
func (s *FileService) GetFile(ctx context.Context, ownerID, fileID string) (domain.File, error) {
	f, err := s.files.GetByID(ctx, ownerID, fileID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.File{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Archivo no encontrado.")
		}
		return domain.File{}, err
	}
	return f, nil
}

// ListFiles lists active files with filtering and pagination.
func (s *FileService) ListFiles(ctx context.Context, ownerID string, filter repository.FileListFilter) ([]domain.File, int, error) {
	return s.files.List(ctx, ownerID, filter)
}

// UpdateFile renames and/or moves a file atomically inside a Writer transaction.
// When the filename extension changes, recalculates mime_type, is_plain_text, is_previewable,
// and FTS5 content OUTSIDE any SQLite Writer transaction (avoiding SQLITE_BUSY during large
// blob UTF-8 validation), then verifies blob_id/version atomically on commit.
func (s *FileService) UpdateFile(ctx context.Context, ownerID, fileID string, in UpdateFileInput) (domain.File, error) {
	var cleanName *string
	if in.Name != nil {
		clean, err := storage.ValidateItemName(*in.Name)
		if err != nil {
			return domain.File{}, err
		}
		cleanName = &clean
	}

	var (
		res repository.FileMetadataUpdateResult
		err error
	)
	const maxReclassifyRetries = 3
	for attempt := 0; attempt < maxReclassifyRetries; attempt++ {
		var precomputed *repository.PrecomputedFileClassification
		if cleanName != nil {
			cur, gerr := s.files.GetByID(ctx, ownerID, fileID)
			if gerr != nil {
				if errors.Is(gerr, sql.ErrNoRows) {
					return domain.File{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Archivo no encontrado.")
				}
				return domain.File{}, gerr
			}
			oldExt := strings.ToLower(filepath.Ext(cur.Name))
			newExt := strings.ToLower(filepath.Ext(*cleanName))
			if oldExt != newExt {
				precomputed, err = s.reclassifyFileOutsideTx(cur, *cleanName)
				if err != nil {
					return domain.File{}, err
				}
			}
		}

		res, err = s.files.UpdateMetadataWithIndex(ctx, repository.FileMetadataUpdateParams{
			ID:          fileID,
			OwnerID:     ownerID,
			Name:        cleanName,
			FolderID:    in.FolderID,
			MoveToRoot:  in.MoveToRoot,
			UpdatedAt:   s.nowFn().UTC(),
			Precomputed: precomputed,
		})
		if errors.Is(err, repository.ErrFileReclassificationStale) {
			if attempt == maxReclassifyRetries-1 {
				return domain.File{}, domain.NewError(
					http.StatusConflict,
					domain.ErrCodeConflictModified,
					"El archivo fue modificado concurrentemente al cambiar su extensión. Inténtalo de nuevo.",
				)
			}
			continue
		}
		break
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.File{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Archivo no encontrado.")
		}
		return domain.File{}, err
	}

	updated := res.Updated
	if res.ExtChanged {
		s.enqueueThumbnail(updated)
	}
	if s.hub != nil {
		s.hub.PublishUser(ownerID, "file.updated", attachOriginClientID(ctx, map[string]any{
			"file_id":           updated.ID,
			"folder_id":         updated.FolderID,
			"version":           updated.Version,
			"item":              updated,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
		oldCategory := classifyStorageCategory(res.Previous.Name, res.Previous.MimeType, res.Previous.IsPlainText)
		newCategory := classifyStorageCategory(updated.Name, updated.MimeType, updated.IsPlainText)
		if res.ExtChanged && (newCategory != oldCategory || res.Previous.HasThumbnail) {
			s.hub.PublishUser(ownerID, "storage.updated", map[string]any{})
		}
	}
	return updated, nil
}

func (s *FileService) reclassifyFileOutsideTx(cur domain.File, newName string) (*repository.PrecomputedFileClassification, error) {
	bf, oerr := s.blobs.Open(cur.BlobID)
	if oerr != nil {
		return nil, oerr
	}
	sample := make([]byte, 8*1024)
	sampleLen, readErr := io.ReadFull(bf, sample)
	closeErr := bf.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	sample = sample[:sampleLen]
	isComplete := cur.SizeBytes <= int64(sampleLen)
	mimeType, isPlain := storage.DetectMIMEAndPlainText(newName, sample, isComplete)

	body := ""
	if isPlain {
		if cur.SizeBytes <= s.maxTextEditBytes {
			fullData, rerr := s.blobs.ReadAll(cur.BlobID, s.maxTextEditBytes)
			if rerr != nil {
				return nil, rerr
			}
			if verr := storage.ValidatePlainTextPayload(newName, fullData); verr != nil {
				isPlain = false
			} else {
				body = string(fullData)
			}
		} else {
			validUTF8, verr := s.blobs.IsValidUTF8Stream(cur.BlobID)
			if verr != nil {
				return nil, verr
			}
			if !validUTF8 {
				isPlain = false
			}
		}
	}
	return &repository.PrecomputedFileClassification{
		ExpectedBlobID:  cur.BlobID,
		ExpectedVersion: cur.Version,
		MimeType:        mimeType,
		IsPlainText:     isPlain,
		IndexBody:       body,
	}, nil
}

// CopyFile creates a deduplicated copy of a file with atomic collision auto-renaming.
func (s *FileService) CopyFile(ctx context.Context, ownerID, fileID string, targetFolderID *string, hasTarget bool) (domain.File, error) {
	src, err := s.files.GetByID(ctx, ownerID, fileID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.File{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Archivo no encontrado.")
		}
		return domain.File{}, err
	}

	destFolder := src.FolderID
	if hasTarget {
		destFolder = targetFolderID
	}
	if destFolder != nil {
		if _, err := s.folders.GetByID(ctx, ownerID, *destFolder); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.File{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta destino no encontrada.")
			}
			return domain.File{}, err
		}
	}

	// Read plain-text body for indexing outside the global blob lifecycle lock.
	indexBody := ""
	if src.IsPlainText && src.SizeBytes <= s.maxTextEditBytes {
		data, rerr := s.blobs.ReadAll(src.BlobID, s.maxTextEditBytes)
		if rerr != nil {
			return domain.File{}, rerr
		}
		indexBody = string(data)
	}

	now := s.nowFn().UTC()
	clone := domain.File{
		ID:            uuid.NewString(),
		OwnerID:       ownerID,
		FolderID:      destFolder,
		BlobID:        src.BlobID,
		MimeType:      src.MimeType,
		SizeBytes:     src.SizeBytes,
		SHA256:        src.SHA256,
		IsPlainText:   src.IsPlainText,
		IsPreviewable: src.IsPreviewable,
		Version:       1,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	s.blobs.Lock()
	if !s.blobs.Exists(src.BlobID) {
		s.blobs.Unlock()
		return domain.File{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Contenido de archivo no encontrado.")
	}

	var createErr error
	for attempt := 0; attempt <= 500; attempt++ {
		copyName := src.Name
		if attempt > 0 {
			copyName = repository.FormatNameCollision(src.Name, "copia", attempt, true)
		}
		clone.Name = copyName
		clone.NameNormalized = textnorm.Normalize(copyName)

		createErr = s.files.CreateWithIndex(ctx, clone, indexBody)
		if createErr == nil {
			break
		}
		if !isNameConflictErr(createErr) {
			s.blobs.Unlock()
			return domain.File{}, createErr
		}
	}
	s.blobs.Unlock()

	if createErr != nil {
		return domain.File{}, domain.NewError(http.StatusConflict, domain.ErrCodeNameConflict, "Demasiadas copias con el mismo nombre en esta carpeta.")
	}

	s.enqueueThumbnail(clone)
	if s.hub != nil {
		s.hub.PublishUser(ownerID, "file.created", attachOriginClientID(ctx, map[string]any{
			"file_id":           clone.ID,
			"folder_id":         clone.FolderID,
			"version":           clone.Version,
			"item":              clone,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
	}
	return clone, nil
}

// GetTextContent reads the UTF-8 content of an editable plain-text file.
// Strictly rejects binary files with 415 BINARY_FILE_NOT_EDITABLE.
func (s *FileService) GetTextContent(ctx context.Context, ownerID, fileID string) (domain.File, string, error) {
	f, err := s.GetFile(ctx, ownerID, fileID)
	if err != nil {
		return domain.File{}, "", err
	}
	if !f.IsPlainText {
		return domain.File{}, "", domain.NewError(
			http.StatusUnsupportedMediaType,
			domain.ErrCodeBinaryFileNotEditable,
			"Los archivos binarios no pueden abrirse en el editor de texto.",
		)
	}
	if f.SizeBytes > s.maxTextEditBytes {
		return domain.File{}, "", domain.NewError(
			http.StatusRequestEntityTooLarge,
			domain.ErrCodePayloadTooLarge,
			"El archivo excede el tamaño máximo editable en línea.",
		)
	}

	data, err := s.blobs.ReadAll(f.BlobID, s.maxTextEditBytes)
	if err != nil {
		return domain.File{}, "", err
	}
	return f, string(data), nil
}

// UpdateTextContent replaces the content of an editable plain-text file atomically and re-indexes FTS5.
func (s *FileService) UpdateTextContent(ctx context.Context, ownerID, fileID, content string, expectedUpdatedAt *time.Time) (domain.File, error) {
	return s.UpdateTextContentVersioned(ctx, ownerID, fileID, content, nil, expectedUpdatedAt)
}

// UpdateTextContentVersioned replaces the content of an editable plain-text file atomically
// enforcing integer expectedVersion (and/or expectedUpdatedAt) optimistic locking.
func (s *FileService) UpdateTextContentVersioned(
	ctx context.Context,
	ownerID, fileID, content string,
	expectedVersion *int,
	expectedUpdatedAt *time.Time,
) (domain.File, error) {
	f, err := s.GetFile(ctx, ownerID, fileID)
	if err != nil {
		return domain.File{}, err
	}
	if !f.IsPlainText {
		return domain.File{}, domain.NewError(
			http.StatusUnsupportedMediaType,
			domain.ErrCodeBinaryFileNotEditable,
			"Los archivos binarios no pueden ser modificados en el editor de texto.",
		)
	}

	rawBytes := []byte(content)
	if int64(len(rawBytes)) > s.maxTextEditBytes {
		return domain.File{}, domain.NewError(
			http.StatusRequestEntityTooLarge,
			domain.ErrCodePayloadTooLarge,
			"El documento excede el tamaño máximo editable.",
		)
	}
	if err := storage.ValidatePlainTextPayload(f.Name, rawBytes); err != nil {
		return domain.File{}, err
	}

	staged, err := s.blobs.StageBytes(rawBytes, s.maxTextEditBytes)
	if err != nil {
		return domain.File{}, err
	}
	defer staged.Discard()

	s.blobs.Lock()

	curFile, ferr := s.files.GetByID(ctx, ownerID, fileID)
	if ferr != nil {
		s.blobs.Unlock()
		if errors.Is(ferr, sql.ErrNoRows) {
			return domain.File{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Archivo no encontrado.")
		}
		return domain.File{}, ferr
	}
	if !curFile.IsPlainText {
		s.blobs.Unlock()
		return domain.File{}, domain.NewError(
			http.StatusUnsupportedMediaType,
			domain.ErrCodeBinaryFileNotEditable,
			"Los archivos binarios no pueden ser modificados en el editor de texto.",
		)
	}

	var reclaimableBytes int64
	if curFile.BlobID != "" && curFile.BlobID != staged.SHA256 {
		if refs, rerr := s.files.CountBlobReferences(ctx, curFile.BlobID); rerr == nil && refs == 1 {
			if sz, ok := s.blobs.StatSize(curFile.BlobID); ok {
				reclaimableBytes = sz
			}
		}
	}

	newBlobID, err := s.resolveOrCommitStagedBlob(ctx, staged, reclaimableBytes)
	if err != nil {
		s.blobs.Unlock()
		return domain.File{}, err
	}

	updated, oldBlobID, err := s.files.UpdateContentWithIndex(
		ctx,
		ownerID,
		fileID,
		newBlobID,
		staged.SizeBytes,
		staged.SHA256,
		s.nowFn().UTC(),
		expectedVersion,
		expectedUpdatedAt,
		content,
	)
	if err != nil {
		s.deleteBlobIfUnreferenced(ctx, newBlobID)
		s.blobs.Unlock()
		if errors.Is(err, sql.ErrNoRows) {
			return domain.File{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Archivo no encontrado.")
		}
		return domain.File{}, err
	}

	// Only delete the old physical blob if no other files still reference it.
	if oldBlobID != newBlobID {
		s.deleteBlobIfUnreferenced(ctx, oldBlobID)
	}
	s.blobs.Unlock()

	s.enqueueThumbnail(updated)
	if s.hub != nil {
		s.hub.PublishUser(ownerID, "file.updated", attachOriginClientID(ctx, map[string]any{
			"file_id":           updated.ID,
			"folder_id":         updated.FolderID,
			"version":           updated.Version,
			"item":              updated,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
		s.hub.PublishUser(ownerID, "storage.updated", map[string]any{})
	}
	return updated, nil
}

// OpenFileBlob opens the underlying physical blob for streaming download or preview.
func (s *FileService) OpenFileBlob(ctx context.Context, ownerID, fileID string) (domain.File, *os.File, error) {
	f, err := s.GetFile(ctx, ownerID, fileID)
	if err != nil {
		return domain.File{}, nil, err
	}
	blobFile, err := s.blobs.Open(f.BlobID)
	if err != nil {
		return domain.File{}, nil, err
	}
	return f, blobFile, nil
}

// OpenTrashedFileBlob opens a soft-deleted file's blob for authenticated read-only Trash preview.
func (s *FileService) OpenTrashedFileBlob(ctx context.Context, ownerID, fileID string) (domain.File, *os.File, error) {
	f, err := s.files.GetTrashedByID(ctx, ownerID, fileID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.File{}, nil, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Archivo no encontrado en la papelera.")
		}
		return domain.File{}, nil, err
	}
	blobFile, err := s.blobs.Open(f.BlobID)
	if err != nil {
		return domain.File{}, nil, err
	}
	return f, blobFile, nil
}

// GetTrashedTextContent reads a soft-deleted plain-text file's content for read-only Trash preview.
func (s *FileService) GetTrashedTextContent(ctx context.Context, ownerID, fileID string) (domain.File, string, error) {
	f, err := s.files.GetTrashedByID(ctx, ownerID, fileID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.File{}, "", domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Archivo no encontrado en la papelera.")
		}
		return domain.File{}, "", err
	}
	if !f.IsPlainText {
		return domain.File{}, "", domain.NewError(
			http.StatusUnsupportedMediaType,
			domain.ErrCodeBinaryFileNotEditable,
			"Los archivos binarios no pueden abrirse como texto plano.",
		)
	}
	if f.SizeBytes > s.maxTextEditBytes {
		return domain.File{}, "", domain.NewError(
			http.StatusRequestEntityTooLarge,
			domain.ErrCodePayloadTooLarge,
			"El archivo excede el tamaño máximo previsualizable como texto.",
		)
	}
	data, err := s.blobs.ReadAll(f.BlobID, s.maxTextEditBytes)
	if err != nil {
		return domain.File{}, "", err
	}
	return f, string(data), nil
}

// ZipEntry represents a single entry inside a ZIP archive listing.
type ZipEntry struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	IsDir     bool   `json:"is_dir"`
}

// ZipEntriesResult is returned by ListZipEntries for read-only ZIP archive inspection.
type ZipEntriesResult struct {
	Entries      []ZipEntry `json:"entries"`
	Truncated    bool       `json:"truncated"`
	TotalEntries int        `json:"total_entries"`
}

const maxZipPreviewEntries = 1000

// ListZipEntries reads the central directory of an active owned ZIP file
// without extracting any entry payload to disk or RAM, capped at 1000 entries.
func (s *FileService) ListZipEntries(ctx context.Context, ownerID, fileID string) (ZipEntriesResult, error) {
	f, err := s.files.GetByID(ctx, ownerID, fileID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ZipEntriesResult{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Archivo no encontrado.")
		}
		return ZipEntriesResult{}, err
	}
	return s.listZipEntriesForFile(f)
}

// ListTrashedZipEntries reads the central directory of a soft-deleted owned ZIP file in Trash
// without extracting any entry payload to disk or RAM, capped at 1000 entries.
func (s *FileService) ListTrashedZipEntries(ctx context.Context, ownerID, fileID string) (ZipEntriesResult, error) {
	f, err := s.files.GetTrashedByID(ctx, ownerID, fileID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ZipEntriesResult{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Archivo no encontrado en la papelera.")
		}
		return ZipEntriesResult{}, err
	}
	return s.listZipEntriesForFile(f)
}

func (s *FileService) listZipEntriesForFile(f domain.File) (ZipEntriesResult, error) {

	ext := strings.ToLower(filepath.Ext(f.Name))
	mimeBase := strings.ToLower(strings.TrimSpace(strings.Split(f.MimeType, ";")[0]))
	if ext != ".zip" && mimeBase != "application/zip" && mimeBase != "application/x-zip-compressed" {
		return ZipEntriesResult{}, domain.NewError(
			http.StatusUnsupportedMediaType,
			domain.ErrCodePreviewNotSupported,
			"El archivo no es un paquete ZIP compatible para inspección.",
		)
	}

	blobFile, err := s.blobs.Open(f.BlobID)
	if err != nil {
		return ZipEntriesResult{}, err
	}
	defer blobFile.Close()

	info, err := blobFile.Stat()
	if err != nil {
		return ZipEntriesResult{}, domain.WrapError(http.StatusInternalServerError, domain.ErrCodeInternalError, "No se pudo leer el archivo ZIP.", err)
	}

	zr, err := zip.NewReader(blobFile, info.Size())
	if err != nil {
		return ZipEntriesResult{}, domain.NewError(
			http.StatusUnsupportedMediaType,
			domain.ErrCodePreviewNotSupported,
			"El archivo no contiene una estructura ZIP válida.",
		)
	}

	total := len(zr.File)
	limit := total
	truncated := false
	if limit > maxZipPreviewEntries {
		limit = maxZipPreviewEntries
		truncated = true
	}

	entries := make([]ZipEntry, 0, limit)
	for i := 0; i < limit; i++ {
		zf := zr.File[i]
		isDir := zf.FileInfo().IsDir() || strings.HasSuffix(zf.Name, "/")
		entries = append(entries, ZipEntry{
			Name:      zf.Name,
			SizeBytes: int64(zf.UncompressedSize64),
			IsDir:     isDir,
		})
	}

	return ZipEntriesResult{
		Entries:      entries,
		Truncated:    truncated,
		TotalEntries: total,
	}, nil
}

// DeleteFile soft-deletes a file into the Trash, removes it from FTS5,
// revokes any active public share links for that file atomically within the same Writer tx,
// and notifies SSE listeners after commit.
func (s *FileService) DeleteFile(ctx context.Context, ownerID, fileID string) error {
	now := s.nowFn().UTC()
	revokedTokens, err := s.files.SoftDelete(ctx, ownerID, fileID, now)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Archivo no encontrado.")
	}
	if err != nil {
		return err
	}

	if s.hub != nil {
		if len(revokedTokens) > 0 {
			s.hub.PublishShareRevoked(revokedTokens...)
		}
		s.hub.PublishUser(ownerID, "file.deleted", attachOriginClientID(ctx, map[string]any{
			"file_id":           fileID,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
	}
	return nil
}

func isNameConflictErr(err error) bool {
	var appErr *domain.AppError
	return errors.As(err, &appErr) && appErr.Code == domain.ErrCodeNameConflict
}
