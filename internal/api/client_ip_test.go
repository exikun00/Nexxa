package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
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

func TestNewClientIPResolverValidation(t *testing.T) {
	if _, err := NewClientIPResolver(false, []string{"127.0.0.1/32"}); err == nil {
		t.Fatal("expected error when trustedProxies is set with trustProxy=false")
	}
	if _, err := NewClientIPResolver(true, []string{"not-an-ip"}); err == nil {
		t.Fatal("expected error for invalid trusted proxy IP")
	}
	if _, err := NewClientIPResolver(true, []string{"10.0.0.1/33"}); err == nil {
		t.Fatal("expected error for invalid CIDR prefix")
	}
	if _, err := NewClientIPResolver(true, []string{"fe80::1%eth0"}); err == nil {
		t.Fatal("expected error for IPv6 zone identifier")
	}
	if _, err := NewClientIPResolver(true, []string{"   "}); err == nil {
		t.Fatal("expected error for empty trusted proxy entry")
	}

	res, err := NewClientIPResolver(true, nil)
	if err != nil {
		t.Fatalf("NewClientIPResolver(true, nil) unexpected error: %v", err)
	}
	if !res.trustProxy || len(res.trustedProxies) != len(DefaultTrustedProxyCIDRs) {
		t.Fatalf("expected default trusted proxy set, got %+v", res)
	}
}

