package service

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/security"
)

func newTestAuthService(t *testing.T) (*AuthService, *security.TokenManager) {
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

	// Light Argon2id params strictly for fast unit tests.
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

	svc := NewAuthService(
		repository.NewUserRepository(db),
		repository.NewSessionRepository(db),
		hasher,
		tm,
	)
	return svc, tm
}

func TestBootstrapAdminIsIdempotent(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestAuthService(t)

	created, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin 1 error: %v", err)
	}
	if !created || len(tempPass) != TempPasswordLength {
		t.Fatalf("BootstrapAdmin 1 = (created=%v, len=%d), want (true, %d)", created, len(tempPass), TempPasswordLength)
	}

	created2, tempPass2, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin 2 error: %v", err)
	}
	if created2 || tempPass2 != "" {
		t.Fatalf("BootstrapAdmin 2 = (created=%v, pass=%q), want (false, empty)", created2, tempPass2)
	}
}

func TestFirstBootCredentialChangeFlow(t *testing.T) {
	ctx := context.Background()
	svc, tm := newTestAuthService(t)

	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	loginRes, err := svc.Login(ctx, LoginInput{
		Username:   "admin",
		Password:   tempPass,
		ClientType: domain.ClientTypeMobile,
		DeviceName: "Pixel 9",
		IPAddress:  "127.0.0.1",
	})
	if err != nil {
		t.Fatalf("initial Login error: %v", err)
	}
	if !loginRes.User.MustChangePassword {
		t.Fatalf("expected must_change_password=true on first login")
	}

	claims, err := tm.ParseAccessToken(loginRes.AccessToken)
	if err != nil || !claims.MustChangePassword {
		t.Fatalf("expected JWT mcp=true, got claims=%+v err=%v", claims, err)
	}

	// Reusing the temp password as the new password must fail.
	if _, err := svc.UpdateCredentials(ctx, loginRes.User.ID, claims.SessionID, UpdateCredentialsInput{
		CurrentPassword: tempPass,
		NewUsername:     "angel",
		NewPassword:     tempPass,
		IPAddress:       "127.0.0.1",
	}); err == nil {
		t.Fatalf("expected error when new password equals temporary password")
	}

	// Update username to "angel" and set new password.
	updated, err := svc.UpdateCredentials(ctx, loginRes.User.ID, claims.SessionID, UpdateCredentialsInput{
		CurrentPassword: tempPass,
		NewUsername:     "angel",
		NewPassword:     "NewSecurePass#2026",
		IPAddress:       "127.0.0.1",
	})
	if err != nil {
		t.Fatalf("UpdateCredentials error: %v", err)
	}
	if updated.User.Username != "angel" || updated.User.MustChangePassword {
		t.Fatalf("unexpected updated user: %+v", updated.User)
	}

	newClaims, err := tm.ParseAccessToken(updated.AccessToken)
	if err != nil || newClaims.MustChangePassword {
		t.Fatalf("expected fresh JWT with mcp=false, got claims=%+v err=%v", newClaims, err)
	}

	// Old username "admin" must no longer work.
	if _, err := svc.Login(ctx, LoginInput{
		Username:   "admin",
		Password:   tempPass,
		ClientType: domain.ClientTypeWeb,
	}); err == nil {
		t.Fatalf("expected login with old username admin to fail")
	}

	// New username and password must succeed.
	relogin, err := svc.Login(ctx, LoginInput{
		Username:   "angel",
		Password:   "NewSecurePass#2026",
		ClientType: domain.ClientTypeWeb,
	})
	if err != nil {
		t.Fatalf("relogin with new credentials failed: %v", err)
	}
	if relogin.User.MustChangePassword {
		t.Errorf("expected must_change_password=false after setup")
	}
}

