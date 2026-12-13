package api

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/exikun00/Nexxa/internal/domain"
)

// ErrorEnvelope is the uniform JSON error response returned by all Nexxa API endpoints.
type ErrorEnvelope struct {
	Error ErrorBody `json:"error"`
}

// ErrorBody describes a structured API error.
type ErrorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

type errorLogContext interface {
	ErrorLogContext() (*http.Request, *slog.Logger)
}

func extractErrorLogContext(w http.ResponseWriter) (errorLogContext, bool) {
	cur := w
	for cur != nil {
		if ec, ok := cur.(errorLogContext); ok {
			return ec, true
		}
		u, ok := cur.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return nil, false
		}
		next := u.Unwrap()
		if next == cur {
			return nil, false
		}
		cur = next
	}
	return nil, false
}

// WriteJSON serializes payload as UTF-8 JSON with the given HTTP status code.
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if payload == nil || status == http.StatusNoContent {
		return
	}
	_ = json.NewEncoder(w).Encode(payload)
}

// WriteError converts any error into a uniform ErrorEnvelope JSON response.
// Internal 5xx errors are logged with structured context without exposing internals to clients.
func WriteError(w http.ResponseWriter, err error) {
	appErr := domain.AsAppError(err)
	if appErr.HTTPStatus >= http.StatusInternalServerError {
		logger := slog.Default()
		var req *http.Request
		if ec, ok := extractErrorLogContext(w); ok {
			req, logger = ec.ErrorLogContext()
			if logger == nil {
				logger = slog.Default()
			}
		}
		attrs := []any{
			"status", appErr.HTTPStatus,
			"code", appErr.Code,
			"error", appErr.Err,
		}
		if req != nil {
			attrs = append(attrs,
				"method", req.Method,
				"path", req.URL.Path,
				"request_id", middleware.GetReqID(req.Context()),
			)
		}
		logger.Error("http_internal_error", attrs...)
	}

	WriteJSON(w, appErr.HTTPStatus, ErrorEnvelope{
		Error: ErrorBody{
			Code:    appErr.Code,
			Message: appErr.Message,
			Details: appErr.Details,
		},
	})
}
