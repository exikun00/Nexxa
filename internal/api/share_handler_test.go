package api

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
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
	fileSvc.SetShareRepository(shareRepo)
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

func TestPublicShareHTTPRangeHardeningCookieUnlockAndPasswordInvalidation(t *testing.T) {
	router, token := setupShareAPITest(t, 20)

	const payload = "0123456789abcdefghijklmnopqrstuvwxyz"
	fileRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"name":    "guia.txt",
		"content": payload,
	}, token)
	if fileRec.Code != http.StatusCreated {
		t.Fatalf("create file status = %d", fileRec.Code)
	}
	var f domain.File
	_ = json.Unmarshal(fileRec.Body.Bytes(), &f)

	// 1. max_downloads=1 with password: Range: bytes=-999999 MUST NOT bypass quota.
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

	// HEAD must not be allowed and must not consume quota.
	headReq := httptest.NewRequest(http.MethodHead, "/api/v1/public/shares/"+link.Token+"/download", nil)
	headReq.AddCookie(unlockCookie)
	headRec := httptest.NewRecorder()
	router.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("HEAD download status = %d, want 405", headRec.Code)
	}

	// Suffix Range bypass attempt (bytes=-999999) receives full 200 OK, Accept-Ranges: none, and consumes quota.
	suffixReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+link.Token+"/download", nil)
	suffixReq.AddCookie(unlockCookie)
	suffixReq.Header.Set("Range", "bytes=-999999")
	suffixRec := httptest.NewRecorder()
	router.ServeHTTP(suffixRec, suffixReq)
	if suffixRec.Code != http.StatusOK || suffixRec.Body.String() != payload {
		t.Fatalf("suffix range on limited share status=%d body=%q, want 200 full payload", suffixRec.Code, suffixRec.Body.String())
	}
	if ar := suffixRec.Header().Get("Accept-Ranges"); ar != "none" {
		t.Fatalf("Accept-Ranges = %q, want 'none'", ar)
	}

	// Second attempt (with or without Range) must return 410 Gone.
	secondReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+link.Token+"/download", nil)
	secondReq.AddCookie(unlockCookie)
	secondReq.Header.Set("Range", "bytes=-999999")
	secondRec := httptest.NewRecorder()
	router.ServeHTTP(secondRec, secondReq)
	if secondRec.Code != http.StatusGone {
		t.Fatalf("second download after suffix range status = %d, want 410", secondRec.Code)
	}

	// 2. max_downloads=1: bytes=0-1 + bytes=2- MUST NOT bypass quota.
	splitRec := doJSONReq(t, router, http.MethodPost, "/api/v1/shares", map[string]any{
		"target_type":   "file",
		"target_id":     f.ID,
		"max_downloads": 1,
	}, token)
	if splitRec.Code != http.StatusCreated {
		t.Fatalf("create split share status = %d", splitRec.Code)
	}
	var splitLink service.ShareLinkView
	_ = json.Unmarshal(splitRec.Body.Bytes(), &splitLink)

	part1Req := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+splitLink.Token+"/download", nil)
	part1Req.Header.Set("Range", "bytes=0-1")
	part1Rec := httptest.NewRecorder()
	router.ServeHTTP(part1Rec, part1Req)
	if part1Rec.Code != http.StatusOK || part1Rec.Body.String() != payload {
		t.Fatalf("bytes=0-1 on limited share status=%d body=%q, want 200 full payload", part1Rec.Code, part1Rec.Body.String())
	}
	if ar := part1Rec.Header().Get("Accept-Ranges"); ar != "none" {
		t.Fatalf("Accept-Ranges = %q, want 'none'", ar)
	}

	part2Req := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+splitLink.Token+"/download", nil)
	part2Req.Header.Set("Range", "bytes=2-")
	part2Rec := httptest.NewRecorder()
	router.ServeHTTP(part2Rec, part2Req)
	if part2Rec.Code != http.StatusGone {
		t.Fatalf("bytes=2- after bytes=0-1 status = %d, want 410", part2Rec.Code)
	}

	// 3. Unlimited share (max_downloads == nil) preserves full Range support (206 Partial Content).
	unlimRec := doJSONReq(t, router, http.MethodPost, "/api/v1/shares", map[string]any{
		"target_type": "file",
		"target_id":   f.ID,
	}, token)
	if unlimRec.Code != http.StatusCreated {
		t.Fatalf("create unlimited share status = %d", unlimRec.Code)
	}
	var unlimLink service.ShareLinkView
	_ = json.Unmarshal(unlimRec.Body.Bytes(), &unlimLink)

	r1 := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+unlimLink.Token+"/download", nil)
	r1.Header.Set("Range", "bytes=0-1")
	r1Rec := httptest.NewRecorder()
	router.ServeHTTP(r1Rec, r1)
	if r1Rec.Code != http.StatusPartialContent || r1Rec.Body.String() != "01" {
		t.Fatalf("unlimited range bytes=0-1 status=%d body=%q, want 206 '01'", r1Rec.Code, r1Rec.Body.String())
	}

	r2 := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+unlimLink.Token+"/download", nil)
	r2.Header.Set("Range", "bytes=2-5")
	r2Rec := httptest.NewRecorder()
	router.ServeHTTP(r2Rec, r2)
	if r2Rec.Code != http.StatusPartialContent || r2Rec.Body.String() != "2345" {
		t.Fatalf("unlimited range bytes=2-5 status=%d body=%q, want 206 '2345'", r2Rec.Code, r2Rec.Body.String())
	}

	// 4. Changing password via PATCH /api/v1/shares/{id} immediately invalidates prior unlock token & cookie.
	pwShareRec := doJSONReq(t, router, http.MethodPost, "/api/v1/shares", map[string]any{
		"target_type": "file",
		"target_id":   f.ID,
		"password":    "PassInicial1",
	}, token)
	if pwShareRec.Code != http.StatusCreated {
		t.Fatalf("create pw share status = %d", pwShareRec.Code)
	}
	var pwLink service.ShareLinkView
	_ = json.Unmarshal(pwShareRec.Body.Bytes(), &pwLink)

	uOldRec := doJSONReq(t, router, http.MethodPost, "/api/v1/public/shares/"+pwLink.Token+"/unlock", map[string]any{
		"password": "PassInicial1",
	}, "")
	if uOldRec.Code != http.StatusOK {
		t.Fatalf("unlock old password status = %d", uOldRec.Code)
	}
	var uOld service.UnlockShareResult
	_ = json.Unmarshal(uOldRec.Body.Bytes(), &uOld)
	var oldCookie *http.Cookie
	for _, c := range uOldRec.Result().Cookies() {
		if c.Name == shareUnlockCookieName {
			oldCookie = c
		}
	}

	patchRec := doJSONReq(t, router, http.MethodPatch, "/api/v1/shares/"+pwLink.ID, map[string]any{
		"password": "PassCambiada2",
	}, token)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch share password status = %d, body = %s", patchRec.Code, patchRec.Body.String())
	}

	// Prior header token fails with 401.
	oldHdrReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+pwLink.Token+"/download", nil)
	oldHdrReq.Header.Set("X-Share-Unlock-Token", uOld.UnlockToken)
	oldHdrRec := httptest.NewRecorder()
	router.ServeHTTP(oldHdrRec, oldHdrReq)
	if oldHdrRec.Code != http.StatusUnauthorized {
		t.Fatalf("download with old unlock header after password change status = %d, want 401", oldHdrRec.Code)
	}

	// Prior cookie also fails with 401.
	oldCkReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+pwLink.Token+"/download", nil)
	oldCkReq.AddCookie(oldCookie)
	oldCkRec := httptest.NewRecorder()
	router.ServeHTTP(oldCkRec, oldCkReq)
	if oldCkRec.Code != http.StatusUnauthorized {
		t.Fatalf("download with old unlock cookie after password change status = %d, want 401", oldCkRec.Code)
	}

	// Unlocking with the new password succeeds.
	uNewRec := doJSONReq(t, router, http.MethodPost, "/api/v1/public/shares/"+pwLink.Token+"/unlock", map[string]any{
		"password": "PassCambiada2",
	}, "")
	if uNewRec.Code != http.StatusOK {
		t.Fatalf("unlock new password status = %d", uNewRec.Code)
	}
	var uNew service.UnlockShareResult
	_ = json.Unmarshal(uNewRec.Body.Bytes(), &uNew)

	newDlReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+pwLink.Token+"/download", nil)
	newDlReq.Header.Set("X-Share-Unlock-Token", uNew.UnlockToken)
	newDlRec := httptest.NewRecorder()
	router.ServeHTTP(newDlRec, newDlReq)
	if newDlRec.Code != http.StatusOK || newDlRec.Body.String() != payload {
		t.Fatalf("download with new unlock token status=%d body=%q", newDlRec.Code, newDlRec.Body.String())
	}

	// 5. Soft-deleting file revokes its shares immediately and restoring from Trash does NOT resurrect them.
	delRec := doJSONReq(t, router, http.MethodDelete, "/api/v1/files/"+f.ID, nil, token)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("delete file status = %d", delRec.Code)
	}
	restoreRec := doJSONReq(t, router, http.MethodPost, "/api/v1/trash/restore", map[string]any{
		"item_type": "file",
		"item_id":   f.ID,
	}, token)
	if restoreRec.Code != http.StatusOK {
		t.Fatalf("restore file status = %d, body = %s", restoreRec.Code, restoreRec.Body.String())
	}
	afterRestoreInsp := doJSONReq(t, router, http.MethodGet, "/api/v1/public/shares/"+unlimLink.Token, nil, "")
	if afterRestoreInsp.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for previously shared link after trash+restore, got %d", afterRestoreInsp.Code)
	}
}

