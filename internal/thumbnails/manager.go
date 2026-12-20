package thumbnails

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/service"
	"github.com/exikun00/Nexxa/internal/storage"
)

const (
	thumbnailThresholdPercent = 90
	defaultWorkerQueueSize    = 512
)

// Manager manages persistent thumbnail storage, strict 90% quota enforcement,
// startup reconciliation, background worker scheduling, and HTTP serving.
type Manager struct {
	db             *database.DB
	blobs          *storage.BlobStore
	baseDir        string
	maxBytes       int64
	thresholdBytes int64
	disabled       bool
	caps           Capabilities
	generator      *Generator
	logger         *slog.Logger
	nowFn          func() time.Time

	mu              sync.Mutex
	usedBytes       int64
	clearGeneration uint64
	callbacks       Callbacks

	workerMu       sync.Mutex
	workerCtx      context.Context
	cancelFn       context.CancelFunc
	started        bool
	stopped        bool
	backfillActive bool
	queue          chan string
	pending   map[string]domain.File
	inFlight  map[string]bool
	rerun     map[string]domain.File
	idleCond  *sync.Cond
	workerWG  sync.WaitGroup
}

// NewManager creates a ThumbnailManager rooted at baseDir with maxBytes cap.
func NewManager(
	db *database.DB,
	blobs *storage.BlobStore,
	baseDir string,
	maxBytes int64,
	logger *slog.Logger,
) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	if maxBytes < 0 {
		maxBytes = 0
	}
	caps := DetectCapabilities()
	m := &Manager{
		db:             db,
		blobs:          blobs,
		baseDir:        baseDir,
		maxBytes:       maxBytes,
		thresholdBytes: int64(float64(maxBytes) * 0.90),
		disabled:       maxBytes == 0,
		caps:           caps,
		generator:      NewGenerator(blobs, baseDir, caps),
		logger:         logger,
		nowFn:          time.Now,
		queue:          make(chan string, defaultWorkerQueueSize),
		pending:        make(map[string]domain.File),
		inFlight:       make(map[string]bool),
		rerun:          make(map[string]domain.File),
	}
	m.idleCond = sync.NewCond(&m.workerMu)
	return m
}

// SetCallbacks installs optional real-time hooks for thumbnail readiness and manual clearing.
func (m *Manager) SetCallbacks(cb Callbacks) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.callbacks = cb
	m.mu.Unlock()
}

// Capabilities returns the detected thumbnail generator capabilities.
func (m *Manager) Capabilities() Capabilities {
	if m == nil {
		return Capabilities{}
	}
	return m.caps
}

// Stats implements service.ThumbnailStatsProvider with live reconciled disk usage.
func (m *Manager) Stats() service.ThumbnailQuotaStats {
	if m == nil {
		return service.ThumbnailQuotaStats{ThresholdPercent: thumbnailThresholdPercent, Disabled: true}
	}
	m.mu.Lock()
	used := m.usedBytes
	m.mu.Unlock()

	remaining := m.maxBytes - used
	if remaining < 0 {
		remaining = 0
	}
	return service.ThumbnailQuotaStats{
		MaxBytes:         m.maxBytes,
		UsedBytes:        used,
		RemainingBytes:   remaining,
		ThresholdPercent: thumbnailThresholdPercent,
		ThresholdReached: !m.disabled && used >= m.thresholdBytes,
		Disabled:         m.disabled,
	}
}

type readyThumbEntry struct {
	fileID  string
	relPath string
	size    int64
}

