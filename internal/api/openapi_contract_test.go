package api

import (
	"bufio"
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/exikun00/Nexxa/docs"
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

	// Verify GET /api/v1/openapi.yaml serves the spec cleanly.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/openapi.yaml", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/openapi.yaml status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "openapi: 3.1.0") {
		t.Errorf("openapi.yaml response missing openapi header")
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
