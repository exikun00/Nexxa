package thumbnails

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/service"
	"github.com/exikun00/Nexxa/internal/storage"
)

type thumbTestEnv struct {
	tmp        string
	db         *database.DB
	blobs      *storage.BlobStore
	thumbsDir  string
	fileRepo   *repository.FileRepository
	trashRepo  *repository.TrashRepository
	files      *service.FileService
	trash      *service.TrashService
	ownerID    string
}

func newThumbTestEnv(t *testing.T) *thumbTestEnv {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()

	db, err := database.Open(ctx, filepath.Join(tmp, "nexxa.db"))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}

	blobs, err := storage.NewBlobStore(filepath.Join(tmp, "blobs"))
	if err != nil {
		t.Fatalf("NewBlobStore: %v", err)
	}

	userRepo := repository.NewUserRepository(db)
	folderRepo := repository.NewFolderRepository(db)
	fileRepo := repository.NewFileRepository(db)
	trashRepo := repository.NewTrashRepository(db)

	now := time.Now().UTC()
	owner := domain.User{
		ID:                 "owner-thumb-1",
		Username:           "angel",
		PasswordHash:       "dummy-hash",
		MustChangePassword: false,
		ThemeColor:         domain.ThemePeriwinkle,
		ThemeMode:          domain.ThemeModeLight,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := userRepo.Create(ctx, owner); err != nil {
		t.Fatalf("create owner: %v", err)
	}

	fileSvc := service.NewFileService(folderRepo, fileRepo, blobs, 10<<20, 1<<20)
	trashSvc := service.NewTrashService(trashRepo, blobs, 30, 1<<20)

	return &thumbTestEnv{
		tmp:       tmp,
		db:        db,
		blobs:     blobs,
		thumbsDir: filepath.Join(tmp, "thumbnails"),
		fileRepo:  fileRepo,
		trashRepo: trashRepo,
		files:     fileSvc,
		trash:     trashSvc,
		ownerID:   owner.ID,
	}
}

