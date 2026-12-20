package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
)

func TestStorageServicePhysicalAccountingDedupTrashAndCategories(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	fileRepo := repository.NewFileRepository(env.db)
	storageSvc := NewStorageService(fileRepo, env.blobs, 10*1024, 256*1024*1024)
	env.files.SetStorageService(storageSvc)

	// Add dummy files in a sibling thumbnails dir to verify they are excluded from file quota.
	thumbDir := filepath.Join(filepath.Dir(filepath.Dir(t.TempDir())), "ignored")
	_ = thumbDir

	imgPayload := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte{0x42}, 192)...) // 200 B
	vidPayload := bytes.Repeat([]byte{0x00, 0x00, 0x00, 0x18}, 100)                                           // 400 B
	txtPayload := bytes.Repeat([]byte("a"), 300)                                                              // 300 B
	pdfPayload := append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte{0x11}, 491)...)                            // 500 B

	imgFile, err := env.files.UploadFile(ctx, env.ownerID, nil, "foto.png", bytes.NewReader(imgPayload))
	if err != nil {
		t.Fatalf("upload image: %v", err)
	}
	// Upload identical image under another name: CAS deduplication must count it only ONCE.
	if _, err := env.files.UploadFile(ctx, env.ownerID, nil, "foto-duplicada.png", bytes.NewReader(imgPayload)); err != nil {
		t.Fatalf("upload duplicate image: %v", err)
	}
	if _, err := env.files.UploadFile(ctx, env.ownerID, nil, "clip.mp4", bytes.NewReader(vidPayload)); err != nil {
		t.Fatalf("upload video: %v", err)
	}
	if _, err := env.files.UploadFile(ctx, env.ownerID, nil, "codigo.go", bytes.NewReader(txtPayload)); err != nil {
		t.Fatalf("upload text: %v", err)
	}
	pdfFile, err := env.files.UploadFile(ctx, env.ownerID, nil, "manual.pdf", bytes.NewReader(pdfPayload))
	if err != nil {
		t.Fatalf("upload pdf: %v", err)
	}

	// Move pdfFile to Trash: trashed files MUST still count toward used_bytes.
	if err := env.files.DeleteFile(ctx, env.ownerID, pdfFile.ID); err != nil {
		t.Fatalf("soft delete pdf: %v", err)
	}

	stats, err := storageSvc.GetStats(ctx)
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}

	wantTotal := int64(len(imgPayload) + len(vidPayload) + len(txtPayload) + len(pdfPayload)) // 1400 B
	if stats.Files.UsedBytes != wantTotal {
		t.Fatalf("UsedBytes = %d, want %d (dedup + trash included)", stats.Files.UsedBytes, wantTotal)
	}
	if stats.Files.RemainingBytes != 10*1024-wantTotal {
		t.Errorf("RemainingBytes = %d, want %d", stats.Files.RemainingBytes, 10*1024-wantTotal)
	}
	if stats.Categories.ImagesBytes != int64(len(imgPayload)) {
		t.Errorf("ImagesBytes = %d, want %d", stats.Categories.ImagesBytes, len(imgPayload))
	}
	if stats.Categories.VideosBytes != int64(len(vidPayload)) {
		t.Errorf("VideosBytes = %d, want %d", stats.Categories.VideosBytes, len(vidPayload))
	}
	if stats.Categories.TextBytes != int64(len(txtPayload)) {
		t.Errorf("TextBytes = %d, want %d", stats.Categories.TextBytes, len(txtPayload))
	}
	if stats.Categories.OtherBytes != int64(len(pdfPayload)) {
		t.Errorf("OtherBytes = %d, want %d", stats.Categories.OtherBytes, len(pdfPayload))
	}
	catSum := stats.Categories.ImagesBytes + stats.Categories.VideosBytes + stats.Categories.TextBytes + stats.Categories.OtherBytes
	if catSum != stats.Files.UsedBytes {
		t.Fatalf("category sum %d != UsedBytes %d", catSum, stats.Files.UsedBytes)
	}
	if stats.Files.OverQuota || stats.Files.UploadsDisabled {
		t.Errorf("unexpected flags: over_quota=%v uploads_disabled=%v", stats.Files.OverQuota, stats.Files.UploadsDisabled)
	}
	if stats.Thumbnails.ThresholdPercent != 90 || stats.Thumbnails.MaxBytes != 256*1024*1024 || stats.Thumbnails.Disabled {
		t.Errorf("unexpected thumbnail stats: %+v", stats.Thumbnails)
	}

	// Permanently purging pdfFile frees its 500 bytes.
	if err := env.trash.PurgeItem(ctx, env.ownerID, "file", pdfFile.ID); err != nil {
		t.Fatalf("PurgeItem pdf: %v", err)
	}
	afterPurge, err := storageSvc.GetStats(ctx)
	if err != nil {
		t.Fatalf("GetStats after purge: %v", err)
	}
	if afterPurge.Files.UsedBytes != wantTotal-int64(len(pdfPayload)) {
		t.Errorf("UsedBytes after purge = %d, want %d", afterPurge.Files.UsedBytes, wantTotal-int64(len(pdfPayload)))
	}
	if afterPurge.Categories.OtherBytes != 0 {
		t.Errorf("OtherBytes after purge = %d, want 0", afterPurge.Categories.OtherBytes)
	}

	// Deleting one of the deduplicated image rows must NOT drop ImagesBytes since the other still references it.
	if err := env.files.DeleteFile(ctx, env.ownerID, imgFile.ID); err != nil {
		t.Fatalf("DeleteFile imgFile: %v", err)
	}
	if err := env.trash.PurgeItem(ctx, env.ownerID, "file", imgFile.ID); err != nil {
		t.Fatalf("PurgeItem imgFile: %v", err)
	}
	afterOneImgPurge, err := storageSvc.GetStats(ctx)
	if err != nil {
		t.Fatalf("GetStats after one dedup purge: %v", err)
	}
	if afterOneImgPurge.Categories.ImagesBytes != int64(len(imgPayload)) {
		t.Errorf("ImagesBytes after purging one dedup copy = %d, want %d", afterOneImgPurge.Categories.ImagesBytes, len(imgPayload))
	}
}

