package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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

	// 4. Preview inline for PNG -> 200 with sandbox; frame-ancestors 'self' CSP
	pvReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+pngFile.ID+"/preview", nil)
	pvReq.Header.Set("Authorization", "Bearer "+token)
	pvRec := httptest.NewRecorder()
	router.ServeHTTP(pvRec, pvReq)
	if pvRec.Code != http.StatusOK {
		t.Fatalf("preview status = %d, want 200", pvRec.Code)
	}
	if pvRec.Header().Get("Content-Security-Policy") != "sandbox; frame-ancestors 'self'" {
		t.Errorf("expected CSP sandbox; frame-ancestors 'self' on preview, got %q", pvRec.Header().Get("Content-Security-Policy"))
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
	if csp := thumbRec.Header().Get("Content-Security-Policy"); csp != previewCSPSVG {
		t.Errorf("Content-Security-Policy = %q, want %q", csp, previewCSPSVG)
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
	if svgPvRec.Header().Get("Content-Security-Policy") != previewCSPSVG {
		t.Errorf("svg preview CSP = %q, want %q", svgPvRec.Header().Get("Content-Security-Policy"), previewCSPSVG)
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
	if pvErr.Error.Message != "Este archivo no admite vista previa integrada." {
		t.Errorf("zip /preview error message = %q, want %q", pvErr.Error.Message, "Este archivo no admite vista previa integrada.")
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

	// Trashed ZIP on /trash/files/{id}/preview returns 415 PREVIEW_NOT_SUPPORTED with non-empty message.
	trashZipPvReq := httptest.NewRequest(http.MethodGet, "/api/v1/trash/files/"+zipFile.ID+"/preview", nil)
	trashZipPvReq.Header.Set("Authorization", "Bearer "+token)
	trashZipPvRec := httptest.NewRecorder()
	router.ServeHTTP(trashZipPvRec, trashZipPvReq)
	if trashZipPvRec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("trashed zip /preview status = %d, want 415", trashZipPvRec.Code)
	}
	var trashPvErr ErrorEnvelope
	_ = json.Unmarshal(trashZipPvRec.Body.Bytes(), &trashPvErr)
	if trashPvErr.Error.Code != domain.ErrCodePreviewNotSupported || trashPvErr.Error.Message != "Este archivo no admite vista previa integrada." {
		t.Errorf("trashed zip /preview error = %+v, want code=%q message=%q", trashPvErr.Error, domain.ErrCodePreviewNotSupported, "Este archivo no admite vista previa integrada.")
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

func TestFilesDownloadTicketStreamingSecurityFlow(t *testing.T) {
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
	trashSvc := service.NewTrashService(trashRepo, blobs, 30, 1*1024*1024)
	ticketStore := security.NewDownloadTicketStore(60*time.Second, 100)

	_, tempPass, err := authSvc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}
	initialLogin, err := authSvc.Login(ctx, service.LoginInput{
		Username: "admin", Password: tempPass, ClientType: domain.ClientTypeMobile,
	})
	if err != nil {
		t.Fatalf("initial Login: %v", err)
	}

	router := NewRouter(ServerConfig{
		Version:             "1.0.0-test",
		CookieSecure:        "false",
		Logger:              discardLogger(),
		DB:                  db,
		AuthService:         authSvc,
		FileService:         fileSvc,
		TrashService:        trashSvc,
		TokenManager:        tm,
		DownloadTicketStore: ticketStore,
	})

	// 1. User with must_change_password=true must be blocked with 403 from issuing download tickets.
	unreadyRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/nonexistent/download-ticket", nil, initialLogin.AccessToken)
	if unreadyRec.Code != http.StatusForbidden {
		t.Fatalf("POST download-ticket while must_change_password=true status = %d, want 403", unreadyRec.Code)
	}

	// Complete initial credential change.
	initialClaims, _ := tm.ParseAccessToken(initialLogin.AccessToken)
	updated, err := authSvc.UpdateCredentials(ctx, initialLogin.User.ID, initialClaims.SessionID, service.UpdateCredentialsInput{
		CurrentPassword: tempPass, NewUsername: "angel", NewPassword: "StrongPassword#1",
	})
	if err != nil {
		t.Fatalf("UpdateCredentials: %v", err)
	}
	token := updated.AccessToken

	// 2. Upload two files to test valid ticket, single-use, wrong-file rejection, and missing blob.
	payload1 := []byte("contenido-en-streaming-archivo-uno")
	up1 := doMultipartUpload(t, router, token, "", "reporte.bin", payload1)
	if up1.Code != http.StatusCreated {
		t.Fatalf("upload file 1 status = %d, body = %s", up1.Code, up1.Body.String())
	}
	var file1 domain.File
	_ = json.Unmarshal(up1.Body.Bytes(), &file1)

	payload2 := []byte("segundo-archivo-distinto")
	up2 := doMultipartUpload(t, router, token, "", "otro.bin", payload2)
	if up2.Code != http.StatusCreated {
		t.Fatalf("upload file 2 status = %d, body = %s", up2.Code, up2.Body.String())
	}
	var file2 domain.File
	_ = json.Unmarshal(up2.Body.Bytes(), &file2)

	// 3. Unauthenticated ticket issuance and nonexistent file are rejected.
	if rec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/"+file1.ID+"/download-ticket", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated download-ticket status = %d, want 401", rec.Code)
	}
	if rec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/no-existe/download-ticket", nil, token); rec.Code != http.StatusNotFound {
		t.Fatalf("missing file download-ticket status = %d, want 404", rec.Code)
	}

	// 4. Issue ticket for file1 -> 200 with ticket, expires_in_seconds=60, download_url.
	type ticketResp struct {
		Ticket           string `json:"ticket"`
		ExpiresInSeconds int    `json:"expires_in_seconds"`
		DownloadURL      string `json:"download_url"`
	}
	issueRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/"+file1.ID+"/download-ticket", nil, token)
	if issueRec.Code != http.StatusOK {
		t.Fatalf("POST download-ticket status = %d, body = %s", issueRec.Code, issueRec.Body.String())
	}
	if got := issueRec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("POST download-ticket Cache-Control = %q, want no-store", got)
	}
	var tResp ticketResp
	if err := json.Unmarshal(issueRec.Body.Bytes(), &tResp); err != nil {
		t.Fatalf("unmarshal ticketResp: %v", err)
	}
	if tResp.Ticket == "" || tResp.ExpiresInSeconds != 60 || !strings.HasPrefix(tResp.DownloadURL, "/api/v1/files/"+file1.ID+"/download?ticket=") {
		t.Fatalf("unexpected ticketResp: %+v", tResp)
	}

	// 5. Using file1's ticket against file2 must be rejected with 401.
	wrongFileReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+file2.ID+"/download?ticket="+tResp.Ticket, nil)
	wrongFileRec := httptest.NewRecorder()
	router.ServeHTTP(wrongFileRec, wrongFileReq)
	if wrongFileRec.Code != http.StatusUnauthorized {
		t.Fatalf("ticket on wrong file status = %d, want 401", wrongFileRec.Code)
	}

	// 6. Valid ticket supports HEAD + full GET + multiple Range requests within 60s TTL (NO Authorization header).
	headReq := httptest.NewRequest(http.MethodHead, tResp.DownloadURL, nil)
	headRec := httptest.NewRecorder()
	router.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusOK {
		t.Fatalf("ticket HEAD download status = %d, want 200", headRec.Code)
	}
	if headRec.Body.Len() != 0 {
		t.Fatalf("ticket HEAD download expected empty body, got %d bytes", headRec.Body.Len())
	}
	if headRec.Header().Get("Cache-Control") != "no-store" || headRec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("ticket HEAD missing security headers: Cache-Control=%q Referrer-Policy=%q",
			headRec.Header().Get("Cache-Control"), headRec.Header().Get("Referrer-Policy"))
	}

	dlReq := httptest.NewRequest(http.MethodGet, tResp.DownloadURL, nil)
	dlRec := httptest.NewRecorder()
	router.ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusOK {
		t.Fatalf("ticket download status = %d, want 200, body = %s", dlRec.Code, dlRec.Body.String())
	}
	if !bytes.Equal(dlRec.Body.Bytes(), payload1) {
		t.Fatalf("ticket download body = %q, want %q", dlRec.Body.String(), string(payload1))
	}
	if cd := dlRec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") {
		t.Errorf("Content-Disposition = %q, want attachment", cd)
	}
	if cc := dlRec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if rp := dlRec.Header().Get("Referrer-Policy"); rp != "no-referrer" {
		t.Errorf("Referrer-Policy = %q, want no-referrer", rp)
	}

	// 7. Reusing the exact same download ticket for multiple Range requests within 60s succeeds,
	//    while using it against /preview or /trash/files/{id}/preview is rejected with 401 (scope enforcement).
	range1Req := httptest.NewRequest(http.MethodGet, tResp.DownloadURL, nil)
	range1Req.Header.Set("Range", "bytes=0-8")
	range1Rec := httptest.NewRecorder()
	router.ServeHTTP(range1Rec, range1Req)
	if range1Rec.Code != http.StatusPartialContent || range1Rec.Body.String() != "contenido" {
		t.Fatalf("ticket Range #1 status=%d body=%q, want 206 'contenido'", range1Rec.Code, range1Rec.Body.String())
	}

	range2Req := httptest.NewRequest(http.MethodGet, tResp.DownloadURL, nil)
	range2Req.Header.Set("Range", "bytes=10-11")
	range2Rec := httptest.NewRecorder()
	router.ServeHTTP(range2Rec, range2Req)
	if range2Rec.Code != http.StatusPartialContent || range2Rec.Body.String() != "en" {
		t.Fatalf("ticket Range #2 status=%d body=%q, want 206 'en'", range2Rec.Code, range2Rec.Body.String())
	}

	wrongScopePreviewReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+file1.ID+"/preview?ticket="+tResp.Ticket, nil)
	wrongScopePreviewRec := httptest.NewRecorder()
	router.ServeHTTP(wrongScopePreviewRec, wrongScopePreviewReq)
	if wrongScopePreviewRec.Code != http.StatusUnauthorized {
		t.Fatalf("download ticket on /preview status = %d, want 401", wrongScopePreviewRec.Code)
	}

	wrongScopeTrashReq := httptest.NewRequest(http.MethodGet, "/api/v1/trash/files/"+file1.ID+"/preview?ticket="+tResp.Ticket, nil)
	wrongScopeTrashRec := httptest.NewRecorder()
	router.ServeHTTP(wrongScopeTrashRec, wrongScopeTrashReq)
	if wrongScopeTrashRec.Code != http.StatusUnauthorized {
		t.Fatalf("download ticket on /trash/files/{id}/preview status = %d, want 401", wrongScopeTrashRec.Code)
	}

	// 8. Bearer Authorization download still works (including Range) and carries security headers.
	bearerReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+file1.ID+"/download", nil)
	bearerReq.Header.Set("Authorization", "Bearer "+token)
	bearerReq.Header.Set("Range", "bytes=0-8")
	bearerRec := httptest.NewRecorder()
	router.ServeHTTP(bearerRec, bearerReq)
	if bearerRec.Code != http.StatusPartialContent || bearerRec.Body.String() != "contenido" {
		t.Fatalf("Bearer Range download status=%d body=%q, want 206 'contenido'", bearerRec.Code, bearerRec.Body.String())
	}
	if bearerRec.Header().Get("Cache-Control") != "no-store" || bearerRec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("Bearer download missing security headers: Cache-Control=%q Referrer-Policy=%q",
			bearerRec.Header().Get("Cache-Control"), bearerRec.Header().Get("Referrer-Policy"))
	}

	// 9. Missing both Bearer and ticket must return 401.
	noAuthReq := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+file1.ID+"/download", nil)
	noAuthRec := httptest.NewRecorder()
	router.ServeHTTP(noAuthRec, noAuthReq)
	if noAuthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated download status = %d, want 401", noAuthRec.Code)
	}

	// 10. Revoking the session after ticket issuance must reject the ticket with 401.
	issue2Rec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/"+file1.ID+"/download-ticket", nil, token)
	if issue2Rec.Code != http.StatusOK {
		t.Fatalf("second ticket issue status = %d", issue2Rec.Code)
	}
	var tResp2 ticketResp
	_ = json.Unmarshal(issue2Rec.Body.Bytes(), &tResp2)

	logoutRec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/logout", nil, token)
	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", logoutRec.Code)
	}

	revokedReq := httptest.NewRequest(http.MethodGet, tResp2.DownloadURL, nil)
	revokedRec := httptest.NewRecorder()
	router.ServeHTTP(revokedRec, revokedReq)
	if revokedRec.Code != http.StatusUnauthorized {
		t.Fatalf("ticket after session revoke status = %d, want 401", revokedRec.Code)
	}

	// 11. Re-login and verify missing blob on disk fails ticket issuance with 404.
	relogin, err := authSvc.Login(ctx, service.LoginInput{
		Username: "angel", Password: "StrongPassword#1", ClientType: domain.ClientTypeMobile,
	})
	if err != nil {
		t.Fatalf("relogin: %v", err)
	}
	storedFile2, err := fileRepo.GetByID(ctx, relogin.User.ID, file2.ID)
	if err != nil {
		t.Fatalf("fileRepo.GetByID: %v", err)
	}
	if err := blobs.Delete(storedFile2.BlobID); err != nil {
		t.Fatalf("blobs.Delete: %v", err)
	}
	missingBlobRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/"+file2.ID+"/download-ticket", nil, relogin.AccessToken)
	if missingBlobRec.Code != http.StatusNotFound {
		t.Fatalf("download-ticket for missing blob status = %d, want 404", missingBlobRec.Code)
	}
}