func TestClientIPResolverSpoofingAndMultiHop(t *testing.T) {
	defaultTrusted, err := NewClientIPResolver(true, nil)
	if err != nil {
		t.Fatalf("NewClientIPResolver default: %v", err)
	}
	explicitTrusted, err := NewClientIPResolver(true, []string{"10.0.0.1/32", "10.0.0.2"})
	if err != nil {
		t.Fatalf("NewClientIPResolver explicit: %v", err)
	}
	disabled, err := NewClientIPResolver(false, nil)
	if err != nil {
		t.Fatalf("NewClientIPResolver disabled: %v", err)
	}

	tests := []struct {
		name        string
		resolver    *ClientIPResolver
		remoteAddr  string
		headers     map[string][]string
		wantIP      string
		wantTrusted bool
	}{
		{
			name:       "trustProxy=false ignores all proxy headers",
			resolver:   disabled,
			remoteAddr: "10.0.0.1:54321",
			headers: map[string][]string{
				"X-Forwarded-For":  {"203.0.113.50"},
				"CF-Connecting-IP": {"203.0.113.51"},
				"X-Real-IP":        {"203.0.113.52"},
				"True-Client-IP":   {"203.0.113.53"},
			},
			wantIP:      "10.0.0.1",
			wantTrusted: false,
		},
		{
			name:       "untrusted peer spoofing XFF, X-Real-IP, CF-Connecting-IP, True-Client-IP is ignored",
			resolver:   defaultTrusted,
			remoteAddr: "198.51.100.42:54321",
			headers: map[string][]string{
				"X-Forwarded-For":  {"1.1.1.1, 203.0.113.50"},
				"X-Real-IP":        {"203.0.113.51"},
				"CF-Connecting-IP": {"203.0.113.52"},
				"True-Client-IP":   {"203.0.113.53"},
			},
			wantIP:      "198.51.100.42",
			wantTrusted: false,
		},
		{
			name:       "explicit trusted list rejects non-listed private peer",
			resolver:   explicitTrusted,
			remoteAddr: "10.0.0.99:40000",
			headers: map[string][]string{
				"X-Forwarded-For": {"203.0.113.50"},
			},
			wantIP:      "10.0.0.99",
			wantTrusted: false,
		},
		{
			name:       "multi-hop XFF right-to-left resists client spoofing",
			resolver:   defaultTrusted,
			remoteAddr: "10.0.0.1:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"1.1.1.1, 203.0.113.50, 10.0.0.2"},
			},
			wantIP:      "203.0.113.50",
			wantTrusted: true,
		},
		{
			name:       "multiple X-Forwarded-For header lines parsed right-to-left",
			resolver:   defaultTrusted,
			remoteAddr: "10.0.0.1:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"1.1.1.1, 203.0.113.77", "10.0.0.2"},
			},
			wantIP:      "203.0.113.77",
			wantTrusted: true,
		},
		{
			name:       "all XFF hops trusted returns leftmost trusted hop",
			resolver:   defaultTrusted,
			remoteAddr: "10.0.0.1:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"10.0.0.5, 10.0.0.2"},
			},
			wantIP:      "10.0.0.5",
			wantTrusted: true,
		},
		{
			name:       "IPv4-mapped IPv6 remote addr is unmapped",
			resolver:   disabled,
			remoteAddr: "[::ffff:198.51.100.7]:55555",
			wantIP:     "198.51.100.7",
		},
		{
			name:       "IPv4-mapped IPv6 trusted peer and XFF entry are unmapped",
			resolver:   defaultTrusted,
			remoteAddr: "[::ffff:10.0.0.1]:55555",
			headers: map[string][]string{
				"X-Forwarded-For": {"1.1.1.1, ::ffff:198.51.100.7, ::ffff:10.0.0.2"},
			},
			wantIP:      "198.51.100.7",
			wantTrusted: true,
		},
		{
			name:       "real IPv6 client in XFF is preserved",
			resolver:   defaultTrusted,
			remoteAddr: "[::1]:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"2001:db8:abcd:1::42"},
			},
			wantIP:      "2001:db8:abcd:1::42",
			wantTrusted: true,
		},
		{
			name:       "fallback to CF-Connecting-IP over X-Real-IP when XFF absent",
			resolver:   defaultTrusted,
			remoteAddr: "127.0.0.1:12345",
			headers: map[string][]string{
				"CF-Connecting-IP": {"198.51.100.20"},
				"X-Real-IP":        {"198.51.100.21"},
			},
			wantIP:      "198.51.100.20",
			wantTrusted: true,
		},
		{
			name:       "fallback to X-Real-IP when XFF absent and CF-Connecting-IP unusable",
			resolver:   defaultTrusted,
			remoteAddr: "127.0.0.1:12345",
			headers: map[string][]string{
				"CF-Connecting-IP": {"not-an-ip"},
				"X-Real-IP":        {"::ffff:198.51.100.25"},
			},
			wantIP:      "198.51.100.25",
			wantTrusted: true,
		},
		{
			name:       "malformed XFF does not fall back to spoofed CF-Connecting-IP or X-Real-IP",
			resolver:   defaultTrusted,
			remoteAddr: "127.0.0.1:12345",
			headers: map[string][]string{
				"X-Forwarded-For":  {"garbage-value"},
				"CF-Connecting-IP": {"198.51.100.20"},
				"X-Real-IP":        {"::ffff:198.51.100.25"},
			},
			wantIP:      "127.0.0.1",
			wantTrusted: true,
		},
		{
			name:       "True-Client-IP is not trusted even from trusted peer",
			resolver:   defaultTrusted,
			remoteAddr: "127.0.0.1:12345",
			headers: map[string][]string{
				"True-Client-IP": {"198.51.100.99"},
			},
			wantIP:      "127.0.0.1",
			wantTrusted: true,
		},
		{
			name:       "corrupted XFF after trusted hop stops scanning left",
			resolver:   defaultTrusted,
			remoteAddr: "10.0.0.1:44321",
			headers: map[string][]string{
				"X-Forwarded-For": {"1.1.1.1, invalid-hop, 10.0.0.2"},
			},
			wantIP:      "10.0.0.2",
			wantTrusted: true,
		},
		{
			name:       "corrupted proxy headers fall back to TCP peer",
			resolver:   defaultTrusted,
			remoteAddr: "10.0.0.1:44321",
			headers: map[string][]string{
				"X-Forwarded-For":  {"evil;header"},
				"CF-Connecting-IP": {"bad"},
				"X-Real-IP":        {"203.0.113.1:8080"},
			},
			wantIP:      "10.0.0.1",
			wantTrusted: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
			req.RemoteAddr = tc.remoteAddr
			for k, vals := range tc.headers {
				for _, v := range vals {
					req.Header.Add(k, v)
				}
			}

			gotIP, gotTrusted := tc.resolver.Resolve(req)
			if gotIP != tc.wantIP {
				t.Errorf("Resolve() ip = %q, want %q", gotIP, tc.wantIP)
			}
			if gotTrusted != tc.wantTrusted {
				t.Errorf("Resolve() trusted = %v, want %v", gotTrusted, tc.wantTrusted)
			}
		})
	}
}

