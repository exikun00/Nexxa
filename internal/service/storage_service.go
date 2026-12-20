package service

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/storage"
)

// FileQuotaStats describes physical storage consumption for uploaded files (active + trash).
type FileQuotaStats struct {
	MaxBytes        int64   `json:"max_bytes"`
	UsedBytes       int64   `json:"used_bytes"`
	RemainingBytes  int64   `json:"remaining_bytes"`
	UsagePercent    float64 `json:"usage_percent"`
	OverQuota       bool    `json:"over_quota"`
	UploadsDisabled bool    `json:"uploads_disabled"`
	MissingBlobs    int     `json:"missing_blobs,omitempty"`
}

// StorageCategoryBreakdown sums deterministically to FileQuotaStats.UsedBytes.
type StorageCategoryBreakdown struct {
	ImagesBytes int64 `json:"images_bytes"`
	VideosBytes int64 `json:"videos_bytes"`
	TextBytes   int64 `json:"text_bytes"`
	OtherBytes  int64 `json:"other_bytes"`
}

// ThumbnailQuotaStats describes thumbnail cache consumption and the 90% threshold.
type ThumbnailQuotaStats struct {
	MaxBytes         int64 `json:"max_bytes"`
	UsedBytes        int64 `json:"used_bytes"`
	RemainingBytes   int64 `json:"remaining_bytes"`
	ThresholdPercent int   `json:"threshold_percent"`
	ThresholdReached bool  `json:"threshold_reached"`
	Disabled         bool  `json:"disabled"`
}

// StorageStats is the response payload for GET /api/v1/storage/stats.
type StorageStats struct {
	Files      FileQuotaStats           `json:"files"`
	Categories StorageCategoryBreakdown `json:"categories"`
	Thumbnails ThumbnailQuotaStats      `json:"thumbnails"`
}

// ThumbnailStatsProvider allows a thumbnail manager to supply live thumbnail usage statistics.
type ThumbnailStatsProvider interface {
	Stats() ThumbnailQuotaStats
}

// StorageService calculates physical blob usage, category breakdowns, and enforces upload quotas.
type StorageService struct {
	files             *repository.FileRepository
	blobs             *storage.BlobStore
	maxStorageBytes   int64
	maxThumbnailBytes int64
	mu                sync.RWMutex
	thumbProvider     ThumbnailStatsProvider
}

// NewStorageService creates a StorageService enforcing maxStorageBytes for uploaded blobs.
func NewStorageService(
	files *repository.FileRepository,
	blobs *storage.BlobStore,
	maxStorageBytes int64,
	maxThumbnailBytes int64,
) *StorageService {
	if maxStorageBytes < 0 {
		maxStorageBytes = 0
	}
	if maxThumbnailBytes < 0 {
		maxThumbnailBytes = 0
	}
	return &StorageService{
		files:             files,
		blobs:             blobs,
		maxStorageBytes:   maxStorageBytes,
		maxThumbnailBytes: maxThumbnailBytes,
	}
}

// SetThumbnailStatsProvider attaches an optional live thumbnail stats provider.
func (s *StorageService) SetThumbnailStatsProvider(provider ThumbnailStatsProvider) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.thumbProvider = provider
	s.mu.Unlock()
}

// MaxStorageBytes returns the configured storage cap for uploaded blobs in bytes.
func (s *StorageService) MaxStorageBytes() int64 {
	if s == nil {
		return 0
	}
	return s.maxStorageBytes
}

