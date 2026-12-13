package api

import (
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

const defaultContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self' data:; connect-src 'self'; frame-src 'self' blob:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'"

type trackedResponseWriter struct {
	middleware.WrapResponseWriter
	req    *http.Request
	logger *slog.Logger
}

func (t *trackedResponseWriter) ErrorLogContext() (*http.Request, *slog.Logger) {
	return t.req, t.logger
}

func (t *trackedResponseWriter) Unwrap() http.ResponseWriter {
	return t.WrapResponseWriter
}

type trackedFlusherResponseWriter struct {
	*trackedResponseWriter
	flusher http.Flusher
}

func (t *trackedFlusherResponseWriter) Flush() {
	t.flusher.Flush()
}

func newTrackedResponseWriter(ww middleware.WrapResponseWriter, r *http.Request, logger *slog.Logger) http.ResponseWriter {
	base := &trackedResponseWriter{
		WrapResponseWriter: ww,
		req:                r,
		logger:             logger,
	}
	if f, ok := ww.(http.Flusher); ok {
		return &trackedFlusherResponseWriter{
			trackedResponseWriter: base,
			flusher:               f,
		}
	}
	return base
}

// SecurityHeaders adds baseline defensive HTTP headers to every response.
// Endpoints with stricter sandboxing (e.g. /preview) may override Content-Security-Policy.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", defaultContentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

// RequestLogger logs structured HTTP access logs via slog and attaches request/logger context
// so WriteError can record internal 5xx causes cleanly.
func RequestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			tw := newTrackedResponseWriter(ww, r, logger)

			next.ServeHTTP(tw, r)

			status := ww.Status()
			if status == 0 {
				status = http.StatusOK
			}

			logger.Info("http_request",
				"request_id", middleware.GetReqID(r.Context()),
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"bytes", ww.BytesWritten(),
				"duration_ms", time.Since(start).Milliseconds(),
				"remote_addr", r.RemoteAddr,
			)
		})
	}
}

// CORS enables Cross-Origin Resource Sharing exclusively for configured origins.
func CORS(allowedOrigins []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin != "" && slices.Contains(allowedOrigins, origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, If-Match, X-Share-Unlock-Token")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				if r.Method == http.MethodOptions {
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