func TestPublicShareDownloadAndUnlockAntiCacheHeaders(t *testing.T) {
	router, token := setupShareAPITest(t, 20)

	// Create a file and a folder with a file inside.
	fRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"name":    "secret.txt",
		"content": "confidential-share-content",
	}, token)
	if fRec.Code != http.StatusCreated {
		t.Fatalf("create file status = %d", fRec.Code)
	}
	var file domain.File
	_ = json.Unmarshal(fRec.Body.Bytes(), &file)

	dirRec := doJSONReq(t, router, http.MethodPost, "/api/v1/folders", map[string]any{"name": "SecretDir"}, token)
	var folder domain.Folder
	_ = json.Unmarshal(dirRec.Body.Bytes(), &folder)
	_ = doJSONReq(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"folder_id": folder.ID,
		"name":      "inside.txt",
		"content":   "inside-content",
	}, token)

	// Password-protected file share.
	fileShareRec := doJSONReq(t, router, http.MethodPost, "/api/v1/shares", map[string]any{
		"target_type": "file",
		"target_id":   file.ID,
		"password":    "Secret#1",
	}, token)
	var fileShare service.ShareLinkView
	_ = json.Unmarshal(fileShareRec.Body.Bytes(), &fileShare)

	// Open folder share.
	folderShareRec := doJSONReq(t, router, http.MethodPost, "/api/v1/shares", map[string]any{
		"target_type": "folder",
		"target_id":   folder.ID,
	}, token)
	var folderShare service.ShareLinkView
	_ = json.Unmarshal(folderShareRec.Body.Bytes(), &folderShare)

	assertHeaders := func(name string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
			t.Errorf("%s Cache-Control = %q, want %q", name, got, "private, no-store")
		}
		if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("%s Referrer-Policy = %q, want %q", name, got, "no-referrer")
		}
	}

	// 1. Unlock response carries anti-cache & no-referrer headers.
	unlockRec := doJSONReq(t, router, http.MethodPost, "/api/v1/public/shares/"+fileShare.Token+"/unlock", map[string]any{
		"password": "Secret#1",
	}, "")
	if unlockRec.Code != http.StatusOK {
		t.Fatalf("unlock status = %d", unlockRec.Code)
	}
	assertHeaders("unlock", unlockRec)

	var unlockRes service.UnlockShareResult
	_ = json.Unmarshal(unlockRec.Body.Bytes(), &unlockRes)
	var unlockCookie *http.Cookie
	for _, c := range unlockRec.Result().Cookies() {
		if c.Name == shareUnlockCookieName {
			unlockCookie = c
		}
	}
	if unlockCookie == nil || !unlockCookie.HttpOnly {
		t.Fatalf("expected HttpOnly %s cookie from unlock", shareUnlockCookieName)
	}

	// 2. Query parameter ?unlock= MUST NOT authorize protected downloads (401) and still carries anti-cache headers.
	dlQueryReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+fileShare.Token+"/download?unlock="+unlockRes.UnlockToken, nil)
	dlQueryRec := httptest.NewRecorder()
	router.ServeHTTP(dlQueryRec, dlQueryReq)
	if dlQueryRec.Code != http.StatusUnauthorized {
		t.Fatalf("file download (?unlock=) status = %d, want 401", dlQueryRec.Code)
	}
	assertHeaders("file download ?unlock= rejected", dlQueryRec)

	// 3. File download via HttpOnly unlock cookie succeeds and carries anti-cache & no-referrer headers.
	dlCookieReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+fileShare.Token+"/download", nil)
	dlCookieReq.AddCookie(unlockCookie)
	dlCookieRec := httptest.NewRecorder()
	router.ServeHTTP(dlCookieRec, dlCookieReq)
	if dlCookieRec.Code != http.StatusOK {
		t.Fatalf("file download (cookie) status = %d, want 200", dlCookieRec.Code)
	}
	assertHeaders("file download cookie", dlCookieRec)

	// 4. File download via X-Share-Unlock-Token header carries anti-cache & no-referrer headers.
	dlHdrReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/shares/"+fileShare.Token+"/download", nil)
	dlHdrReq.Header.Set("X-Share-Unlock-Token", unlockRes.UnlockToken)
	dlHdrRec := httptest.NewRecorder()
	router.ServeHTTP(dlHdrRec, dlHdrReq)
	if dlHdrRec.Code != http.StatusOK {
		t.Fatalf("file download (header) status = %d", dlHdrRec.Code)
	}
	assertHeaders("file download header", dlHdrRec)

	// 5. Folder ZIP download carries anti-cache & no-referrer headers.
	dlFolderRec := doJSONReq(t, router, http.MethodGet, "/api/v1/public/shares/"+folderShare.Token+"/download", nil, "")
	if dlFolderRec.Code != http.StatusOK {
		t.Fatalf("folder download status = %d", dlFolderRec.Code)
	}
	assertHeaders("folder download", dlFolderRec)
}