// GetStats computes real physical storage usage across all active and trashed files (deduplicated by CAS blob_id),
// along with the exact 4-category breakdown and thumbnail stats.
func (s *StorageService) GetStats(ctx context.Context) (StorageStats, error) {
	records, err := s.files.ListUniqueBlobsForQuota(ctx)
	if err != nil {
		return StorageStats{}, err
	}

	var (
		usedBytes    int64
		missingBlobs int
		categories   StorageCategoryBreakdown
	)

	for _, rec := range records {
		size := rec.SizeBytes
		if s.blobs != nil {
			if physSize, ok := s.blobs.StatSize(rec.BlobID); ok {
				size = physSize
			} else {
				slog.Error("missing_physical_blob_in_quota_scan", "blob_id", rec.BlobID, "name", rec.Name)
				missingBlobs++
				size = 0
			}
		}
		if size < 0 {
			size = 0
		}
		usedBytes += size
		switch classifyStorageCategory(rec.Name, rec.MimeType, rec.IsPlainText) {
		case storageCategoryImages:
			categories.ImagesBytes += size
		case storageCategoryVideos:
			categories.VideosBytes += size
		case storageCategoryText:
			categories.TextBytes += size
		default:
			categories.OtherBytes += size
		}
	}

	remaining := s.maxStorageBytes - usedBytes
	if remaining < 0 {
		remaining = 0
	}

	var usagePercent float64
	if s.maxStorageBytes == 0 {
		if usedBytes > 0 {
			usagePercent = 100.0
		}
	} else {
		usagePercent = math.Round((float64(usedBytes)/float64(s.maxStorageBytes))*1000) / 10
	}

	fileStats := FileQuotaStats{
		MaxBytes:        s.maxStorageBytes,
		UsedBytes:       usedBytes,
		RemainingBytes:  remaining,
		UsagePercent:    usagePercent,
		OverQuota:       usedBytes > s.maxStorageBytes,
		UploadsDisabled: s.maxStorageBytes == 0,
		MissingBlobs:    missingBlobs,
	}

	s.mu.RLock()
	provider := s.thumbProvider
	s.mu.RUnlock()

	var thumbStats ThumbnailQuotaStats
	if provider != nil {
		thumbStats = provider.Stats()
	} else {
		thumbStats = ThumbnailQuotaStats{
			MaxBytes:         s.maxThumbnailBytes,
			UsedBytes:        0,
			RemainingBytes:   s.maxThumbnailBytes,
			ThresholdPercent: 90,
			ThresholdReached: false,
			Disabled:         s.maxThumbnailBytes == 0,
		}
	}

	return StorageStats{
		Files:      fileStats,
		Categories: categories,
		Thumbnails: thumbStats,
	}, nil
}

// CheckOnStartup reconciles current physical usage against the configured limit and logs a warning
// if the storage quota is currently exceeded.
func (s *StorageService) CheckOnStartup(ctx context.Context, logger *slog.Logger) (StorageStats, error) {
	if logger == nil {
		logger = slog.Default()
	}
	stats, err := s.GetStats(ctx)
	if err != nil {
		return StorageStats{}, err
	}

	if stats.Files.OverQuota {
		logger.Warn("storage quota exceeded on startup",
			"used_bytes", stats.Files.UsedBytes,
			"max_bytes", stats.Files.MaxBytes,
			"over_by_bytes", stats.Files.UsedBytes-stats.Files.MaxBytes,
		)
	} else if stats.Files.UploadsDisabled {
		logger.Info("file uploads disabled by storage quota configuration",
			"max_bytes", 0,
			"used_bytes", stats.Files.UsedBytes,
		)
	} else {
		logger.Info("storage quota verified",
			"used_bytes", stats.Files.UsedBytes,
			"max_bytes", stats.Files.MaxBytes,
			"remaining_bytes", stats.Files.RemainingBytes,
		)
	}
	return stats, nil
}

// PreCheckUpload performs a fast quota check before streaming an upload to disk.
// Rejects immediately when uploads are disabled (max == 0), storage is already over quota,
// or estimatedPayloadBytes mathematically cannot fit even with deduplication.
func (s *StorageService) PreCheckUpload(ctx context.Context, estimatedPayloadBytes int64) error {
	if s == nil {
		return nil
	}
	if s.maxStorageBytes == 0 {
		return storageUploadsDisabledError()
	}

	stats, err := s.GetStats(ctx)
	if err != nil {
		return err
	}
	if stats.Files.OverQuota {
		return storageQuotaExceededError()
	}

	if estimatedPayloadBytes > 0 &&
		estimatedPayloadBytes > stats.Files.UsedBytes &&
		stats.Files.UsedBytes+estimatedPayloadBytes > s.maxStorageBytes {
		return storageQuotaExceededError()
	}
	return nil
}

