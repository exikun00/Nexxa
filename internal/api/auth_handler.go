package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/security"
	"github.com/exikun00/Nexxa/internal/service"
)

const (
	refreshCookieName   = "nexxa_refresh"
	refreshCookiePath   = "/api/v1/auth"
	refreshCookieMaxAge = 30 * 24 * 60 * 60
	maxJSONBodyBytes    = 1 << 20 // 1 MiB
)

type authHandler struct {
	auth            *service.AuthService
	tokens          *security.TokenManager
	cookieSecure    string // "auto", "true", "false"
	trustProxy      bool
	ssePingInterval time.Duration
}

type loginRequest struct {
	Username   string            `json:"username"`
	Password   string            `json:"password"`
	ClientType domain.ClientType `json:"client_type"`
	DeviceName string            `json:"device_name"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type updateCredentialsRequest struct {
	CurrentPassword string `json:"current_password"`
	NewUsername     string `json:"new_username"`
	NewPassword     string `json:"new_password"`
}

type updatePreferencesRequest struct {
	ThemeColor         *domain.ThemeColor `json:"theme_color"`
	ThemeMode          *domain.ThemeMode  `json:"theme_mode"`
	Locale             *string            `json:"locale"`
	TimeFormat         *string            `json:"time_format"`
	TimezoneOffsetMin  *int               `json:"timezone_offset_min"`
	TrashRetentionDays *int               `json:"trash_retention_days"`
}

type authTokenResponse struct {
	AccessToken      string      `json:"access_token"`
	RefreshToken     *string     `json:"refresh_token,omitempty"`
	ExpiresInSeconds int         `json:"expires_in_seconds"`
	User             domain.User `json:"user"`
}

func (h *authHandler) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(r, &req); err != nil {
		WriteError(w, err)
		return
	}

	deviceName := strings.TrimSpace(req.DeviceName)
	if deviceName == "" {
		deviceName = r.UserAgent()
	}

	res, err := h.auth.Login(r.Context(), service.LoginInput{
		Username:   req.Username,
		Password:   req.Password,
		ClientType: req.ClientType,
		DeviceName: deviceName,
		IPAddress:  clientIP(r),
	})
	if err != nil {
		WriteError(w, err)
		return
	}

	h.writeAuthTokenResponse(w, r, res)
}

func (h *authHandler) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var req refreshRequest
	if r.ContentLength != 0 {
		if err := decodeJSONAllowEmpty(r, &req); err != nil {
			WriteError(w, err)
			return
		}
	}

	usedCookie := false
	rawRefresh := strings.TrimSpace(req.RefreshToken)
	if rawRefresh == "" {
		if c, err := r.Cookie(refreshCookieName); err == nil {
			rawRefresh = strings.TrimSpace(c.Value)
			usedCookie = true
		}
	}

	res, err := h.auth.Refresh(r.Context(), rawRefresh, clientIP(r))
	if err != nil {
		var appErr *domain.AppError
		if usedCookie && errors.As(err, &appErr) && appErr.HTTPStatus == http.StatusUnauthorized {
			h.clearRefreshCookie(w, r)
		}
		WriteError(w, err)
		return
	}

	h.writeAuthTokenResponse(w, r, res)
}

func (h *authHandler) handleLogout(w http.ResponseWriter, r *http.Request) {
	ac, ok := AuthFromContext(r.Context())
	if !ok {
		WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "No autenticado."))
		return
	}

	if err := h.auth.Logout(r.Context(), ac.UserID, ac.SessionID); err != nil {
		WriteError(w, err)
		return
	}

	h.clearRefreshCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (h *authHandler) handleMe(w http.ResponseWriter, r *http.Request) {
	ac, ok := AuthFromContext(r.Context())
	if !ok {
		WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "No autenticado."))
		return
	}

	user, err := h.auth.GetProfile(r.Context(), ac.UserID)
	if err != nil {
		WriteError(w, err)
		return
	}

	WriteJSON(w, http.StatusOK, user)
}

func (h *authHandler) handleEvents(w http.ResponseWriter, r *http.Request) {
	h.serveUserSSE(w, r, false)
}

func (h *authHandler) handleSessionEvents(w http.ResponseWriter, r *http.Request) {
	h.serveUserSSE(w, r, true)
}

func (h *authHandler) serveUserSSE(w http.ResponseWriter, r *http.Request, legacyRevokeOnly bool) {
	ac, ok := AuthFromContext(r.Context())
	if !ok {
		WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "No autenticado."))
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		WriteError(w, domain.NewError(http.StatusInternalServerError, domain.ErrCodeInternalError, "Streaming SSE no soportado."))
		return
	}

	hub := h.auth.EventHub()
	if hub == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	var tokenExpiresAt time.Time
	if h.tokens != nil {
		if rawTok, ok := extractBearerToken(r); ok {
			if claims, err := h.tokens.ParseAccessToken(rawTok); err == nil && claims.ExpiresAt != nil {
				tokenExpiresAt = claims.ExpiresAt.Time.UTC()
			}
		}
	}
	if !tokenExpiresAt.IsZero() && !time.Now().UTC().Before(tokenExpiresAt) {
		WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Token inválido o expirado."))
		return
	}

	familyID, err := h.auth.GetSessionFamilyID(r.Context(), ac.UserID, ac.SessionID)
	if err != nil {
		WriteError(w, domain.WrapError(http.StatusInternalServerError, domain.ErrCodeInternalError, "No se pudo verificar la sesión.", err))
		return
	}

	// Subscribe before re-checking active status so a concurrent revocation cannot be missed.
	ch, unsubscribe := hub.SubscribeUser(ac.UserID, ac.SessionID, familyID)
	defer unsubscribe()

	active, err := h.auth.IsSessionActive(r.Context(), ac.UserID, ac.SessionID)
	if err != nil {
		WriteError(w, domain.WrapError(http.StatusInternalServerError, domain.ErrCodeInternalError, "No se pudo verificar la sesión.", err))
		return
	}
	if !active {
		WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Tu sesión fue cerrada o ha expirado."))
		return
	}

	var expTimer *time.Timer
	var expCh <-chan time.Time
	if !tokenExpiresAt.IsZero() {
		d := time.Until(tokenExpiresAt)
		if d <= 0 {
			WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Token inválido o expirado."))
			return
		}
		expTimer = time.NewTimer(d)
		defer expTimer.Stop()
		expCh = expTimer.C
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	if _, err := io.WriteString(w, "event: connected\ndata: {\"status\":\"active\"}\n\n"); err != nil {
		return
	}
	flusher.Flush()

	pingInterval := h.ssePingInterval
	if pingInterval <= 0 {
		pingInterval = 25 * time.Second
	}
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()

	emitExpired := func() {
		if !legacyRevokeOnly {
			if _, err := io.WriteString(w, "event: auth.expired\ndata: {\"reason\":\"token_expired\"}\n\n"); err == nil {
				flusher.Flush()
			}
		}
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-expCh:
			emitExpired()
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			if legacyRevokeOnly && ev.Type != "session.revoked" {
				continue
			}
			eventName := ev.Type
			if legacyRevokeOnly && ev.Type == "session.revoked" {
				eventName = "revoked"
			}
			payload, err := json.Marshal(ev.Data)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventName, payload); err != nil {
				return
			}
			flusher.Flush()
			if ev.Type == "session.revoked" || ev.Type == "stream.evicted" {
				return
			}
		case <-ticker.C:
			if !tokenExpiresAt.IsZero() && !time.Now().UTC().Before(tokenExpiresAt) {
				emitExpired()
				return
			}
			active, err := h.auth.IsSessionActive(r.Context(), ac.UserID, ac.SessionID)
			if err != nil {
				slog.WarnContext(r.Context(), "closing user SSE stream after session revalidation error",
					"user_id", ac.UserID,
					"session_id", ac.SessionID,
					"error", err,
				)
				return
			}
			if !active {
				evName := "session.revoked"
				if legacyRevokeOnly {
					evName = "revoked"
				}
				if _, werr := fmt.Fprintf(w, "event: %s\ndata: {\"reason\":\"session_expired\"}\n\n", evName); werr == nil {
					flusher.Flush()
				}
				return
			}
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func extractBearerToken(r *http.Request) (string, bool) {
	rawHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if rawHeader == "" {
		return "", false
	}
	parts := strings.SplitN(rawHeader, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	tok := strings.TrimSpace(parts[1])
	if tok == "" {
		return "", false
	}
	return tok, true
}

func (h *authHandler) handleUpdateCredentials(w http.ResponseWriter, r *http.Request) {
	ac, ok := AuthFromContext(r.Context())
	if !ok {
		WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "No autenticado."))
		return
	}

	var req updateCredentialsRequest
	if err := decodeJSON(r, &req); err != nil {
		WriteError(w, err)
		return
	}

	res, err := h.auth.UpdateCredentials(r.Context(), ac.UserID, ac.SessionID, service.UpdateCredentialsInput{
		CurrentPassword: req.CurrentPassword,
		NewUsername:     req.NewUsername,
		NewPassword:     req.NewPassword,
		IPAddress:       clientIP(r),
		DeviceName:      r.UserAgent(),
	})
	if err != nil {
		WriteError(w, err)
		return
	}

	h.writeAuthTokenResponse(w, r, res)
}

func (h *authHandler) handleUpdatePreferences(w http.ResponseWriter, r *http.Request) {
	ac, ok := AuthFromContext(r.Context())
	if !ok {
		WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "No autenticado."))
		return
	}

	var req updatePreferencesRequest
	if err := decodeJSON(r, &req); err != nil {
		WriteError(w, err)
		return
	}

	user, err := h.auth.UpdatePreferences(r.Context(), ac.UserID, service.UpdatePreferencesInput{
		ThemeColor:         req.ThemeColor,
		ThemeMode:          req.ThemeMode,
		Locale:             req.Locale,
		TimeFormat:         req.TimeFormat,
		TimezoneOffsetMin:  req.TimezoneOffsetMin,
		TrashRetentionDays: req.TrashRetentionDays,
	})
	if err != nil {
		WriteError(w, err)
		return
	}

	WriteJSON(w, http.StatusOK, user)
}

func (h *authHandler) handleListSessions(w http.ResponseWriter, r *http.Request) {
	ac, ok := AuthFromContext(r.Context())
	if !ok {
		WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "No autenticado."))
		return
	}

	items, err := h.auth.ListSessions(r.Context(), ac.UserID, ac.SessionID)
	if err != nil {
		WriteError(w, err)
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *authHandler) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	ac, ok := AuthFromContext(r.Context())
	if !ok {
		WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "No autenticado."))
		return
	}

	sessionID := chi.URLParam(r, "id")
	if err := h.auth.RevokeSession(r.Context(), ac.UserID, sessionID); err != nil {
		WriteError(w, err)
		return
	}

	if sessionID == ac.SessionID {
		h.clearRefreshCookie(w, r)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *authHandler) handleRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	ac, ok := AuthFromContext(r.Context())
	if !ok {
		WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "No autenticado."))
		return
	}

	if err := h.auth.RevokeOtherSessions(r.Context(), ac.UserID, ac.SessionID); err != nil {
		WriteError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *authHandler) writeAuthTokenResponse(w http.ResponseWriter, r *http.Request, res service.AuthResult) {
	payload := authTokenResponse{
		AccessToken:      res.AccessToken,
		ExpiresInSeconds: res.ExpiresInSeconds,
		User:             res.User,
	}

	if res.ClientType == domain.ClientTypeWeb {
		if !res.SkipRefreshCookie {
			http.SetCookie(w, &http.Cookie{
				Name:     refreshCookieName,
				Value:    res.RefreshToken,
				Path:     refreshCookiePath,
				MaxAge:   refreshCookieMaxAge,
				HttpOnly: true,
				Secure:   h.shouldSetSecureCookie(r),
				SameSite: http.SameSiteStrictMode,
			})
		}
	} else {
		if res.RefreshToken == "" {
			WriteError(w, domain.NewError(http.StatusInternalServerError, domain.ErrCodeInternalError, "No se pudo emitir el refresh token de sesión."))
			return
		}
		tok := res.RefreshToken
		payload.RefreshToken = &tok
	}

	WriteJSON(w, http.StatusOK, payload)
}

func (h *authHandler) clearRefreshCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     refreshCookiePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.shouldSetSecureCookie(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func (h *authHandler) shouldSetSecureCookie(r *http.Request) bool {
	switch h.cookieSecure {
	case "true":
		return true
	case "false":
		return false
	default: // "auto"
		if r.TLS != nil {
			return true
		}
		if h.trustProxy && isFromTrustedProxy(r) && isForwardedHTTPS(r) {
			return true
		}
		return false
	}
}

func decodeJSON(r *http.Request, dst any) error {
	return decodeJSONWithLimit(r, dst, maxJSONBodyBytes)
}

func decodeJSONAllowEmpty(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	if r.ContentLength > maxJSONBodyBytes {
		return domain.NewError(http.StatusRequestEntityTooLarge, domain.ErrCodePayloadTooLarge, "El cuerpo de la petición excede el tamaño máximo permitido.")
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes+1))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return domain.NewError(http.StatusRequestEntityTooLarge, domain.ErrCodePayloadTooLarge, "El cuerpo de la petición excede el tamaño máximo permitido.")
		}
		return domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Cuerpo JSON inválido.")
	}
	if int64(len(raw)) > maxJSONBodyBytes {
		return domain.NewError(http.StatusRequestEntityTooLarge, domain.ErrCodePayloadTooLarge, "El cuerpo de la petición excede el tamaño máximo permitido.")
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Cuerpo JSON inválido.")
	}
	return nil
}