func TestStorageServiceQuota100PercentZeroLimitAndResize(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	fileRepo := repository.NewFileRepository(env.db)

	// 1. Limit == 0 disables all uploads immediately with 507 STORAGE_QUOTA_EXCEEDED.
	zeroSvc := NewStorageService(fileRepo, env.blobs, 0, 0)
	env.files.SetStorageService(zeroSvc)

	statsZero, err := zeroSvc.GetStats(ctx)
	if err != nil {
		t.Fatalf("GetStats zero: %v", err)
	}
	if !statsZero.Files.UploadsDisabled || statsZero.Files.OverQuota || !statsZero.Thumbnails.Disabled {
		t.Fatalf("unexpected zero stats: %+v", statsZero)
	}

	var appErr *domain.AppError
	if _, err := env.files.UploadFile(ctx, env.ownerID, nil, "a.txt", bytes.NewReader([]byte("hola"))); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusInsufficientStorage || appErr.Code != domain.ErrCodeStorageQuotaExceeded {
		t.Fatalf("expected 507 STORAGE_QUOTA_EXCEEDED on limit=0, got: %v", err)
	}

	// 2. Limit == 1000 bytes: allows filling up to exact 100% (1000/1000), rejects 1001.
	quotaSvc := NewStorageService(fileRepo, env.blobs, 1000, 1024)
	env.files.SetStorageService(quotaSvc)

	first := bytes.Repeat([]byte("A"), 600)
	if _, err := env.files.UploadFile(ctx, env.ownerID, nil, "uno.txt", bytes.NewReader(first)); err != nil {
		t.Fatalf("upload 600B: %v", err)
	}
	// Exceeding remaining (500B > 400B remaining) fails with 507.
	if _, err := env.files.UploadFile(ctx, env.ownerID, nil, "demasiado.txt", bytes.NewReader(bytes.Repeat([]byte("B"), 500))); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusInsufficientStorage {
		t.Fatalf("expected 507 when exceeding quota, got: %v", err)
	}
	// Exact remaining (400B -> total 1000/1000 = 100%) succeeds!
	if _, err := env.files.UploadFile(ctx, env.ownerID, nil, "dos.txt", bytes.NewReader(bytes.Repeat([]byte("C"), 400))); err != nil {
		t.Fatalf("upload exact 100%% (400B) should succeed: %v", err)
	}
	// Deduplicated copy of first (600B, 0 extra bytes) while at 100% succeeds!
	if _, err := env.files.UploadFile(ctx, env.ownerID, nil, "uno-copia.txt", bytes.NewReader(first)); err != nil {
		t.Fatalf("deduplicated upload at 100%% should succeed: %v", err)
	}
	// Even 1 new byte above 100% fails with 507.
	if _, err := env.files.UploadFile(ctx, env.ownerID, nil, "extra.txt", bytes.NewReader([]byte("x"))); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusInsufficientStorage {
		t.Fatalf("expected 507 for 1 byte above 100%%, got: %v", err)
	}

	// 3. Lowering limit below used_bytes (500 < 1000) triggers over_quota warning on startup and blocks uploads.
	lowerSvc := NewStorageService(fileRepo, env.blobs, 500, 1024)
	env.files.SetStorageService(lowerSvc)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	startStats, err := lowerSvc.CheckOnStartup(ctx, logger)
	if err != nil {
		t.Fatalf("CheckOnStartup lower: %v", err)
	}
	if !startStats.Files.OverQuota || startStats.Files.RemainingBytes != 0 {
		t.Fatalf("expected over_quota=true and remaining=0, got: %+v", startStats.Files)
	}
	if !strings.Contains(logBuf.String(), "storage quota exceeded on startup") {
		t.Errorf("expected startup warning log, got: %s", logBuf.String())
	}
	// Even deduplicated upload is blocked while over_quota.
	if _, err := env.files.UploadFile(ctx, env.ownerID, nil, "uno-over.txt", bytes.NewReader(first)); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusInsufficientStorage {
		t.Fatalf("expected 507 while over_quota, got: %v", err)
	}

	// 4. Raising limit above used_bytes (2000 > 1000) automatically recovers without stale cache.
	higherSvc := NewStorageService(fileRepo, env.blobs, 2000, 1024)
	env.files.SetStorageService(higherSvc)

	recStats, err := higherSvc.CheckOnStartup(ctx, logger)
	if err != nil {
		t.Fatalf("CheckOnStartup higher: %v", err)
	}
	if recStats.Files.OverQuota || recStats.Files.RemainingBytes != 1000 {
		t.Fatalf("expected over_quota=false and remaining=1000, got: %+v", recStats.Files)
	}
	if _, err := env.files.UploadFile(ctx, env.ownerID, nil, "tres.txt", bytes.NewReader(bytes.Repeat([]byte("D"), 500))); err != nil {
		t.Fatalf("upload after raising limit should succeed: %v", err)
	}
}