// CheckCommitQuota enforces the exact atomic storage limit right before CommitCAS().
// Caller MUST hold blobs.Lock() to prevent concurrent race conditions.
// When deduplicated is true (0 additional physical bytes), commits are allowed as long as used <= max.
// reclaimableBytes accounts for an existing blob that will become unreferenced after an in-place edit.
func (s *StorageService) CheckCommitQuota(ctx context.Context, incomingBytes int64, deduplicated bool, reclaimableBytes int64) error {
	if s == nil {
		return nil
	}
	if s.maxStorageBytes == 0 {
		return storageUploadsDisabledError()
	}

	stats, err := s.GetStats(ctx)
	if err != nil {
		return err
	}
	if stats.Files.OverQuota {
		return storageQuotaExceededError()
	}
	if deduplicated {
		return nil
	}

	effectiveUsed := stats.Files.UsedBytes - reclaimableBytes
	if effectiveUsed < 0 {
		effectiveUsed = 0
	}
	if effectiveUsed+incomingBytes > s.maxStorageBytes {
		return storageQuotaExceededError()
	}
	return nil
}

func storageUploadsDisabledError() error {
	return domain.NewError(
		http.StatusInsufficientStorage,
		domain.ErrCodeStorageQuotaExceeded,
		"Las subidas de archivos están deshabilitadas por la cuota de almacenamiento configurada.",
	)
}

func storageQuotaExceededError() error {
	return domain.NewError(
		http.StatusInsufficientStorage,
		domain.ErrCodeStorageQuotaExceeded,
		"No hay espacio disponible suficiente para guardar este archivo.",
	)
}

type storageCategory int

const (
	storageCategoryOther storageCategory = iota
	storageCategoryImages
	storageCategoryVideos
	storageCategoryText
)

var imageExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
	".avif": true, ".bmp": true, ".ico": true, ".tif": true, ".tiff": true,
	".heic": true, ".heif": true, ".svg": true, ".psd": true, ".raw": true,
	".cr2": true, ".nef": true, ".arw": true, ".dng": true,
}

var videoExtensions = map[string]bool{
	".mp4": true, ".mkv": true, ".avi": true, ".mov": true, ".webm": true,
	".wmv": true, ".m4v": true, ".flv": true, ".ogv": true, ".mpeg": true,
	".mpg": true, ".3gp": true, ".m2ts": true,
}

var textExtensions = map[string]bool{
	".txt": true, ".md": true, ".markdown": true, ".json": true, ".yaml": true,
	".yml": true, ".toml": true, ".xml": true, ".html": true, ".htm": true,
	".css": true, ".csv": true, ".tsv": true, ".sql": true, ".js": true,
	".mjs": true, ".cjs": true, ".jsx": true, ".ts": true, ".tsx": true,
	".go": true, ".py": true, ".rs": true, ".java": true, ".kt": true,
	".kts": true, ".c": true, ".h": true, ".cpp": true, ".hpp": true,
	".sh": true, ".bash": true, ".zsh": true, ".ini": true, ".cfg": true,
	".conf": true, ".env": true, ".log": true, ".dockerfile": true,
	".gitignore": true, ".rtf": true, ".tex": true, ".rb": true, ".php": true,
	".swift": true, ".cs": true, ".vue": true, ".svelte": true,
}

func classifyStorageCategory(name, mimeType string, isPlainText bool) storageCategory {
	mimeBase := strings.ToLower(strings.TrimSpace(mimeType))
	if idx := strings.IndexByte(mimeBase, ';'); idx != -1 {
		mimeBase = strings.TrimSpace(mimeBase[:idx])
	}
	ext := strings.ToLower(filepath.Ext(name))

	if strings.HasPrefix(mimeBase, "image/") || imageExtensions[ext] {
		return storageCategoryImages
	}
	if strings.HasPrefix(mimeBase, "video/") || videoExtensions[ext] {
		return storageCategoryVideos
	}
	if isPlainText || strings.HasPrefix(mimeBase, "text/") || textExtensions[ext] {
		return storageCategoryText
	}
	switch mimeBase {
	case "application/json", "application/xml", "application/yaml", "application/x-yaml",
		"application/toml", "application/javascript", "application/sql", "application/x-sh",
		"application/xhtml+xml":
		return storageCategoryText
	}
	return storageCategoryOther
}