func TestFilesDownloadTicketExpirationRejected(t *testing.T) {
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

	authSvc := service.NewAuthService(repository.NewUserRepository(db), repository.NewSessionRepository(db), hasher, tm)
	fileSvc := service.NewFileService(repository.NewFolderRepository(db), repository.NewFileRepository(db), blobs, 10*1024*1024, 1*1024*1024)
	trashSvc := service.NewTrashService(repository.NewTrashRepository(db), blobs, 30, 1*1024*1024)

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

	shortTickets := security.NewDownloadTicketStore(30*time.Millisecond, 100)
	router := NewRouter(ServerConfig{
		Version:             "1.0.0-test",
		CookieSecure:        "false",
		Logger:              discardLogger(),
		DB:                  db,
		AuthService:         authSvc,
		FileService:         fileSvc,
		TrashService:        trashSvc,
		TokenManager:        tm,
		DownloadTicketStore: shortTickets,
	})

	upRec := doMultipartUpload(t, router, updated.AccessToken, "", "ephemeral.txt", []byte("expira pronto"))
	if upRec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d", upRec.Code)
	}
	var f domain.File
	_ = json.Unmarshal(upRec.Body.Bytes(), &f)

	issueRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/"+f.ID+"/download-ticket", nil, updated.AccessToken)
	if issueRec.Code != http.StatusOK {
		t.Fatalf("issue ticket status = %d", issueRec.Code)
	}
	var resp struct {
		DownloadURL string `json:"download_url"`
	}
	_ = json.Unmarshal(issueRec.Body.Bytes(), &resp)

	time.Sleep(60 * time.Millisecond)

	expReq := httptest.NewRequest(http.MethodGet, resp.DownloadURL, nil)
	expRec := httptest.NewRecorder()
	router.ServeHTTP(expRec, expReq)
	if expRec.Code != http.StatusUnauthorized {
		t.Fatalf("expired ticket download status = %d, want 401", expRec.Code)
	}
}

