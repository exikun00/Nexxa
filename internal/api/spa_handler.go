package api

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/exikun00/Nexxa/internal/domain"
)

// SPAHandler serves static frontend assets from distFS with proper caching headers
// and falls back to index.html for client-side routes (excluding /api/* which always returns JSON 404).
func SPAHandler(distFS fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(distFS))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			WriteError(w, domain.NewError(
				http.StatusNotFound,
				domain.ErrCodeNotFound,
				"Recurso no encontrado.",
			))
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			WriteError(w, domain.NewError(
				http.StatusMethodNotAllowed,
				domain.ErrCodeValidation,
				"Método HTTP no permitido.",
			))
			return
		}

		cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanPath == "" {
			cleanPath = "index.html"
		}

		if info, err := fs.Stat(distFS, cleanPath); err == nil && !info.IsDir() {
			if strings.HasPrefix(cleanPath, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else if cleanPath == "index.html" {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
			return
		}

		// SPA client-side route fallback (e.g. /files, /notes/123, /s/token) -> serve index.html
		indexBytes, err := fs.ReadFile(distFS, "index.html")
		if err != nil {
			WriteError(w, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Interfaz web no disponible."))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(indexBytes)
		}
	})
}