func makeTestPNG(t *testing.T, w, h int, transparent bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint8(255)
			if transparent && x == 0 && y == 0 {
				a = 0
			}
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 180, A: a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8((x * 3) % 256), G: uint8((y * 5) % 256), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

// makeMinimalBombHeaderPNG crafts a tiny PNG file whose IHDR header claims 20000x20000 pixels.
func makeMinimalBombHeaderPNG() []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], 20000)
	binary.BigEndian.PutUint32(ihdr[4:8], 20000)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // RGB
	writeChunk := func(typ string, data []byte) {
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(data)))
		buf.Write(lenBuf[:])
		buf.WriteString(typ)
		buf.Write(data)
		crc := crc32.NewIEEE()
		_, _ = crc.Write([]byte(typ))
		_, _ = crc.Write(data)
		var crcBuf [4]byte
		binary.BigEndian.PutUint32(crcBuf[:], crc.Sum32())
		buf.Write(crcBuf[:])
	}
	writeChunk("IHDR", ihdr)
	writeChunk("IEND", nil)
	return buf.Bytes()
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestThumbnailGenerationImagesTextSVGAndBombGuard(t *testing.T) {
	ctx := context.Background()
	env := newThumbTestEnv(t)

	mgr := NewManager(env.db, env.blobs, env.thumbsDir, 10<<20, discardLogger())
	if err := mgr.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("ReconcileOnStartup: %v", err)
	}

	// 1. Opaque JPEG (800x400) -> resized to 400x200 JPEG thumbnail.
	jpgFile, err := env.files.UploadFile(ctx, env.ownerID, nil, "paisaje.jpg", bytes.NewReader(makeTestJPEG(t, 800, 400)))
	if err != nil {
		t.Fatalf("upload jpg: %v", err)
	}
	mgr.ProcessFile(ctx, jpgFile)

	jpgContent, err := mgr.OpenThumbnail(ctx, env.ownerID, jpgFile.ID)
	if err != nil {
		t.Fatalf("OpenThumbnail jpg: %v", err)
	}
	cfg, _, err := image.DecodeConfig(jpgContent.File)
	_ = jpgContent.File.Close()
	if err != nil {
		t.Fatalf("decode jpg thumb config: %v", err)
	}
	if jpgContent.MimeType != "image/jpeg" || cfg.Width != 400 || cfg.Height != 200 || jpgContent.Version != 1 {
		t.Errorf("unexpected jpg thumb: mime=%q %dx%d v=%d", jpgContent.MimeType, cfg.Width, cfg.Height, jpgContent.Version)
	}

	// 2. Transparent PNG (600x600) -> resized to 400x400 PNG thumbnail preserving alpha.
	pngFile, err := env.files.UploadFile(ctx, env.ownerID, nil, "logo.png", bytes.NewReader(makeTestPNG(t, 600, 600, true)))
	if err != nil {
		t.Fatalf("upload png: %v", err)
	}
	mgr.ProcessFile(ctx, pngFile)

	pngContent, err := mgr.OpenThumbnail(ctx, env.ownerID, pngFile.ID)
	if err != nil {
		t.Fatalf("OpenThumbnail png: %v", err)
	}
	pngCfg, _, err := image.DecodeConfig(pngContent.File)
	_ = pngContent.File.Close()
	if err != nil {
		t.Fatalf("decode png thumb config: %v", err)
	}
	if pngContent.MimeType != "image/png" || pngCfg.Width != 400 || pngCfg.Height != 400 {
		t.Errorf("unexpected png thumb: mime=%q %dx%d", pngContent.MimeType, pngCfg.Width, pngCfg.Height)
	}

	// 3. Plain-text file with malicious script tags -> clean escaped SVG miniature.
	txtFile, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "notas.md", "# Título <script>alert(1)</script>\nLínea & segura > 2")
	if err != nil {
		t.Fatalf("create text: %v", err)
	}
	mgr.ProcessFile(ctx, txtFile)

	txtContent, err := mgr.OpenThumbnail(ctx, env.ownerID, txtFile.ID)
	if err != nil {
		t.Fatalf("OpenThumbnail txt: %v", err)
	}
	svgBytes, _ := io.ReadAll(txtContent.File)
	_ = txtContent.File.Close()
	svgStr := string(svgBytes)
	if txtContent.MimeType != "image/svg+xml" {
		t.Errorf("txt thumb mime = %q, want image/svg+xml", txtContent.MimeType)
	}
	if strings.Contains(strings.ToLower(svgStr), "<script") {
		t.Fatalf("text preview SVG must escape script tags: %s", svgStr)
	}
	if !strings.Contains(svgStr, "&lt;script&gt;alert(1)&lt;/script&gt;") || !strings.Contains(svgStr, "&amp;") {
		t.Errorf("text preview SVG missing properly escaped content: %s", svgStr)
	}
	// Full-bleed edge-to-edge canvas without 18px outer #F8FAFC border frame.
	if !strings.Contains(svgStr, `<rect width="320" height="320" fill="#FFFFFF"/>`) {
		t.Errorf("text preview SVG should fill 320x320 canvas with #FFFFFF: %s", svgStr)
	}
	if strings.Contains(svgStr, "#F8FAFC") || strings.Contains(svgStr, `width="284"`) {
		t.Errorf("text preview SVG must not have outer #F8FAFC frame or 18px inset border: %s", svgStr)
	}

	// 4. Malicious SVG with <script> is rejected as unsupported; static SVG succeeds.
	badSVG, err := env.files.UploadFile(ctx, env.ownerID, nil, "malo.svg", strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	if err != nil {
		t.Fatalf("upload bad svg: %v", err)
	}
	mgr.ProcessFile(ctx, badSVG)
	if _, err := mgr.OpenThumbnail(ctx, env.ownerID, badSVG.ID); err == nil {
		t.Fatalf("expected malicious SVG to be marked unsupported and return 404")
	}

	goodSVG, err := env.files.UploadFile(ctx, env.ownerID, nil, "icono.svg", strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="10"/></svg>`))
	if err != nil {
		t.Fatalf("upload good svg: %v", err)
	}
	mgr.ProcessFile(ctx, goodSVG)
	goodContent, err := mgr.OpenThumbnail(ctx, env.ownerID, goodSVG.ID)
	if err != nil {
		t.Fatalf("OpenThumbnail static svg: %v", err)
	}
	_ = goodContent.File.Close()

	// 5. Decompression bomb (20000x20000 IHDR) is safely marked unsupported without OOM.
	bombFile, err := env.files.UploadFile(ctx, env.ownerID, nil, "bomb.png", bytes.NewReader(makeMinimalBombHeaderPNG()))
	if err != nil {
		t.Fatalf("upload bomb png: %v", err)
	}
	mgr.ProcessFile(ctx, bombFile)
	if _, err := mgr.OpenThumbnail(ctx, env.ownerID, bombFile.ID); err == nil {
		t.Fatalf("expected decompression bomb to be rejected as unsupported")
	}
}

func TestThumbnailStrict90PercentCutoffAndStartupReconciliation(t *testing.T) {
	ctx := context.Background()
	env := newThumbTestEnv(t)

	// Measure exact size of one text SVG thumbnail first.
	f1, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "uno.txt", "Linea 1\nLinea 2\nLinea 3")
	if err != nil {
		t.Fatalf("create f1: %v", err)
	}
	f2, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "dos.txt", "Contenido del segundo archivo de prueba")
	if err != nil {
		t.Fatalf("create f2: %v", err)
	}
	f3, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "tres.txt", "Contenido del tercer archivo de prueba")
	if err != nil {
		t.Fatalf("create f3: %v", err)
	}

	// Probe size with generous limit.
	probeMgr := NewManager(env.db, env.blobs, env.thumbsDir, 10<<20, discardLogger())
	_ = probeMgr.ReconcileOnStartup(ctx)
	probeMgr.ProcessFile(ctx, f1)
	oneThumbSize := probeMgr.Stats().UsedBytes
	if oneThumbSize <= 0 {
		t.Fatalf("expected positive thumbnail size, got %d", oneThumbSize)
	}
	_ = probeMgr.ClearAll(ctx, env.ownerID)

	// Set maxBytes so that threshold (90%) is strictly > oneThumbSize and < 2*oneThumbSize.
	// Thus:
	// - f1 generates (0 < threshold) -> used == oneThumbSize (< threshold)
	// - f2 generates (oneThumbSize < threshold) -> used == 2*oneThumbSize (>= threshold, KEPT intact!)
	// - f3 is BLOCKED because used >= threshold!
	maxBytes := int64(float64(oneThumbSize) * 1.7)
	mgr := NewManager(env.db, env.blobs, env.thumbsDir, maxBytes, discardLogger())
	if err := mgr.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("ReconcileOnStartup: %v", err)
	}

	mgr.ProcessFile(ctx, f1)
	if mgr.Stats().ThresholdReached {
		t.Fatalf("after f1, threshold should not yet be reached: %+v", mgr.Stats())
	}

	mgr.ProcessFile(ctx, f2)
	statsAfterF2 := mgr.Stats()
	if !statsAfterF2.ThresholdReached {
		t.Fatalf("after f2 crossing 90%%, ThresholdReached should be true: %+v", statsAfterF2)
	}
	// f2 crossed 90% and MUST remain intact!
	if c, err := mgr.OpenThumbnail(ctx, env.ownerID, f2.ID); err != nil {
		t.Fatalf("f2 thumbnail that crossed 90%% must remain intact, got err: %v", err)
	} else {
		_ = c.File.Close()
	}

	// f3 MUST be blocked because used >= 90%.
	mgr.ProcessFile(ctx, f3)
	if _, err := mgr.OpenThumbnail(ctx, env.ownerID, f3.ID); err == nil {
		t.Fatalf("f3 must be blocked once 90%% threshold is reached")
	}

	// Simulate restart with INCREASED limit -> unlocks creation for f3!
	biggerMgr := NewManager(env.db, env.blobs, env.thumbsDir, maxBytes*5, discardLogger())
	if err := biggerMgr.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("ReconcileOnStartup bigger: %v", err)
	}
	if biggerMgr.Stats().ThresholdReached {
		t.Fatalf("expected threshold cleared after increasing limit: %+v", biggerMgr.Stats())
	}
	biggerMgr.ProcessFile(ctx, f3)
	if c, err := biggerMgr.OpenThumbnail(ctx, env.ownerID, f3.ID); err != nil {
		t.Fatalf("f3 should succeed after raising limit: %v", err)
	} else {
		_ = c.File.Close()
	}

	// Add a larger image thumbnail so we can verify largest-to-smallest eviction when lowering limit!
	bigImg, err := env.files.UploadFile(ctx, env.ownerID, nil, "grande.png", bytes.NewReader(makeTestPNG(t, 400, 400, true)))
	if err != nil {
		t.Fatalf("upload big png: %v", err)
	}
	biggerMgr.ProcessFile(ctx, bigImg)
	if c, err := biggerMgr.OpenThumbnail(ctx, env.ownerID, bigImg.ID); err != nil {
		t.Fatalf("bigImg thumbnail should exist: %v", err)
	} else {
		_ = c.File.Close()
	}

	// Also drop an orphan file in thumbnails/ to verify startup reconciliation removes it.
	orphanPath := filepath.Join(env.thumbsDir, "zz", "orphan-file.jpg")
	_ = os.MkdirAll(filepath.Dir(orphanPath), 0o700)
	_ = os.WriteFile(orphanPath, []byte("orphan"), 0o600)

	// Restart with LOWERED limit so only the smaller text thumbnails fit (threshold < used with bigImg, >= 3 small text thumbs).
	smallTotal := biggerMgr.Stats().UsedBytes
	bigInfo, err := os.Stat(filepath.Join(env.thumbsDir, strings.ToLower(bigImg.ID[:2]), bigImg.ID+"_v1.png"))
	if err != nil {
		t.Fatalf("stat versioned bigImg thumbnail: %v", err)
	}
	withoutBig := smallTotal - bigInfo.Size()
	loweredMax := int64(float64(withoutBig)/0.90) + 100

	smallerMgr := NewManager(env.db, env.blobs, env.thumbsDir, loweredMax, discardLogger())
	if err := smallerMgr.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("ReconcileOnStartup smaller: %v", err)
	}
	if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
		t.Errorf("expected orphan disk file to be deleted during startup reconciliation")
	}
	// The largest thumbnail (bigImg) must have been evicted while smaller ones remain!
	if _, err := smallerMgr.OpenThumbnail(ctx, env.ownerID, bigImg.ID); err == nil {
		t.Errorf("expected largest thumbnail (bigImg) to be evicted when lowering limit")
	}
	if c, err := smallerMgr.OpenThumbnail(ctx, env.ownerID, f1.ID); err != nil {
		t.Errorf("expected smaller thumbnail f1 to remain after largest-first eviction: %v", err)
	} else {
		_ = c.File.Close()
	}
	if smallerMgr.Stats().UsedBytes > int64(float64(loweredMax)*0.90) {
		t.Errorf("expected used_bytes <= 90%% after startup eviction, got %+v", smallerMgr.Stats())
	}

	// Restart with limit == 0 (disabled) -> wipes ALL existing thumbnails on disk and DB!
	zeroMgr := NewManager(env.db, env.blobs, env.thumbsDir, 0, discardLogger())
	if err := zeroMgr.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("ReconcileOnStartup zero: %v", err)
	}
	if !zeroMgr.Stats().Disabled || zeroMgr.Stats().UsedBytes != 0 {
		t.Fatalf("expected disabled=true and used_bytes=0, got %+v", zeroMgr.Stats())
	}
	if _, err := zeroMgr.OpenThumbnail(ctx, env.ownerID, f1.ID); err == nil {
		t.Fatalf("expected all thumbnails wiped when maxBytes == 0")
	}
	zeroMgr.ProcessFile(ctx, f1)
	if zeroMgr.Stats().UsedBytes != 0 {
		t.Fatalf("expected no thumbnails generated when disabled")
	}
}

func TestThumbnailLifecycleWorkerCoalescingTrashPurgeAndClearAllRace(t *testing.T) {
	ctx := context.Background()
	env := newThumbTestEnv(t)

	mgr := NewManager(env.db, env.blobs, env.thumbsDir, 10<<20, discardLogger())
	if err := mgr.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("ReconcileOnStartup: %v", err)
	}

	var (
		readyMu     sync.Mutex
		readyEvents []int
		clearedHits atomic.Int32
	)
	mgr.SetCallbacks(Callbacks{
		OnThumbnailReady: func(userID, fileID string, version int, _ time.Time) {
			readyMu.Lock()
			readyEvents = append(readyEvents, version)
			readyMu.Unlock()
		},
		OnThumbnailsCleared: func(userID string) {
			clearedHits.Add(1)
		},
	})

	env.files.SetThumbnailScheduler(mgr)
	env.trash.SetThumbnailCleaner(mgr)

	wctx, cancel := context.WithCancel(ctx)
	mgr.Start(wctx, 2)
	defer func() {
		cancel()
		mgr.Stop()
	}()

	// 1. Create text file -> background worker generates v1 thumbnail.
	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "diario.txt", "Versión uno")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}
	waitCtx, wCancel := context.WithTimeout(ctx, 5*time.Second)
	defer wCancel()
	if err := mgr.WaitIdle(waitCtx); err != nil {
		t.Fatalf("WaitIdle 1: %v", err)
	}

	meta1, err := env.files.GetFile(ctx, env.ownerID, doc.ID)
	if err != nil {
		t.Fatalf("GetFile 1: %v", err)
	}
	if !meta1.HasThumbnail || meta1.ThumbnailVersion != 1 {
		t.Fatalf("expected has_thumbnail=true v=1, got has=%v v=%d", meta1.HasThumbnail, meta1.ThumbnailVersion)
	}

	// 2. Edit text file -> regenerates thumbnail, bumps version to 2, and updates SVG content.
	if _, err := env.files.UpdateTextContent(ctx, env.ownerID, doc.ID, "Versión dos actualizada", nil); err != nil {
		t.Fatalf("UpdateTextContent: %v", err)
	}
	if err := mgr.WaitIdle(waitCtx); err != nil {
		t.Fatalf("WaitIdle 2: %v", err)
	}

	meta2, err := env.files.GetFile(ctx, env.ownerID, doc.ID)
	if err != nil {
		t.Fatalf("GetFile 2: %v", err)
	}
	if !meta2.HasThumbnail || meta2.ThumbnailVersion != 2 {
		t.Fatalf("expected has_thumbnail=true v=2 after edit, got has=%v v=%d", meta2.HasThumbnail, meta2.ThumbnailVersion)
	}
	c2, err := mgr.OpenThumbnail(ctx, env.ownerID, doc.ID)
	if err != nil {
		t.Fatalf("OpenThumbnail v2: %v", err)
	}
	svg2, _ := io.ReadAll(c2.File)
	_ = c2.File.Close()
	if !strings.Contains(string(svg2), "actualizada") {
		t.Errorf("expected updated text in v2 SVG thumbnail, got: %s", string(svg2))
	}

	// 3. Move to Trash -> thumbnail MUST be preserved for Trash preview and Trash listing!
	if err := env.files.DeleteFile(ctx, env.ownerID, doc.ID); err != nil {
		t.Fatalf("DeleteFile (move to trash): %v", err)
	}
	if cTrash, err := mgr.OpenThumbnail(ctx, env.ownerID, doc.ID); err != nil {
		t.Fatalf("trashed file must keep thumbnail, got err: %v", err)
	} else {
		_ = cTrash.File.Close()
	}
	trashItems, err := env.trash.List(ctx, env.ownerID)
	if err != nil || len(trashItems) != 1 || !trashItems[0].HasThumbnail || trashItems[0].ThumbnailVersion != 2 {
		t.Fatalf("trash item should expose has_thumbnail=true v=2, got: %+v err=%v", trashItems, err)
	}

	// 4. Permanently purge from Trash -> thumbnail MUST be deleted from disk and used_bytes drops to 0.
	if err := env.trash.PurgeItem(ctx, env.ownerID, "file", doc.ID); err != nil {
		t.Fatalf("PurgeItem: %v", err)
	}
	if _, err := mgr.OpenThumbnail(ctx, env.ownerID, doc.ID); err == nil {
		t.Fatalf("expected thumbnail deleted after permanent purge")
	}
	if mgr.Stats().UsedBytes != 0 {
		t.Errorf("expected used_bytes == 0 after purging only file, got %d", mgr.Stats().UsedBytes)
	}

	// 5. Concurrent generation + ClearAll under -race leaves disk & counters clean.
	var created []domain.File
	for i := 0; i < 6; i++ {
		f, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "bulk-"+string(rune('a'+i))+".txt", "contenido concurrente")
		if err != nil {
			t.Fatalf("create bulk %d: %v", i, err)
		}
		created = append(created, f)
	}
	_ = created
	if err := mgr.WaitIdle(waitCtx); err != nil {
		t.Fatalf("WaitIdle bulk: %v", err)
	}
	if mgr.Stats().UsedBytes == 0 {
		t.Fatalf("expected non-zero used_bytes after bulk creation")
	}

	if err := mgr.ClearAll(ctx, env.ownerID); err != nil {
		t.Fatalf("ClearAll: %v", err)
	}
	if mgr.Stats().UsedBytes != 0 {
		t.Errorf("expected used_bytes == 0 after ClearAll, got %d", mgr.Stats().UsedBytes)
	}
	if clearedHits.Load() != 1 {
		t.Errorf("expected OnThumbnailsCleared called once, got %d", clearedHits.Load())
	}
	readyMu.Lock()
	if len(readyEvents) < 2 {
		t.Errorf("expected >= 2 OnThumbnailReady callbacks, got %v", readyEvents)
	}
	readyMu.Unlock()
}

func TestStartBackfillGeneratesMissingThumbnails(t *testing.T) {
	env := newThumbTestEnv(t)
	ctx := context.Background()

	// Create pre-existing files BEFORE starting any thumbnail manager (simulating pre-v2 data dir).
	imgFile, err := env.files.UploadFile(ctx, env.ownerID, nil, "legacy-photo.png", bytes.NewReader(makeTestPNG(t, 240, 180, false)))
	if err != nil {
		t.Fatalf("UploadFile png: %v", err)
	}
	txtFile, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "legacy-note.txt", "archivo previo a v2")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}
	binFile, err := env.files.UploadFile(ctx, env.ownerID, nil, "archive.bin", bytes.NewReader([]byte{0x00, 0x01, 0x02, 0x03, 0x04}))
	if err != nil {
		t.Fatalf("UploadFile bin: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := NewManager(env.db, env.blobs, env.thumbsDir, 10*1024*1024, logger)
	if err := mgr.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("ReconcileOnStartup: %v", err)
	}
	mgr.Start(ctx, 2)
	defer mgr.Stop()

	mgr.StartBackfill()

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := mgr.WaitIdle(waitCtx); err != nil {
		t.Fatalf("WaitIdle after backfill: %v", err)
	}

	// Both pre-existing image and text files should now have ready thumbnails.
	for _, id := range []string{imgFile.ID, txtFile.ID} {
		c, err := mgr.OpenThumbnail(ctx, env.ownerID, id)
		if err != nil {
			t.Fatalf("expected backfilled thumbnail for %s, got err: %v", id, err)
		}
		_ = c.File.Close()
	}

	// Unsupported binary file must not have a thumbnail.
	if _, err := mgr.OpenThumbnail(ctx, env.ownerID, binFile.ID); err == nil {
		t.Fatalf("expected no thumbnail for unsupported binary file")
	}
	if mgr.Stats().UsedBytes == 0 {
		t.Fatalf("expected non-zero used_bytes after backfill")
	}
}

func TestThumbnailVersionedPathPreservesPreviousOnSQLiteFailure(t *testing.T) {
	ctx := context.Background()
	env := newThumbTestEnv(t)

	mgr := NewManager(env.db, env.blobs, env.thumbsDir, 10<<20, discardLogger())
	if err := mgr.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("ReconcileOnStartup: %v", err)
	}

	// 1. Generate v1 thumbnail and verify versioned path on disk & DB.
	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "versionado.txt", "Contenido version uno")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}
	mgr.ProcessFile(ctx, doc)

	shard := strings.ToLower(doc.ID[:2])
	v1Rel := shard + "/" + doc.ID + "_v1.svg"
	v2Rel := shard + "/" + doc.ID + "_v2.svg"
	v1Full := filepath.Join(env.thumbsDir, filepath.FromSlash(v1Rel))
	v2Full := filepath.Join(env.thumbsDir, filepath.FromSlash(v2Rel))

	if _, err := os.Stat(v1Full); err != nil {
		t.Fatalf("expected versioned v1 thumbnail on disk at %s: %v", v1Full, err)
	}
	v1Used := mgr.Stats().UsedBytes
	if v1Used <= 0 {
		t.Fatalf("expected positive used_bytes after v1 generation, got %d", v1Used)
	}

	// 2. Edit the file and simulate a SQLite write failure on file_thumbnails update.
	updatedDoc, err := env.files.UpdateTextContent(ctx, env.ownerID, doc.ID, "Contenido version dos fallida", nil)
	if err != nil {
		t.Fatalf("UpdateTextContent: %v", err)
	}

	if _, err := env.db.Writer().ExecContext(ctx, `
		CREATE TRIGGER fail_file_thumbnails_update
		BEFORE UPDATE ON file_thumbnails
		BEGIN
			SELECT RAISE(ABORT, 'simulated sqlite failure');
		END;
	`); err != nil {
		t.Fatalf("create failing trigger: %v", err)
	}

	mgr.ProcessFile(ctx, updatedDoc)

	// New v2 file MUST be removed on SQLite failure, while v1 file & DB row MUST remain intact!
	if _, err := os.Stat(v2Full); !os.IsNotExist(err) {
		t.Fatalf("expected failed v2 thumbnail %s to be removed on SQLite error, stat err=%v", v2Full, err)
	}
	if _, err := os.Stat(v1Full); err != nil {
		t.Fatalf("previous valid v1 thumbnail %s was destroyed on SQLite failure: %v", v1Full, err)
	}
	if mgr.Stats().UsedBytes != v1Used {
		t.Fatalf("used_bytes changed after failed SQLite update: got %d, want %d", mgr.Stats().UsedBytes, v1Used)
	}
	c1, err := mgr.OpenThumbnail(ctx, env.ownerID, doc.ID)
	if err != nil {
		t.Fatalf("OpenThumbnail after failed SQLite update must still serve v1: %v", err)
	}
	svg1, _ := io.ReadAll(c1.File)
	_ = c1.File.Close()
	if c1.Version != 1 || !strings.Contains(string(svg1), "version uno") {
		t.Fatalf("expected intact v1 thumbnail, got version=%d svg=%s", c1.Version, string(svg1))
	}

	// 3. Remove the failing trigger and retry -> v2 succeeds and cleans up v1!
	if _, err := env.db.Writer().ExecContext(ctx, `DROP TRIGGER fail_file_thumbnails_update`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	mgr.ProcessFile(ctx, updatedDoc)

	if _, err := os.Stat(v2Full); err != nil {
		t.Fatalf("expected v2 thumbnail at %s after retry: %v", v2Full, err)
	}
	if _, err := os.Stat(v1Full); !os.IsNotExist(err) {
		t.Fatalf("expected superseded v1 thumbnail %s to be removed after v2 commit, stat err=%v", v1Full, err)
	}
	c2, err := mgr.OpenThumbnail(ctx, env.ownerID, doc.ID)
	if err != nil {
		t.Fatalf("OpenThumbnail v2 after retry: %v", err)
	}
	svg2, _ := io.ReadAll(c2.File)
	_ = c2.File.Close()
	if c2.Version != 2 || !strings.Contains(string(svg2), "version dos") {
		t.Fatalf("expected committed v2 thumbnail, got version=%d svg=%s", c2.Version, string(svg2))
	}
}

func makeIHDRPNG(w, h uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	ihdr[8] = 8
	ihdr[9] = 2
	writeChunk := func(typ string, data []byte) {
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(data)))
		buf.Write(lenBuf[:])
		buf.WriteString(typ)
		buf.Write(data)
		crc := crc32.NewIEEE()
		_, _ = crc.Write([]byte(typ))
		_, _ = crc.Write(data)
		var crcBuf [4]byte
		binary.BigEndian.PutUint32(crcBuf[:], crc.Sum32())
		buf.Write(crcBuf[:])
	}
	writeChunk("IHDR", ihdr)
	writeChunk("IEND", nil)
	return buf.Bytes()
}

func TestGenerateVideoPassesProtocolWhitelistFile(t *testing.T) {
	ctx := context.Background()
	env := newThumbTestEnv(t)

	if err := os.MkdirAll(env.thumbsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll thumbsDir: %v", err)
	}

	// Write a minimal valid JPEG fixture that our fake ffmpeg script will copy to the output path.
	fixtureJPG := filepath.Join(t.TempDir(), "frame.jpg")
	if err := os.WriteFile(fixtureJPG, makeTestJPEG(t, 160, 90), 0o600); err != nil {
		t.Fatalf("write fixture jpg: %v", err)
	}
	argsLog := filepath.Join(t.TempDir(), "ffmpeg-args.txt")
	fakeFFmpeg := filepath.Join(t.TempDir(), "fake-ffmpeg.sh")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > '" + argsLog + "'\n" +
		"out=\"\"\n" +
		"for a in \"$@\"; do out=\"$a\"; done\n" +
		"cp '" + fixtureJPG + "' \"$out\"\n"
	if err := os.WriteFile(fakeFFmpeg, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake ffmpeg: %v", err)
	}

	vidFile, err := env.files.UploadFile(ctx, env.ownerID, nil, "clip.mp4", bytes.NewReader([]byte("fake mp4 bytes")))
	if err != nil {
		t.Fatalf("upload mp4: %v", err)
	}

	gen := NewGenerator(env.blobs, env.thumbsDir, Capabilities{FFmpegPath: fakeFFmpeg})
	art, err := gen.Generate(ctx, vidFile)
	if err != nil {
		t.Fatalf("Generate video: %v", err)
	}
	defer art.Discard()

	rawArgs, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatalf("read ffmpeg args log: %v", err)
	}
	args := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")

	wlIdx, iIdx := -1, -1
	for idx, a := range args {
		if a == "-protocol_whitelist" && idx+1 < len(args) && args[idx+1] == "file" {
			wlIdx = idx
		}
		if a == "-i" {
			iIdx = idx
		}
	}
	if wlIdx == -1 {
		t.Fatalf("expected '-protocol_whitelist file' in ffmpeg args, got: %v", args)
	}
	if iIdx == -1 || wlIdx >= iIdx {
		t.Fatalf("expected '-protocol_whitelist file' before '-i', got wlIdx=%d iIdx=%d args=%v", wlIdx, iIdx, args)
	}
}

func TestGeneratePDFMuToolResizesOversizedOutputAndCleansTempDir(t *testing.T) {
	ctx := context.Background()
	env := newThumbTestEnv(t)

	if err := os.MkdirAll(env.thumbsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll thumbsDir: %v", err)
	}

	// Prepare an oversized 1200x600 PNG that fake mutool will emit.
	bigPNG := filepath.Join(t.TempDir(), "big-page.png")
	if err := os.WriteFile(bigPNG, makeTestPNG(t, 1200, 600, false), 0o600); err != nil {
		t.Fatalf("write big png: %v", err)
	}
	fakeMuTool := filepath.Join(t.TempDir(), "fake-mutool.sh")
	script := "#!/bin/sh\n" +
		"out=\"\"\n" +
		"while [ $# -gt 0 ]; do\n" +
		"  if [ \"$1\" = \"-o\" ]; then shift; out=\"$1\"; fi\n" +
		"  shift\n" +
		"done\n" +
		"cp '" + bigPNG + "' \"$out\"\n"
	if err := os.WriteFile(fakeMuTool, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake mutool: %v", err)
	}

	pdfFile, err := env.files.UploadFile(ctx, env.ownerID, nil, "plano.pdf", bytes.NewReader([]byte("%PDF-1.7\n%%EOF\n")))
	if err != nil {
		t.Fatalf("upload pdf: %v", err)
	}

	gen := NewGenerator(env.blobs, env.thumbsDir, Capabilities{MuToolPath: fakeMuTool})
	art, err := gen.Generate(ctx, pdfFile)
	if err != nil {
		t.Fatalf("Generate pdf via mutool: %v", err)
	}
	defer art.Discard()

	if art.Width != maxThumbDimension || art.Height != 200 || art.MimeType != "image/png" {
		t.Fatalf("expected resized 400x200 image/png from mutool, got %dx%d %q", art.Width, art.Height, art.MimeType)
	}

	// Verify the temporary .tmp-pdf-* directory was cleaned up completely.
	entries, err := os.ReadDir(env.thumbsDir)
	if err != nil {
		t.Fatalf("ReadDir thumbsDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-pdf-") {
			t.Errorf("leftover pdf temp entry found in thumbsDir: %s", e.Name())
		}
	}
}

func TestIsStaticSafeSVGHardening(t *testing.T) {
	unsafeCases := []struct {
		name string
		svg  string
	}{
		{"css_url_https", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="background:url(https://evil.example/a.png)"/></svg>`},
		{"css_url_http_quoted", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill: url('http://evil.example/x')"/></svg>`},
		{"css_url_proto_relative", `<svg xmlns="http://www.w3.org/2000/svg"><style>.a{background:url(//evil.example/x)}</style></svg>`},
		{"css_url_data_html", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="background:url(data:text/html,foo)"/></svg>`},
		{"css_import", `<svg xmlns="http://www.w3.org/2000/svg"><style>@import "https://evil.example/a.css";</style></svg>`},
		{"smil_animate", `<svg xmlns="http://www.w3.org/2000/svg"><animate attributeName="href" to="javascript:alert(1)"/></svg>`},
		{"smil_set", `<svg xmlns="http://www.w3.org/2000/svg"><set attributeName="onmouseover" to="alert(1)"/></svg>`},
		{"smil_handler", `<svg xmlns="http://www.w3.org/2000/svg"><handler>alert(1)</handler></svg>`},
		{"entity_href_decimal", `<svg xmlns="http://www.w3.org/2000/svg"><a href="&#106;avascript:alert(1)"><rect/></a></svg>`},
		{"entity_xlink_href_hex", `<svg xmlns="http://www.w3.org/2000/svg"><use xlink:href="&#x68;ttp://evil.example/a.svg#x"/></svg>`},
		{"entity_style_attr", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="background:&#x75;rl(http://evil.example/x)"/></svg>`},
		{"entity_style_tag", `<svg xmlns="http://www.w3.org/2000/svg"><style>.a{background:&#117;rl(https://evil.example/x)}</style></svg>`},
	}

	for _, tc := range unsafeCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if isStaticSafeSVG(tc.svg) {
				t.Errorf("expected isStaticSafeSVG to reject %s: %s", tc.name, tc.svg)
			}
		})
	}

	safeCases := []struct {
		name string
		svg  string
	}{
		{"local_gradient_url", `<svg xmlns="http://www.w3.org/2000/svg"><defs><linearGradient id="g"><stop offset="0%"/></linearGradient></defs><rect fill="url(#g)"/></svg>`},
		{"text_entity", `<svg xmlns="http://www.w3.org/2000/svg"><text x="4" y="14">&#169; Nexxa</text></svg>`},
	}
	for _, tc := range safeCases {
		t.Run("accept_"+tc.name, func(t *testing.T) {
			if !isStaticSafeSVG(tc.svg) {
				t.Errorf("expected isStaticSafeSVG to accept %s: %s", tc.name, tc.svg)
			}
		})
	}
}