func TestFilesPreviewTicketStreamingScopeAndTrashFlow(t *testing.T) {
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

	authSvc := service.NewAuthService(repository.NewUserRepository(db), repository.NewSessionRepository(db), hasher, tm)
	fileSvc := service.NewFileService(repository.NewFolderRepository(db), repository.NewFileRepository(db), blobs, 10*1024*1024, 1*1024*1024)
	trashSvc := service.NewTrashService(repository.NewTrashRepository(db), blobs, 30, 1*1024*1024)
	ticketStore := security.NewDownloadTicketStore(60*time.Second, 100)

	_, tempPass, err := authSvc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}
	initialLogin, err := authSvc.Login(ctx, service.LoginInput{
		Username: "admin", Password: tempPass, ClientType: domain.ClientTypeMobile,
	})
	if err != nil {
		t.Fatalf("initial Login: %v", err)
	}

	router := NewRouter(ServerConfig{
		Version:             "1.0.0-test",
		CookieSecure:        "false",
		Logger:              discardLogger(),
		DB:                  db,
		AuthService:         authSvc,
		FileService:         fileSvc,
		TrashService:        trashSvc,
		TokenManager:        tm,
		DownloadTicketStore: ticketStore,
	})

	// must_change_password=true blocked with 403 on preview-ticket endpoints.
	if rec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/any/preview-ticket", nil, initialLogin.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("POST preview-ticket while must_change_password=true status = %d, want 403", rec.Code)
	}
	if rec := doJSONReq(t, router, http.MethodPost, "/api/v1/trash/files/any/preview-ticket", nil, initialLogin.AccessToken); rec.Code != http.StatusForbidden {
		t.Fatalf("POST trash preview-ticket while must_change_password=true status = %d, want 403", rec.Code)
	}

	claims, _ := tm.ParseAccessToken(initialLogin.AccessToken)
	updated, err := authSvc.UpdateCredentials(ctx, initialLogin.User.ID, claims.SessionID, service.UpdateCredentialsInput{
		CurrentPassword: tempPass, NewUsername: "angel", NewPassword: "StrongPassword#1",
	})
	if err != nil {
		t.Fatalf("UpdateCredentials: %v", err)
	}
	token := updated.AccessToken

	// Upload a previewable PDF, another previewable PDF (to trash), and a non-previewable binary.
	pdfPayload := []byte("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")
	upPDF1 := doMultipartUpload(t, router, token, "", "manual.pdf", pdfPayload)
	if upPDF1.Code != http.StatusCreated {
		t.Fatalf("upload pdf1 status = %d, body = %s", upPDF1.Code, upPDF1.Body.String())
	}
	var pdf1 domain.File
	_ = json.Unmarshal(upPDF1.Body.Bytes(), &pdf1)

	pdf2Payload := []byte("%PDF-1.7\n2 0 obj\n<< /Trash true >>\nendobj\n%%EOF\n")
	upPDF2 := doMultipartUpload(t, router, token, "", "borrado.pdf", pdf2Payload)
	if upPDF2.Code != http.StatusCreated {
		t.Fatalf("upload pdf2 status = %d, body = %s", upPDF2.Code, upPDF2.Body.String())
	}
	var pdf2 domain.File
	_ = json.Unmarshal(upPDF2.Body.Bytes(), &pdf2)

	upBin := doMultipartUpload(t, router, token, "", "app.bin", []byte{0x00, 0x01, 0x02, 0x03})
	if upBin.Code != http.StatusCreated {
		t.Fatalf("upload bin status = %d, body = %s", upBin.Code, upBin.Body.String())
	}
	var binFile domain.File
	_ = json.Unmarshal(upBin.Body.Bytes(), &binFile)

	// Non-previewable file rejected with 415 PREVIEW_NOT_SUPPORTED on preview-ticket.
	unsupRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/"+binFile.ID+"/preview-ticket", nil, token)
	if unsupRec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("preview-ticket on non-previewable file status = %d, want 415", unsupRec.Code)
	}
	var unsupErr ErrorEnvelope
	_ = json.Unmarshal(unsupRec.Body.Bytes(), &unsupErr)
	if unsupErr.Error.Code != domain.ErrCodePreviewNotSupported || unsupErr.Error.Message != "Este archivo no admite vista previa integrada." {
		t.Fatalf("preview-ticket error = %+v, want code=%q message=%q", unsupErr.Error, domain.ErrCodePreviewNotSupported, "Este archivo no admite vista previa integrada.")
	}

	// Issue active preview ticket.
	type previewTicketResp struct {
		Ticket           string `json:"ticket"`
		ExpiresInSeconds int    `json:"expires_in_seconds"`
		PreviewURL       string `json:"preview_url"`
	}
	pvTicketRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/"+pdf1.ID+"/preview-ticket", nil, token)
	if pvTicketRec.Code != http.StatusOK {
		t.Fatalf("POST preview-ticket status = %d, body = %s", pvTicketRec.Code, pvTicketRec.Body.String())
	}
	if pvTicketRec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("preview-ticket Cache-Control = %q, want no-store", pvTicketRec.Header().Get("Cache-Control"))
	}
	var pvResp previewTicketResp
	if err := json.Unmarshal(pvTicketRec.Body.Bytes(), &pvResp); err != nil {
		t.Fatalf("unmarshal previewTicketResp: %v", err)
	}
	pvClaim, ok := ticketStore.Validate(pvResp.Ticket, pdf1.ID, security.TicketScopePreview)
	if !ok {
		t.Fatalf("issued preview ticket did not validate in store")
	}
	wantPvExp := int(math.Round(time.Until(pvClaim.ExpiresAt).Seconds()))
	if pvResp.Ticket == "" || pvResp.ExpiresInSeconds < 1 || math.Abs(float64(pvResp.ExpiresInSeconds-wantPvExp)) > 2 || !strings.HasPrefix(pvResp.PreviewURL, "/api/v1/files/"+pdf1.ID+"/preview?ticket=") {
		t.Fatalf("unexpected previewTicketResp: %+v (want expires_in_seconds~=%d)", pvResp, wantPvExp)
	}

	// HEAD + multiple Range requests succeed with the same preview ticket within 60s.
	headReq := httptest.NewRequest(http.MethodHead, pvResp.PreviewURL, nil)
	headRec := httptest.NewRecorder()
	router.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD /preview?ticket status=%d bodyLen=%d, want 200 & 0", headRec.Code, headRec.Body.Len())
	}
	if headRec.Header().Get("Cache-Control") != "no-store" || headRec.Header().Get("Referrer-Policy") != "no-referrer" || headRec.Header().Get("Content-Security-Policy") != "default-src 'none'; object-src 'self'; frame-ancestors 'self'" {
		t.Errorf("HEAD /preview?ticket missing security headers: cc=%q rp=%q csp=%q",
			headRec.Header().Get("Cache-Control"), headRec.Header().Get("Referrer-Policy"), headRec.Header().Get("Content-Security-Policy"))
	}

	r1Req := httptest.NewRequest(http.MethodGet, pvResp.PreviewURL, nil)
	r1Req.Header.Set("Range", "bytes=0-7")
	r1Rec := httptest.NewRecorder()
	router.ServeHTTP(r1Rec, r1Req)
	if r1Rec.Code != http.StatusPartialContent || r1Rec.Body.String() != "%PDF-1.7" {
		t.Fatalf("preview Range #1 status=%d body=%q, want 206 '%%PDF-1.7'", r1Rec.Code, r1Rec.Body.String())
	}

	r2Req := httptest.NewRequest(http.MethodGet, pvResp.PreviewURL, nil)
	r2Req.Header.Set("Range", "bytes=9-15")
	r2Rec := httptest.NewRecorder()
	router.ServeHTTP(r2Rec, r2Req)
	if r2Rec.Code != http.StatusPartialContent || r2Rec.Body.String() != "1 0 obj" {
		t.Fatalf("preview Range #2 status=%d body=%q, want 206 '1 0 obj'", r2Rec.Code, r2Rec.Body.String())
	}
	if r2Rec.Header().Get("Cache-Control") != "no-store" || r2Rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("preview Range #2 missing no-store/no-referrer headers")
	}

	// Scope enforcement: preview ticket MUST NOT work on /download, wrong fileID, or /trash/files/{id}/preview.
	for _, tc := range []struct {
		name string
		path string
	}{
		{"preview ticket on /download", "/api/v1/files/" + pdf1.ID + "/download?ticket=" + pvResp.Ticket},
		{"preview ticket on wrong file", "/api/v1/files/" + pdf2.ID + "/preview?ticket=" + pvResp.Ticket},
		{"preview ticket on trash preview", "/api/v1/trash/files/" + pdf1.ID + "/preview?ticket=" + pvResp.Ticket},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", tc.name, rec.Code)
		}
	}

	// Soft-delete pdf2 and test trash preview ticket flow.
	delRec := doJSONReq(t, router, http.MethodDelete, "/api/v1/files/"+pdf2.ID, nil, token)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE pdf2 status = %d", delRec.Code)
	}
	if rec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/"+pdf2.ID+"/preview-ticket", nil, token); rec.Code != http.StatusNotFound {
		t.Fatalf("active preview-ticket for trashed file status = %d, want 404", rec.Code)
	}

	trashTicketRec := doJSONReq(t, router, http.MethodPost, "/api/v1/trash/files/"+pdf2.ID+"/preview-ticket", nil, token)
	if trashTicketRec.Code != http.StatusOK {
		t.Fatalf("POST trash preview-ticket status = %d, body = %s", trashTicketRec.Code, trashTicketRec.Body.String())
	}
	var trashPvResp previewTicketResp
	_ = json.Unmarshal(trashTicketRec.Body.Bytes(), &trashPvResp)
	trashClaim, ok := ticketStore.Validate(trashPvResp.Ticket, pdf2.ID, security.TicketScopeTrashPreview)
	if !ok {
		t.Fatalf("issued trash preview ticket did not validate in store")
	}
	wantTrashExp := int(math.Round(time.Until(trashClaim.ExpiresAt).Seconds()))
	if trashPvResp.Ticket == "" || trashPvResp.ExpiresInSeconds < 1 || math.Abs(float64(trashPvResp.ExpiresInSeconds-wantTrashExp)) > 2 || !strings.HasPrefix(trashPvResp.PreviewURL, "/api/v1/trash/files/"+pdf2.ID+"/preview?ticket=") {
		t.Fatalf("unexpected trash previewTicketResp: %+v (want expires_in_seconds~=%d)", trashPvResp, wantTrashExp)
	}

	// HEAD + multiple Range on /trash/files/{id}/preview?ticket=...
	trHeadRec := httptest.NewRecorder()
	router.ServeHTTP(trHeadRec, httptest.NewRequest(http.MethodHead, trashPvResp.PreviewURL, nil))
	if trHeadRec.Code != http.StatusOK || trHeadRec.Body.Len() != 0 {
		t.Fatalf("HEAD trash preview status=%d bodyLen=%d, want 200 & 0", trHeadRec.Code, trHeadRec.Body.Len())
	}
	trRangeReq := httptest.NewRequest(http.MethodGet, trashPvResp.PreviewURL, nil)
	trRangeReq.Header.Set("Range", "bytes=0-7")
	trRangeRec := httptest.NewRecorder()
	router.ServeHTTP(trRangeRec, trRangeReq)
	if trRangeRec.Code != http.StatusPartialContent || trRangeRec.Body.String() != "%PDF-1.7" {
		t.Fatalf("trash preview Range status=%d body=%q, want 206 '%%PDF-1.7'", trRangeRec.Code, trRangeRec.Body.String())
	}
	if trRangeRec.Header().Get("Cache-Control") != "no-store" || trRangeRec.Header().Get("Referrer-Policy") != "no-referrer" || trRangeRec.Header().Get("Content-Security-Policy") != "default-src 'none'; object-src 'self'; frame-ancestors 'self'" {
		t.Errorf("trash preview missing security headers: cc=%q rp=%q csp=%q",
			trRangeRec.Header().Get("Cache-Control"), trRangeRec.Header().Get("Referrer-Policy"), trRangeRec.Header().Get("Content-Security-Policy"))
	}

	// trash_preview ticket MUST NOT work on active /preview or /download.
	for _, tc := range []struct {
		name string
		path string
	}{
		{"trash_preview ticket on active /preview", "/api/v1/files/" + pdf2.ID + "/preview?ticket=" + trashPvResp.Ticket},
		{"trash_preview ticket on /download", "/api/v1/files/" + pdf2.ID + "/download?ticket=" + trashPvResp.Ticket},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", tc.name, rec.Code)
		}
	}

	// Session revocation immediately invalidates active preview and trash_preview tickets (0ms).
	logoutRec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/logout", nil, token)
	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", logoutRec.Code)
	}

	revokedPvRec := httptest.NewRecorder()
	router.ServeHTTP(revokedPvRec, httptest.NewRequest(http.MethodGet, pvResp.PreviewURL, nil))
	if revokedPvRec.Code != http.StatusUnauthorized {
		t.Fatalf("preview ticket after logout status = %d, want 401", revokedPvRec.Code)
	}

	revokedTrashRec := httptest.NewRecorder()
	router.ServeHTTP(revokedTrashRec, httptest.NewRequest(http.MethodGet, trashPvResp.PreviewURL, nil))
	if revokedTrashRec.Code != http.StatusUnauthorized {
		t.Fatalf("trash preview ticket after logout status = %d, want 401", revokedTrashRec.Code)
	}

	if ticketStore.Len() != 0 {
		t.Fatalf("expected revoked session tickets to be evicted from store, got len=%d", ticketStore.Len())
	}
}

