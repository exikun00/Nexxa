package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/security"
	"github.com/exikun00/Nexxa/internal/service"
	"github.com/exikun00/Nexxa/internal/storage"
	"github.com/exikun00/Nexxa/internal/thumbnails"
)

func setupFilesAPITest(t *testing.T) (chi.Router, string) {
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

	hasher := security.NewPasswordHasher(security.Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
	tm, _ := security.NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)

	userRepo := repository.NewUserRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	folderRepo := repository.NewFolderRepository(db)
	fileRepo := repository.NewFileRepository(db)
	trashRepo := repository.NewTrashRepository(db)

	authSvc := service.NewAuthService(userRepo, sessionRepo, hasher, tm)
	fileSvc := service.NewFileService(folderRepo, fileRepo, blobs, 10*1024*1024, 1*1024*1024)
	storageSvc := service.NewStorageService(fileRepo, blobs, 5*1024*1024, 256*1024*1024)
	fileSvc.SetStorageService(storageSvc)
	thumbMgr := thumbnails.NewManager(db, blobs, filepath.Join(tmp, "thumbnails"), 256*1024*1024, discardLogger())
	if err := thumbMgr.ReconcileOnStartup(ctx); err != nil {
		t.Fatalf("thumbMgr.ReconcileOnStartup: %v", err)
	}
	storageSvc.SetThumbnailStatsProvider(thumbMgr)
	fileSvc.SetThumbnailScheduler(thumbMgr)
	trashSvc := service.NewTrashService(trashRepo, blobs, 30, 1*1024*1024)
	trashSvc.SetThumbnailCleaner(thumbMgr)
	thumbCtx, cancelThumb := context.WithCancel(ctx)
	thumbMgr.Start(thumbCtx, 2)
	t.Cleanup(func() {
		cancelThumb()
		thumbMgr.Stop()
	})

	_, tempPass, err := authSvc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}
	loginRes, err := authSvc.Login(ctx, service.LoginInput{
		Username: "admin", Password: tempPass, ClientType: domain.ClientTypeMobile,
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	claims, _ := tm.ParseAccessToken(loginRes.AccessToken)
	updated, err := authSvc.UpdateCredentials(ctx, loginRes.User.ID, claims.SessionID, service.UpdateCredentialsInput{
		CurrentPassword: tempPass, NewUsername: "angel", NewPassword: "StrongPassword#1",
	})
	if err != nil {
		t.Fatalf("UpdateCredentials: %v", err)
	}

	router := NewRouter(ServerConfig{
		Version:          "1.0.0-test",
		CookieSecure:     "false",
		Logger:           discardLogger(),
		DB:               db,
		AuthService:      authSvc,
		FileService:      fileSvc,
		TrashService:     trashSvc,
		StorageService:   storageSvc,
		ThumbnailManager: thumbMgr,
		TokenManager:     tm,
	})
	return router, updated.AccessToken
}

func doMultipartUpload(t *testing.T, router http.Handler, bearer, folderID, filename string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if folderID != "" {
		_ = w.WriteField("folder_id", folderID)
	}
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := io.Copy(part, bytes.NewReader(data)); err != nil {
		t.Fatalf("copy upload bytes: %v", err)
	}
	_ = w.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/files/upload", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+bearer)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestFilesHTTPFlowUploadRangePreviewEditAndDateFilter(t *testing.T) {
	router, token := setupFilesAPITest(t)

	// 1. Create folder
	fRec := doJSONReq(t, router, http.MethodPost, "/api/v1/folders", map[string]any{"name": "Media"}, token)
	if fRec.Code != http.StatusCreated {
		t.Fatalf("create folder status = %d, body = %s", fRec.Code, fRec.Body.String())
	}
	var folder domain.Folder
	_ = json.Unmarshal(fRec.Body.Bytes(), &folder)

	// 2. Upload PNG binary into folder
	pngBytes := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89,
	}
	upRec := doMultipartUpload(t, router, token, folder.ID, "logo.png", pngBytes)
	if upRec.Code != http.StatusCreated {
		t.Fatalf("upload png status = %d, body = %s", upRec.Code, upRec.Body.String())
	}
	var pngFile domain.File
	_ = json.Unmarshal(upRec.Body.Bytes(), &pngFile)

	// 3. Download with HTTP Range header -> 206 Partial Content
	dlReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+pngFile.ID+"/download", nil)
	dlReq.Header.Set("Authorization", "Bearer "+token)
	dlReq.Header.Set("Range", "bytes=0-15")
	dlRec := httptest.NewRecorder()
	router.ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusPartialContent {
		t.Fatalf("Range download status = %d, want 206", dlRec.Code)
	}
	if dlRec.Body.Len() != 16 {
		t.Errorf("Range download len = %d, want 16", dlRec.Body.Len())
	}

	// 4. Preview inline for PNG -> 200 with sandbox CSP
	pvReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+pngFile.ID+"/preview", nil)
	pvReq.Header.Set("Authorization", "Bearer "+token)
	pvRec := httptest.NewRecorder()
	router.ServeHTTP(pvRec, pvReq)
	if pvRec.Code != http.StatusOK {
		t.Fatalf("preview status = %d, want 200", pvRec.Code)
	}
	if pvRec.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("expected CSP sandbox on preview, got %q", pvRec.Header().Get("Content-Security-Policy"))
	}

	// 5. Editing binary PNG must return 415 BINARY_FILE_NOT_EDITABLE
	editBin := doJSONReq(t, router, http.MethodPut, "/api/v1/files/"+pngFile.ID+"/content", map[string]any{
		"content": "not allowed",
	}, token)
	if editBin.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("edit binary status = %d, want 415", editBin.Code)
	}

	// 6. Create & edit plain-text file
	txtRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"folder_id": folder.ID,
		"name":      "apuntes.md",
		"content":   "# Hola Nexxa",
	}, token)
	if txtRec.Code != http.StatusCreated {
		t.Fatalf("create text status = %d, body = %s", txtRec.Code, txtRec.Body.String())
	}
	var txtFile domain.File
	_ = json.Unmarshal(txtRec.Body.Bytes(), &txtFile)

	putTxt := doJSONReq(t, router, http.MethodPut, "/api/v1/files/"+txtFile.ID+"/content", map[string]any{
		"content": "# Hola Nexxa Editado",
	}, token)
	if putTxt.Code != http.StatusOK {
		t.Fatalf("edit plain text status = %d, body = %s", putTxt.Code, putTxt.Body.String())
	}

	// Creating text file with binary extension (.exe) must return 422
	badExt := doJSONReq(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"name":    "app.exe",
		"content": "hello",
	}, token)
	if badExt.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create .exe text status = %d, want 422", badExt.Code)
	}

	// 7. Filter by future date_from returns 0 items; today returns 2 items.
	future := time.Now().UTC().Add(48 * time.Hour).Format("2006-01-02")
	listFuture := doJSONReq(t, router, http.MethodGet, "/api/v1/files?date_from="+future, nil, token)
	if listFuture.Code != http.StatusOK {
		t.Fatalf("list future status = %d", listFuture.Code)
	}
	var page struct {
		Items []domain.File `json:"items"`
		Total int           `json:"total"`
	}
	_ = json.Unmarshal(listFuture.Body.Bytes(), &page)
	if page.Total != 0 {
		t.Errorf("future date_from total = %d, want 0", page.Total)
	}

	today := time.Now().UTC().Format("2006-01-02")
	listToday := doJSONReq(t, router, http.MethodGet, "/api/v1/files?date_from="+today+"&date_to="+today, nil, token)
	_ = json.Unmarshal(listToday.Body.Bytes(), &page)
	if page.Total != 2 {
		t.Errorf("today date filter total = %d, want 2", page.Total)
	}

	// 8. GET /api/v1/health exposes max_upload_bytes and oversized upload returns 413 immediately
	healthRec := doJSONReq(t, router, http.MethodGet, "/api/v1/health", nil, "")
	if healthRec.Code != http.StatusOK {
		t.Fatalf("health status = %d", healthRec.Code)
	}
	var health HealthResponse
	_ = json.Unmarshal(healthRec.Body.Bytes(), &health)
	if health.MaxUploadBytes != 10<<20 {
		t.Fatalf("health.MaxUploadBytes = %d, want %d", health.MaxUploadBytes, 10<<20)
	}

	oversizedReq := httptest.NewRequest(http.MethodPost, "/api/v1/files/upload", bytes.NewReader([]byte("x")))
	oversizedReq.ContentLength = (10 << 20) + (5 << 20)
	oversizedReq.Header.Set("Authorization", "Bearer "+token)
	oversizedReq.Header.Set("Content-Type", "multipart/form-data; boundary=abc")
	oversizedRec := httptest.NewRecorder()
	router.ServeHTTP(oversizedRec, oversizedReq)
	if oversizedRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload status = %d, want 413 (body=%s)", oversizedRec.Code, oversizedRec.Body.String())
	}
}

