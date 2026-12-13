package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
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
)

func setupShareAPITest(t *testing.T, unlockLimit int) (chi.Router, string) {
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

	blobs, _ := storage.NewBlobStore(filepath.Join(tmp, "blobs"))
	hasher := security.NewPasswordHasher(security.Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
	tm, _ := security.NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)

	folderRepo := repository.NewFolderRepository(db)
	fileRepo := repository.NewFileRepository(db)
	shareRepo := repository.NewShareRepository(db)

	userRepo := repository.NewUserRepository(db)
	authSvc := service.NewAuthService(userRepo, repository.NewSessionRepository(db), hasher, tm)
	fileSvc := service.NewFileService(folderRepo, fileRepo, blobs, 10<<20, 1<<20)
	trashSvc := service.NewTrashService(repository.NewTrashRepository(db), blobs, 30, 1<<20)
	shareSvc := service.NewShareService(shareRepo, fileRepo, folderRepo, userRepo, blobs, hasher, tm)

	_, tempPass, _ := authSvc.BootstrapAdmin(ctx)
	loginRes, _ := authSvc.Login(ctx, service.LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeMobile})
	claims, _ := tm.ParseAccessToken(loginRes.AccessToken)
	updated, _ := authSvc.UpdateCredentials(ctx, loginRes.User.ID, claims.SessionID, service.UpdateCredentialsInput{
		CurrentPassword: tempPass, NewUsername: "angel", NewPassword: "StrongPassword#1",
	})

	router := NewRouter(ServerConfig{
		Version:            "1.0.0-test",
		CookieSecure:       "false",
		Logger:             discardLogger(),
		DB:                 db,
		AuthService:        authSvc,
		FileService:        fileSvc,
		TrashService:       trashSvc,
		ShareService:       shareSvc,
		TokenManager:       tm,
		ShareUnlockLimiter: security.NewRateLimiter(unlockLimit, time.Minute),
	})
	return router, updated.AccessToken
}