func TestRefreshRotationAndReuseDetection(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestAuthService(t)

	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	loginRes, err := svc.Login(ctx, LoginInput{
		Username:   "admin",
		Password:   tempPass,
		ClientType: domain.ClientTypeMobile,
		DeviceName: "Mobile Client",
		IPAddress:  "10.0.0.2",
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	baseNow := time.Now().UTC()
	currentNow := baseNow
	svc.nowFn = func() time.Time { return currentNow }

	// First rotation succeeds.
	rot1, err := svc.Refresh(ctx, loginRes.RefreshToken, "10.0.0.2")
	if err != nil {
		t.Fatalf("Refresh 1 error: %v", err)
	}
	if rot1.RefreshToken == loginRes.RefreshToken {
		t.Fatalf("expected rotated refresh token to differ from original")
	}

	// Late replay attack outside the 10s grace window revokes the entire session family.
	currentNow = baseNow.Add(RefreshRotationGraceWindow + time.Second)
	_, err = svc.Refresh(ctx, loginRes.RefreshToken, "10.0.0.99")
	var appErr *domain.AppError
	if !errors.As(err, &appErr) || appErr.Code != domain.ErrCodeTokenReuseDetected {
		t.Fatalf("expected TOKEN_REUSE_DETECTED on late replay, got: %v", err)
	}

	// Even the newer rotated token must now be revoked because the family was compromised.
	_, err = svc.Refresh(ctx, rot1.RefreshToken, "10.0.0.2")
	if !errors.As(err, &appErr) || appErr.Code != domain.ErrCodeTokenReuseDetected {
		t.Fatalf("expected newer token in compromised family to be revoked, got: %v", err)
	}
}

func TestConcurrentMultiTabRefreshGraceWindowAndStrictReuse(t *testing.T) {
	ctx := context.Background()
	svc, tm := newTestAuthService(t)

	var clockMu sync.Mutex
	currentNow := time.Now().UTC()
	svc.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return currentNow
	}
	setNow := func(ts time.Time) {
		clockMu.Lock()
		currentNow = ts
		clockMu.Unlock()
	}

	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	loginRes, err := svc.Login(ctx, LoginInput{
		Username:   "admin",
		Password:   tempPass,
		ClientType: domain.ClientTypeWeb,
		DeviceName: "MultiTab Browser",
		IPAddress:  "10.0.0.5",
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	origClaims, err := tm.ParseAccessToken(loginRes.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccessToken orig: %v", err)
	}

	// Simulate 2 tabs refreshing simultaneously with the exact same refresh token.
	start := make(chan struct{})
	type refreshOutcome struct {
		res AuthResult
		err error
	}
	outcomes := make([]refreshOutcome, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			res, err := svc.Refresh(ctx, loginRes.RefreshToken, "10.0.0.5")
			outcomes[idx] = refreshOutcome{res: res, err: err}
		}(i)
	}
	close(start)
	wg.Wait()

	var winner, graceHit *AuthResult
	for i := range outcomes {
		if outcomes[i].err != nil {
			t.Fatalf("concurrent Refresh[%d] failed unexpectedly: %v", i, outcomes[i].err)
		}
		if outcomes[i].res.SkipRefreshCookie {
			graceHit = &outcomes[i].res
		} else {
			winner = &outcomes[i].res
		}
	}
	if winner == nil || graceHit == nil {
		t.Fatalf("expected 1 primary rotation and 1 grace hit, got outcomes=%+v", outcomes)
	}
	if winner.RefreshToken == "" || winner.RefreshToken == loginRes.RefreshToken {
		t.Fatalf("winner must receive a newly rotated refresh token")
	}
	if graceHit.RefreshToken != "" {
		t.Fatalf("grace hit must NOT emit a refresh token, got %q", graceHit.RefreshToken)
	}

	winnerClaims, err := tm.ParseAccessToken(winner.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccessToken winner: %v", err)
	}
	graceClaims, err := tm.ParseAccessToken(graceHit.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccessToken graceHit: %v", err)
	}
	if graceClaims.SessionID != winnerClaims.SessionID {
		t.Fatalf("grace hit JWT session_id = %q, want successor %q", graceClaims.SessionID, winnerClaims.SessionID)
	}

	// Original session ID remains accepted within the 15s IsActive grace window (in-flight tab requests).
	setNow(currentNow.Add(10 * time.Second))
	if active, err := svc.IsSessionActive(ctx, loginRes.User.ID, origClaims.SessionID); err != nil || !active {
		t.Fatalf("expected rotated predecessor to be active within 15s grace window, got active=%v err=%v", active, err)
	}

	// After 15s, the rotated predecessor is no longer accepted by IsSessionActive, while successor stays active.
	setNow(currentNow.Add(6 * time.Second)) // +16s total
	if active, err := svc.IsSessionActive(ctx, loginRes.User.ID, origClaims.SessionID); err != nil || active {
		t.Fatalf("expected rotated predecessor to expire after 15s grace window, got active=%v err=%v", active, err)
	}
	if active, err := svc.IsSessionActive(ctx, loginRes.User.ID, winnerClaims.SessionID); err != nil || !active {
		t.Fatalf("expected successor session to remain active, got active=%v err=%v", active, err)
	}

	// Rotate again (s2 -> s3) using winner's refresh token.
	rot3, err := svc.Refresh(ctx, winner.RefreshToken, "10.0.0.5")
	if err != nil {
		t.Fatalf("second rotation with successor token failed: %v", err)
	}

	// Even if s1 were somehow presented immediately after s2 rotated to s3, s2 is no longer active
	// so presenting an ancestor MUST revoke the entire family with TOKEN_REUSE_DETECTED.
	_, err = svc.Refresh(ctx, loginRes.RefreshToken, "10.0.0.5")
	var appErr *domain.AppError
	if !errors.As(err, &appErr) || appErr.Code != domain.ErrCodeTokenReuseDetected {
		t.Fatalf("expected TOKEN_REUSE_DETECTED for ancestor token, got: %v", err)
	}
	if _, err = svc.Refresh(ctx, rot3.RefreshToken, "10.0.0.5"); !errors.As(err, &appErr) || appErr.Code != domain.ErrCodeTokenReuseDetected {
		t.Fatalf("expected entire family including s3 to be revoked, got: %v", err)
	}
}

func TestExplicitRevocationHasZeroGraceWindow(t *testing.T) {
	ctx := context.Background()
	svc, tm := newTestAuthService(t)

	now := time.Now().UTC()
	svc.nowFn = func() time.Time { return now }

	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	// Session family A: rotate s1 -> s2, then revoke s2 explicitly.
	loginA, err := svc.Login(ctx, LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeWeb, DeviceName: "Tab A"})
	if err != nil {
		t.Fatalf("Login A: %v", err)
	}
	claimsA1, _ := tm.ParseAccessToken(loginA.AccessToken)
	rotA2, err := svc.Refresh(ctx, loginA.RefreshToken, "127.0.0.1")
	if err != nil {
		t.Fatalf("Refresh A: %v", err)
	}
	claimsA2, _ := tm.ParseAccessToken(rotA2.AccessToken)

	// Confirm grace window works before revocation (2s after rotation).
	now = now.Add(2 * time.Second)
	if active, err := svc.IsSessionActive(ctx, loginA.User.ID, claimsA1.SessionID); err != nil || !active {
		t.Fatalf("expected s1 active in grace window before revocation, got active=%v err=%v", active, err)
	}

	// Explicit revocation of s2 must immediately invalidate BOTH s2 and s1 (0ms grace).
	if err := svc.RevokeSession(ctx, loginA.User.ID, claimsA2.SessionID); err != nil {
		t.Fatalf("RevokeSession A2: %v", err)
	}
	if active, err := svc.IsSessionActive(ctx, loginA.User.ID, claimsA2.SessionID); err != nil || active {
		t.Fatalf("revoked s2 must be inactive immediately, got active=%v err=%v", active, err)
	}
	if active, err := svc.IsSessionActive(ctx, loginA.User.ID, claimsA1.SessionID); err != nil || active {
		t.Fatalf("predecessor s1 must lose grace window immediately after s2 revocation, got active=%v err=%v", active, err)
	}

	// Presenting s1's refresh token immediately after s2 revocation must return TOKEN_REUSE_DETECTED.
	var appErr *domain.AppError
	if _, err := svc.Refresh(ctx, loginA.RefreshToken, "127.0.0.1"); !errors.As(err, &appErr) || appErr.Code != domain.ErrCodeTokenReuseDetected {
		t.Fatalf("expected TOKEN_REUSE_DETECTED after explicit revocation, got: %v", err)
	}

	// Session family B: rotate s1 -> s2, then Logout using predecessor s1's session ID -> revokes s2 immediately too.
	loginB, err := svc.Login(ctx, LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeWeb, DeviceName: "Tab B"})
	if err != nil {
		t.Fatalf("Login B: %v", err)
	}
	claimsB1, _ := tm.ParseAccessToken(loginB.AccessToken)
	rotB2, err := svc.Refresh(ctx, loginB.RefreshToken, "127.0.0.1")
	if err != nil {
		t.Fatalf("Refresh B: %v", err)
	}
	claimsB2, _ := tm.ParseAccessToken(rotB2.AccessToken)

	if err := svc.Logout(ctx, loginB.User.ID, claimsB1.SessionID); err != nil {
		t.Fatalf("Logout with predecessor session ID: %v", err)
	}
	if active, err := svc.IsSessionActive(ctx, loginB.User.ID, claimsB2.SessionID); err != nil || active {
		t.Fatalf("successor s2 must be revoked when sibling tab logs out with s1, got active=%v err=%v", active, err)
	}
	if active, err := svc.IsSessionActive(ctx, loginB.User.ID, claimsB1.SessionID); err != nil || active {
		t.Fatalf("logged-out s1 must be inactive immediately, got active=%v err=%v", active, err)
	}
}

