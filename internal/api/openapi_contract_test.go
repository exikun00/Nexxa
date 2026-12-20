package api

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/exikun00/Nexxa/docs"
	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/security"
	"github.com/exikun00/Nexxa/internal/service"
	"github.com/exikun00/Nexxa/internal/thumbnails"
)

// TestOpenAPIContractMatchesRouter parses docs/openapi.yaml and verifies that every declared
// (METHOD, /api/v1/path) pair is registered in the Chi router.
func TestOpenAPIContractMatchesRouter(t *testing.T) {
	tm, _ := security.NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)

	// Non-nil service pointers ensure every route group is mounted during inspection.
	router := NewRouter(ServerConfig{
		Logger:        discardLogger(),
		AuthService:   &service.AuthService{},
		FileService:   &service.FileService{},
		TrashService:  &service.TrashService{},
		NoteService:    &service.NoteService{},
		SearchService:  &service.SearchService{},
		ShareService:     &service.ShareService{},
		StorageService:   &service.StorageService{},
		ThumbnailManager: &thumbnails.Manager{},
		EventHub:         service.NewEventHub(),
		TokenManager:     tm,
		StaticFS:      fstest.MapFS{"index.html": {Data: []byte("<!doctype html><html></html>")}},
	})

	mounted := make(map[string]bool)
	err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		mounted[method+" "+route] = true
		return nil
	})
	if err != nil {
		t.Fatalf("chi.Walk error: %v", err)
	}

	declared := parseOpenAPIPaths(docs.OpenAPISpec)
	if len(declared) < 30 {
		t.Fatalf("expected >= 30 OpenAPI operations parsed, got %d", len(declared))
	}

	declaredSet := make(map[string]bool, len(declared))
	for _, op := range declared {
		declaredSet[op] = true
		if !mounted[op] {
			t.Errorf("OpenAPI declares %q, but it is NOT mounted on the Chi router", op)
		}
	}

	// Reverse direction: every mounted /api/v1/* route except /api/v1/openapi.yaml must be declared in OpenAPI.
	for op := range mounted {
		parts := strings.SplitN(op, " ", 2)
		if len(parts) != 2 {
			continue
		}
		route := parts[1]
		if !strings.HasPrefix(route, "/api/v1/") || route == "/api/v1/openapi.yaml" {
			continue
		}
		if !declaredSet[op] {
			t.Errorf("Chi router mounts %q, but it is NOT declared in docs/openapi.yaml", op)
		}
	}

	// Verify GET /api/v1/openapi.yaml requires authentication by default.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/openapi.yaml", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/openapi.yaml without auth status = %d, want 401", rec.Code)
	}

	// Verify SPA fallback vs /api/* JSON 404.
	spaRec := httptest.NewRecorder()
	router.ServeHTTP(spaRec, httptest.NewRequest(http.MethodGet, "/s/some-token", nil))
	if spaRec.Code != http.StatusOK || !strings.Contains(spaRec.Header().Get("Content-Type"), "text/html") {
		t.Errorf("SPA fallback /s/some-token failed: status=%d ct=%q", spaRec.Code, spaRec.Header().Get("Content-Type"))
	}

	api404 := httptest.NewRecorder()
	router.ServeHTTP(api404, httptest.NewRequest(http.MethodGet, "/api/v1/no-existe", nil))
	if api404.Code != http.StatusNotFound || !strings.Contains(api404.Header().Get("Content-Type"), "application/json") {
		t.Errorf("API 404 failed: status=%d ct=%q", api404.Code, api404.Header().Get("Content-Type"))
	}
}

func TestOpenAPIEndpointAuthAndExposeFlag(t *testing.T) {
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

	// Default (ExposeOpenAPI: false): 401 without auth, 200 with valid Bearer JWT.
	protectedRouter := NewRouter(ServerConfig{
		Logger:       discardLogger(),
		AuthService:  authSvc,
		TokenManager: tm,
	})

	unauthRec := httptest.NewRecorder()
	protectedRouter.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/api/v1/openapi.yaml", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("default GET /api/v1/openapi.yaml without auth status = %d, want 401", unauthRec.Code)
	}

	authReq := httptest.NewRequest(http.MethodGet, "/api/v1/openapi.yaml", nil)
	authReq.Header.Set("Authorization", "Bearer "+loginRes.AccessToken)
	authRec := httptest.NewRecorder()
	protectedRouter.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusOK {
		t.Fatalf("authenticated GET /api/v1/openapi.yaml status = %d, want 200 (body=%s)", authRec.Code, authRec.Body.String())
	}
	if !strings.Contains(authRec.Body.String(), "openapi: 3.1.0") {
		t.Errorf("authenticated openapi.yaml response missing openapi header")
	}

	// Opt-in (ExposeOpenAPI: true): 200 without auth.
	exposedRouter := NewRouter(ServerConfig{
		Logger:        discardLogger(),
		ExposeOpenAPI: true,
		AuthService:   authSvc,
		TokenManager:  tm,
	})

	pubRec := httptest.NewRecorder()
	exposedRouter.ServeHTTP(pubRec, httptest.NewRequest(http.MethodGet, "/api/v1/openapi.yaml", nil))
	if pubRec.Code != http.StatusOK {
		t.Fatalf("exposed GET /api/v1/openapi.yaml status = %d, want 200", pubRec.Code)
	}
	if !strings.Contains(pubRec.Body.String(), "openapi: 3.1.0") {
		t.Errorf("exposed openapi.yaml response missing openapi header")
	}
}

func parseOpenAPIPaths(spec []byte) []string {
	scanner := bufio.NewScanner(bytes.NewReader(spec))
	inPaths := false
	currentPath := ""
	var ops []string

	httpMethods := map[string]bool{
		"get": true, "head": true, "post": true, "put": true, "patch": true, "delete": true,
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "paths:" {
			inPaths = true
			continue
		}
		if inPaths && len(line) > 0 && line[0] != ' ' {
			break // reached next top-level section (e.g. components:)
		}
		if !inPaths {
			continue
		}

		// Path entries are indented by exactly 2 spaces: "  /files/{id}:"
		if strings.HasPrefix(line, "  /") && strings.HasSuffix(line, ":") {
			currentPath = "/api/v1" + strings.TrimSuffix(strings.TrimSpace(line), ":")
			continue
		}

		// Method entries are indented by exactly 4 spaces: "    get:"
		if currentPath != "" && strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") && strings.HasSuffix(line, ":") {
			m := strings.TrimSuffix(strings.TrimSpace(line), ":")
			if httpMethods[m] {
				ops = append(ops, strings.ToUpper(m)+" "+currentPath)
			}
		}
	}
	return ops
}