func TestPreviewCSPPolicyPDFvsSVGAndImageActiveAndTrash(t *testing.T) {
	router, token := setupFilesAPITest(t)

	pdfUp := doMultipartUpload(t, router, token, "", "manual.pdf", []byte("%PDF-1.7\n1 0 obj\n<<>>\nendobj\n%%EOF\n"))
	if pdfUp.Code != http.StatusCreated {
		t.Fatalf("upload pdf status = %d, body = %s", pdfUp.Code, pdfUp.Body.String())
	}
	var pdfFile domain.File
	_ = json.Unmarshal(pdfUp.Body.Bytes(), &pdfFile)

	svgUp := doMultipartUpload(t, router, token, "", "vector.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><circle cx="5" cy="5" r="4"/></svg>`))
	if svgUp.Code != http.StatusCreated {
		t.Fatalf("upload svg status = %d, body = %s", svgUp.Code, svgUp.Body.String())
	}
	var svgFile domain.File
	_ = json.Unmarshal(svgUp.Body.Bytes(), &svgFile)

	const wantPDFCSP = "default-src 'none'; object-src 'self'; frame-ancestors 'self'"
	const wantSVGCSP = "sandbox; default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'"
	const wantSandboxCSP = "sandbox; frame-ancestors 'self'"

	pngUp := doMultipartUpload(t, router, token, "", "pic.png", []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89,
	})
	if pngUp.Code != http.StatusCreated {
		t.Fatalf("upload png status = %d, body = %s", pngUp.Code, pngUp.Body.String())
	}
	var pngFile domain.File
	_ = json.Unmarshal(pngUp.Body.Bytes(), &pngFile)

	checkHeaders := func(label, urlPath, wantCSP string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, urlPath, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200 (body=%s)", label, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != wantCSP {
			t.Errorf("%s CSP = %q, want %q", label, got, wantCSP)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s X-Content-Type-Options = %q, want nosniff", label, got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s Cache-Control = %q, want no-store", label, got)
		}
		if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("%s Referrer-Policy = %q, want no-referrer", label, got)
		}
	}

	// Active previews
	checkHeaders("active pdf", "/api/v1/files/"+pdfFile.ID+"/preview", wantPDFCSP)
	checkHeaders("active svg", "/api/v1/files/"+svgFile.ID+"/preview", wantSVGCSP)
	checkHeaders("active png", "/api/v1/files/"+pngFile.ID+"/preview", wantSandboxCSP)

	// Move to Trash and verify trashed previews apply the exact same per-MIME CSP
	if del := doJSONReq(t, router, http.MethodDelete, "/api/v1/files/"+pdfFile.ID, nil, token); del.Code != http.StatusNoContent {
		t.Fatalf("delete pdf status = %d", del.Code)
	}
	if del := doJSONReq(t, router, http.MethodDelete, "/api/v1/files/"+svgFile.ID, nil, token); del.Code != http.StatusNoContent {
		t.Fatalf("delete svg status = %d", del.Code)
	}
	if del := doJSONReq(t, router, http.MethodDelete, "/api/v1/files/"+pngFile.ID, nil, token); del.Code != http.StatusNoContent {
		t.Fatalf("delete png status = %d", del.Code)
	}
	checkHeaders("trashed pdf", "/api/v1/trash/files/"+pdfFile.ID+"/preview", wantPDFCSP)
	checkHeaders("trashed svg", "/api/v1/trash/files/"+svgFile.ID+"/preview", wantSVGCSP)
	checkHeaders("trashed png", "/api/v1/trash/files/"+pngFile.ID+"/preview", wantSandboxCSP)
}