func TestMultipartFileBeforeFolderIDDecode413AndStorageStatsHTTP(t *testing.T) {
	router, token := setupFilesAPITest(t)

	// 1. Create folder and upload multipart where 'file' arrives BEFORE 'folder_id'.
	fRec := doJSONReq(t, router, http.MethodPost, "/api/v1/folders", map[string]any{"name": "Destino"}, token)
	if fRec.Code != http.StatusCreated {
		t.Fatalf("create folder status = %d", fRec.Code)
	}
	var folder domain.Folder
	_ = json.Unmarshal(fRec.Body.Bytes(), &folder)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "orden-inverso.txt")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write([]byte("contenido con folder_id al final"))
	_ = mw.WriteField("folder_id", folder.ID)
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/files/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("reverse-order upload status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var uploaded domain.File
	_ = json.Unmarshal(rec.Body.Bytes(), &uploaded)
	if uploaded.FolderID == nil || *uploaded.FolderID != folder.ID {
		t.Fatalf("expected file inside folder %q when folder_id comes after file, got %v", folder.ID, uploaded.FolderID)
	}

	// 2. GET /api/v1/storage/stats returns physical usage + 4-category breakdown + thumbnails.
	statsRec := doJSONReq(t, router, http.MethodGet, "/api/v1/storage/stats", nil, token)
	if statsRec.Code != http.StatusOK {
		t.Fatalf("GET /storage/stats status = %d, body = %s", statsRec.Code, statsRec.Body.String())
	}
	var stats service.StorageStats
	if err := json.Unmarshal(statsRec.Body.Bytes(), &stats); err != nil {
		t.Fatalf("unmarshal storage stats: %v", err)
	}
	wantBytes := int64(len("contenido con folder_id al final"))
	if stats.Files.UsedBytes != wantBytes || stats.Categories.TextBytes != wantBytes {
		t.Fatalf("unexpected storage stats: %+v", stats)
	}
	if stats.Files.MaxBytes != 5*1024*1024 || stats.Thumbnails.ThresholdPercent != 90 {
		t.Fatalf("unexpected limits in stats: %+v", stats)
	}

	// 3. Exceeding storage quota (5 MiB limit) via HTTP upload returns 507 STORAGE_QUOTA_EXCEEDED.
	tooMuchQuota := doMultipartUpload(t, router, token, "", "grande.bin", bytes.Repeat([]byte{0x7f}, 6*1024*1024))
	if tooMuchQuota.Code != http.StatusInsufficientStorage {
		t.Fatalf("quota exceeded status = %d, want 507 (body=%s)", tooMuchQuota.Code, tooMuchQuota.Body.String())
	}
	var qEnv ErrorEnvelope
	_ = json.Unmarshal(tooMuchQuota.Body.Bytes(), &qEnv)
	if qEnv.Error.Code != domain.ErrCodeStorageQuotaExceeded {
		t.Errorf("quota error code = %q, want %q", qEnv.Error.Code, domain.ErrCodeStorageQuotaExceeded)
	}

	// 4. Oversized JSON payload to decodeJSONWithLimit returns 413 PAYLOAD_TOO_LARGE (not 400).
	hugeJSON := bytes.NewBufferString(`{"name":"a.txt","content":"`)
	hugeJSON.Write(bytes.Repeat([]byte("z"), (10<<20)+1024))
	hugeJSON.WriteString(`"}`)
	jsonReq := httptest.NewRequest(http.MethodPost, "/api/v1/files/text", hugeJSON)
	jsonReq.Header.Set("Content-Type", "application/json")
	jsonReq.Header.Set("Authorization", "Bearer "+token)
	jsonRec := httptest.NewRecorder()
	router.ServeHTTP(jsonRec, jsonReq)
	if jsonRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized JSON status = %d, want 413 (body=%s)", jsonRec.Code, jsonRec.Body.String())
	}
	var jEnv ErrorEnvelope
	_ = json.Unmarshal(jsonRec.Body.Bytes(), &jEnv)
	if jEnv.Error.Code != domain.ErrCodePayloadTooLarge {
		t.Errorf("oversized JSON error code = %q, want %q", jEnv.Error.Code, domain.ErrCodePayloadTooLarge)
	}
}

