package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
)

type failingHealthChecker struct{}

func (failingHealthChecker) PingContext(context.Context) error {
	return errors.New("db unavailable")
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestHealthEndpointOK(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "nexxa.db"))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	defer db.Close()

	router := NewRouter(ServerConfig{
		Version:   "1.0.0-test",
		Logger:    discardLogger(),
		DB:        db,
		StartTime: time.Now().Add(-5 * time.Second),
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Errorf("X-Frame-Options = %q, want SAMEORIGIN", got)
	}
	if got := rec.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Errorf("Referrer-Policy = %q, want strict-origin-when-cross-origin", got)
	}
	if got := rec.Header().Get("Permissions-Policy"); !strings.Contains(got, "camera=()") {
		t.Errorf("Permissions-Policy = %q, want camera=() policy", got)
	}
	if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'self'") {
		t.Errorf("Content-Security-Policy = %q, want default-src 'self'", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want application/json; charset=utf-8", got)
	}

	var resp HealthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Status != "ok" {
		t.Errorf("Status = %q, want ok", resp.Status)
	}
	if resp.Version != "1.0.0-test" {
		t.Errorf("Version = %q, want 1.0.0-test", resp.Version)
	}
	if resp.UptimeSeconds < 4 {
		t.Errorf("UptimeSeconds = %d, want >= 4", resp.UptimeSeconds)
	}
}

func TestHealthEndpointDBUnavailable(t *testing.T) {
	router := NewRouter(ServerConfig{
		Version: "1.0.0-test",
		Logger:  discardLogger(),
		DB:      failingHealthChecker{},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}

	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal error envelope: %v", err)
	}
	if env.Error.Code != domain.ErrCodeServiceUnavailable {
		t.Errorf("error.code = %q, want %q", env.Error.Code, domain.ErrCodeServiceUnavailable)
	}
}

func TestNotFoundAndMethodNotAllowedJSONEnvelope(t *testing.T) {
	router := NewRouter(ServerConfig{
		Logger: discardLogger(),
	})

	// 404
	req404 := httptest.NewRequest(http.MethodGet, "/api/v1/does-not-exist", nil)
	rec404 := httptest.NewRecorder()
	router.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("404 status = %d, want 404", rec404.Code)
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rec404.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal 404 envelope: %v", err)
	}
	if env.Error.Code != domain.ErrCodeNotFound {
		t.Errorf("404 code = %q, want %q", env.Error.Code, domain.ErrCodeNotFound)
	}

	// 405
	req405 := httptest.NewRequest(http.MethodPost, "/api/v1/health", nil)
	rec405 := httptest.NewRecorder()
	router.ServeHTTP(rec405, req405)
	if rec405.Code != http.StatusMethodNotAllowed {
		t.Fatalf("405 status = %d, want 405", rec405.Code)
	}
}

func TestCORSAllowlist(t *testing.T) {
	router := NewRouter(ServerConfig{
		Logger:      discardLogger(),
		CORSOrigins: []string{"http://localhost:5173"},
	})

	// Allowed preflight
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/health", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Errorf("Access-Control-Allow-Origin = %q, want http://localhost:5173", got)
	}

	// Disallowed origin
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req2.Header.Set("Origin", "https://evil.example")
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	if got := rec2.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin = %q, want empty for disallowed origin", got)
	}
}

func TestWriteErrorLogs5xxCauseWithoutExposingToClient(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	router := NewRouter(ServerConfig{
		Logger: logger,
		DB:     failingHealthChecker{},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "db unavailable") {
		t.Fatalf("internal error cause leaked to HTTP client: %s", rec.Body.String())
	}
	logs := logBuf.String()
	for _, want := range []string{"http_internal_error", "db unavailable", "SERVICE_UNAVAILABLE", "path=/api/v1/health", "method=GET", "request_id="} {
		if !strings.Contains(logs, want) {
			t.Errorf("expected 5xx log to contain %q, got:\n%s", want, logs)
		}
	}
}