func TestSessionListingAndRevocation(t *testing.T) {
	ctx := context.Background()
	svc, tm := newTestAuthService(t)

	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	s1, err := svc.Login(ctx, LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeWeb, DeviceName: "Browser"})
	if err != nil {
		t.Fatalf("login 1: %v", err)
	}
	s2, err := svc.Login(ctx, LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeMobile, DeviceName: "Mobile Client"})
	if err != nil {
		t.Fatalf("login 2: %v", err)
	}
	s3, err := svc.Login(ctx, LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeMobile, DeviceName: "Tablet"})
	if err != nil {
		t.Fatalf("login 3: %v", err)
	}

	c1, _ := tm.ParseAccessToken(s1.AccessToken)
	c2, _ := tm.ParseAccessToken(s2.AccessToken)
	_ = s3

	list, err := svc.ListSessions(ctx, s1.User.ID, c1.SessionID)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("len(list) = %d, want 3", len(list))
	}

	// Revoke session 2 individually.
	if err := svc.RevokeSession(ctx, s1.User.ID, c2.SessionID); err != nil {
		t.Fatalf("RevokeSession s2: %v", err)
	}
	list, _ = svc.ListSessions(ctx, s1.User.ID, c1.SessionID)
	if len(list) != 2 {
		t.Fatalf("len(list) after revoking s2 = %d, want 2", len(list))
	}

	// Revoke all other sessions except s1.
	if err := svc.RevokeOtherSessions(ctx, s1.User.ID, c1.SessionID); err != nil {
		t.Fatalf("RevokeOtherSessions: %v", err)
	}
	list, _ = svc.ListSessions(ctx, s1.User.ID, c1.SessionID)
	if len(list) != 1 || !list[0].IsCurrent {
		t.Fatalf("expected only current session s1 to remain, got: %+v", list)
	}
}

func TestSanitizeDeviceNameRuneTruncationAndUnknownUserLogin(t *testing.T) {
	// Multi-byte UTF-8 characters must be truncated by runes without corrupting UTF-8.
	longUTF8 := strings.Repeat("áéíóú🚀", 40) // 240 runes, > 120
	got := sanitizeDeviceName("  " + longUTF8 + "  ")
	if !utf8.ValidString(got) {
		t.Fatalf("sanitizeDeviceName produced invalid UTF-8")
	}
	if utf8.RuneCountInString(got) != maxDeviceNameLength {
		t.Fatalf("rune count = %d, want %d", utf8.RuneCountInString(got), maxDeviceNameLength)
	}

	// Non-existent user login exercises dummy Argon2id check and still returns 401 INVALID_CREDENTIALS.
	ctx := context.Background()
	svc, _ := newTestAuthService(t)
	_, _, _ = svc.BootstrapAdmin(ctx)

	_, err := svc.Login(ctx, LoginInput{
		Username:   "no-existe-usuario",
		Password:   "SomePassword123!",
		ClientType: domain.ClientTypeWeb,
	})
	var appErr *domain.AppError
	if !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusUnauthorized || appErr.Code != domain.ErrCodeInvalidCredentials {
		t.Fatalf("expected 401 INVALID_CREDENTIALS for unknown user, got: %v", err)
	}
}