func TestThumbnailEndpointsServeCacheDeleteAndTrashAccess(t *testing.T) {
	router, token := setupFilesAPITest(t)

	// Upload a plain-text file and wait briefly for background thumbnail worker.
	upRec := doMultipartUpload(t, router, token, "", "resumen.txt", []byte("Hola miniatura HTTP"))
	if upRec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", upRec.Code, upRec.Body.String())
	}
	var uploaded domain.File
	_ = json.Unmarshal(upRec.Body.Bytes(), &uploaded)

	// Poll briefly (max 2s) until thumbnail endpoint returns 200.
	var thumbRec *httptest.ResponseRecorder
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+uploaded.ID+"/thumbnail", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		thumbRec = httptest.NewRecorder()
		router.ServeHTTP(thumbRec, req)
		if thumbRec.Code == http.StatusOK {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if thumbRec == nil || thumbRec.Code != http.StatusOK {
		t.Fatalf("GET /thumbnail status = %d, want 200", thumbRec.Code)
	}
	if ct := thumbRec.Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Errorf("Content-Type = %q, want image/svg+xml", ct)
	}
	if csp := thumbRec.Header().Get("Content-Security-Policy"); csp != "sandbox" {
		t.Errorf("Content-Security-Policy = %q, want sandbox", csp)
	}
	etag := thumbRec.Header().Get("ETag")
	if etag != `"thumb-`+uploaded.ID+`-v1"` {
		t.Errorf("ETag = %q, want %q", etag, `"thumb-`+uploaded.ID+`-v1"`)
	}
	if cc := thumbRec.Header().Get("Cache-Control"); cc != "private, max-age=3600" {
		t.Errorf("Cache-Control = %q, want private, max-age=3600", cc)
	}

	// Conditional ETag request returns 304 Not Modified.
	condReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+uploaded.ID+"/thumbnail", nil)
	condReq.Header.Set("Authorization", "Bearer "+token)
	condReq.Header.Set("If-None-Match", etag)
	condRec := httptest.NewRecorder()
	router.ServeHTTP(condRec, condReq)
	if condRec.Code != http.StatusNotModified {
		t.Errorf("conditional GET /thumbnail status = %d, want 304", condRec.Code)
	}

	// GET /files/{id} reports has_thumbnail=true and thumbnail_version=1.
	metaRec := doJSONReq(t, router, http.MethodGet, "/api/v1/files/"+uploaded.ID, nil, token)
	var meta domain.File
	_ = json.Unmarshal(metaRec.Body.Bytes(), &meta)
	if !meta.HasThumbnail || meta.ThumbnailVersion != 1 {
		t.Errorf("file metadata thumbnail fields = (%v, %d), want (true, 1)", meta.HasThumbnail, meta.ThumbnailVersion)
	}

	// Move file to Trash: thumbnail MUST still be served (200 OK).
	delRec := doJSONReq(t, router, http.MethodDelete, "/api/v1/files/"+uploaded.ID, nil, token)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("delete file to trash status = %d", delRec.Code)
	}
	trashThumbReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+uploaded.ID+"/thumbnail", nil)
	trashThumbReq.Header.Set("Authorization", "Bearer "+token)
	trashThumbRec := httptest.NewRecorder()
	router.ServeHTTP(trashThumbRec, trashThumbReq)
	if trashThumbRec.Code != http.StatusOK {
		t.Fatalf("trashed file GET /thumbnail status = %d, want 200", trashThumbRec.Code)
	}

	// GET /storage/stats reports real non-zero thumbnails.used_bytes.
	statsBefore := doJSONReq(t, router, http.MethodGet, "/api/v1/storage/stats", nil, token)
	var st1 service.StorageStats
	_ = json.Unmarshal(statsBefore.Body.Bytes(), &st1)
	if st1.Thumbnails.UsedBytes <= 0 {
		t.Fatalf("expected thumbnails.used_bytes > 0 before clear, got %+v", st1.Thumbnails)
	}

	// DELETE /storage/thumbnails clears all thumbnails and returns updated stats with used_bytes=0.
	clearRec := doJSONReq(t, router, http.MethodDelete, "/api/v1/storage/thumbnails", nil, token)
	if clearRec.Code != http.StatusOK {
		t.Fatalf("DELETE /storage/thumbnails status = %d, body = %s", clearRec.Code, clearRec.Body.String())
	}
	var st2 service.StorageStats
	_ = json.Unmarshal(clearRec.Body.Bytes(), &st2)
	if st2.Thumbnails.UsedBytes != 0 {
		t.Fatalf("expected thumbnails.used_bytes == 0 after clear, got %+v", st2.Thumbnails)
	}

	// After clear, GET /thumbnail returns 404.
	afterClearReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+uploaded.ID+"/thumbnail", nil)
	afterClearReq.Header.Set("Authorization", "Bearer "+token)
	afterClearRec := httptest.NewRecorder()
	router.ServeHTTP(afterClearRec, afterClearReq)
	if afterClearRec.Code != http.StatusNotFound {
		t.Fatalf("GET /thumbnail after clear status = %d, want 404", afterClearRec.Code)
	}
}