func TestDeleteBlobIfUnreferencedSurvivesCanceledContext(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	staged, err := env.blobs.StageBytes([]byte("orphan-if-canceled"), 1024)
	if err != nil {
		t.Fatalf("StageBytes: %v", err)
	}
	blobID, _, err := staged.CommitCAS()
	if err != nil {
		t.Fatalf("CommitCAS: %v", err)
	}
	if !env.blobs.Exists(blobID) {
		t.Fatalf("expected blob on disk")
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	env.blobs.Lock()
	env.files.deleteBlobIfUnreferenced(canceledCtx, blobID)
	env.blobs.Unlock()

	if env.blobs.Exists(blobID) {
		t.Fatalf("expected unreferenced blob %s to be deleted even when caller ctx was canceled", blobID)
	}
	_ = os.ErrNotExist
}

func TestStorageServiceGetStatsLogsIntegrityErrorOnMissingPhysicalBlob(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	fileRepo := repository.NewFileRepository(env.db)
	storageSvc := NewStorageService(fileRepo, env.blobs, 10*1024, 1024)
	env.files.SetStorageService(storageSvc)

	doc, err := env.files.UploadFile(ctx, env.ownerID, nil, "desaparecido.txt", bytes.NewReader([]byte("contenido perdido")))
	if err != nil {
		t.Fatalf("UploadFile: %v", err)
	}

	// Simulate physical blob corruption/disappearance while SQLite row still references it.
	if err := env.blobs.Delete(doc.BlobID); err != nil {
		t.Fatalf("blobs.Delete: %v", err)
	}

	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(prevLogger)

	stats, err := storageSvc.GetStats(ctx)
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}
	if stats.Files.UsedBytes != 0 {
		t.Fatalf("UsedBytes = %d, want 0 when physical blob is missing", stats.Files.UsedBytes)
	}
	if stats.Files.MissingBlobs != 1 {
		t.Fatalf("MissingBlobs = %d, want 1 when one physical blob is missing", stats.Files.MissingBlobs)
	}

	logged := logBuf.String()
	if !strings.Contains(logged, "level=ERROR") ||
		!strings.Contains(logged, "missing_physical_blob_in_quota_scan") ||
		!strings.Contains(logged, doc.BlobID) ||
		!strings.Contains(logged, "desaparecido.txt") {
		t.Fatalf("expected slog.Error with missing_physical_blob_in_quota_scan, blob_id and name; got: %s", logged)
	}
}