func TestPublicShareFolderZIPUnlockAndRateLimitHTTP(t *testing.T) {
	router, token := setupShareAPITest(t, 5)

	// Create folder + file inside
	fRec := doJSONReq(t, router, http.MethodPost, "/api/v1/folders", map[string]any{"name": "DocsCompartidos"}, token)
	var folder domain.Folder
	_ = json.Unmarshal(fRec.Body.Bytes(), &folder)

	_ = doJSONReq(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"folder_id": folder.ID,
		"name":      "hola.txt",
		"content":   "Hola desde ZIP compartido",
	}, token)

	// Create password-protected folder share
	shareRec := doJSONReq(t, router, http.MethodPost, "/api/v1/shares", map[string]any{
		"target_type": "folder",
		"target_id":   folder.ID,
		"password":    "ClaveSegura",
	}, token)
	if shareRec.Code != http.StatusCreated {
		t.Fatalf("create share status = %d, body = %s", shareRec.Code, shareRec.Body.String())
	}
	var link service.ShareLinkView
	_ = json.Unmarshal(shareRec.Body.Bytes(), &link)

	// Public inspect hides name
	inspRec := doJSONReq(t, router, http.MethodGet, "/api/v1/public/shares/"+link.Token, nil, "")
	if inspRec.Code != http.StatusOK {
		t.Fatalf("inspect status = %d", inspRec.Code)
	}
	var pub service.PublicShareInfo
	_ = json.Unmarshal(inspRec.Body.Bytes(), &pub)
	if !pub.RequiresPassword || pub.Name != nil {
		t.Fatalf("expected requires_password=true and nil name, got %+v", pub)
	}

	// Unlock with valid password
	unlockRec := doJSONReq(t, router, http.MethodPost, "/api/v1/public/shares/"+link.Token+"/unlock", map[string]any{
		"password": "ClaveSegura",
	}, "")
	if unlockRec.Code != http.StatusOK {
		t.Fatalf("unlock status = %d, body = %s", unlockRec.Code, unlockRec.Body.String())
	}
	var unlockResp service.UnlockShareResult
	_ = json.Unmarshal(unlockRec.Body.Bytes(), &unlockResp)

	// Download folder as streaming ZIP using X-Share-Unlock-Token header
	dlReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+link.Token+"/download", nil)
	dlReq.Header.Set("X-Share-Unlock-Token", unlockResp.UnlockToken)
	dlRec := httptest.NewRecorder()
	router.ServeHTTP(dlRec, dlReq)

	if dlRec.Code != http.StatusOK {
		t.Fatalf("download zip status = %d, body = %s", dlRec.Code, dlRec.Body.String())
	}
	if ct := dlRec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Errorf("Content-Type = %q, want application/zip", ct)
	}
	if cd := dlRec.Header().Get("Content-Disposition"); !strings.Contains(cd, "DocsCompartidos.zip") {
		t.Errorf("Content-Disposition = %q, expected DocsCompartidos.zip", cd)
	}

	// Verify ZIP payload is valid and contains hola.txt
	zr, err := zip.NewReader(bytes.NewReader(dlRec.Body.Bytes()), int64(dlRec.Body.Len()))
	if err != nil {
		t.Fatalf("invalid zip payload: %v", err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "hola.txt" {
		t.Errorf("unexpected zip files: %+v", zr.File)
	}

	// Rate limit check on /unlock (already used 1 attempt above; 4 more -> 401, 5th extra -> 429).
	for i := 0; i < 4; i++ {
		badRec := doJSONReq(t, router, http.MethodPost, "/api/v1/public/shares/"+link.Token+"/unlock", map[string]any{
			"password": "wrong",
		}, "")
		if badRec.Code != http.StatusUnauthorized {
			t.Fatalf("bad attempt %d status = %d, want 401", i+1, badRec.Code)
		}
	}
	rlRec := doJSONReq(t, router, http.MethodPost, "/api/v1/public/shares/"+link.Token+"/unlock", map[string]any{
		"password": "wrong",
	}, "")
	if rlRec.Code != http.StatusTooManyRequests {
		t.Fatalf("rate-limited unlock status = %d, want 429", rlRec.Code)
	}
	if rlRec.Header().Get("Retry-After") == "" {
		t.Errorf("expected Retry-After header on 429")
	}

	// Verify owner's theme_color/theme_mode propagates to PublicShareInfo and target filtering / bulk revoke works.
	prefRec := doJSONReq(t, router, http.MethodPatch, "/api/v1/account/preferences", map[string]any{
		"theme_color": "sakura",
		"theme_mode":  "dark",
	}, token)
	if prefRec.Code != http.StatusOK {
		t.Fatalf("update preferences status = %d", prefRec.Code)
	}

	inspThemeRec := doJSONReq(t, router, http.MethodGet, "/api/v1/public/shares/"+link.Token, nil, "")
	if inspThemeRec.Code != http.StatusOK {
		t.Fatalf("inspect public share status = %d", inspThemeRec.Code)
	}
	var pubInfo service.PublicShareInfo
	_ = json.Unmarshal(inspThemeRec.Body.Bytes(), &pubInfo)
	if pubInfo.ThemeColor != domain.ThemeSakura || pubInfo.ThemeMode != domain.ThemeModeDark {
		t.Fatalf("public share theme = (%q, %q), want (sakura, dark)", pubInfo.ThemeColor, pubInfo.ThemeMode)
	}

	// Create a second link for the same folder and filter by target_type + target_id
	create2 := doJSONReq(t, router, http.MethodPost, "/api/v1/shares", map[string]any{
		"target_type": "folder",
		"target_id":   folder.ID,
	}, token)
	if create2.Code != http.StatusCreated {
		t.Fatalf("create second share status = %d", create2.Code)
	}

	listByTarget := doJSONReq(t, router, http.MethodGet, "/api/v1/shares?target_type=folder&target_id="+folder.ID, nil, token)
	if listByTarget.Code != http.StatusOK {
		t.Fatalf("list shares by target status = %d", listByTarget.Code)
	}
	var targetPayload struct {
		Items []service.ShareLinkView `json:"items"`
	}
	_ = json.Unmarshal(listByTarget.Body.Bytes(), &targetPayload)
	if len(targetPayload.Items) != 2 {
		t.Fatalf("expected 2 links for folder, got %d", len(targetPayload.Items))
	}

	// Stop sharing all links for that folder via DELETE /api/v1/shares?target_type=...&target_id=...
	revokeAllRec := doJSONReq(t, router, http.MethodDelete, "/api/v1/shares?target_type=folder&target_id="+folder.ID, nil, token)
	if revokeAllRec.Code != http.StatusOK {
		t.Fatalf("revoke target shares status = %d, body = %s", revokeAllRec.Code, revokeAllRec.Body.String())
	}
	var revokedResp struct {
		Revoked int64 `json:"revoked"`
	}
	_ = json.Unmarshal(revokeAllRec.Body.Bytes(), &revokedResp)
	if revokedResp.Revoked != 2 {
		t.Fatalf("expected 2 revoked links, got %d", revokedResp.Revoked)
	}

	// Hard-deleted links must be completely absent from GET /api/v1/shares.
	listAfterRevoke := doJSONReq(t, router, http.MethodGet, "/api/v1/shares", nil, token)
	if listAfterRevoke.Code != http.StatusOK {
		t.Fatalf("list shares after revoke status = %d", listAfterRevoke.Code)
	}
	var afterPayload struct {
		Items []service.ShareLinkView `json:"items"`
	}
	_ = json.Unmarshal(listAfterRevoke.Body.Bytes(), &afterPayload)
	if len(afterPayload.Items) != 0 {
		t.Fatalf("expected 0 links after hard-delete revoke, got %d", len(afterPayload.Items))
	}
}

func TestPublicShareHTTPRangeProbeAndCookieUnlock(t *testing.T) {
	router, token := setupShareAPITest(t, 5)

	fileRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"name":    "guia.txt",
		"content": "0123456789abcdefghijklmnopqrstuvwxyz",
	}, token)
	if fileRec.Code != http.StatusCreated {
		t.Fatalf("create file status = %d", fileRec.Code)
	}
	var f domain.File
	_ = json.Unmarshal(fileRec.Body.Bytes(), &f)

	shareRec := doJSONReq(t, router, http.MethodPost, "/api/v1/shares", map[string]any{
		"target_type":   "file",
		"target_id":     f.ID,
		"password":      "Secreta123",
		"max_downloads": 1,
	}, token)
	if shareRec.Code != http.StatusCreated {
		t.Fatalf("create share status = %d, body = %s", shareRec.Code, shareRec.Body.String())
	}
	var link service.ShareLinkView
	_ = json.Unmarshal(shareRec.Body.Bytes(), &link)

	// Unlock and capture the HttpOnly cookie.
	unlockRec := doJSONReq(t, router, http.MethodPost, "/api/v1/public/shares/"+link.Token+"/unlock", map[string]any{
		"password": "Secreta123",
	}, "")
	if unlockRec.Code != http.StatusOK {
		t.Fatalf("unlock status = %d", unlockRec.Code)
	}
	var unlockCookie *http.Cookie
	for _, c := range unlockRec.Result().Cookies() {
		if c.Name == shareUnlockCookieName {
			unlockCookie = c
		}
	}
	if unlockCookie == nil || !unlockCookie.HttpOnly {
		t.Fatalf("expected HttpOnly %s cookie, got %+v", shareUnlockCookieName, unlockRec.Result().Cookies())
	}

	// 1. 2-byte Range probe using HttpOnly cookie must succeed (206) without exhausting max_downloads=1.
	probeReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+link.Token+"/download", nil)
	probeReq.AddCookie(unlockCookie)
	probeReq.Header.Set("Range", "bytes=0-1")
	probeRec := httptest.NewRecorder()
	router.ServeHTTP(probeRec, probeReq)
	if probeRec.Code != http.StatusPartialContent || probeRec.Body.String() != "01" {
		t.Fatalf("range probe status=%d body=%q, want 206 '01'", probeRec.Code, probeRec.Body.String())
	}

	// 2. Full download via HttpOnly cookie succeeds (200) and consumes the 1 allowed download.
	fullReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+link.Token+"/download", nil)
	fullReq.AddCookie(unlockCookie)
	fullRec := httptest.NewRecorder()
	router.ServeHTTP(fullRec, fullReq)
	if fullRec.Code != http.StatusOK || fullRec.Body.String() != "0123456789abcdefghijklmnopqrstuvwxyz" {
		t.Fatalf("full download status=%d body=%q", fullRec.Code, fullRec.Body.String())
	}

	// 3. Second full download returns 410 Gone.
	secondReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+link.Token+"/download", nil)
	secondReq.AddCookie(unlockCookie)
	secondRec := httptest.NewRecorder()
	router.ServeHTTP(secondRec, secondReq)
	if secondRec.Code != http.StatusGone {
		t.Fatalf("second download status = %d, want 410", secondRec.Code)
	}
}