// ReconcileOnStartup scans <data_dir>/thumbnails/ against SQLite, deletes orphan files and stale rows,
// removes all thumbnails when disabled (maxBytes == 0), and evicts largest-to-smallest when over 90%.
func (m *Manager) ReconcileOnStartup(ctx context.Context) error {
	if m == nil {
		return nil
	}
	if err := os.MkdirAll(m.baseDir, 0o700); err != nil {
		return fmt.Errorf("create thumbnails dir %q: %w", m.baseDir, err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// Remove any abandoned .tmp-* files from previous runs.
	_ = m.cleanupTempFilesLocked()

	if m.disabled {
		if err := m.wipeDiskLocked(); err != nil {
			return fmt.Errorf("wipe thumbnails when disabled: %w", err)
		}
		if _, err := m.db.Writer().ExecContext(ctx, `DELETE FROM file_thumbnails`); err != nil {
			return fmt.Errorf("clear file_thumbnails table when disabled: %w", err)
		}
		m.usedBytes = 0
		m.logger.Info("thumbnails disabled by configuration",
			"max_bytes", 0,
			"images", "disabled",
			"text", "disabled",
			"video", "disabled",
			"pdf", "disabled",
		)
		return nil
	}

	// 1. Scan all physical files under baseDir.
	diskFiles := make(map[string]int64)
	if err := filepath.WalkDir(m.baseDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != m.baseDir && strings.HasPrefix(d.Name(), ".tmp-") {
				_ = os.RemoveAll(path)
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".tmp-") {
			_ = os.Remove(path)
			return nil
		}
		rel, rerr := filepath.Rel(m.baseDir, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		diskFiles[rel] = info.Size()
		return nil
	}); err != nil {
		return fmt.Errorf("walk thumbnails dir: %w", err)
	}

	// 2. Load all DB rows and reconcile against files table and physical disk.
	rows, err := m.db.Reader().QueryContext(
		ctx,
		`SELECT ft.file_id, ft.status, ft.rel_path, ft.size_bytes,
		        CASE WHEN f.id IS NOT NULL THEN 1 ELSE 0 END
		 FROM file_thumbnails ft
		 LEFT JOIN files f ON f.id = ft.file_id`,
	)
	if err != nil {
		return fmt.Errorf("query file_thumbnails for reconciliation: %w", err)
	}

	type dbRow struct {
		fileID     string
		status     string
		relPath    string
		sizeBytes  int64
		fileExists bool
	}
	var allRows []dbRow
	for rows.Next() {
		var r dbRow
		var existsInt int
		if err := rows.Scan(&r.fileID, &r.status, &r.relPath, &r.sizeBytes, &existsInt); err != nil {
			rows.Close()
			return fmt.Errorf("scan file_thumbnails row: %w", err)
		}
		r.fileExists = existsInt == 1
		allRows = append(allRows, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	referencedDisk := make(map[string]bool)
	var validReady []readyThumbEntry
	var totalUsed int64

	for _, r := range allRows {
		if !r.fileExists {
			_, _ = m.db.Writer().ExecContext(ctx, `DELETE FROM file_thumbnails WHERE file_id = ?`, r.fileID)
			continue
		}
		if Status(r.status) != StatusReady {
			continue
		}
		rel := filepath.ToSlash(r.relPath)
		diskSize, onDisk := diskFiles[rel]
		if rel == "" || !onDisk {
			_, _ = m.db.Writer().ExecContext(ctx, `DELETE FROM file_thumbnails WHERE file_id = ?`, r.fileID)
			continue
		}
		referencedDisk[rel] = true
		if diskSize != r.sizeBytes {
			_, _ = m.db.Writer().ExecContext(ctx, `UPDATE file_thumbnails SET size_bytes = ? WHERE file_id = ?`, diskSize, r.fileID)
		}
		validReady = append(validReady, readyThumbEntry{
			fileID:  r.fileID,
			relPath: rel,
			size:    diskSize,
		})
		totalUsed += diskSize
	}

	// 3. Delete physical files in thumbnails/ not referenced by any valid ready DB row.
	orphanFilesRemoved := 0
	for rel := range diskFiles {
		if !referencedDisk[rel] {
			if full, ok := m.safeFullPath(rel); ok {
				if err := os.Remove(full); err == nil {
					orphanFilesRemoved++
				}
			}
		}
	}

	// 4. If limit was lowered below current usage, evict largest-to-smallest until <= 90%.
	evicted := 0
	if totalUsed > m.thresholdBytes {
		sort.Slice(validReady, func(i, j int) bool {
			if validReady[i].size != validReady[j].size {
				return validReady[i].size > validReady[j].size
			}
			return validReady[i].fileID < validReady[j].fileID
		})
		for _, entry := range validReady {
			if totalUsed <= m.thresholdBytes {
				break
			}
			if full, ok := m.safeFullPath(entry.relPath); ok {
				_ = os.Remove(full)
			}
			_, _ = m.db.Writer().ExecContext(ctx, `DELETE FROM file_thumbnails WHERE file_id = ?`, entry.fileID)
			totalUsed -= entry.size
			if totalUsed < 0 {
				totalUsed = 0
			}
			evicted++
		}
	}

	m.usedBytes = totalUsed
	m.logger.Info("thumbnail manager ready",
		"images", "go",
		"text", "go",
		"video", m.caps.VideoMode(),
		"pdf", m.caps.PDFMode(),
		"used_bytes", m.usedBytes,
		"max_bytes", m.maxBytes,
		"threshold_bytes", m.thresholdBytes,
		"orphans_removed", orphanFilesRemoved,
		"evicted_for_quota", evicted,
	)
	return nil
}

// ProcessFile generates and commits a thumbnail for file enforcing the strict 90% threshold.
func (m *Manager) ProcessFile(ctx context.Context, file domain.File) {
	if m == nil || m.disabled || file.ID == "" || len(file.ID) < 2 {
		return
	}
	if ctx.Err() != nil {
		return
	}

	// Fast pre-check under mutex before spending CPU/IO generating a thumbnail.
	m.mu.Lock()
	if m.disabled {
		m.mu.Unlock()
		return
	}
	prevSize, _, _, _ := m.loadExistingThumbLocked(ctx, file.ID)
	effectiveUsed := m.usedBytes - prevSize
	if effectiveUsed < 0 {
		effectiveUsed = 0
	}
	if effectiveUsed >= m.thresholdBytes {
		m.mu.Unlock()
		return
	}
	genEpoch := m.clearGeneration
	m.mu.Unlock()

	artifact, err := m.generator.Generate(ctx, file)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		status := StatusFailed
		if errors.Is(err, ErrUnsupported) {
			status = StatusUnsupported
		} else {
			m.logger.Debug("thumbnail generation failed", "file_id", file.ID, "name", file.Name, "error", err)
		}
		m.recordNonReadyStatus(ctx, file.OwnerID, file.ID, status, genEpoch)
		return
	}
	defer artifact.Discard()

	var (
		newVersion int
		now        time.Time
		onReady    func(userID, fileID string, version int, updatedAt time.Time)
	)

	m.mu.Lock()
	if m.disabled || m.clearGeneration != genEpoch {
		m.mu.Unlock()
		return
	}
	if !m.fileExistsLocked(ctx, file.ID) {
		m.mu.Unlock()
		return
	}

	prevSize, prevRelPath, prevVersion, _ := m.loadExistingThumbLocked(ctx, file.ID)
	effectiveUsed = m.usedBytes - prevSize
	if effectiveUsed < 0 {
		effectiveUsed = 0
	}
	// Strict 90% cutoff: block new generation when already at/above 90%,
	// but keep this thumbnail intact if effectiveUsed < 90% even when adding it crosses 90%.
	if effectiveUsed >= m.thresholdBytes {
		m.mu.Unlock()
		return
	}

	newVersion = prevVersion + 1
	if newVersion < 1 {
		newVersion = 1
	}

	shard := strings.ToLower(file.ID[:2])
	relPath := shard + "/" + file.ID + "_v" + strconv.Itoa(newVersion) + artifact.Ext
	fullPath, ok := m.safeFullPath(relPath)
	if !ok {
		m.mu.Unlock()
		return
	}
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
		m.mu.Unlock()
		m.logger.Warn("create thumbnail shard dir failed", "file_id", file.ID, "error", err)
		return
	}
	if err := os.Rename(artifact.TempPath, fullPath); err != nil {
		m.mu.Unlock()
		m.logger.Warn("atomic rename thumbnail failed", "file_id", file.ID, "error", err)
		return
	}
	artifact.TempPath = ""

	now = m.nowFn().UTC()

	if _, err := m.db.Writer().ExecContext(
		ctx,
		`INSERT INTO file_thumbnails (file_id, status, rel_path, mime_type, size_bytes, width, height, version, updated_at)
		 VALUES (?, 'ready', ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(file_id) DO UPDATE SET
		   status = 'ready',
		   rel_path = excluded.rel_path,
		   mime_type = excluded.mime_type,
		   size_bytes = excluded.size_bytes,
		   width = excluded.width,
		   height = excluded.height,
		   version = excluded.version,
		   updated_at = excluded.updated_at`,
		file.ID, relPath, artifact.MimeType, artifact.SizeBytes, artifact.Width, artifact.Height, newVersion, domain.FormatTime(now),
	); err != nil {
		_ = os.Remove(fullPath)
		m.mu.Unlock()
		m.logger.Warn("persist thumbnail metadata failed", "file_id", file.ID, "error", err)
		return
	}

	if prevRelPath != "" && prevRelPath != relPath {
		if oldFull, ok := m.safeFullPath(prevRelPath); ok {
			_ = os.Remove(oldFull)
		}
	}

	m.usedBytes = effectiveUsed + artifact.SizeBytes
	onReady = m.callbacks.OnThumbnailReady
	m.mu.Unlock()

	if onReady != nil {
		onReady(file.OwnerID, file.ID, newVersion, now)
	}
}

func (m *Manager) recordNonReadyStatus(ctx context.Context, ownerID, fileID string, status Status, genEpoch uint64) {
	var (
		removed   bool
		onRemoved func(userID, fileID string)
	)

	m.mu.Lock()
	if m.disabled || m.clearGeneration != genEpoch {
		m.mu.Unlock()
		return
	}
	if !m.fileExistsLocked(ctx, fileID) {
		m.mu.Unlock()
		return
	}
	prevSize, prevRelPath, prevVersion, _ := m.loadExistingThumbLocked(ctx, fileID)
	ver := prevVersion
	if ver < 1 {
		ver = 1
	}
	if _, err := m.db.Writer().ExecContext(
		ctx,
		`INSERT INTO file_thumbnails (file_id, status, rel_path, mime_type, size_bytes, width, height, version, updated_at)
		 VALUES (?, ?, '', '', 0, 0, 0, ?, ?)
		 ON CONFLICT(file_id) DO UPDATE SET
		   status = excluded.status,
		   rel_path = '',
		   mime_type = '',
		   size_bytes = 0,
		   width = 0,
		   height = 0,
		   updated_at = excluded.updated_at`,
		fileID, string(status), ver, domain.FormatTime(m.nowFn().UTC()),
	); err != nil {
		m.mu.Unlock()
		m.logger.Warn("persist non-ready thumbnail status failed", "file_id", fileID, "status", status, "error", err)
		return
	}
	if prevRelPath != "" {
		if oldFull, ok := m.safeFullPath(prevRelPath); ok {
			_ = os.Remove(oldFull)
		}
		m.usedBytes -= prevSize
		if m.usedBytes < 0 {
			m.usedBytes = 0
		}
		removed = true
		onRemoved = m.callbacks.OnThumbnailRemoved
	}
	m.mu.Unlock()

	if removed && onRemoved != nil {
		onRemoved(ownerID, fileID)
	}
}

// ClearAll cancels queued jobs, removes every thumbnail on disk and in SQLite, resets used_bytes to 0,
// and notifies OnThumbnailsCleared.
func (m *Manager) ClearAll(ctx context.Context, actorUserID string) error {
	if m == nil {
		return nil
	}

	// Discard any queued pending/rerun jobs so cleared thumbnails are not immediately recreated.
	m.drainQueuedJobs()

	m.mu.Lock()
	m.clearGeneration++
	if err := m.wipeDiskLocked(); err != nil {
		m.mu.Unlock()
		return fmt.Errorf("clear thumbnail files: %w", err)
	}
	if _, err := m.db.Writer().ExecContext(ctx, `DELETE FROM file_thumbnails`); err != nil {
		m.mu.Unlock()
		return fmt.Errorf("clear file_thumbnails rows: %w", err)
	}
	m.usedBytes = 0
	onCleared := m.callbacks.OnThumbnailsCleared
	m.mu.Unlock()

	if onCleared != nil {
		onCleared(actorUserID)
	}
	return nil
}

// DeleteForFiles implements service.ThumbnailCleaner for permanently purged files.
func (m *Manager) DeleteForFiles(ctx context.Context, fileIDs []string, relPaths []string) {
	if m == nil || (len(fileIDs) == 0 && len(relPaths) == 0) {
		return
	}

	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	// Remove queued work for purged files.
	m.workerMu.Lock()
	for _, id := range fileIDs {
		delete(m.pending, id)
		delete(m.rerun, id)
	}
	m.workerMu.Unlock()

	m.mu.Lock()
	defer m.mu.Unlock()

	candidates := make(map[string]struct{}, len(relPaths)+len(fileIDs)*3)
	for _, rel := range relPaths {
		if rel != "" {
			candidates[filepath.ToSlash(rel)] = struct{}{}
		}
	}
	for _, id := range fileIDs {
		if id == "" {
			continue
		}
		if _, rel, _, ok := m.loadExistingThumbLocked(cleanupCtx, id); ok && rel != "" {
			candidates[filepath.ToSlash(rel)] = struct{}{}
		}
		if len(id) >= 2 {
			shard := strings.ToLower(id[:2])
			for _, ext := range []string{".jpg", ".png", ".svg"} {
				candidates[shard+"/"+id+ext] = struct{}{}
			}
			if matches, gerr := filepath.Glob(filepath.Join(m.baseDir, shard, id+"_v*")); gerr == nil {
				for _, match := range matches {
					if rel, rerr := filepath.Rel(m.baseDir, match); rerr == nil {
						candidates[filepath.ToSlash(rel)] = struct{}{}
					}
				}
			}
		}
		_, _ = m.db.Writer().ExecContext(cleanupCtx, `DELETE FROM file_thumbnails WHERE file_id = ?`, id)
	}

	var freed int64
	for rel := range candidates {
		full, ok := m.safeFullPath(rel)
		if !ok {
			continue
		}
		info, err := os.Stat(full)
		if err != nil || info.IsDir() {
			continue
		}
		if err := os.Remove(full); err == nil {
			freed += info.Size()
		}
	}
	m.usedBytes -= freed
	if m.usedBytes < 0 {
		m.usedBytes = 0
	}
}

// OpenThumbnail opens a ready thumbnail for an active or trashed file owned by ownerID.
func (m *Manager) OpenThumbnail(ctx context.Context, ownerID, fileID string) (Content, error) {
	if m == nil || m.disabled {
		return Content{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Miniatura no disponible.")
	}

	var (
		relPath    string
		mimeType   string
		version    int
		updatedStr string
	)
	err := m.db.Reader().QueryRowContext(
		ctx,
		`SELECT ft.rel_path, ft.mime_type, ft.version, ft.updated_at
		 FROM file_thumbnails ft
		 JOIN files f ON f.id = ft.file_id
		 WHERE ft.file_id = ? AND f.owner_id = ? AND ft.status = 'ready'`,
		fileID, ownerID,
	).Scan(&relPath, &mimeType, &version, &updatedStr)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Content{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Miniatura no disponible.")
		}
		return Content{}, err
	}

	fullPath, ok := m.safeFullPath(relPath)
	if !ok {
		return Content{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Miniatura no disponible.")
	}
	f, err := os.Open(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Content{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Miniatura no disponible.")
		}
		return Content{}, err
	}

	updatedAt, perr := time.Parse(domain.TimeFormatUTC, updatedStr)
	if perr != nil {
		if t2, err2 := time.Parse(time.RFC3339Nano, updatedStr); err2 == nil {
			updatedAt = t2.UTC()
		} else {
			updatedAt = time.Now().UTC()
		}
	}

	return Content{
		File:      f,
		FileID:    fileID,
		MimeType:  mimeType,
		Version:   version,
		UpdatedAt: updatedAt,
	}, nil
}

func (m *Manager) loadExistingThumbLocked(ctx context.Context, fileID string) (sizeBytes int64, relPath string, version int, found bool) {
	var (
		status string
		sz     int64
		rel    string
		ver    int
	)
	err := m.db.Reader().QueryRowContext(
		ctx,
		`SELECT status, size_bytes, rel_path, version FROM file_thumbnails WHERE file_id = ?`,
		fileID,
	).Scan(&status, &sz, &rel, &ver)
	if err != nil {
		return 0, "", 0, false
	}
	if Status(status) != StatusReady {
		return 0, "", ver, true
	}
	return sz, rel, ver, true
}

func (m *Manager) fileExistsLocked(ctx context.Context, fileID string) bool {
	var found int
	err := m.db.Reader().QueryRowContext(ctx, `SELECT 1 FROM files WHERE id = ? LIMIT 1`, fileID).Scan(&found)
	return err == nil && found == 1
}

func (m *Manager) safeFullPath(relPath string) (string, bool) {
	clean := filepath.Clean(filepath.FromSlash(relPath))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || filepath.IsAbs(clean) {
		return "", false
	}
	full := filepath.Join(m.baseDir, clean)
	absBase, err1 := filepath.Abs(m.baseDir)
	absFull, err2 := filepath.Abs(full)
	if err1 != nil || err2 != nil {
		return "", false
	}
	if !strings.HasPrefix(absFull, absBase+string(filepath.Separator)) {
		return "", false
	}
	return full, true
}

func (m *Manager) wipeDiskLocked() error {
	entries, err := os.ReadDir(m.baseDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(m.baseDir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) cleanupTempFilesLocked() error {
	return filepath.WalkDir(m.baseDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != m.baseDir && strings.HasPrefix(d.Name(), ".tmp-") {
				_ = os.RemoveAll(path)
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".tmp-") {
			_ = os.Remove(path)
		}
		return nil
	})
}
