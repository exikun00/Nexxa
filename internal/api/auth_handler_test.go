package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/security"
	"github.com/exikun00/Nexxa/internal/service"
)

func setupAuthTestRouter(t *testing.T, loginLimit int) (chi.Router, string) {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "nexxa.db"))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}

	hasher := security.NewPasswordHasher(security.Argon2Params{
		Time:    1,
		Memory:  8 * 1024,
		Threads: 1,
		SaltLen: 16,
		KeyLen:  32,
	})
	tm, err := security.NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewTokenManager: %v", err)
	}

	authSvc := service.NewAuthService(
		repository.NewUserRepository(db),
		repository.NewSessionRepository(db),
		hasher,
		tm,
	)

	_, tempPass, err := authSvc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	router := NewRouter(ServerConfig{
		Version:      "1.0.0-test",
		CookieSecure: "false",
		Logger:       discardLogger(),
		DB:           db,
		AuthService:  authSvc,
		TokenManager: tm,
		LoginLimiter: security.NewRateLimiter(loginLimit, time.Minute),
	})
	return router, tempPass
}

func doJSONReq(t *testing.T, router http.Handler, method, path string, body any, bearer string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = "127.0.0.1:42424"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestWebLoginCookieRefreshAndPasswordChangeEnforcement(t *testing.T) {
	router, tempPass := setupAuthTestRouter(t, 20)

	// 1. Login as web client -> HttpOnly cookie set, refresh_token omitted from JSON body.
	rec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    tempPass,
		"client_type": "web",
	}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("web login status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var rawMap map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rawMap); err != nil {
		t.Fatalf("unmarshal raw login response: %v", err)
	}
	if _, exists := rawMap["refresh_token"]; exists {
		t.Fatalf("web login response must NOT expose refresh_token in JSON body")
	}

	var loginResp authTokenResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &loginResp); err != nil {
		t.Fatalf("unmarshal loginResp: %v", err)
	}

	var refreshCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == refreshCookieName {
			refreshCookie = c
		}
	}
	if refreshCookie == nil || !refreshCookie.HttpOnly || refreshCookie.Path != refreshCookiePath || refreshCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected HttpOnly SameSite=Strict refresh cookie at %s, got: %+v", refreshCookiePath, refreshCookie)
	}

	// 2. While must_change_password=true, /account/preferences must return 403 PASSWORD_CHANGE_REQUIRED.
	prefBlocked := doJSONReq(t, router, http.MethodPatch, "/api/v1/account/preferences", map[string]any{
		"theme_color": "rose",
	}, loginResp.AccessToken)
	if prefBlocked.Code != http.StatusForbidden {
		t.Fatalf("expected 403 before password change, got %d: %s", prefBlocked.Code, prefBlocked.Body.String())
	}
	var errEnv ErrorEnvelope
	_ = json.Unmarshal(prefBlocked.Body.Bytes(), &errEnv)
	if errEnv.Error.Code != domain.ErrCodePasswordChangeRequired {
		t.Errorf("error code = %q, want %q", errEnv.Error.Code, domain.ErrCodePasswordChangeRequired)
	}

	// 3. /auth/me IS allowed during must_change_password=true.
	meRec := doJSONReq(t, router, http.MethodGet, "/api/v1/auth/me", nil, loginResp.AccessToken)
	if meRec.Code != http.StatusOK {
		t.Fatalf("/auth/me status = %d, want 200", meRec.Code)
	}

	// 4. Refresh via cookie works for web client.
	refRec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/refresh", nil, "", refreshCookie)
	if refRec.Code != http.StatusOK {
		t.Fatalf("cookie refresh status = %d, body = %s", refRec.Code, refRec.Body.String())
	}
	var refResp authTokenResponse
	_ = json.Unmarshal(refRec.Body.Bytes(), &refResp)

	// 5. Complete first-boot credential change.
	credRec := doJSONReq(t, router, http.MethodPut, "/api/v1/account/credentials", map[string]any{
		"current_password": tempPass,
		"new_username":     "angel",
		"new_password":     "MyStrongPass2026!",
	}, refResp.AccessToken)
	if credRec.Code != http.StatusOK {
		t.Fatalf("credentials update status = %d, body = %s", credRec.Code, credRec.Body.String())
	}
	var credResp authTokenResponse
	_ = json.Unmarshal(credRec.Body.Bytes(), &credResp)
	if credResp.User.Username != "angel" || credResp.User.MustChangePassword {
		t.Fatalf("unexpected user after credential update: %+v", credResp.User)
	}

	// 6. Now /account/preferences works for all 5 pastel themes & light/dark modes.
	for _, color := range []string{"rose", "sakura", "mint", "sky", "periwinkle"} {
		prefOK := doJSONReq(t, router, http.MethodPatch, "/api/v1/account/preferences", map[string]any{
			"theme_color": color,
			"theme_mode":  "dark",
		}, credResp.AccessToken)
		if prefOK.Code != http.StatusOK {
			t.Fatalf("update preferences (%s) status = %d, body = %s", color, prefOK.Code, prefOK.Body.String())
		}
	}

	// Invalid color must fail 400.
	prefBad := doJSONReq(t, router, http.MethodPatch, "/api/v1/account/preferences", map[string]any{
		"theme_color": "chartreuse",
	}, credResp.AccessToken)
	if prefBad.Code != http.StatusBadRequest {
		t.Fatalf("invalid theme_color status = %d, want 400", prefBad.Code)
	}

	// Verify persisted preferences via /auth/me.
	meAfter := doJSONReq(t, router, http.MethodGet, "/api/v1/auth/me", nil, credResp.AccessToken)
	var profile domain.User
	_ = json.Unmarshal(meAfter.Body.Bytes(), &profile)
	if profile.ThemeColor != domain.ThemePeriwinkle || profile.ThemeMode != domain.ThemeModeDark {
		t.Errorf("persisted preferences = (%s, %s), want (periwinkle, dark)", profile.ThemeColor, profile.ThemeMode)
	}

	// 7. Logout revokes session and clears cookie with SameSite=Strict.
	logoutRec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/logout", nil, credResp.AccessToken)
	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", logoutRec.Code)
	}
	var clearedCookie *http.Cookie
	for _, c := range logoutRec.Result().Cookies() {
		if c.Name == refreshCookieName {
			clearedCookie = c
		}
	}
	if clearedCookie == nil || clearedCookie.MaxAge >= 0 || clearedCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected cleared SameSite=Strict refresh cookie on logout, got: %+v", clearedCookie)
	}
}