func TestSupportedLocalesAndLegacyDBFallback(t *testing.T) {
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
	svc := NewAuthService(repository.NewUserRepository(db), repository.NewSessionRepository(db), hasher, tm)
	svc.SetPreferenceDefaults("es_DO", 30)

	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}
	loginRes, err := svc.Login(ctx, LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeWeb})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	userID := loginRes.User.ID

	// Only es_DO, es_ES, and en_US are accepted.
	for _, valid := range []string{"es_DO", "es_ES", "en_US"} {
		loc := valid
		updated, err := svc.UpdatePreferences(ctx, userID, UpdatePreferencesInput{Locale: &loc})
		if err != nil {
			t.Fatalf("UpdatePreferences(%q) unexpected error: %v", valid, err)
		}
		if updated.Locale != valid {
			t.Errorf("updated.Locale = %q, want %q", updated.Locale, valid)
		}
	}

	// Legacy or unknown locales must be rejected with 400 VALIDATION_ERROR.
	for _, invalid := range []string{"es_MX", "es_CO", "en_GB", "fr_FR", "pt_BR", "xx_ZZ", ""} {
		loc := invalid
		_, err := svc.UpdatePreferences(ctx, userID, UpdatePreferencesInput{Locale: &loc})
		var appErr *domain.AppError
		if !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusBadRequest || appErr.Code != domain.ErrCodeValidation {
			t.Fatalf("UpdatePreferences(%q) = %v, want 400 VALIDATION_ERROR", invalid, err)
		}
	}

	// Simulate an existing DB row storing an unsupported legacy locale ("es_MX").
	if _, err := db.Writer().ExecContext(ctx, `UPDATE users SET locale = ? WHERE id = ?`, "es_MX", userID); err != nil {
		t.Fatalf("inject legacy locale in DB: %v", err)
	}

	profile, err := svc.GetProfile(ctx, userID)
	if err != nil {
		t.Fatalf("GetProfile with legacy DB locale: %v", err)
	}
	if profile.Locale != "es_DO" {
		t.Fatalf("GetProfile legacy locale fallback = %q, want %q", profile.Locale, "es_DO")
	}

	// Updating an unrelated preference must also return the fallback locale (es_DO).
	dark := domain.ThemeModeDark
	updatedAfterLegacy, err := svc.UpdatePreferences(ctx, userID, UpdatePreferencesInput{ThemeMode: &dark})
	if err != nil {
		t.Fatalf("UpdatePreferences theme_mode with legacy DB locale: %v", err)
	}
	if updatedAfterLegacy.Locale != "es_DO" {
		t.Fatalf("UpdatePreferences legacy locale fallback = %q, want %q", updatedAfterLegacy.Locale, "es_DO")
	}
}