func TestPreviewSVGFontZipEntriesAndTrashMetadata(t *testing.T) {
	router, token := setupFilesAPITest(t)

	// 1. SVG preview -> 200 with sandbox CSP and nosniff
	svgBody := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><circle cx="8" cy="8" r="6"/></svg>`)
	svgUp := doMultipartUpload(t, router, token, "", "icon.svg", svgBody)
	if svgUp.Code != http.StatusCreated {
		t.Fatalf("upload svg status = %d, body = %s", svgUp.Code, svgUp.Body.String())
	}
	var svgFile domain.File
	_ = json.Unmarshal(svgUp.Body.Bytes(), &svgFile)
	if !svgFile.IsPreviewable {
		t.Fatalf("expected svg to be previewable")
	}

	svgPvReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+svgFile.ID+"/preview", nil)
	svgPvReq.Header.Set("Authorization", "Bearer "+token)
	svgPvRec := httptest.NewRecorder()
	router.ServeHTTP(svgPvRec, svgPvReq)
	if svgPvRec.Code != http.StatusOK {
		t.Fatalf("svg preview status = %d, want 200", svgPvRec.Code)
	}
	if svgPvRec.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("svg preview CSP = %q, want sandbox", svgPvRec.Header().Get("Content-Security-Policy"))
	}
	if svgPvRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("svg preview nosniff = %q, want nosniff", svgPvRec.Header().Get("X-Content-Type-Options"))
	}

	// 2. Font (.woff2) preview -> 200 with sandbox CSP and font/woff2 MIME
	fontUp := doMultipartUpload(t, router, token, "", "NexxaSans.woff2", []byte{'w', 'O', 'F', '2', 0x00, 0x01, 0x00, 0x00})
	if fontUp.Code != http.StatusCreated {
		t.Fatalf("upload font status = %d, body = %s", fontUp.Code, fontUp.Body.String())
	}
	var fontFile domain.File
	_ = json.Unmarshal(fontUp.Body.Bytes(), &fontFile)
	if fontFile.MimeType != "font/woff2" || !fontFile.IsPreviewable {
		t.Fatalf("font file metadata = (mime=%q, previewable=%v), want (font/woff2, true)", fontFile.MimeType, fontFile.IsPreviewable)
	}
	fontPvReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+fontFile.ID+"/preview", nil)
	fontPvReq.Header.Set("Authorization", "Bearer "+token)
	fontPvRec := httptest.NewRecorder()
	router.ServeHTTP(fontPvRec, fontPvReq)
	if fontPvRec.Code != http.StatusOK {
		t.Fatalf("font preview status = %d, want 200", fontPvRec.Code)
	}

	// 3. Build a real ZIP archive and upload it
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	_, _ = zw.Create("docs/")
	fw, _ := zw.Create("docs/readme.txt")
	_, _ = fw.Write([]byte("Hola ZIP Nexxa"))
	_ = zw.Close()

	zipUp := doMultipartUpload(t, router, token, "", "paquete.zip", zipBuf.Bytes())
	if zipUp.Code != http.StatusCreated {
		t.Fatalf("upload zip status = %d, body = %s", zipUp.Code, zipUp.Body.String())
	}
	var zipFile domain.File
	_ = json.Unmarshal(zipUp.Body.Bytes(), &zipFile)

	// /preview on ZIP must return 415 PREVIEW_NOT_SUPPORTED
	zipPvReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+zipFile.ID+"/preview", nil)
	zipPvReq.Header.Set("Authorization", "Bearer "+token)
	zipPvRec := httptest.NewRecorder()
	router.ServeHTTP(zipPvRec, zipPvReq)
	if zipPvRec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("zip /preview status = %d, want 415", zipPvRec.Code)
	}
	var pvErr ErrorEnvelope
	_ = json.Unmarshal(zipPvRec.Body.Bytes(), &pvErr)
	if pvErr.Error.Code != domain.ErrCodePreviewNotSupported {
		t.Errorf("zip /preview error code = %q, want %q", pvErr.Error.Code, domain.ErrCodePreviewNotSupported)
	}
	if pvErr.Error.Message != "" {
		t.Errorf("zip /preview error message = %q, want empty (no warning text)", pvErr.Error.Message)
	}

	// GET /files/{id}/zip-entries lists the archive contents cleanly
	zeRec := doJSONReq(t, router, http.MethodGet, "/api/v1/files/"+zipFile.ID+"/zip-entries", nil, token)
	if zeRec.Code != http.StatusOK {
		t.Fatalf("GET /zip-entries status = %d, body = %s", zeRec.Code, zeRec.Body.String())
	}
	var ze service.ZipEntriesResult
	if err := json.Unmarshal(zeRec.Body.Bytes(), &ze); err != nil {
		t.Fatalf("unmarshal zip entries: %v", err)
	}
	if ze.TotalEntries != 2 || ze.Truncated || len(ze.Entries) != 2 {
		t.Fatalf("unexpected zip entries result: %+v", ze)
	}
	if !ze.Entries[0].IsDir || ze.Entries[1].Name != "docs/readme.txt" || ze.Entries[1].SizeBytes != int64(len("Hola ZIP Nexxa")) {
		t.Errorf("unexpected zip entries items: %+v", ze.Entries)
	}

	// Active ZIP on /trash/files/{id}/zip-entries must return 404 (strictly scoped to trashed files).
	activeTrashZipRec := doJSONReq(t, router, http.MethodGet, "/api/v1/trash/files/"+zipFile.ID+"/zip-entries", nil, token)
	if activeTrashZipRec.Code != http.StatusNotFound {
		t.Fatalf("active zip on /trash/files/{id}/zip-entries status = %d, want 404", activeTrashZipRec.Code)
	}

	// GET /files/{id}/zip-entries on non-ZIP returns 415 PREVIEW_NOT_SUPPORTED
	nonZipRec := doJSONReq(t, router, http.MethodGet, "/api/v1/files/"+svgFile.ID+"/zip-entries", nil, token)
	if nonZipRec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("non-zip /zip-entries status = %d, want 415", nonZipRec.Code)
	}

	// 4. Move ZIP & SVG to Trash: GET /trash exposes mime_type & is_plain_text, /files/{id}/zip-entries returns 404,
	// and /trash/files/{id}/zip-entries returns 200.
	if del := doJSONReq(t, router, http.MethodDelete, "/api/v1/files/"+zipFile.ID, nil, token); del.Code != http.StatusNoContent {
		t.Fatalf("delete zip status = %d", del.Code)
	}
	if del := doJSONReq(t, router, http.MethodDelete, "/api/v1/files/"+svgFile.ID, nil, token); del.Code != http.StatusNoContent {
		t.Fatalf("delete svg status = %d", del.Code)
	}

	trashRec := doJSONReq(t, router, http.MethodGet, "/api/v1/trash", nil, token)
	if trashRec.Code != http.StatusOK {
		t.Fatalf("GET /trash status = %d", trashRec.Code)
	}
	var trashResp struct {
		Items []repository.TrashItem `json:"items"`
	}
	_ = json.Unmarshal(trashRec.Body.Bytes(), &trashResp)
	foundSVG := false
	foundZIP := false
	for _, it := range trashResp.Items {
		if it.ItemID == svgFile.ID {
			foundSVG = true
			if it.MimeType != "image/svg+xml" || !it.IsPlainText || !it.IsPreviewable {
				t.Errorf("trashed svg metadata = (mime=%q, isPlain=%v, isPreviewable=%v), want (image/svg+xml, true, true)", it.MimeType, it.IsPlainText, it.IsPreviewable)
			}
		}
		if it.ItemID == zipFile.ID {
			foundZIP = true
			if it.IsPreviewable {
				t.Errorf("trashed zip should have is_previewable=false")
			}
		}
	}
	if !foundSVG {
		t.Errorf("trashed svg not found in GET /trash")
	}
	if !foundZIP {
		t.Errorf("trashed zip not found in GET /trash")
	}

	// Trashed ZIP on /trash/files/{id}/preview returns 415 PREVIEW_NOT_SUPPORTED with empty message.
	trashZipPvReq := httptest.NewRequest(http.MethodGet, "/api/v1/trash/files/"+zipFile.ID+"/preview", nil)
	trashZipPvReq.Header.Set("Authorization", "Bearer "+token)
	trashZipPvRec := httptest.NewRecorder()
	router.ServeHTTP(trashZipPvRec, trashZipPvReq)
	if trashZipPvRec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("trashed zip /preview status = %d, want 415", trashZipPvRec.Code)
	}
	var trashPvErr ErrorEnvelope
	_ = json.Unmarshal(trashZipPvRec.Body.Bytes(), &trashPvErr)
	if trashPvErr.Error.Code != domain.ErrCodePreviewNotSupported || trashPvErr.Error.Message != "" {
		t.Errorf("trashed zip /preview error = %+v, want code=%q message=\"\"", trashPvErr.Error, domain.ErrCodePreviewNotSupported)
	}

	// Trashed ZIP on active /files/{id}/zip-entries must return 404.
	trashedActiveZipRec := doJSONReq(t, router, http.MethodGet, "/api/v1/files/"+zipFile.ID+"/zip-entries", nil, token)
	if trashedActiveZipRec.Code != http.StatusNotFound {
		t.Fatalf("trashed zip on /files/{id}/zip-entries status = %d, want 404", trashedActiveZipRec.Code)
	}

	trashZipRec := doJSONReq(t, router, http.MethodGet, "/api/v1/trash/files/"+zipFile.ID+"/zip-entries", nil, token)
	if trashZipRec.Code != http.StatusOK {
		t.Fatalf("GET /trash/files/{id}/zip-entries status = %d, body = %s", trashZipRec.Code, trashZipRec.Body.String())
	}
}

func TestTextJSONBodyLimitDynamic(t *testing.T) {
	small := &filesHandler{files: service.NewFileService(nil, nil, nil, 10<<20, 1<<20)}
	if got := small.textJSONBodyLimit(); got != 10<<20 {
		t.Fatalf("small textJSONBodyLimit() = %d, want %d", got, 10<<20)
	}

	large := &filesHandler{files: service.NewFileService(nil, nil, nil, 50<<20, 8<<20)}
	wantLarge := int64((8<<20)*2 + (1 << 20))
	if got := large.textJSONBodyLimit(); got != wantLarge {
		t.Fatalf("large textJSONBodyLimit() = %d, want %d", got, wantLarge)
	}
}

func TestTrashRestoreAllHTTP(t *testing.T) {
	router, token := setupFilesAPITest(t)

	// 1. Empty trash returns 200 with zero counts.
	emptyRec := doJSONReq(t, router, http.MethodPost, "/api/v1/trash/restore-all", nil, token)
	if emptyRec.Code != http.StatusOK {
		t.Fatalf("POST /trash/restore-all (empty) status = %d, body = %s", emptyRec.Code, emptyRec.Body.String())
	}
	var emptyResp struct {
		Status        string `json:"status"`
		RestoredCount int    `json:"restored_count"`
		FoldersCount  int    `json:"folders_count"`
		FilesCount    int    `json:"files_count"`
		NotesCount    int    `json:"notes_count"`
	}
	if err := json.Unmarshal(emptyRec.Body.Bytes(), &emptyResp); err != nil {
		t.Fatalf("unmarshal empty restore-all: %v", err)
	}
	if emptyResp.Status != "restored" || emptyResp.RestoredCount != 0 {
		t.Fatalf("unexpected empty restore-all response: %+v", emptyResp)
	}

	// 2. Create folder + nested file + root file, trash them, and create a colliding root file.
	fRec := doJSONReq(t, router, http.MethodPost, "/api/v1/folders", map[string]any{"name": "Archivados"}, token)
	var folder domain.Folder
	_ = json.Unmarshal(fRec.Body.Bytes(), &folder)

	nestedRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"folder_id": folder.ID,
		"name":      "dentro.txt",
		"content":   "hola dentro",
	}, token)
	var nestedFile domain.File
	_ = json.Unmarshal(nestedRec.Body.Bytes(), &nestedFile)

	rootRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"name":    "doc.txt",
		"content": "version vieja",
	}, token)
	var rootFile domain.File
	_ = json.Unmarshal(rootRec.Body.Bytes(), &rootFile)

	// Soft-delete all.
	_ = doJSONReq(t, router, http.MethodDelete, "/api/v1/folders/"+folder.ID, nil, token)
	_ = doJSONReq(t, router, http.MethodDelete, "/api/v1/files/"+rootFile.ID, nil, token)

	// Create colliding active doc.txt.
	_ = doJSONReq(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"name":    "doc.txt",
		"content": "version nueva",
	}, token)

	// Restore all via HTTP.
	restoreRec := doJSONReq(t, router, http.MethodPost, "/api/v1/trash/restore-all", nil, token)
	if restoreRec.Code != http.StatusOK {
		t.Fatalf("POST /trash/restore-all status = %d, body = %s", restoreRec.Code, restoreRec.Body.String())
	}
	var resp struct {
		Status        string `json:"status"`
		RestoredCount int    `json:"restored_count"`
		FoldersCount  int    `json:"folders_count"`
		FilesCount    int    `json:"files_count"`
		NotesCount    int    `json:"notes_count"`
	}
	_ = json.Unmarshal(restoreRec.Body.Bytes(), &resp)
	if resp.Status != "restored" || resp.RestoredCount != 2 || resp.FoldersCount != 1 || resp.FilesCount != 1 || resp.NotesCount != 0 {
		t.Fatalf("unexpected restore-all response: %+v", resp)
	}

	// Trash is now empty.
	trashRec := doJSONReq(t, router, http.MethodGet, "/api/v1/trash", nil, token)
	var trashList struct {
		Items []repository.TrashItem `json:"items"`
	}
	_ = json.Unmarshal(trashRec.Body.Bytes(), &trashList)
	if len(trashList.Items) != 0 {
		t.Fatalf("expected 0 trash items after restore-all, got %d", len(trashList.Items))
	}

	// Colliding root file was renamed on restore.
	gotRoot := doJSONReq(t, router, http.MethodGet, "/api/v1/files/"+rootFile.ID, nil, token)
	if gotRoot.Code != http.StatusOK {
		t.Fatalf("GET restored rootFile status = %d", gotRoot.Code)
	}
	var restored domain.File
	_ = json.Unmarshal(gotRoot.Body.Bytes(), &restored)
	if restored.Name != "doc (restaurado).txt" {
		t.Errorf("restored rootFile name = %q, want 'doc (restaurado).txt'", restored.Name)
	}
}
