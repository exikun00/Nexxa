package api

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/security"
	"github.com/exikun00/Nexxa/internal/service"
)

type authContextKey struct{}

// AuthContext stores verified identity claims extracted from the Bearer JWT.
type AuthContext struct {
	UserID             string
	SessionID          string
	MustChangePassword bool
}

// AuthFromContext extracts AuthContext stored by RequireAuth.
func AuthFromContext(ctx context.Context) (AuthContext, bool) {
	ac, ok := ctx.Value(authContextKey{}).(AuthContext)
	return ac, ok
}

// SessionValidator checks whether the session backing a JWT is still active in storage.
type SessionValidator interface {
	IsSessionActive(ctx context.Context, userID, sessionID string) (bool, error)
}

// RequireAuth validates the Authorization: Bearer <jwt> header, ensures the backing
// session has not been revoked, and attaches AuthContext.
func RequireAuth(tokens *security.TokenManager, validator SessionValidator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawHeader := strings.TrimSpace(r.Header.Get("Authorization"))
			if rawHeader == "" {
				WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Token de autenticación requerido."))
				return
			}
			parts := strings.SplitN(rawHeader, " ", 2)
			if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
				WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Cabecera Authorization inválida."))
				return
			}

			claims, err := tokens.ParseAccessToken(strings.TrimSpace(parts[1]))
			if err != nil {
				WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Token inválido o expirado."))
				return
			}

			if validator != nil {
				active, err := validator.IsSessionActive(r.Context(), claims.Subject, claims.SessionID)
				if err != nil {
					WriteError(w, domain.WrapError(http.StatusInternalServerError, domain.ErrCodeInternalError, "No se pudo verificar el estado de la sesión.", err))
					return
				}
				if !active {
					WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Tu sesión fue cerrada o ha expirado."))
					return
				}
			}

			ctx := context.WithValue(r.Context(), authContextKey{}, AuthContext{
				UserID:             claims.Subject,
				SessionID:          claims.SessionID,
				MustChangePassword: claims.MustChangePassword,
			})
			ctx = service.WithOriginSessionID(ctx, claims.SessionID)
			if clientID := sanitizeClientID(r.Header.Get("X-Client-ID")); clientID != "" {
				ctx = service.WithOriginClientID(ctx, clientID)
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func sanitizeClientID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 128 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x21 || c > 0x7e {
			return ""
		}
	}
	return s
}

// RequirePasswordChanged blocks access to business endpoints until the initial admin
// temporary password has been changed.
func RequirePasswordChanged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ac, ok := AuthFromContext(r.Context())
		if !ok {
			WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "No autenticado."))
			return
		}
		if ac.MustChangePassword {
			WriteError(w, domain.NewError(
				http.StatusForbidden,
				domain.ErrCodePasswordChangeRequired,
				"Debes cambiar la contraseña temporal inicial antes de acceder a Nexxa.",
			))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RateLimitMiddleware enforces a RateLimiter keyed by keyFn and responds 429 with Retry-After.
func RateLimitMiddleware(limiter *security.RateLimiter, keyFn func(*http.Request) string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limiter != nil {
				key := keyFn(r)
				if allowed, retryAfter := limiter.Allow(key); !allowed {
					secs := int(math.Ceil(retryAfter.Seconds()))
					if secs < 1 {
						secs = 1
					}
					w.Header().Set("Retry-After", strconv.Itoa(secs))
					WriteError(w, domain.NewError(
						http.StatusTooManyRequests,
						domain.ErrCodeRateLimitExceeded,
						"Demasiados intentos. Intenta nuevamente en unos momentos.",
					))
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