func TestMobileLoginAndBodyRefresh(t *testing.T) {
	router, tempPass := setupAuthTestRouter(t, 20)

	rec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    tempPass,
		"client_type": "mobile",
		"device_name": "Pixel 9 Pro",
	}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("mobile login status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Mobile client must NOT get a refresh cookie, and MUST get refresh_token in JSON.
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("mobile login should not set cookies, got: %+v", rec.Result().Cookies())
	}
	var loginResp authTokenResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &loginResp)
	if loginResp.RefreshToken == nil || *loginResp.RefreshToken == "" {
		t.Fatalf("expected refresh_token in mobile login response")
	}

	// Refresh via JSON body.
	refRec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/refresh", map[string]any{
		"refresh_token": *loginResp.RefreshToken,
	}, "")
	if refRec.Code != http.StatusOK {
		t.Fatalf("mobile refresh status = %d, body = %s", refRec.Code, refRec.Body.String())
	}
	var refResp authTokenResponse
	_ = json.Unmarshal(refRec.Body.Bytes(), &refResp)
	if refResp.RefreshToken == nil || *refResp.RefreshToken == *loginResp.RefreshToken {
		t.Fatalf("expected rotated refresh_token in mobile refresh response")
	}
}

func TestLoginRateLimitReturns429WithRetryAfter(t *testing.T) {
	router, _ := setupAuthTestRouter(t, 5)

	for i := 0; i < 5; i++ {
		rec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
			"username":    "admin",
			"password":    "wrong-password",
			"client_type": "web",
		}, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401", i+1, rec.Code)
		}
	}

	// 6th attempt must be rate-limited with 429 and Retry-After header.
	rec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    "wrong-password",
		"client_type": "web",
	}, "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("6th attempt status = %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Errorf("expected Retry-After header on 429 response")
	}
	var env ErrorEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Error.Code != domain.ErrCodeRateLimitExceeded {
		t.Errorf("error code = %q, want %q", env.Error.Code, domain.ErrCodeRateLimitExceeded)
	}
}