func TestRasterPixelAndDimensionLimits(t *testing.T) {
	ctx := context.Background()
	env := newThumbTestEnv(t)
	if err := os.MkdirAll(env.thumbsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	gen := NewGenerator(env.blobs, env.thumbsDir, Capabilities{})

	// 6000x6000 = 36 MP (> 25 MP limit) must return ErrUnsupported.
	overPixels, err := env.files.UploadFile(ctx, env.ownerID, nil, "36mp.png", bytes.NewReader(makeIHDRPNG(6000, 6000)))
	if err != nil {
		t.Fatalf("upload 36mp: %v", err)
	}
	if _, err := gen.Generate(ctx, overPixels); err != ErrUnsupported {
		t.Fatalf("expected ErrUnsupported for 6000x6000 (36MP), got: %v", err)
	}

	// 11000x100 (> 10000 maxSourceDimension) must return ErrUnsupported.
	overDim, err := env.files.UploadFile(ctx, env.ownerID, nil, "wide.png", bytes.NewReader(makeIHDRPNG(11000, 100)))
	if err != nil {
		t.Fatalf("upload wide: %v", err)
	}
	if _, err := gen.Generate(ctx, overDim); err != ErrUnsupported {
		t.Fatalf("expected ErrUnsupported for 11000x100 (>10000 dim), got: %v", err)
	}
}

func TestRunBackfillSkipsPermanentlyUnsupportedImagesAndRetriesExternalToolsOnly(t *testing.T) {
	ctx := context.Background()
	env := newThumbTestEnv(t)

	badSVG, err := env.files.UploadFile(ctx, env.ownerID, nil, "malo.svg", strings.NewReader(`<svg><script>alert(1)</script></svg>`))
	if err != nil {
		t.Fatalf("upload bad svg: %v", err)
	}
	bombPNG, err := env.files.UploadFile(ctx, env.ownerID, nil, "bomb.png", bytes.NewReader(makeIHDRPNG(6000, 6000)))
	if err != nil {
		t.Fatalf("upload bomb png: %v", err)
	}
	pdfFile, err := env.files.UploadFile(ctx, env.ownerID, nil, "doc.pdf", bytes.NewReader([]byte("%PDF-1.7\n%%EOF\n")))
	if err != nil {
		t.Fatalf("upload pdf: %v", err)
	}

	// Simulate an earlier run with no PDF/video tools: all three ended up marked 'unsupported'.
	oldTS := domain.FormatTime(time.Now().UTC().Add(-2 * time.Hour))
	for _, id := range []string{badSVG.ID, bombPNG.ID, pdfFile.ID} {
		if _, err := env.db.Writer().ExecContext(
			ctx,
			`INSERT INTO file_thumbnails (file_id, status, rel_path, mime_type, size_bytes, width, height, version, updated_at)
			 VALUES (?, 'unsupported', '', '', 0, 0, 0, 1, ?)`,
			id, oldTS,
		); err != nil {
			t.Fatalf("seed unsupported row %s: %v", id, err)
		}
	}

	// Now create a Manager with a working fake mutool (PDFMode() != "fallback").
	fixturePNG := filepath.Join(t.TempDir(), "page.png")
	if err := os.WriteFile(fixturePNG, makeTestPNG(t, 200, 260, false), 0o600); err != nil {
		t.Fatalf("write fixture png: %v", err)
	}
	fakeMuTool := filepath.Join(t.TempDir(), "fake-mutool.sh")
	script := "#!/bin/sh\nout=\"\"\nwhile [ $# -gt 0 ]; do\n  if [ \"$1\" = \"-o\" ]; then shift; out=\"$1\"; fi\n  shift\ndone\ncp '" + fixturePNG + "' \"$out\"\n"
	if err := os.WriteFile(fakeMuTool, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake mutool: %v", err)
	}

	mgr := NewManager(env.db, env.blobs, env.thumbsDir, 10<<20, discardLogger())
	mgr.caps = Capabilities{MuToolPath: fakeMuTool}
	mgr.generator = NewGenerator(env.blobs, env.thumbsDir, mgr.caps)
	if err := mgr.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("ReconcileOnStartup: %v", err)
	}
	mgr.Start(ctx, 2)
	defer mgr.Stop()

	mgr.StartBackfill()
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := mgr.WaitIdle(waitCtx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}

	// PDF MUST have been retried and become 'ready'.
	c, err := mgr.OpenThumbnail(ctx, env.ownerID, pdfFile.ID)
	if err != nil {
		t.Fatalf("expected unsupported PDF to be retried when PDF tool is available: %v", err)
	}
	_ = c.File.Close()

	// Permanently unsupported SVG and bomb PNG MUST NOT have been reprocessed (updated_at unchanged).
	for _, id := range []string{badSVG.ID, bombPNG.ID} {
		var status, updatedAt string
		if err := env.db.Reader().QueryRowContext(
			ctx,
			`SELECT status, updated_at FROM file_thumbnails WHERE file_id = ?`,
			id,
		).Scan(&status, &updatedAt); err != nil {
			t.Fatalf("query file_thumbnails for %s: %v", id, err)
		}
		if status != "unsupported" || updatedAt != oldTS {
			t.Errorf("file %s should NOT be reprocessed during backfill: got status=%q updated_at=%q (want unsupported, %q)", id, status, updatedAt, oldTS)
		}
	}
}