func TestRateLimitIPKey(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "198.51.100.7", want: "198.51.100.7"},
		{in: "::ffff:198.51.100.7", want: "198.51.100.7"},
		{in: "[::ffff:198.51.100.7]:44321", want: "198.51.100.7"},
		{in: "2001:db8:abcd:1::1", want: "2001:db8:abcd:1::/64"},
		{in: "2001:db8:abcd:1::ffff", want: "2001:db8:abcd:1::/64"},
		{in: "2001:0db8:abcd:0001:dead:beef:cafe:1234", want: "2001:db8:abcd:1::/64"},
		{in: "2001:db8:abcd:2::1", want: "2001:db8:abcd:2::/64"},
	}

	for _, tc := range tests {
		if got := rateLimitIPKey(tc.in); got != tc.want {
			t.Errorf("rateLimitIPKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if rateLimitIPKey("2001:db8:abcd:1::1") != rateLimitIPKey("2001:db8:abcd:1::ffff") {
		t.Fatal("expected two IPv6 addresses in the same /64 to produce identical rate limit keys")
	}
	if rateLimitIPKey("2001:db8:abcd:1::1") == rateLimitIPKey("2001:db8:abcd:2::1") {
		t.Fatal("expected IPv6 addresses in different /64 prefixes to produce different keys")
	}
}

func setupProxyTestStack(t *testing.T, trustProxy bool, trustedProxies []string, cookieSecure string, loginLimit, credLimit, unlockLimit int) (chi.Router, *bytes.Buffer, string, *service.EventHub) {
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

	userRepo := repository.NewUserRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	folderRepo := repository.NewFolderRepository(db)
	fileRepo := repository.NewFileRepository(db)
	shareRepo := repository.NewShareRepository(db)
	hub := service.NewEventHub()

	authSvc := service.NewAuthService(userRepo, sessionRepo, hasher, tm)
	authSvc.SetEventHub(hub)
	fileSvc := service.NewFileService(folderRepo, fileRepo, blobs, 10<<20, 1<<20)
	trashSvc := service.NewTrashService(repository.NewTrashRepository(db), blobs, 30, 1<<20)
	shareSvc := service.NewShareService(shareRepo, fileRepo, folderRepo, userRepo, blobs, hasher, tm)
	shareSvc.SetEventHub(hub)

	_, tempPass, err := authSvc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	router := NewRouter(ServerConfig{
		Version:            "1.0.0-test",
		TrustProxy:         trustProxy,
		TrustedProxies:     trustedProxies,
		CookieSecure:       cookieSecure,
		Logger:             logger,
		DB:                 db,
		AuthService:        authSvc,
		FileService:        fileSvc,
		TrashService:       trashSvc,
		ShareService:       shareSvc,
		EventHub:           hub,
		TokenManager:       tm,
		LoginLimiter:       security.NewRateLimiter(loginLimit, time.Minute),
		CredentialsLimiter: security.NewRateLimiter(credLimit, time.Minute),
		ShareUnlockLimiter: security.NewRateLimiter(unlockLimit, time.Minute),
	})
	return router, &logBuf, tempPass, hub
}

func doReqWithRemote(t *testing.T, router http.Handler, method, path string, body any, bearer, remoteAddr string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = remoteAddr
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestRouterProxySpoofingUnmapSessionAndLoggingConsistency(t *testing.T) {
	router, logBuf, tempPass, _ := setupProxyTestStack(t, true, []string{"10.0.0.0/8"}, "auto", 20, 20, 20)

	// 1. Login via trusted proxy chain with spoofed leftmost IP -> session & log record 203.0.113.50, and Secure cookie is set via trusted X-Forwarded-Proto.
	rec := doReqWithRemote(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    tempPass,
		"client_type": "web",
	}, "", "10.0.0.1:44444", map[string]string{
		"X-Forwarded-For":   "1.1.1.1, 203.0.113.50, 10.0.0.2",
		"X-Forwarded-Proto": "https",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var loginResp authTokenResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &loginResp); err != nil {
		t.Fatalf("unmarshal login: %v", err)
	}

	var refreshCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == refreshCookieName {
			refreshCookie = c
		}
	}
	if refreshCookie == nil || !refreshCookie.Secure {
		t.Fatalf("expected Secure refresh cookie from trusted proxy with X-Forwarded-Proto=https, got %+v", refreshCookie)
	}
	if !strings.Contains(logBuf.String(), "remote_addr=203.0.113.50") {
		t.Errorf("expected RequestLogger to log remote_addr=203.0.113.50, got:\n%s", logBuf.String())
	}

	// Change initial password so we can list sessions.
	credRec := doReqWithRemote(t, router, http.MethodPut, "/api/v1/account/credentials", map[string]any{
		"current_password": tempPass,
		"new_username":     "admin",
		"new_password":     "NewStrongPass#2026",
	}, loginResp.AccessToken, "10.0.0.1:44445", map[string]string{
		"X-Forwarded-For": "1.1.1.1, 203.0.113.50, 10.0.0.2",
	})
	if credRec.Code != http.StatusOK {
		t.Fatalf("update credentials status = %d, body = %s", credRec.Code, credRec.Body.String())
	}
	var credResp authTokenResponse
	_ = json.Unmarshal(credRec.Body.Bytes(), &credResp)

	// 2. Login from an UNTRUSTED IPv4-mapped IPv6 peer attempting to spoof XFF + X-Forwarded-Proto.
	logBuf.Reset()
	untrustedRec := doReqWithRemote(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    "NewStrongPass#2026",
		"client_type": "web",
	}, "", "[::ffff:198.51.100.7]:50505", map[string]string{
		"X-Forwarded-For":   "8.8.8.8",
		"X-Real-IP":         "8.8.4.4",
		"True-Client-IP":    "9.9.9.9",
		"X-Forwarded-Proto": "https",
	})
	if untrustedRec.Code != http.StatusOK {
		t.Fatalf("untrusted peer login status = %d, body = %s", untrustedRec.Code, untrustedRec.Body.String())
	}
	for _, c := range untrustedRec.Result().Cookies() {
		if c.Name == refreshCookieName && c.Secure {
			t.Fatalf("untrusted peer must NOT be able to force Secure cookie via spoofed X-Forwarded-Proto")
		}
	}
	if !strings.Contains(logBuf.String(), "remote_addr=198.51.100.7") {
		t.Errorf("expected RequestLogger to log unmapped remote_addr=198.51.100.7, got:\n%s", logBuf.String())
	}

	// Verify stored session IP addresses match resolved/unmapped IPs without spoofing.
	sessRec := doReqWithRemote(t, router, http.MethodGet, "/api/v1/account/sessions", nil, credResp.AccessToken, "127.0.0.1:1234", nil)
	if sessRec.Code != http.StatusOK {
		t.Fatalf("list sessions status = %d, body = %s", sessRec.Code, sessRec.Body.String())
	}
	var sessPayload struct {
		Items []struct {
			IPAddress string `json:"ip_address"`
		} `json:"items"`
	}
	if err := json.Unmarshal(sessRec.Body.Bytes(), &sessPayload); err != nil {
		t.Fatalf("unmarshal sessions: %v", err)
	}
	seen := map[string]bool{}
	for _, it := range sessPayload.Items {
		seen[it.IPAddress] = true
	}
	if !seen["203.0.113.50"] {
		t.Errorf("expected session with ip_address 203.0.113.50, got %+v", sessPayload.Items)
	}
	if !seen["198.51.100.7"] {
		t.Errorf("expected session with unmapped ip_address 198.51.100.7, got %+v", sessPayload.Items)
	}
	if seen["1.1.1.1"] || seen["8.8.8.8"] || seen["8.8.4.4"] || seen["9.9.9.9"] {
		t.Errorf("spoofed IP was recorded in sessions: %+v", sessPayload.Items)
	}
}