func TestMultipartUploadLargeFramingOverheadDoesNotFalseReject507(t *testing.T) {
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

	authSvc := service.NewAuthService(repository.NewUserRepository(db), repository.NewSessionRepository(db), hasher, tm)
	fileRepo := repository.NewFileRepository(db)
	fileSvc := service.NewFileService(repository.NewFolderRepository(db), fileRepo, blobs, 10*1024*1024, 1*1024*1024)
	// Tight quota: 1000 bytes total.
	storageSvc := service.NewStorageService(fileRepo, blobs, 1000, 1024)
	fileSvc.SetStorageService(storageSvc)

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
		Version:        "1.0.0-test",
		CookieSecure:   "false",
		Logger:         discardLogger(),
		DB:             db,
		AuthService:    authSvc,
		FileService:    fileSvc,
		TrashService:   service.NewTrashService(repository.NewTrashRepository(db), blobs, 30, 1*1024*1024),
		StorageService: storageSvc,
		TokenManager:   tm,
	})

	// Build a multipart body with >4096 bytes of extra form field overhead, but only a 200-byte file
	// (which easily fits in the 1000-byte quota). Previously ContentLength - 4096 > 1000 falsely returned 507.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("metadata_padding", strings.Repeat("p", 8192))
	part, err := mw.CreateFormFile("file", "small.txt")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write(bytes.Repeat([]byte("a"), 200))
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/files/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+updated.AccessToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("small upload with large multipart overhead status = %d, want 201 (body=%s)", rec.Code, rec.Body.String())
	}

	// Now fill the remaining 800 bytes and verify a subsequent upload is rejected with 507 before staging.
	fillRec := doMultipartUpload(t, router, updated.AccessToken, "", "fill.txt", bytes.Repeat([]byte("b"), 800))
	if fillRec.Code != http.StatusCreated {
		t.Fatalf("fill upload status = %d, want 201 (body=%s)", fillRec.Code, fillRec.Body.String())
	}
	fullRec := doMultipartUpload(t, router, updated.AccessToken, "", "over.txt", bytes.Repeat([]byte("c"), 50))
	if fullRec.Code != http.StatusInsufficientStorage {
		t.Fatalf("upload when quota 100%% full status = %d, want 507 (body=%s)", fullRec.Code, fullRec.Body.String())
	}
}

