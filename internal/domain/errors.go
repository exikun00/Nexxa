package domain

import (
	"errors"
	"net/http"
)

// Standard API error codes returned by the Nexxa HTTP API.
const (
	ErrCodeValidation               = "VALIDATION_ERROR"
	ErrCodeInvalidMoveCycle         = "INVALID_MOVE_CYCLE"
	ErrCodeUnauthorized             = "UNAUTHORIZED"
	ErrCodeInvalidCredentials       = "INVALID_CREDENTIALS"
	ErrCodeTokenReuseDetected       = "TOKEN_REUSE_DETECTED"
	ErrCodePasswordChangeRequired   = "PASSWORD_CHANGE_REQUIRED"
	ErrCodeNotFound                 = "NOT_FOUND"
	ErrCodeConflict                 = "CONFLICT"
	ErrCodeNameConflict             = "NAME_CONFLICT"
	ErrCodeConflictModified         = "CONFLICT_MODIFIED"
	ErrCodeShareExpired             = "SHARE_EXPIRED"
	ErrCodePayloadTooLarge          = "PAYLOAD_TOO_LARGE"
	ErrCodeStorageQuotaExceeded     = "STORAGE_QUOTA_EXCEEDED"
	ErrCodeBinaryFileNotEditable    = "BINARY_FILE_NOT_EDITABLE"
	ErrCodePreviewNotSupported      = "PREVIEW_NOT_SUPPORTED"
	ErrCodeUnsupportedTextExtension = "UNSUPPORTED_TEXT_EXTENSION"
	ErrCodeRateLimitExceeded        = "RATE_LIMIT_EXCEEDED"
	ErrCodeInternalError            = "INTERNAL_ERROR"
	ErrCodeServiceUnavailable       = "SERVICE_UNAVAILABLE"
)

// AppError represents a structured domain/HTTP error returned by Nexxa.
type AppError struct {
	HTTPStatus int            `json:"-"`
	Code       string         `json:"code"`
	Message    string         `json:"message"`
	Details    map[string]any `json:"details,omitempty"`
	Err        error          `json:"-"`
}

func (e *AppError) Error() string {
	if e.Err != nil {
		return e.Code + ": " + e.Message + ": " + e.Err.Error()
	}
	return e.Code + ": " + e.Message
}

func (e *AppError) Unwrap() error {
	return e.Err
}

// NewError creates a new AppError.
func NewError(status int, code, message string, details ...map[string]any) *AppError {
	var d map[string]any
	if len(details) > 0 {
		d = details[0]
	}
	return &AppError{
		HTTPStatus: status,
		Code:       code,
		Message:    message,
		Details:    d,
	}
}

// WrapError wraps an underlying error into an AppError.
func WrapError(status int, code, message string, err error) *AppError {
	return &AppError{
		HTTPStatus: status,
		Code:       code,
		Message:    message,
		Err:        err,
	}
}

// AsAppError extracts an *AppError from err, falling back to an internal server error.
func AsAppError(err error) *AppError {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr
	}
	return &AppError{
		HTTPStatus: http.StatusInternalServerError,
		Code:       ErrCodeInternalError,
		Message:    "Ha ocurrido un error interno inesperado.",
		Err:        err,
	}
}