func TestRouterRateLimitIPv6Slash64AndAntiSpoofing(t *testing.T) {
	// LoginLimiter=2, CredentialsLimiter=2, ShareUnlockLimiter=2
	router, _, tempPass, hub := setupProxyTestStack(t, true, []string{"10.0.0.1/32"}, "false", 2, 2, 2)

	// 1. Untrusted peer cannot bypass LoginLimiter by rotating spoofed X-Forwarded-For headers.
	for i := 0; i < 2; i++ {
		rec := doReqWithRemote(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
			"username":    "admin",
			"password":    "wrong-password",
			"client_type": "web",
		}, "", "198.51.100.90:40000", map[string]string{
			"X-Forwarded-For": "203.0.113." + string(rune('1'+i)),
			"X-Real-IP":       "203.0.113." + string(rune('5'+i)),
		})
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401", i+1, rec.Code)
		}
	}
	blockedUntrusted := doReqWithRemote(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    "wrong-password",
		"client_type": "web",
	}, "", "198.51.100.90:40001", map[string]string{
		"X-Forwarded-For": "203.0.113.99",
		"True-Client-IP":  "203.0.113.100",
	})
	if blockedUntrusted.Code != http.StatusTooManyRequests {
		t.Fatalf("untrusted peer bypassed rate limit with spoofed headers: got %d, want 429", blockedUntrusted.Code)
	}

	// 2. Two distinct IPv6 addresses in the SAME /64 share the LoginLimiter bucket.
	r1 := doReqWithRemote(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    "wrong",
		"client_type": "web",
	}, "", "10.0.0.1:40000", map[string]string{
		"X-Forwarded-For": "2001:db8:abcd:1::1",
	})
	if r1.Code != http.StatusUnauthorized {
		t.Fatalf("ipv6 login attempt 1 status = %d, want 401", r1.Code)
	}
	r2 := doReqWithRemote(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    "wrong",
		"client_type": "web",
	}, "", "10.0.0.1:40001", map[string]string{
		"X-Forwarded-For": "2001:db8:abcd:1::ffff",
	})
	if r2.Code != http.StatusUnauthorized {
		t.Fatalf("ipv6 login attempt 2 status = %d, want 401", r2.Code)
	}
	r3 := doReqWithRemote(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    "wrong",
		"client_type": "web",
	}, "", "10.0.0.1:40002", map[string]string{
		"X-Forwarded-For": "2001:db8:abcd:1::dead:beef",
	})
	if r3.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 3rd IPv6 in same /64 to hit 429, got %d", r3.Code)
	}

	// A different /64 prefix is NOT blocked by the first /64 bucket.
	loginOK := doReqWithRemote(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    tempPass,
		"client_type": "mobile",
	}, "", "10.0.0.1:40003", map[string]string{
		"X-Forwarded-For": "2001:db8:abcd:2::1",
	})
	if loginOK.Code != http.StatusOK {
		t.Fatalf("different /64 should succeed login, got %d: %s", loginOK.Code, loginOK.Body.String())
	}
	var loginResp authTokenResponse
	_ = json.Unmarshal(loginOK.Body.Bytes(), &loginResp)

	// 3. CredentialsLimiter also buckets IPv6 by /64.
	c1 := doReqWithRemote(t, router, http.MethodPut, "/api/v1/account/credentials", map[string]any{
		"current_password": "wrong",
		"new_username":     "admin",
		"new_password":     "NewStrongPass#2026",
	}, loginResp.AccessToken, "[2001:db8:cafe:1::1]:1111", nil)
	if c1.Code != http.StatusUnauthorized {
		t.Fatalf("cred attempt 1 status = %d, want 401", c1.Code)
	}
	c2 := doReqWithRemote(t, router, http.MethodPut, "/api/v1/account/credentials", map[string]any{
		"current_password": "wrong",
		"new_username":     "admin",
		"new_password":     "NewStrongPass#2026",
	}, loginResp.AccessToken, "[2001:db8:cafe:1::ffff]:2222", nil)
	if c2.Code != http.StatusUnauthorized {
		t.Fatalf("cred attempt 2 status = %d, want 401", c2.Code)
	}
	c3 := doReqWithRemote(t, router, http.MethodPut, "/api/v1/account/credentials", map[string]any{
		"current_password": "wrong",
		"new_username":     "admin",
		"new_password":     "NewStrongPass#2026",
	}, loginResp.AccessToken, "[2001:db8:cafe:1::9999]:3333", nil)
	if c3.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 3rd credentials attempt in same /64 to hit 429, got %d", c3.Code)
	}

	// Complete password change from another IP so we can create a public share.
	credOK := doReqWithRemote(t, router, http.MethodPut, "/api/v1/account/credentials", map[string]any{
		"current_password": tempPass,
		"new_username":     "admin",
		"new_password":     "NewStrongPass#2026",
	}, loginResp.AccessToken, "198.51.100.10:1234", nil)
	if credOK.Code != http.StatusOK {
		t.Fatalf("credentials update status = %d, body = %s", credOK.Code, credOK.Body.String())
	}
	var updatedResp authTokenResponse
	_ = json.Unmarshal(credOK.Body.Bytes(), &updatedResp)

	fileRec := doReqWithRemote(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"name":    "note.txt",
		"content": "hello",
	}, updatedResp.AccessToken, "198.51.100.10:1234", nil)
	if fileRec.Code != http.StatusCreated {
		t.Fatalf("create text file status = %d, body = %s", fileRec.Code, fileRec.Body.String())
	}
	var createdFile domain.File
	_ = json.Unmarshal(fileRec.Body.Bytes(), &createdFile)

	shareRec := doReqWithRemote(t, router, http.MethodPost, "/api/v1/shares", map[string]any{
		"target_type": "file",
		"target_id":   createdFile.ID,
		"password":    "Secret#123",
	}, updatedResp.AccessToken, "198.51.100.10:1234", nil)
	if shareRec.Code != http.StatusCreated {
		t.Fatalf("create share status = %d, body = %s", shareRec.Code, shareRec.Body.String())
	}
	var link service.ShareLinkView
	_ = json.Unmarshal(shareRec.Body.Bytes(), &link)

	// 4. ShareUnlockLimiter buckets IPv6 by /64.
	for i, ip := range []string{"2001:db8:feed:1::1", "2001:db8:feed:1::ffff"} {
		uRec := doReqWithRemote(t, router, http.MethodPost, "/api/v1/public/shares/"+link.Token+"/unlock", map[string]any{
			"password": "wrong",
		}, "", "10.0.0.1:50000", map[string]string{
			"X-Forwarded-For": ip,
		})
		if uRec.Code != http.StatusUnauthorized {
			t.Fatalf("share unlock attempt %d status = %d, want 401", i+1, uRec.Code)
		}
	}
	uBlocked := doReqWithRemote(t, router, http.MethodPost, "/api/v1/public/shares/"+link.Token+"/unlock", map[string]any{
		"password": "wrong",
	}, "", "10.0.0.1:50001", map[string]string{
		"X-Forwarded-For": "2001:db8:feed:1::42",
	})
	if uBlocked.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 3rd share unlock in same /64 to hit 429, got %d", uBlocked.Code)
	}

	// 5. Public share SSE SubscribePublicShare uses rateLimitIPKey (/64 bucket for IPv6).
	// Open 16 active subscriptions using the canonical /64 key, then verify an HTTP SSE request
	// from another IPv6 address in the same /64 is rejected with 429.
	unsubs := make([]func(), 0, 16)
	defer func() {
		for _, fn := range unsubs {
			fn()
		}
	}()
	for i := 0; i < 16; i++ {
		_, unsub, err := hub.SubscribePublicShare(link.Token, updatedResp.User.ID, rateLimitIPKey("2001:db8:9999:1::1"))
		if err != nil {
			t.Fatalf("pre-subscribe %d failed: %v", i, err)
		}
		unsubs = append(unsubs, unsub)
	}

	sseRec := doReqWithRemote(t, router, http.MethodGet, "/api/v1/public/shares/"+link.Token+"/events", nil, "", "10.0.0.1:50002", map[string]string{
		"X-Forwarded-For": "2001:db8:9999:1::ffff",
	})
	if sseRec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 17th public SSE connection in same IPv6 /64 to return 429, got %d: %s", sseRec.Code, sseRec.Body.String())
	}
}