type failingAfterBody struct {
	prefix []byte
	offset int
}

func (f *failingAfterBody) Read(p []byte) (int, error) {
	if f.offset < len(f.prefix) {
		n := copy(p, f.prefix[f.offset:])
		f.offset += n
		return n, nil
	}
	return 0, errors.New("simulated mid-part connection reset")
}

func (f *failingAfterBody) Close() error { return nil }

func TestPreviewTicketExpiresInComputedFromActualExpiresAt(t *testing.T) {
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
	blobs, _ := storage.NewBlobStore(filepath.Join(tmp, "blobs"))
	hasher := security.NewPasswordHasher(security.Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
	tm, _ := security.NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)

	authSvc := service.NewAuthService(repository.NewUserRepository(db), repository.NewSessionRepository(db), hasher, tm)
	fileSvc := service.NewFileService(repository.NewFolderRepository(db), repository.NewFileRepository(db), blobs, 10<<20, 1<<20)
	// Custom 180s TTL store to verify expires_in_seconds derives from expiresAt, not hardcoded 60.
	customStore := security.NewDownloadTicketStore(180*time.Second, 100)

	_, tempPass, _ := authSvc.BootstrapAdmin(ctx)
	loginRes, _ := authSvc.Login(ctx, service.LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeMobile})
	claims, _ := tm.ParseAccessToken(loginRes.AccessToken)
	updated, _ := authSvc.UpdateCredentials(ctx, loginRes.User.ID, claims.SessionID, service.UpdateCredentialsInput{
		CurrentPassword: tempPass, NewUsername: "angel", NewPassword: "StrongPassword#1",
	})

	router := NewRouter(ServerConfig{
		Version:             "1.0.0-test",
		CookieSecure:        "false",
		Logger:              discardLogger(),
		DB:                  db,
		AuthService:         authSvc,
		FileService:         fileSvc,
		TrashService:        service.NewTrashService(repository.NewTrashRepository(db), blobs, 30, 1<<20),
		TokenManager:        tm,
		DownloadTicketStore: customStore,
	})

	up := doMultipartUpload(t, router, updated.AccessToken, "", "doc.pdf", []byte("%PDF-1.7\n%%EOF\n"))
	if up.Code != http.StatusCreated {
		t.Fatalf("upload pdf status = %d", up.Code)
	}
	var pdf domain.File
	_ = json.Unmarshal(up.Body.Bytes(), &pdf)

	rec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/"+pdf.ID+"/preview-ticket", nil, updated.AccessToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST preview-ticket status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		ExpiresInSeconds int `json:"expires_in_seconds"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.ExpiresInSeconds < 178 || resp.ExpiresInSeconds > 180 {
		t.Fatalf("preview-ticket expires_in_seconds = %d, want ~180", resp.ExpiresInSeconds)
	}
}

func TestMultipartFolderIDReadErrorNotSilentlyIgnored(t *testing.T) {
	router, token := setupFilesAPITest(t)

	// Craft a multipart stream that begins a folder_id field and then fails mid-read before boundary.
	boundary := "nexxaTestBoundary123"
	prefix := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"folder_id\"\r\n\r\npartial-folder"
	req := httptest.NewRequest(http.MethodPost, "/api/v1/files/upload", &failingAfterBody{prefix: []byte(prefix)})
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	req.Header.Set("Authorization", "Bearer "+token)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when reading folder_id multipart field fails, got %d (body=%s)", rec.Code, rec.Body.String())
	}
}