func TestUpdateCredentialsAtomicRollbackAndSessionRevocation(t *testing.T) {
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
	svc := NewAuthService(repository.NewUserRepository(db), repository.NewSessionRepository(db), hasher, tm)

	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	// Create two active sessions before credential update.
	s1, err := svc.Login(ctx, LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeWeb, DeviceName: "Web"})
	if err != nil {
		t.Fatalf("Login s1: %v", err)
	}
	s2, err := svc.Login(ctx, LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeMobile, DeviceName: "Phone"})
	if err != nil {
		t.Fatalf("Login s2: %v", err)
	}
	c1, err := tm.ParseAccessToken(s1.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccessToken s1: %v", err)
	}
	c2, err := tm.ParseAccessToken(s2.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccessToken s2: %v", err)
	}

	// Inject a SQLite trigger that forces session insertion to fail mid-transaction.
	if _, err := db.Writer().ExecContext(
		ctx,
		`CREATE TRIGGER fail_new_session_insert
		 BEFORE INSERT ON sessions
		 BEGIN
		   SELECT RAISE(ABORT, 'simulated session insert failure');
		 END;`,
	); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	_, err = svc.UpdateCredentials(ctx, s1.User.ID, c1.SessionID, UpdateCredentialsInput{
		CurrentPassword: tempPass,
		NewUsername:     "angel_new",
		NewPassword:     "NewAtomicPass#2026",
		IPAddress:       "127.0.0.1",
	})
	if err == nil {
		t.Fatalf("expected UpdateCredentials to fail when session insert aborts")
	}

	// Drop the trigger and verify the entire transaction rolled back:
	// credentials remain untouched AND both previous sessions remain active.
	if _, err := db.Writer().ExecContext(ctx, `DROP TRIGGER fail_new_session_insert`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}

	profile, err := svc.GetProfile(ctx, s1.User.ID)
	if err != nil {
		t.Fatalf("GetProfile after rollback: %v", err)
	}
	if profile.Username != "admin" || !profile.MustChangePassword {
		t.Fatalf("expected user credentials to roll back completely, got username=%q mcp=%v", profile.Username, profile.MustChangePassword)
	}

	// Old password must still work and new password must not.
	if _, err := svc.Login(ctx, LoginInput{Username: "angel_new", Password: "NewAtomicPass#2026", ClientType: domain.ClientTypeWeb}); err == nil {
		t.Fatalf("rolled-back credentials must NOT authenticate")
	}
	for _, sid := range []string{c1.SessionID, c2.SessionID} {
		active, err := svc.IsSessionActive(ctx, s1.User.ID, sid)
		if err != nil || !active {
			t.Fatalf("session %s must remain active after rollback (active=%v err=%v)", sid, active, err)
		}
	}

	// Now run UpdateCredentials cleanly: username/password update, all previous sessions revoked,
	// and exactly one new active session created atomically.
	updated, err := svc.UpdateCredentials(ctx, s1.User.ID, c1.SessionID, UpdateCredentialsInput{
		CurrentPassword: tempPass,
		NewUsername:     "angel_new",
		NewPassword:     "NewAtomicPass#2026",
		IPAddress:       "127.0.0.1",
	})
	if err != nil {
		t.Fatalf("UpdateCredentials after dropping trigger: %v", err)
	}
	newClaims, err := tm.ParseAccessToken(updated.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccessToken new: %v", err)
	}

	for _, sid := range []string{c1.SessionID, c2.SessionID} {
		active, err := svc.IsSessionActive(ctx, s1.User.ID, sid)
		if err != nil || active {
			t.Fatalf("old session %s must be revoked after UpdateCredentials (active=%v err=%v)", sid, active, err)
		}
	}
	if active, err := svc.IsSessionActive(ctx, s1.User.ID, newClaims.SessionID); err != nil || !active {
		t.Fatalf("new session %s must be active after UpdateCredentials (active=%v err=%v)", newClaims.SessionID, active, err)
	}
	sessions, err := svc.ListSessions(ctx, s1.User.ID, newClaims.SessionID)
	if err != nil || len(sessions) != 1 || !sessions[0].IsCurrent {
		t.Fatalf("expected exactly 1 active current session, got %+v (err=%v)", sessions, err)
	}
}