func TestShareUnlockCookieSecureRespectsTrustedProxy(t *testing.T) {
	router, _, tempPass, _ := setupProxyTestStack(t, true, []string{"10.0.0.1/32"}, "auto", 20, 20, 20)

	loginRec := doReqWithRemote(t, router, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    tempPass,
		"client_type": "mobile",
	}, "", "127.0.0.1:1234", nil)
	var loginResp authTokenResponse
	_ = json.Unmarshal(loginRec.Body.Bytes(), &loginResp)

	credRec := doReqWithRemote(t, router, http.MethodPut, "/api/v1/account/credentials", map[string]any{
		"current_password": tempPass,
		"new_username":     "admin",
		"new_password":     "NewStrongPass#2026",
	}, loginResp.AccessToken, "127.0.0.1:1234", nil)
	var updatedResp authTokenResponse
	_ = json.Unmarshal(credRec.Body.Bytes(), &updatedResp)

	fileRec := doReqWithRemote(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"name":    "doc.txt",
		"content": "data",
	}, updatedResp.AccessToken, "127.0.0.1:1234", nil)
	var createdFile domain.File
	_ = json.Unmarshal(fileRec.Body.Bytes(), &createdFile)

	shareRec := doReqWithRemote(t, router, http.MethodPost, "/api/v1/shares", map[string]any{
		"target_type": "file",
		"target_id":   createdFile.ID,
		"password":    "Unlock#123",
	}, updatedResp.AccessToken, "127.0.0.1:1234", nil)
	var link service.ShareLinkView
	_ = json.Unmarshal(shareRec.Body.Bytes(), &link)

	// Untrusted peer spoofing X-Forwarded-Proto: https -> cookie must NOT be Secure.
	recUntrusted := doReqWithRemote(t, router, http.MethodPost, "/api/v1/public/shares/"+link.Token+"/unlock", map[string]any{
		"password": "Unlock#123",
	}, "", "198.51.100.55:4444", map[string]string{
		"X-Forwarded-Proto": "https",
	})
	if recUntrusted.Code != http.StatusOK {
		t.Fatalf("untrusted unlock status = %d", recUntrusted.Code)
	}
	for _, c := range recUntrusted.Result().Cookies() {
		if c.Name == shareUnlockCookieName && c.Secure {
			t.Fatal("untrusted peer must not set Secure share unlock cookie via spoofed X-Forwarded-Proto")
		}
	}

	// Trusted proxy with spoofed leftmost "https, http" -> rightmost is http -> NOT Secure.
	recMixed := doReqWithRemote(t, router, http.MethodPost, "/api/v1/public/shares/"+link.Token+"/unlock", map[string]any{
		"password": "Unlock#123",
	}, "", "10.0.0.1:4445", map[string]string{
		"X-Forwarded-Proto": "https, http",
	})
	if recMixed.Code != http.StatusOK {
		t.Fatalf("mixed proto unlock status = %d", recMixed.Code)
	}
	for _, c := range recMixed.Result().Cookies() {
		if c.Name == shareUnlockCookieName && c.Secure {
			t.Fatal("X-Forwarded-Proto: https, http must not set Secure cookie")
		}
	}

	// Trusted proxy with X-Forwarded-Proto: https -> cookie IS Secure.
	recTrusted := doReqWithRemote(t, router, http.MethodPost, "/api/v1/public/shares/"+link.Token+"/unlock", map[string]any{
		"password": "Unlock#123",
	}, "", "10.0.0.1:4446", map[string]string{
		"X-Forwarded-Proto": "https",
	})
	if recTrusted.Code != http.StatusOK {
		t.Fatalf("trusted unlock status = %d", recTrusted.Code)
	}
	var gotSecure bool
	for _, c := range recTrusted.Result().Cookies() {
		if c.Name == shareUnlockCookieName {
			gotSecure = c.Secure
		}
	}
	if !gotSecure {
		t.Fatal("expected Secure share unlock cookie from trusted proxy with X-Forwarded-Proto: https")
	}
}