func TestPublicShareUnlockCascadeIPAndTokenRateLimit(t *testing.T) {
	router, _ := setupShareAPITest(t, 5)

	// Send 20 unlock requests from the same IP targeting 20 DIFFERENT random tokens.
	// The default per-IP cascade limiter (20 req/min) must allow 20 and block the 21st.
	for i := 0; i < 20; i++ {
		rec := doJSONReq(t, router, http.MethodPost, "/api/v1/public/shares/random-tok-"+string(rune('a'+i))+"/unlock", map[string]any{
			"password": "guess",
		}, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("random token %d status = %d, want 404", i+1, rec.Code)
		}
	}

	blocked := doJSONReq(t, router, http.MethodPost, "/api/v1/public/shares/random-tok-overflow/unlock", map[string]any{
		"password": "guess",
	}, "")
	if blocked.Code != http.StatusTooManyRequests {
		t.Fatalf("21st unlock across random tokens from same IP status = %d, want 429 (body=%s)", blocked.Code, blocked.Body.String())
	}
}

func TestPublicShareSSEClosesOnExpirationAndQuotaExhaustion(t *testing.T) {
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
	hub := service.NewEventHub()
	t.Cleanup(hub.Close)

	userRepo := repository.NewUserRepository(db)
	folderRepo := repository.NewFolderRepository(db)
	fileRepo := repository.NewFileRepository(db)
	shareRepo := repository.NewShareRepository(db)

	authSvc := service.NewAuthService(userRepo, repository.NewSessionRepository(db), hasher, tm)
	authSvc.SetEventHub(hub)
	fileSvc := service.NewFileService(folderRepo, fileRepo, blobs, 10<<20, 1<<20)
	trashSvc := service.NewTrashService(repository.NewTrashRepository(db), blobs, 30, 1<<20)
	shareSvc := service.NewShareService(shareRepo, fileRepo, folderRepo, userRepo, blobs, hasher, tm)
	shareSvc.SetEventHub(hub)

	_, tempPass, _ := authSvc.BootstrapAdmin(ctx)
	loginRes, _ := authSvc.Login(ctx, service.LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeMobile})
	claims, _ := tm.ParseAccessToken(loginRes.AccessToken)
	updated, _ := authSvc.UpdateCredentials(ctx, loginRes.User.ID, claims.SessionID, service.UpdateCredentialsInput{
		CurrentPassword: tempPass, NewUsername: "angel", NewPassword: "StrongPassword#1",
	})

	router := NewRouter(ServerConfig{
		Version:         "1.0.0-test",
		CookieSecure:    "false",
		Logger:          discardLogger(),
		DB:              db,
		AuthService:     authSvc,
		FileService:     fileSvc,
		TrashService:    trashSvc,
		ShareService:    shareSvc,
		EventHub:        hub,
		TokenManager:    tm,
		SSEPingInterval: 40 * time.Millisecond,
	})
	ts := httptest.NewServer(router)
	defer ts.Close()

	doc, err := fileSvc.CreateTextFile(ctx, updated.User.ID, nil, "exp-sse.txt", "hola sse")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}

	// Case 1: share expires naturally by expires_at timer -> SSE emits share.revoked and closes cleanly.
	shortExp := time.Now().UTC().Add(180 * time.Millisecond)
	expLink, err := shareSvc.Create(ctx, updated.User.ID, service.CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
		ExpiresAt:  &shortExp,
	})
	if err != nil {
		t.Fatalf("Create expiring share: %v", err)
	}

	expCtx, cancelExp := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelExp()
	expReq, _ := http.NewRequestWithContext(expCtx, http.MethodGet, ts.URL+"/api/v1/public/shares/"+expLink.Token+"/events", nil)
	expResp, err := http.DefaultClient.Do(expReq)
	if err != nil {
		t.Fatalf("open expiring share SSE: %v", err)
	}
	defer expResp.Body.Close()
	if expResp.StatusCode != http.StatusOK {
		t.Fatalf("expiring share SSE status = %d, want 200", expResp.StatusCode)
	}
	expBody, err := io.ReadAll(expResp.Body)
	if err != nil {
		t.Fatalf("read expiring share SSE: %v", err)
	}
	if !strings.Contains(string(expBody), "event: connected") || !strings.Contains(string(expBody), "event: share.revoked") {
		t.Fatalf("expected connected + share.revoked on expiry, got:\n%s", string(expBody))
	}

	// Case 2: share exhausts max_downloads=1 while SSE is open -> periodic tick closes stream with share.revoked.
	maxOne := 1
	quotaLink, err := shareSvc.Create(ctx, updated.User.ID, service.CreateShareInput{
		TargetType:   domain.ShareTargetFile,
		TargetID:     doc.ID,
		MaxDownloads: &maxOne,
	})
	if err != nil {
		t.Fatalf("Create quota share: %v", err)
	}

	qCtx, cancelQ := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelQ()
	qReq, _ := http.NewRequestWithContext(qCtx, http.MethodGet, ts.URL+"/api/v1/public/shares/"+quotaLink.Token+"/events", nil)
	qResp, err := http.DefaultClient.Do(qReq)
	if err != nil {
		t.Fatalf("open quota share SSE: %v", err)
	}
	defer qResp.Body.Close()

	qReader := bufio.NewReader(qResp.Body)
	if ev, _ := readSSEEvent(t, qReader); ev != "connected" {
		t.Fatalf("expected connected event, got %q", ev)
	}

	// Exhaust max_downloads=1 via real HTTP download.
	dlRec := doJSONReq(t, router, http.MethodGet, "/api/v1/public/shares/"+quotaLink.Token+"/download", nil, "")
	if dlRec.Code != http.StatusOK {
		t.Fatalf("quota download status = %d, want 200", dlRec.Code)
	}

	qRest, err := io.ReadAll(qReader)
	if err != nil {
		t.Fatalf("read quota share SSE after exhaustion: %v", err)
	}
	if !strings.Contains(string(qRest), "event: share.revoked") {
		t.Fatalf("expected share.revoked after max_downloads exhaustion, got:\n%s", string(qRest))
	}
}