func TestSessionRevokeByIDAtomicRollbackAndErrorPropagation(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "nexxa.db"))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}

	userRepo := repository.NewUserRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	hasher := security.NewPasswordHasher(security.Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
	tm, err := security.NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewTokenManager: %v", err)
	}
	svc := NewAuthService(userRepo, sessionRepo, hasher, tm)

	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	loginRes, err := svc.Login(ctx, LoginInput{
		Username:   "admin",
		Password:   tempPass,
		ClientType: domain.ClientTypeWeb,
		DeviceName: "Browser",
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	c1, err := tm.ParseAccessToken(loginRes.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccessToken s1: %v", err)
	}

	rotRes, err := svc.Refresh(ctx, loginRes.RefreshToken, "127.0.0.1")
	if err != nil {
		t.Fatalf("Refresh s1->s2: %v", err)
	}
	c2, err := tm.ParseAccessToken(rotRes.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccessToken s2: %v", err)
	}

	// Abort ONLY the second UPDATE inside RevokeByID (clearing rotated_at on predecessor s1).
	if _, err := db.Writer().ExecContext(
		ctx,
		`CREATE TRIGGER fail_clear_predecessor_grace
		 BEFORE UPDATE ON sessions
		 WHEN OLD.replaced_by_session_id IS NOT NULL AND OLD.rotated_at IS NOT NULL AND NEW.rotated_at IS NULL
		 BEGIN
		   SELECT RAISE(ABORT, 'simulated second update failure');
		 END;`,
	); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	revoked, err := sessionRepo.RevokeByID(ctx, loginRes.User.ID, c2.SessionID)
	if err == nil {
		t.Fatalf("expected RevokeByID to propagate second UPDATE error, got revoked=%v err=nil", revoked)
	}

	if _, err := db.Writer().ExecContext(ctx, `DROP TRIGGER fail_clear_predecessor_grace`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}

	// Because both UPDATEs run in ONE Writer transaction, s2 MUST still be active and s1.RotatedAt intact.
	s2AfterFail, err := sessionRepo.GetByID(ctx, c2.SessionID)
	if err != nil {
		t.Fatalf("GetByID s2: %v", err)
	}
	if s2AfterFail.IsRevoked {
		t.Fatalf("s2 must NOT be revoked after second UPDATE rolled back")
	}
	s1AfterFail, err := sessionRepo.GetByID(ctx, c1.SessionID)
	if err != nil {
		t.Fatalf("GetByID s1: %v", err)
	}
	if s1AfterFail.RotatedAt == nil {
		t.Fatalf("s1.RotatedAt must remain intact after rollback")
	}

	// Now RevokeByID succeeds atomically: s2 is revoked and s1.RotatedAt is cleared.
	revoked, err = sessionRepo.RevokeByID(ctx, loginRes.User.ID, c2.SessionID)
	if err != nil || !revoked {
		t.Fatalf("RevokeByID after dropping trigger: revoked=%v err=%v", revoked, err)
	}
	s2Final, err := sessionRepo.GetByID(ctx, c2.SessionID)
	if err != nil || !s2Final.IsRevoked {
		t.Fatalf("expected s2 revoked, got %+v err=%v", s2Final, err)
	}
	s1Final, err := sessionRepo.GetByID(ctx, c1.SessionID)
	if err != nil || s1Final.RotatedAt != nil {
		t.Fatalf("expected s1.RotatedAt == nil after revocation, got %+v err=%v", s1Final, err)
	}
}

func TestConcurrentMobileRefreshReturns409WithoutRevokingFamily(t *testing.T) {
	ctx := context.Background()
	svc, tm := newTestAuthService(t)

	var clockMu sync.Mutex
	currentNow := time.Now().UTC()
	svc.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return currentNow
	}
	setNow := func(ts time.Time) {
		clockMu.Lock()
		currentNow = ts
		clockMu.Unlock()
	}

	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	loginRes, err := svc.Login(ctx, LoginInput{
		Username:   "admin",
		Password:   tempPass,
		ClientType: domain.ClientTypeMobile,
		DeviceName: "Pixel 9",
		IPAddress:  "10.0.0.7",
	})
	if err != nil {
		t.Fatalf("Login mobile: %v", err)
	}

	// Simulate 2 concurrent mobile refresh calls using the same refresh token.
	start := make(chan struct{})
	type outcome struct {
		res AuthResult
		err error
	}
	outcomes := make([]outcome, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			res, err := svc.Refresh(ctx, loginRes.RefreshToken, "10.0.0.7")
			outcomes[idx] = outcome{res: res, err: err}
		}(i)
	}
	close(start)
	wg.Wait()

	var (
		winner   *AuthResult
		conflict *domain.AppError
	)
	for i := range outcomes {
		if outcomes[i].err == nil {
			res := outcomes[i].res
			winner = &res
			continue
		}
		var appErr *domain.AppError
		if errors.As(outcomes[i].err, &appErr) && appErr.HTTPStatus == http.StatusConflict && appErr.Code == domain.ErrCodeConflict {
			conflict = appErr
		} else {
			t.Fatalf("concurrent mobile Refresh[%d] returned unexpected error: %v", i, outcomes[i].err)
		}
	}
	if winner == nil || conflict == nil {
		t.Fatalf("expected 1 winner and 1 409 CONFLICT, got outcomes=%+v", outcomes)
	}
	if winner.SkipRefreshCookie || winner.RefreshToken == "" || winner.RefreshToken == loginRes.RefreshToken {
		t.Fatalf("mobile winner must receive a rotated non-empty refresh token, got %+v", *winner)
	}

	// Session family MUST remain intact: winner's session is active and can rotate again.
	winnerClaims, err := tm.ParseAccessToken(winner.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccessToken winner: %v", err)
	}
	if active, err := svc.IsSessionActive(ctx, loginRes.User.ID, winnerClaims.SessionID); err != nil || !active {
		t.Fatalf("winner mobile session must remain active after concurrent 409, got active=%v err=%v", active, err)
	}

	// Another stale retry still within 10s grace window returns 409 CONFLICT without revoking family.
	setNow(currentNow.Add(5 * time.Second))
	_, err = svc.Refresh(ctx, loginRes.RefreshToken, "10.0.0.7")
	var appErr *domain.AppError
	if !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusConflict || appErr.Code != domain.ErrCodeConflict {
		t.Fatalf("expected 409 CONFLICT within mobile grace window, got: %v", err)
	}

	// Winner's token still rotates cleanly (s2 -> s3).
	rot3, err := svc.Refresh(ctx, winner.RefreshToken, "10.0.0.7")
	if err != nil || rot3.RefreshToken == "" {
		t.Fatalf("subsequent mobile refresh with winner token failed: res=%+v err=%v", rot3, err)
	}

	// Outside grace window (11s after s2->s3), replaying s2 MUST revoke the entire family with TOKEN_REUSE_DETECTED.
	setNow(currentNow.Add(RefreshRotationGraceWindow + time.Second))
	_, err = svc.Refresh(ctx, winner.RefreshToken, "10.0.0.99")
	if !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusUnauthorized || appErr.Code != domain.ErrCodeTokenReuseDetected {
		t.Fatalf("expected 401 TOKEN_REUSE_DETECTED outside mobile grace window, got: %v", err)
	}
	if _, err = svc.Refresh(ctx, rot3.RefreshToken, "10.0.0.7"); !errors.As(err, &appErr) || appErr.Code != domain.ErrCodeTokenReuseDetected {
		t.Fatalf("expected entire mobile family revoked after late replay, got: %v", err)
	}
}