func TestRemoteSessionRevocationImmediatelyBlocksAPIAndPushesSSE(t *testing.T) {
	router, tempPass := setupAuthTestRouter(t, 30)
	ts := httptest.NewServer(router)
	defer ts.Close()

	// Complete initial password change so /account/sessions endpoints are accessible.
	initLogin := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    tempPass,
		"client_type": "web",
	}, "")
	var initResp authTokenResponse
	_ = json.Unmarshal(initLogin.Body.Bytes(), &initResp)

	credRec := doJSONReq(t, router, http.MethodPut, "/api/v1/account/credentials", map[string]any{
		"current_password": tempPass,
		"new_username":     "alice",
		"new_password":     "SuperSecurePass123!",
	}, initResp.AccessToken)
	if credRec.Code != http.StatusOK {
		t.Fatalf("update credentials status = %d, body = %s", credRec.Code, credRec.Body.String())
	}

	// Device A logs in.
	devALogin := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "alice",
		"password":    "SuperSecurePass123!",
		"client_type": "web",
		"device_name": "Device A",
	}, "")
	if devALogin.Code != http.StatusOK {
		t.Fatalf("device A login status = %d", devALogin.Code)
	}
	var devAResp authTokenResponse
	_ = json.Unmarshal(devALogin.Body.Bytes(), &devAResp)

	// Device B logs in.
	devBLogin := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "alice",
		"password":    "SuperSecurePass123!",
		"client_type": "web",
		"device_name": "Device B",
	}, "")
	if devBLogin.Code != http.StatusOK {
		t.Fatalf("device B login status = %d", devBLogin.Code)
	}
	var devBResp authTokenResponse
	_ = json.Unmarshal(devBLogin.Body.Bytes(), &devBResp)

	// Open real SSE stream as Device A.
	sseCtx, cancelSSE := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelSSE()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/v1/auth/session-events", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	sseReq.Header.Set("Authorization", "Bearer "+devAResp.AccessToken)
	sseRes, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("SSE connect: %v", err)
	}
	defer sseRes.Body.Close()
	if sseRes.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d, want 200", sseRes.StatusCode)
	}

	reader := bufio.NewReader(sseRes.Body)
	// Read initial connected event
	connectedLine, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(connectedLine, "event: connected") {
		t.Fatalf("expected connected SSE event, got %q (err=%v)", connectedLine, err)
	}
	_, _ = reader.ReadString('\n') // data line
	_, _ = reader.ReadString('\n') // blank line

	// Device B lists sessions and revokes Device A's session.
	listRec := doJSONReq(t, router, http.MethodGet, "/api/v1/account/sessions", nil, devBResp.AccessToken)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list sessions status = %d", listRec.Code)
	}
	var listPayload struct {
		Items []service.SessionView `json:"items"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listPayload)

	var devASessionID string
	for _, s := range listPayload.Items {
		if s.DeviceName == "Device A" {
			devASessionID = s.ID
			break
		}
	}
	if devASessionID == "" {
		t.Fatalf("could not find Device A session in %+v", listPayload.Items)
	}

	revokeRec := doJSONReq(t, router, http.MethodDelete, "/api/v1/account/sessions/"+devASessionID, nil, devBResp.AccessToken)
	if revokeRec.Code != http.StatusNoContent {
		t.Fatalf("revoke Device A status = %d, want 204", revokeRec.Code)
	}

	// 1. Device A's SSE stream must immediately receive "event: revoked".
	evLine, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(evLine, "event: revoked") {
		t.Fatalf("expected revoked SSE event on Device A, got %q (err=%v)", evLine, err)
	}

	// 2. Device A's still-unexpired JWT must immediately be rejected with 401 on protected endpoints.
	meRec := doJSONReq(t, router, http.MethodGet, "/api/v1/auth/me", nil, devAResp.AccessToken)
	if meRec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked Device A /auth/me status = %d, want 401 (body=%s)", meRec.Code, meRec.Body.String())
	}
	sessionsRec := doJSONReq(t, router, http.MethodGet, "/api/v1/account/sessions", nil, devAResp.AccessToken)
	if sessionsRec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked Device A /account/sessions status = %d, want 401", sessionsRec.Code)
	}

	// 3. Device B must remain authenticated and unaffected.
	meBRec := doJSONReq(t, router, http.MethodGet, "/api/v1/auth/me", nil, devBResp.AccessToken)
	if meBRec.Code != http.StatusOK {
		t.Fatalf("Device B /auth/me status = %d, want 200", meBRec.Code)
	}
}

func TestMultiTabConcurrentCookieRefreshPreservesCookieAndHonorsImmediateLogout(t *testing.T) {
	router, tempPass := setupAuthTestRouter(t, 30)

	// Initial web login gets HttpOnly refresh cookie c1 and JWT jwt1.
	loginRec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    tempPass,
		"client_type": "web",
	}, "")
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", loginRec.Code, loginRec.Body.String())
	}
	var loginResp authTokenResponse
	_ = json.Unmarshal(loginRec.Body.Bytes(), &loginResp)

	var c1 *http.Cookie
	for _, c := range loginRec.Result().Cookies() {
		if c.Name == refreshCookieName {
			c1 = c
		}
	}
	if c1 == nil || c1.Value == "" {
		t.Fatalf("expected initial refresh cookie")
	}

	// Simulate two browser tabs hitting POST /api/v1/auth/refresh concurrently with cookie c1.
	start := make(chan struct{})
	recs := make([]*httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			recs[idx] = doJSONReq(t, router, http.MethodPost, "/api/v1/auth/refresh", nil, "", c1)
		}(i)
	}
	close(start)
	wg.Wait()

	var (
		c2          *http.Cookie
		cookieSets  int
		skippedSets int
		tokens      []string
	)
	for i, rec := range recs {
		if rec.Code != http.StatusOK {
			t.Fatalf("concurrent refresh[%d] status = %d, want 200 (body=%s)", i, rec.Code, rec.Body.String())
		}
		var resp authTokenResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.AccessToken == "" {
			t.Fatalf("concurrent refresh[%d] invalid JSON: %s", i, rec.Body.String())
		}
		tokens = append(tokens, resp.AccessToken)

		var found *http.Cookie
		for _, c := range rec.Result().Cookies() {
			if c.Name == refreshCookieName {
				found = c
			}
		}
		if found != nil {
			cookieSets++
			c2 = found
		} else {
			skippedSets++
		}
	}

	if cookieSets != 1 || skippedSets != 1 || c2 == nil || c2.Value == "" || c2.Value == c1.Value {
		t.Fatalf("expected exactly 1 Set-Cookie (rotated) and 1 skipped cookie, got sets=%d skipped=%d c2=%+v", cookieSets, skippedSets, c2)
	}

	// Both refreshed JWTs AND the pre-rotation JWT (within 15s grace) must succeed on /auth/me.
	for idx, tok := range []string{loginResp.AccessToken, tokens[0], tokens[1]} {
		meRec := doJSONReq(t, router, http.MethodGet, "/api/v1/auth/me", nil, tok)
		if meRec.Code != http.StatusOK {
			t.Fatalf("/auth/me with token[%d] status = %d, want 200 (body=%s)", idx, meRec.Code, meRec.Body.String())
		}
	}

	// A subsequent refresh with c2 proves the session family remained healthy and intact.
	nextRef := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/refresh", nil, "", c2)
	if nextRef.Code != http.StatusOK {
		t.Fatalf("subsequent refresh with c2 status = %d, want 200 (body=%s)", nextRef.Code, nextRef.Body.String())
	}
	var nextResp authTokenResponse
	_ = json.Unmarshal(nextRef.Body.Bytes(), &nextResp)

	// Explicit logout immediately invalidates both the current JWT and any rotated predecessor JWT (0ms grace).
	logoutRec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/logout", nil, nextResp.AccessToken)
	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", logoutRec.Code)
	}
	for idx, tok := range []string{loginResp.AccessToken, tokens[0], nextResp.AccessToken} {
		meAfter := doJSONReq(t, router, http.MethodGet, "/api/v1/auth/me", nil, tok)
		if meAfter.Code != http.StatusUnauthorized {
			t.Fatalf("/auth/me after logout for token[%d] status = %d, want 401", idx, meAfter.Code)
		}
	}
}

func TestMobileConcurrentRefreshReturns409AndKeepsFamilyHealthy(t *testing.T) {
	router, tempPass := setupAuthTestRouter(t, 30)

	loginRec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    tempPass,
		"client_type": "mobile",
		"device_name": "Pixel 9 Pro",
	}, "")
	if loginRec.Code != http.StatusOK {
		t.Fatalf("mobile login status = %d, body = %s", loginRec.Code, loginRec.Body.String())
	}
	var loginResp authTokenResponse
	if err := json.Unmarshal(loginRec.Body.Bytes(), &loginResp); err != nil || loginResp.RefreshToken == nil || *loginResp.RefreshToken == "" {
		t.Fatalf("expected non-empty mobile refresh_token, body=%s", loginRec.Body.String())
	}

	// Simulate two concurrent mobile refresh requests presenting the same refresh_token.
	start := make(chan struct{})
	recs := make([]*httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			recs[idx] = doJSONReq(t, router, http.MethodPost, "/api/v1/auth/refresh", map[string]any{
				"refresh_token": *loginResp.RefreshToken,
			}, "")
		}(i)
	}
	close(start)
	wg.Wait()

	var (
		okResp      *authTokenResponse
		conflictCnt int
	)
	for i, rec := range recs {
		if len(rec.Result().Cookies()) != 0 {
			t.Fatalf("mobile refresh[%d] must not set cookies, got: %+v", i, rec.Result().Cookies())
		}
		switch rec.Code {
		case http.StatusOK:
			var resp authTokenResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal ok refresh[%d]: %v", i, err)
			}
			if resp.AccessToken == "" || resp.RefreshToken == nil || *resp.RefreshToken == "" || *resp.RefreshToken == *loginResp.RefreshToken {
				t.Fatalf("mobile ok refresh[%d] missing rotated refresh_token: %s", i, rec.Body.String())
			}
			okResp = &resp
		case http.StatusConflict:
			var env ErrorEnvelope
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("unmarshal conflict refresh[%d]: %v", i, err)
			}
			if env.Error.Code != domain.ErrCodeConflict {
				t.Fatalf("conflict refresh[%d] error code = %q, want %q", i, env.Error.Code, domain.ErrCodeConflict)
			}
			conflictCnt++
		default:
			t.Fatalf("unexpected status on concurrent mobile refresh[%d]: %d body=%s", i, rec.Code, rec.Body.String())
		}
	}

	if okResp == nil || conflictCnt != 1 {
		t.Fatalf("expected 1 OK and 1 409 CONFLICT, got ok=%v conflictCnt=%d", okResp != nil, conflictCnt)
	}

	// Verify the winning mobile token still works on /auth/me and can refresh cleanly again.
	meRec := doJSONReq(t, router, http.MethodGet, "/api/v1/auth/me", nil, okResp.AccessToken)
	if meRec.Code != http.StatusOK {
		t.Fatalf("/auth/me with winning mobile access_token status = %d, want 200 (body=%s)", meRec.Code, meRec.Body.String())
	}
	nextRef := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/refresh", map[string]any{
		"refresh_token": *okResp.RefreshToken,
	}, "")
	if nextRef.Code != http.StatusOK {
		t.Fatalf("subsequent mobile refresh with winning token status = %d, want 200 (body=%s)", nextRef.Code, nextRef.Body.String())
	}
	var nextResp authTokenResponse
	if err := json.Unmarshal(nextRef.Body.Bytes(), &nextResp); err != nil || nextResp.RefreshToken == nil || *nextResp.RefreshToken == "" {
		t.Fatalf("expected rotated refresh_token on subsequent mobile refresh, body=%s", nextRef.Body.String())
	}
}

func TestRefreshEndpointRateLimit(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "nexxa.db"))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}

	hasher := security.NewPasswordHasher(security.Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
	tm, _ := security.NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)
	authSvc := service.NewAuthService(repository.NewUserRepository(db), repository.NewSessionRepository(db), hasher, tm)
	_, _, _ = authSvc.BootstrapAdmin(ctx)

	router := NewRouter(ServerConfig{
		Version:        "1.0.0-test",
		CookieSecure:   "false",
		Logger:         discardLogger(),
		DB:             db,
		AuthService:    authSvc,
		TokenManager:   tm,
		RefreshLimiter: security.NewRateLimiter(3, time.Minute),
	})

	for i := 0; i < 3; i++ {
		rec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/refresh", map[string]any{
			"refresh_token": "invalid-token",
		}, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("refresh attempt %d status = %d, want 401", i+1, rec.Code)
		}
	}

	blocked := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/refresh", map[string]any{
		"refresh_token": "invalid-token",
	}, "")
	if blocked.Code != http.StatusTooManyRequests {
		t.Fatalf("4th refresh attempt status = %d, want 429 (body=%s)", blocked.Code, blocked.Body.String())
	}
	if blocked.Header().Get("Retry-After") == "" {
		t.Errorf("expected Retry-After header on 429 response")
	}
}

func TestJSONRecovererReturnsStructuredErrorEnvelope(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(RequestLogger(logger))
	r.Use(JSONRecoverer(logger))
	r.Get("/boom", func(http.ResponseWriter, *http.Request) {
		panic("unexpected nil pointer boom")
	})
	r.Get("/abort", func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})

	req := httptest.NewRequest(http.MethodGet, "/boom", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal ErrorEnvelope: %v (body=%s)", err, rec.Body.String())
	}
	if env.Error.Code != domain.ErrCodeInternalError {
		t.Fatalf("error code = %q, want %q", env.Error.Code, domain.ErrCodeInternalError)
	}
	logs := logBuf.String()
	for _, want := range []string{"http_panic_recovered", "unexpected nil pointer boom", "request_id=", "path=/boom", "stack="} {
		if !strings.Contains(logs, want) {
			t.Errorf("expected structured panic log to contain %q, got:\n%s", want, logs)
		}
	}

	// http.ErrAbortHandler must be re-panicked per net/http contract.
	var repanicked any
	func() {
		defer func() {
			repanicked = recover()
		}()
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
	}()
	if repanicked != http.ErrAbortHandler {
		t.Fatalf("expected http.ErrAbortHandler to re-panic, got %v", repanicked)
	}
}

func TestCORSVaryOriginAlwaysSet(t *testing.T) {
	router := NewRouter(ServerConfig{
		Version:     "1.0.0-test",
		Logger:      discardLogger(),
		CORSOrigins: []string{"https://allowed.example"},
	})

	// Request without Origin header still receives Vary: Origin.
	recNoOrigin := doJSONReq(t, router, http.MethodGet, "/api/v1/health", nil, "")
	if recNoOrigin.Code != http.StatusOK {
		t.Fatalf("health without origin status = %d", recNoOrigin.Code)
	}
	if !strings.Contains(strings.Join(recNoOrigin.Header().Values("Vary"), ","), "Origin") {
		t.Fatalf("expected Vary: Origin even without Origin header, got %v", recNoOrigin.Header().Values("Vary"))
	}

	// Request with disallowed Origin also receives Vary: Origin and no ACAO.
	reqDisallowed := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	reqDisallowed.Header.Set("Origin", "https://evil.example")
	recDisallowed := httptest.NewRecorder()
	router.ServeHTTP(recDisallowed, reqDisallowed)
	if !strings.Contains(strings.Join(recDisallowed.Header().Values("Vary"), ","), "Origin") {
		t.Fatalf("expected Vary: Origin on disallowed Origin, got %v", recDisallowed.Header().Values("Vary"))
	}
	if got := recDisallowed.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("disallowed Origin must not receive ACAO, got %q", got)
	}

	// Request with allowed Origin receives ACAO and Vary: Origin.
	reqAllowed := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	reqAllowed.Header.Set("Origin", "https://allowed.example")
	recAllowed := httptest.NewRecorder()
	router.ServeHTTP(recAllowed, reqAllowed)
	if got := recAllowed.Header().Get("Access-Control-Allow-Origin"); got != "https://allowed.example" {
		t.Fatalf("allowed Origin ACAO = %q, want https://allowed.example", got)
	}
	if !strings.Contains(strings.Join(recAllowed.Header().Values("Vary"), ","), "Origin") {
		t.Fatalf("expected Vary: Origin on allowed Origin, got %v", recAllowed.Header().Values("Vary"))
	}
}

func TestRequestReadDeadlineOnSlowJSONBody(t *testing.T) {
	r := chi.NewRouter()
	r.Use(RequestLogger(discardLogger()))
	r.Use(JSONRecoverer(discardLogger()))
	r.Use(RequestReadDeadline(80 * time.Millisecond))
	r.Post("/slow-json", func(w http.ResponseWriter, req *http.Request) {
		var dst map[string]any
		if err := decodeJSON(req, &dst); err != nil {
			WriteError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, dst)
	})

	ts := httptest.NewServer(r)
	defer ts.Close()

	// Pipe a body that stalls past the 80ms read deadline -> handler returns 400 promptly.
	pr, pw := io.Pipe()
	defer pw.Close()
	go func() {
		_, _ = pw.Write([]byte(`{"hello":`))
		// Intentionally stall without closing pw.
	}()

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/slow-json", pr)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("slow-json request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("slow-json status = %d, want 400", resp.StatusCode)
	}

	// Fast JSON request succeeds cleanly on the same server.
	fastResp, err := client.Post(ts.URL+"/slow-json", "application/json", strings.NewReader(`{"ok":true}`))
	if err != nil {
		t.Fatalf("fast-json request failed: %v", err)
	}
	defer fastResp.Body.Close()
	if fastResp.StatusCode != http.StatusOK {
		t.Fatalf("fast-json status = %d, want 200", fastResp.StatusCode)
	}
}

func TestServeUserSSEEmitsStreamEvicted(t *testing.T) {
	router, tempPass := setupAuthTestRouter(t, 20)

	loginRec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    tempPass,
		"client_type": "web",
	}, "")
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status = %d", loginRec.Code)
	}
	var loginResp authTokenResponse
	_ = json.Unmarshal(loginRec.Body.Bytes(), &loginResp)

	ts := httptest.NewServer(router)
	defer ts.Close()

	openSSE := func() (*http.Response, *bufio.Reader, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/events", nil)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+loginResp.AccessToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			cancel()
			t.Fatalf("connect SSE: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			cancel()
			t.Fatalf("SSE status = %d, want 200", resp.StatusCode)
		}
		reader := bufio.NewReader(resp.Body)
		// Drain initial "event: connected" frame.
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				cancel()
				t.Fatalf("read initial connected frame: %v", err)
			}
			if line == "\n" {
				break
			}
		}
		return resp, reader, cancel
	}

	firstResp, firstReader, firstCancel := openSSE()
	defer func() {
		firstCancel()
		_ = firstResp.Body.Close()
	}()

	var cleanups []func()
	defer func() {
		for _, fn := range cleanups {
			fn()
		}
	}()

	// Open 16 more SSE streams (total 17) to evict the 1st stream.
	for i := 0; i < 16; i++ {
		resp, _, cancel := openSSE()
		cleanups = append(cleanups, func() {
			cancel()
			_ = resp.Body.Close()
		})
	}

	// The 1st stream must receive event: stream.evicted with reason=too_many_connections and then EOF cleanly.
	var frame strings.Builder
	readDone := make(chan error, 1)
	go func() {
		for {
			line, err := firstReader.ReadString('\n')
			if line != "" {
				frame.WriteString(line)
			}
			if err != nil {
				readDone <- err
				return
			}
		}
	}()

	select {
	case err := <-readDone:
		if err != io.EOF {
			t.Fatalf("expected clean EOF after stream.evicted, got err=%v frame=%q", err, frame.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for evicted SSE stream to close; received so far: %q", frame.String())
	}

	got := frame.String()
	if !strings.Contains(got, "event: stream.evicted") || !strings.Contains(got, `"too_many_connections"`) {
		t.Fatalf("expected stream.evicted event with too_many_connections, got:\n%s", got)
	}
}

func TestRequestReadDeadlineNotBypassedByMultipartContentType(t *testing.T) {
	// Unit check: only exact POST /api/v1/files/upload receives the upload read deadline.
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	loginReq.Header.Set("Content-Type", "multipart/form-data; boundary=abc")
	if d, ok := readDeadlineForRequest(loginReq, 15*time.Second); !ok || d != 15*time.Second {
		t.Fatalf("login multipart deadline = (%v, %v), want (15s, true)", d, ok)
	}

	uploadReq := httptest.NewRequest(http.MethodPost, "/api/v1/files/upload", nil)
	uploadReq.Header.Set("Content-Type", "multipart/form-data; boundary=abc")
	if d, ok := readDeadlineForRequest(uploadReq, 15*time.Second); !ok || d != defaultUploadReadDeadline {
		t.Fatalf("upload deadline = (%v, %v), want (%v, true)", d, ok, defaultUploadReadDeadline)
	}

	// Real HTTP Slowloris test: sending Content-Type: multipart/form-data to /api/v1/auth/login
	// MUST still hit the strict read deadline and return 400 promptly.
	r := chi.NewRouter()
	r.Use(RequestLogger(discardLogger()))
	r.Use(JSONRecoverer(discardLogger()))
	r.Use(RequestReadDeadline(80 * time.Millisecond))
	r.Post("/api/v1/auth/login", func(w http.ResponseWriter, req *http.Request) {
		var dst loginRequest
		if err := decodeJSON(req, &dst); err != nil {
			WriteError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, dst)
	})

	ts := httptest.NewServer(r)
	defer ts.Close()

	pr, pw := io.Pipe()
	defer pw.Close()
	go func() {
		_, _ = pw.Write([]byte(`{"username":"admin"`))
		// Stall intentionally without closing pw.
	}()

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/auth/login", pr)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary=slowloris")

	client := &http.Client{Timeout: 2 * time.Second}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("slow multipart login request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("slow multipart login status = %d, want 400", resp.StatusCode)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("slow multipart login took %v, expected prompt deadline enforcement", elapsed)
	}
}

func TestServeUserSSEClosesOnTokenAndSessionExpiration(t *testing.T) {
	t.Run("closes on JWT expiration", func(t *testing.T) {
		ctx := context.Background()
		db, err := database.Open(ctx, filepath.Join(t.TempDir(), "nexxa.db"))
		if err != nil {
			t.Fatalf("database.Open: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := db.Migrate(ctx); err != nil {
			t.Fatalf("db.Migrate: %v", err)
		}

		hasher := security.NewPasswordHasher(security.Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
		// JWT NumericDate has 1-second resolution; use 2s TTL so initial connect succeeds
		// reliably across sub-second boundaries and expires promptly in the test.
		tm, err := security.NewTokenManager("0123456789abcdef0123456789abcdef", 2*time.Second)
		if err != nil {
			t.Fatalf("NewTokenManager: %v", err)
		}
		authSvc := service.NewAuthService(repository.NewUserRepository(db), repository.NewSessionRepository(db), hasher, tm)
		_, tempPass, err := authSvc.BootstrapAdmin(ctx)
		if err != nil {
			t.Fatalf("BootstrapAdmin: %v", err)
		}
		loginRes, err := authSvc.Login(ctx, service.LoginInput{
			Username:   "admin",
			Password:   tempPass,
			ClientType: domain.ClientTypeMobile,
		})
		if err != nil {
			t.Fatalf("Login: %v", err)
		}

		router := NewRouter(ServerConfig{
			Version:         "1.0.0-test",
			CookieSecure:    "false",
			Logger:          discardLogger(),
			DB:              db,
			AuthService:     authSvc,
			TokenManager:    tm,
			SSEPingInterval: 100 * time.Millisecond,
		})
		ts := httptest.NewServer(router)
		defer ts.Close()

		reqCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, ts.URL+"/api/v1/events", nil)
		req.Header.Set("Authorization", "Bearer "+loginRes.AccessToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("SSE connect: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("SSE status = %d, want 200", resp.StatusCode)
		}

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read SSE until close: %v", err)
		}
		got := string(body)
		if !strings.Contains(got, "event: connected") || !strings.Contains(got, "event: auth.expired") {
			t.Fatalf("expected connected + auth.expired before EOF, got:\n%s", got)
		}
	})

	t.Run("closes on DB session expiry without explicit revoke event", func(t *testing.T) {
		ctx := context.Background()
		db, err := database.Open(ctx, filepath.Join(t.TempDir(), "nexxa.db"))
		if err != nil {
			t.Fatalf("database.Open: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := db.Migrate(ctx); err != nil {
			t.Fatalf("db.Migrate: %v", err)
		}

		hasher := security.NewPasswordHasher(security.Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
		tm, err := security.NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)
		if err != nil {
			t.Fatalf("NewTokenManager: %v", err)
		}
		authSvc := service.NewAuthService(repository.NewUserRepository(db), repository.NewSessionRepository(db), hasher, tm)
		_, tempPass, err := authSvc.BootstrapAdmin(ctx)
		if err != nil {
			t.Fatalf("BootstrapAdmin: %v", err)
		}
		loginRes, err := authSvc.Login(ctx, service.LoginInput{
			Username:   "admin",
			Password:   tempPass,
			ClientType: domain.ClientTypeMobile,
		})
		if err != nil {
			t.Fatalf("Login: %v", err)
		}
		claims, err := tm.ParseAccessToken(loginRes.AccessToken)
		if err != nil {
			t.Fatalf("ParseAccessToken: %v", err)
		}

		router := NewRouter(ServerConfig{
			Version:         "1.0.0-test",
			CookieSecure:    "false",
			Logger:          discardLogger(),
			DB:              db,
			AuthService:     authSvc,
			TokenManager:    tm,
			SSEPingInterval: 50 * time.Millisecond,
		})
		ts := httptest.NewServer(router)
		defer ts.Close()

		reqCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, ts.URL+"/api/v1/events", nil)
		req.Header.Set("Authorization", "Bearer "+loginRes.AccessToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("SSE connect: %v", err)
		}
		defer resp.Body.Close()

		reader := bufio.NewReader(resp.Body)
		if ev, _ := readSSEEvent(t, reader); ev != "connected" {
			t.Fatalf("expected connected event, got %q", ev)
		}

		// Expire the session in SQLite directly (simulating natural expires_at passage with no hub push).
		past := domain.FormatTime(time.Now().UTC().Add(-time.Minute))
		if _, err := db.Writer().ExecContext(ctx, `UPDATE sessions SET expires_at = ? WHERE id = ?`, past, claims.SessionID); err != nil {
			t.Fatalf("expire session in DB: %v", err)
		}

		rest, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read SSE after session expiry: %v", err)
		}
		if !strings.Contains(string(rest), "event: session.revoked") {
			t.Fatalf("expected session.revoked on expired DB session before EOF, got:\n%s", string(rest))
		}
	})
}
