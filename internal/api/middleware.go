package api

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"time"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/exikun00/Nexxa/internal/domain"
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
				"remote_addr", clientIP(r),
			)
		})
	}
}

// CORS enables Cross-Origin Resource Sharing exclusively for configured origins.
func CORS(allowedOrigins []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("Vary", "Origin")
			origin := r.Header.Get("Origin")
			if origin != "" && slices.Contains(allowedOrigins, origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, If-Match, X-Client-ID, X-Share-Unlock-Token, X-Share-Unlock")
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

type recovererResponseWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (rw *recovererResponseWriter) WriteHeader(code int) {
	rw.wroteHeader = true
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *recovererResponseWriter) Write(p []byte) (int, error) {
	rw.wroteHeader = true
	return rw.ResponseWriter.Write(p)
}

func (rw *recovererResponseWriter) Unwrap() http.ResponseWriter {
	return rw.ResponseWriter
}

type recovererFlusherResponseWriter struct {
	*recovererResponseWriter
	flusher http.Flusher
}

func (rw *recovererFlusherResponseWriter) Flush() {
	rw.wroteHeader = true
	rw.flusher.Flush()
}

// JSONRecoverer catches panics, logs structured details including request_id, method, path,
// and stack trace, and writes a uniform JSON ErrorEnvelope 500 response if headers were not yet sent.
func JSONRecoverer(logger *slog.Logger) func(http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			base := &recovererResponseWriter{ResponseWriter: w}
			var wrapped http.ResponseWriter = base
			if f, ok := w.(http.Flusher); ok {
				wrapped = &recovererFlusherResponseWriter{
					recovererResponseWriter: base,
					flusher:                 f,
				}
			}

			defer func() {
				if rvr := recover(); rvr != nil {
					if rvr == http.ErrAbortHandler {
						panic(rvr)
					}
					logger.Error("http_panic_recovered",
						"request_id", middleware.GetReqID(r.Context()),
						"method", r.Method,
						"path", r.URL.Path,
						"panic", fmt.Sprint(rvr),
						"stack", string(debug.Stack()),
					)
					if !base.wroteHeader {
						WriteJSON(wrapped, http.StatusInternalServerError, ErrorEnvelope{
							Error: ErrorBody{
								Code:    domain.ErrCodeInternalError,
								Message: "Error interno del servidor.",
							},
						})
					}
				}
			}()

			next.ServeHTTP(wrapped, r)
		})
	}
}

const (
	defaultJSONReadDeadline   = 15 * time.Second
	defaultUploadReadDeadline = 30 * time.Minute
)

// RequestReadDeadline applies a defensive read deadline to body-bearing requests
// when supported by the ResponseWriter, and clears the deadline before returning
// so keep-alive connections are unaffected.
//
// Never exempts based on Content-Type (which would allow Slowloris attacks via
// spoofed multipart/ headers on unauthenticated routes). Only the exact upload
// endpoint POST /api/v1/files/upload receives the extended upload read deadline
// (defaultUploadReadDeadline = 30m).
func RequestReadDeadline(timeout time.Duration) func(http.Handler) http.Handler {
	if timeout <= 0 {
		timeout = defaultJSONReadDeadline
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if deadline, ok := readDeadlineForRequest(r, timeout); ok {
				rc := http.NewResponseController(w)
				if err := rc.SetReadDeadline(time.Now().Add(deadline)); err == nil {
					defer func() {
						_ = rc.SetReadDeadline(time.Time{})
					}()
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func readDeadlineForRequest(r *http.Request, defaultTimeout time.Duration) (time.Duration, bool) {
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return 0, false
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/v1/files/upload" {
		return defaultUploadReadDeadline, true
	}
	return defaultTimeout, true
}