func TestRevokeSessionAcrossConcurrentRotation(t *testing.T) {
	ctx := context.Background()
	svc, tm := newTestAuthService(t)

	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	// Device A logs in (S1) and rotates to S2.
	loginA, err := svc.Login(ctx, LoginInput{
		Username:   "admin",
		Password:   tempPass,
		ClientType: domain.ClientTypeWeb,
		DeviceName: "Device A",
		IPAddress:  "10.0.0.10",
	})
	if err != nil {
		t.Fatalf("Login A: %v", err)
	}
	claimsA1, err := tm.ParseAccessToken(loginA.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccessToken A1: %v", err)
	}
	famA, err := svc.GetSessionFamilyID(ctx, loginA.User.ID, claimsA1.SessionID)
	if err != nil || famA == "" {
		t.Fatalf("GetSessionFamilyID A1 = (%q, %v)", famA, err)
	}

	rotA2, err := svc.Refresh(ctx, loginA.RefreshToken, "10.0.0.10")
	if err != nil {
		t.Fatalf("Refresh A1->A2: %v", err)
	}
	claimsA2, err := tm.ParseAccessToken(rotA2.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccessToken A2: %v", err)
	}

	// Device B logs in independently (different family) and must stay active.
	loginB, err := svc.Login(ctx, LoginInput{
		Username:   "admin",
		Password:   tempPass,
		ClientType: domain.ClientTypeWeb,
		DeviceName: "Device B",
		IPAddress:  "10.0.0.20",
	})
	if err != nil {
		t.Fatalf("Login B: %v", err)
	}
	claimsB, err := tm.ParseAccessToken(loginB.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccessToken B: %v", err)
	}

	// Subscribe Device A's successor S2 on EventHub.
	chA2, unsubA2 := svc.EventHub().SubscribeUser(loginA.User.ID, claimsA2.SessionID, famA)
	defer unsubA2()

	// Admin revokes Device A using the stale session ID S1 (just rotated to S2).
	if err := svc.RevokeSession(ctx, loginA.User.ID, claimsA1.SessionID); err != nil {
		t.Fatalf("RevokeSession(stale S1) unexpectedly failed: %v", err)
	}

	// Successor S2 MUST be revoked immediately (not left alive!).
	if active, err := svc.IsSessionActive(ctx, loginA.User.ID, claimsA2.SessionID); err != nil || active {
		t.Fatalf("expected successor S2 to be revoked, got active=%v err=%v", active, err)
	}
	if active, err := svc.IsSessionActive(ctx, loginA.User.ID, claimsA1.SessionID); err != nil || active {
		t.Fatalf("expected predecessor S1 grace window cleared, got active=%v err=%v", active, err)
	}

	// Device A's SSE listener on S2 must receive session.revoked.
	select {
	case ev := <-chA2:
		if ev.Type != "session.revoked" {
			t.Fatalf("expected session.revoked on S2 stream, got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatalf("expected session.revoked SSE notification on rotated successor S2")
	}

	// Device B MUST remain active.
	if active, err := svc.IsSessionActive(ctx, loginB.User.ID, claimsB.SessionID); err != nil || !active {
		t.Fatalf("expected unrelated Device B to stay active, got active=%v err=%v", active, err)
	}

	// Revoking S1 a second time now returns 404 since the whole family is already revoked.
	var appErr *domain.AppError
	if err := svc.RevokeSession(ctx, loginA.User.ID, claimsA1.SessionID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 on second RevokeSession, got %v", err)
	}
}

func TestRevokeOtherSessionsFromGraceWindowPreservesSuccessor(t *testing.T) {
	ctx := context.Background()
	svc, tm := newTestAuthService(t)

	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	// Current browser logs in (S1), then Tab 2 rotates S1 -> S2 while Tab 1 still holds S1 in grace window.
	loginCur, err := svc.Login(ctx, LoginInput{
		Username:   "admin",
		Password:   tempPass,
		ClientType: domain.ClientTypeWeb,
		DeviceName: "Current Browser",
		IPAddress:  "10.0.0.10",
	})
	if err != nil {
		t.Fatalf("Login Current: %v", err)
	}
	claimsS1, _ := tm.ParseAccessToken(loginCur.AccessToken)
	famCur, _ := svc.GetSessionFamilyID(ctx, loginCur.User.ID, claimsS1.SessionID)

	rotS2, err := svc.Refresh(ctx, loginCur.RefreshToken, "10.0.0.10")
	if err != nil {
		t.Fatalf("Refresh S1->S2: %v", err)
	}
	claimsS2, _ := tm.ParseAccessToken(rotS2.AccessToken)

	// Other device logs in (distinct family).
	loginOther, err := svc.Login(ctx, LoginInput{
		Username:   "admin",
		Password:   tempPass,
		ClientType: domain.ClientTypeMobile,
		DeviceName: "Other Phone",
		IPAddress:  "10.0.0.99",
	})
	if err != nil {
		t.Fatalf("Login Other: %v", err)
	}
	claimsOther, _ := tm.ParseAccessToken(loginOther.AccessToken)
	famOther, _ := svc.GetSessionFamilyID(ctx, loginOther.User.ID, claimsOther.SessionID)

	chS2, unsubS2 := svc.EventHub().SubscribeUser(loginCur.User.ID, claimsS2.SessionID, famCur)
	defer unsubS2()
	chOther, unsubOther := svc.EventHub().SubscribeUser(loginOther.User.ID, claimsOther.SessionID, famOther)
	defer unsubOther()

	// Tab 1 (still holding stale S1 in 15s grace window) calls RevokeOtherSessions.
	if err := svc.RevokeOtherSessions(ctx, loginCur.User.ID, claimsS1.SessionID); err != nil {
		t.Fatalf("RevokeOtherSessions from grace-window S1 failed: %v", err)
	}

	// Successor S2 in the SAME family MUST remain active and NOT receive session.revoked!
	if active, err := svc.IsSessionActive(ctx, loginCur.User.ID, claimsS2.SessionID); err != nil || !active {
		t.Fatalf("expected current browser successor S2 to stay active, got active=%v err=%v", active, err)
	}
	select {
	case ev := <-chS2:
		t.Fatalf("current browser successor S2 must NOT receive session.revoked, got %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}

	// Other device MUST be revoked and receive session.revoked via SSE.
	if active, err := svc.IsSessionActive(ctx, loginOther.User.ID, claimsOther.SessionID); err != nil || active {
		t.Fatalf("expected other device session to be revoked, got active=%v err=%v", active, err)
	}
	select {
	case ev := <-chOther:
		if ev.Type != "session.revoked" {
			t.Fatalf("expected session.revoked on other device stream, got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatalf("expected session.revoked SSE notification on other device")
	}
}

func TestUserRepositoryUsernameConflict409(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "nexxa.db"))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}

	userRepo := repository.NewUserRepository(db)
	now := time.Now().UTC()

	u1 := domain.User{
		ID:           "user-1",
		Username:     "alice",
		PasswordHash: "hash1",
		ThemeColor:   domain.ThemePeriwinkle,
		ThemeMode:    domain.ThemeModeLight,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	u2 := domain.User{
		ID:           "user-2",
		Username:     "bob",
		PasswordHash: "hash2",
		ThemeColor:   domain.ThemePeriwinkle,
		ThemeMode:    domain.ThemeModeLight,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := userRepo.Create(ctx, u1); err != nil {
		t.Fatalf("Create u1: %v", err)
	}
	if err := userRepo.Create(ctx, u2); err != nil {
		t.Fatalf("Create u2: %v", err)
	}

	var appErr *domain.AppError
	// 1. Create with duplicate username (case-insensitive) -> 409 CONFLICT.
	dup := u1
	dup.ID = "user-3"
	dup.Username = "ALICE"
	if err := userRepo.Create(ctx, dup); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusConflict || appErr.Code != domain.ErrCodeConflict {
		t.Fatalf("Create duplicate username err = %v, want 409 CONFLICT", err)
	}

	// 2. UpdateCredentials to existing username -> 409 CONFLICT.
	if _, err := userRepo.UpdateCredentials(ctx, u2.ID, "alice", "hash2new", false, now); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusConflict || appErr.Code != domain.ErrCodeConflict {
		t.Fatalf("UpdateCredentials duplicate username err = %v, want 409 CONFLICT", err)
	}

	// 3. UpdateCredentialsAndReplaceSessions to existing username -> 409 CONFLICT.
	newSess := domain.Session{
		ID:               "sess-new",
		UserID:           u2.ID,
		FamilyID:         "fam-new",
		RefreshTokenHash: "tokhash-new",
		ClientType:       domain.ClientTypeWeb,
		ExpiresAt:        now.Add(time.Hour),
		LastUsedAt:       now,
		CreatedAt:        now,
	}
	if _, err := userRepo.UpdateCredentialsAndReplaceSessions(ctx, u2.ID, "ALICE", "hash2new", false, now, newSess); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusConflict || appErr.Code != domain.ErrCodeConflict {
		t.Fatalf("UpdateCredentialsAndReplaceSessions duplicate username err = %v, want 409 CONFLICT", err)
	}
}

func TestBootstrapAdminDerivesTimezoneOffsetFromDefaultLocale(t *testing.T) {
	cases := []struct {
		locale     string
		wantOffset int
	}{
		{locale: "es_DO", wantOffset: -240},
		{locale: "es_ES", wantOffset: 60},
		{locale: "en_US", wantOffset: -300},
	}

	for _, tc := range cases {
		t.Run(tc.locale, func(t *testing.T) {
			ctx := context.Background()
			svc, _ := newTestAuthService(t)
			svc.SetPreferenceDefaults(tc.locale, 30)

			created, tempPass, err := svc.BootstrapAdmin(ctx)
			if err != nil || !created {
				t.Fatalf("BootstrapAdmin(%s): created=%v err=%v", tc.locale, created, err)
			}

			loginRes, err := svc.Login(ctx, LoginInput{
				Username:   DefaultAdminUsername,
				Password:   tempPass,
				ClientType: domain.ClientTypeWeb,
			})
			if err != nil {
				t.Fatalf("Login(%s): %v", tc.locale, err)
			}
			if loginRes.User.TimezoneOffsetMin != tc.wantOffset {
				t.Fatalf("BootstrapAdmin(%s) TimezoneOffsetMin = %d, want %d", tc.locale, loginRes.User.TimezoneOffsetMin, tc.wantOffset)
			}
			if loginRes.User.Locale != tc.locale {
				t.Fatalf("BootstrapAdmin(%s) Locale = %q, want %q", tc.locale, loginRes.User.Locale, tc.locale)
			}
		})
	}
}

func TestUpdateCredentialsPropagatesSessionLookupDBError(t *testing.T) {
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
	svc := NewAuthService(repository.NewUserRepository(db), repository.NewSessionRepository(db), hasher, tm)

	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}
	loginRes, err := svc.Login(ctx, LoginInput{
		Username:   DefaultAdminUsername,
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

	// Simulate a real SQLite error on the sessions table while users lookup & password verify succeed.
	if _, err := db.Writer().ExecContext(ctx, `PRAGMA foreign_keys = OFF; DROP TABLE sessions;`); err != nil {
		t.Fatalf("drop sessions table: %v", err)
	}

	_, err = svc.UpdateCredentials(ctx, loginRes.User.ID, claims.SessionID, UpdateCredentialsInput{
		CurrentPassword: tempPass,
		NewUsername:     "owner2",
		NewPassword:     "NewValidPass#2026",
	})
	if err == nil {
		t.Fatalf("expected UpdateCredentials to propagate SQLite error from sessions.GetByID")
	}
	if !strings.Contains(err.Error(), "load current session") {
		t.Fatalf("expected wrapped session lookup error, got: %v", err)
	}
}