func TestPublicShareInspectDownloadRateLimitsAndZIPConcurrencySemaphore(t *testing.T) {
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

	userRepo := repository.NewUserRepository(db)
	folderRepo := repository.NewFolderRepository(db)
	fileRepo := repository.NewFileRepository(db)
	shareRepo := repository.NewShareRepository(db)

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

	folder, err := fileSvc.CreateFolder(ctx, updated.User.ID, "ZipThrottle", nil)
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	if _, err := fileSvc.CreateTextFile(ctx, updated.User.ID, &folder.ID, "a.txt", "hello zip"); err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}
	maxOne := 1
	shareLink, err := shareSvc.Create(ctx, updated.User.ID, service.CreateShareInput{
		TargetType:   domain.ShareTargetFolder,
		TargetID:     folder.ID,
		MaxDownloads: &maxOne,
	})
	if err != nil {
		t.Fatalf("Create folder share: %v", err)
	}

	// 1. Inspect and download rate limiters return 429 with Retry-After.
	rlRouter := NewRouter(ServerConfig{
		Version:              "1.0.0-test",
		CookieSecure:         "false",
		Logger:               discardLogger(),
		DB:                   db,
		AuthService:          authSvc,
		FileService:          fileSvc,
		TrashService:         trashSvc,
		ShareService:         shareSvc,
		TokenManager:         tm,
		ShareInspectLimiter:  security.NewRateLimiter(2, time.Minute),
		ShareDownloadLimiter: security.NewRateLimiter(2, time.Minute),
	})

	for i := 0; i < 2; i++ {
		rec := doJSONReq(t, rlRouter, http.MethodGet, "/api/v1/public/shares/"+shareLink.Token, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("inspect %d status = %d, want 200", i+1, rec.Code)
		}
	}
	rlInspect := doJSONReq(t, rlRouter, http.MethodGet, "/api/v1/public/shares/"+shareLink.Token, nil, "")
	if rlInspect.Code != http.StatusTooManyRequests || rlInspect.Header().Get("Retry-After") == "" {
		t.Fatalf("3rd inspect = (status=%d, retry-after=%q), want (429, non-empty)", rlInspect.Code, rlInspect.Header().Get("Retry-After"))
	}

	for i := 0; i < 2; i++ {
		rec := doJSONReq(t, rlRouter, http.MethodGet, "/api/v1/public/shares/nonexistent-dl-token/download", nil, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("download %d status = %d, want 404", i+1, rec.Code)
		}
	}
	rlDownload := doJSONReq(t, rlRouter, http.MethodGet, "/api/v1/public/shares/nonexistent-dl-token/download", nil, "")
	if rlDownload.Code != http.StatusTooManyRequests || rlDownload.Header().Get("Retry-After") == "" {
		t.Fatalf("3rd download = (status=%d, retry-after=%q), want (429, non-empty)", rlDownload.Code, rlDownload.Header().Get("Retry-After"))
	}

	// 2. Public ZIP concurrency semaphore returns 503 with Retry-After: 5, JSON error body,
	// no ZIP headers, and does NOT consume max_downloads when saturated.
	sh := &shareHandler{
		shares: shareSvc,
		logger: discardLogger(),
		zipSem: make(chan struct{}, 1),
	}
	// Saturate the single ZIP slot.
	sh.zipSem <- struct{}{}

	r := chi.NewRouter()
	r.Get("/api/v1/public/shares/{token}/download", sh.handleDownloadPublicShare)

	busyRec := doJSONReq(t, r, http.MethodGet, "/api/v1/public/shares/"+shareLink.Token+"/download", nil, "")
	if busyRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("saturated ZIP download status = %d, want 503 (body=%s)", busyRec.Code, busyRec.Body.String())
	}
	if busyRec.Header().Get("Retry-After") != "5" {
		t.Fatalf("saturated ZIP Retry-After = %q, want '5'", busyRec.Header().Get("Retry-After"))
	}
	if ct := busyRec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("saturated ZIP Content-Type = %q, want application/json", ct)
	}
	if cd := busyRec.Header().Get("Content-Disposition"); cd != "" {
		t.Fatalf("saturated ZIP must not set Content-Disposition, got %q", cd)
	}

	// Release slot -> quota was NOT burned by 503, so the subsequent ZIP download succeeds!
	<-sh.zipSem
	okRec := doJSONReq(t, r, http.MethodGet, "/api/v1/public/shares/"+shareLink.Token+"/download", nil, "")
	if okRec.Code != http.StatusOK || okRec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("post-release ZIP download = (status=%d, ct=%q), want (200, application/zip)", okRec.Code, okRec.Header().Get("Content-Type"))
	}
}
