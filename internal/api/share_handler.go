package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/service"
)

const (
	shareUnlockCookieName          = "nexxa_share_unlock"
	defaultMaxConcurrentPublicZIPs = 4
)

var errPublicZIPBusy = errors.New("public zip download concurrency limit reached")

type shareHandler struct {
	shares          *service.ShareService
	hub             *service.EventHub
	cookieSecure    string
	trustProxy      bool
	logger          *slog.Logger
	zipSem          chan struct{}
	ssePingInterval time.Duration
}

type createShareRequest struct {
	TargetType   domain.ShareTargetType `json:"target_type"`
	TargetID     string                 `json:"target_id"`
	Password     *string                `json:"password"`
	ExpiresAt    *string                `json:"expires_at"`
	MaxDownloads *int                   `json:"max_downloads"`
}

type unlockShareRequest struct {
	Password string `json:"password"`
}

func (h *shareHandler) handleListShares(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	targetType := strings.TrimSpace(r.URL.Query().Get("target_type"))
	targetID := strings.TrimSpace(r.URL.Query().Get("target_id"))

	var (
		items []service.ShareLinkView
		err   error
	)
	if targetType != "" || targetID != "" {
		items, err = h.shares.ListByTarget(r.Context(), ac.UserID, domain.ShareTargetType(targetType), targetID)
	} else {
		items, err = h.shares.List(r.Context(), ac.UserID)
	}
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *shareHandler) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	var req createShareRequest
	if err := decodeJSON(r, &req); err != nil {
		WriteError(w, err)
		return
	}

	var expiresAt *time.Time
	if req.ExpiresAt != nil && strings.TrimSpace(*req.ExpiresAt) != "" {
		t, err := parseISO8601(strings.TrimSpace(*req.ExpiresAt))
		if err != nil {
			WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "expires_at debe ser una fecha ISO-8601 válida."))
			return
		}
		expiresAt = &t
	}

	created, err := h.shares.Create(r.Context(), ac.UserID, service.CreateShareInput{
		TargetType:   req.TargetType,
		TargetID:     req.TargetID,
		Password:     req.Password,
		ExpiresAt:    expiresAt,
		MaxDownloads: req.MaxDownloads,
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusCreated, created)
}

func (h *shareHandler) handleUpdateShare(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())

	var raw map[string]json.RawMessage
	if err := decodeJSON(r, &raw); err != nil {
		WriteError(w, err)
		return
	}

	var in service.UpdateShareInput
	if v, ok := raw["clear_password"]; ok {
		if err := json.Unmarshal(v, &in.ClearPassword); err != nil {
			WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "clear_password inválido."))
			return
		}
	}
	if v, ok := raw["password"]; ok && string(v) != "null" {
		var p string
		if err := json.Unmarshal(v, &p); err != nil {
			WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "password inválido."))
			return
		}
		in.Password = &p
	}
	if v, ok := raw["expires_at"]; ok {
		in.HasExpiresAt = true
		if string(v) != "null" {
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "expires_at inválido."))
				return
			}
			if strings.TrimSpace(s) != "" {
				t, err := parseISO8601(strings.TrimSpace(s))
				if err != nil {
					WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "expires_at debe ser una fecha ISO-8601 válida."))
					return
				}
				in.ExpiresAt = &t
			}
		}
	}
	if v, ok := raw["max_downloads"]; ok {
		in.HasMaxDownloads = true
		if string(v) != "null" {
			var m int
			if err := json.Unmarshal(v, &m); err != nil {
				WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "max_downloads inválido."))
				return
			}
			in.MaxDownloads = &m
		}
	}

	updated, err := h.shares.Update(r.Context(), ac.UserID, chi.URLParam(r, "id"), in)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, updated)
}

func (h *shareHandler) handleRevokeShare(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	if err := h.shares.Revoke(r.Context(), ac.UserID, chi.URLParam(r, "id")); err != nil {
		WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *shareHandler) handleRevokeShares(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	targetType := strings.TrimSpace(r.URL.Query().Get("target_type"))
	targetID := strings.TrimSpace(r.URL.Query().Get("target_id"))

	var (
		revoked int64
		err     error
	)
	if targetType != "" || targetID != "" {
		revoked, err = h.shares.RevokeByTarget(r.Context(), ac.UserID, domain.ShareTargetType(targetType), targetID)
	} else {
		revoked, err = h.shares.RevokeAll(r.Context(), ac.UserID)
	}
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"revoked": revoked})
}

func (h *shareHandler) handleInspectPublicShare(w http.ResponseWriter, r *http.Request) {
	info, err := h.shares.InspectPublic(r.Context(), chi.URLParam(r, "token"))
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, info)
}

func (h *shareHandler) handlePublicShareEvents(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	link, themeColor, themeMode, err := h.shares.ValidatePublicEventStream(r.Context(), token)
	if err != nil {
		WriteError(w, err)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		WriteError(w, domain.NewError(http.StatusInternalServerError, domain.ErrCodeInternalError, "Streaming SSE no soportado."))
		return
	}
	if h.hub == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	ch, unsubscribe, err := h.hub.SubscribePublicShare(link.Token, link.OwnerID, rateLimitIPKey(clientIP(r)))
	if err != nil {
		WriteError(w, err)
		return
	}
	defer unsubscribe()

	// Re-validate after subscribing so a concurrent revocation/expiration cannot slip through.
	link, themeColor, themeMode, err = h.shares.ValidatePublicEventStream(r.Context(), token)
	if err != nil {
		WriteError(w, err)
		return
	}

	initPayload, err := json.Marshal(map[string]any{
		"status":      "active",
		"theme_color": themeColor,
		"theme_mode":  themeMode,
	})
	if err != nil {
		WriteError(w, domain.WrapError(http.StatusInternalServerError, domain.ErrCodeInternalError, "No se pudo inicializar el flujo SSE.", err))
		return
	}

	var (
		expTimer   *time.Timer
		expCh      <-chan time.Time
		currentExp *time.Time
	)
	resetExpiryTimer := func(exp *time.Time) bool {
		if expTimer != nil {
			if !expTimer.Stop() {
				select {
				case <-expTimer.C:
				default:
				}
			}
			expTimer = nil
			expCh = nil
		}
		currentExp = exp
		if exp == nil {
			return true
		}
		d := time.Until(*exp)
		if d <= 0 {
			return false
		}
		expTimer = time.NewTimer(d)
		expCh = expTimer.C
		return true
	}
	defer func() {
		if expTimer != nil {
			expTimer.Stop()
		}
	}()
	if !resetExpiryTimer(link.ExpiresAt) {
		WriteError(w, domain.NewError(http.StatusGone, domain.ErrCodeShareExpired, "Este enlace compartido ha expirado."))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	if _, err := fmt.Fprintf(w, "event: connected\ndata: %s\n\n", initPayload); err != nil {
		return
	}
	flusher.Flush()

	pingInterval := h.ssePingInterval
	if pingInterval <= 0 {
		pingInterval = 25 * time.Second
	}
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()

	emitRevoked := func(reason string) {
		if _, err := fmt.Fprintf(w, "event: share.revoked\ndata: {\"reason\":%q}\n\n", reason); err == nil {
			flusher.Flush()
		}
	}
	logRevalidateErr := func(err error) {
		var appErr *domain.AppError
		if errors.As(err, &appErr) && (appErr.HTTPStatus == http.StatusNotFound || appErr.HTTPStatus == http.StatusGone) {
			return
		}
		logger := h.logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.WarnContext(r.Context(), "closing public share SSE stream after revalidation error",
			"token", token,
			"error", err,
		)
	}

	sameExpiry := func(a, b *time.Time) bool {
		if a == nil && b == nil {
			return true
		}
		if a == nil || b == nil {
			return false
		}
		return a.Equal(*b)
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-expCh:
			updatedLink, _, _, err := h.shares.ValidatePublicEventStream(r.Context(), token)
			if err != nil {
				logRevalidateErr(err)
				emitRevoked("share_expired")
				return
			}
			if !resetExpiryTimer(updatedLink.ExpiresAt) {
				emitRevoked("share_expired")
				return
			}
		case ev, open := <-ch:
			if !open {
				return
			}
			payload, merr := json.Marshal(ev.Data)
			if merr != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, payload); err != nil {
				return
			}
			flusher.Flush()
			if ev.Type == "share.revoked" {
				return
			}
		case <-ticker.C:
			updatedLink, _, _, err := h.shares.ValidatePublicEventStream(r.Context(), token)
			if err != nil {
				logRevalidateErr(err)
				emitRevoked("share_unavailable")
				return
			}
			if !sameExpiry(currentExp, updatedLink.ExpiresAt) {
				if !resetExpiryTimer(updatedLink.ExpiresAt) {
					emitRevoked("share_expired")
					return
				}
			}
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (h *shareHandler) handleUnlockPublicShare(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")

	var req unlockShareRequest
	if err := decodeJSON(r, &req); err != nil {
		WriteError(w, err)
		return
	}

	token := chi.URLParam(r, "token")
	res, err := h.shares.UnlockPublic(r.Context(), token, req.Password)
	if err != nil {
		WriteError(w, err)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     shareUnlockCookieName,
		Value:    res.UnlockToken,
		Path:     "/api/v1/public/shares/" + token,
		MaxAge:   res.ExpiresInSeconds,
		HttpOnly: true,
		Secure:   h.shouldSetSecureCookie(r),
		SameSite: http.SameSiteLaxMode,
	})

	WriteJSON(w, http.StatusOK, res)
}

func (h *shareHandler) handleDownloadPublicShare(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")

	if r.Method != http.MethodGet {
		WriteError(w, domain.NewError(
			http.StatusMethodNotAllowed,
			domain.ErrCodeValidation,
			"Método HTTP no permitido para esta ruta.",
		))
		return
	}

	token := chi.URLParam(r, "token")

	// Accept unlock tokens exclusively via explicit header or HttpOnly cookie
	// (never via query string ?unlock=, which leaks into logs, history, and Referer).
	unlockTok := strings.TrimSpace(r.Header.Get("X-Share-Unlock-Token"))
	if unlockTok == "" {
		unlockTok = strings.TrimSpace(r.Header.Get("X-Share-Unlock"))
	}
	if unlockTok == "" {
		if c, err := r.Cookie(shareUnlockCookieName); err == nil {
			unlockTok = strings.TrimSpace(c.Value)
		}
	}

	var releaseZIP func()
	defer func() {
		if releaseZIP != nil {
			releaseZIP()
		}
	}()

	prepared, err := h.shares.PrepareDownloadWithGate(
		r.Context(),
		token,
		unlockTok,
		r.Header.Get("Range"),
		func() error {
			if h.zipSem == nil {
				return nil
			}
			select {
			case h.zipSem <- struct{}{}:
				releaseZIP = func() { <-h.zipSem }
				return nil
			default:
				return errPublicZIPBusy
			}
		},
	)
	if err != nil {
		if errors.Is(err, errPublicZIPBusy) {
			w.Header().Set("Retry-After", "5")
			WriteError(w, domain.NewError(
				http.StatusServiceUnavailable,
				domain.ErrCodeServiceUnavailable,
				"Demasiadas descargas ZIP simultáneas. Intenta nuevamente en unos segundos.",
			))
			return
		}
		WriteError(w, err)
		return
	}
	defer func() { _ = prepared.Close() }()

	switch prepared.TargetType {
	case domain.ShareTargetFile:
		w.Header().Set("Content-Disposition", formatContentDisposition("attachment", prepared.File.Name))
		w.Header().Set("Content-Type", prepared.File.MimeType)
		w.Header().Set("ETag", `"`+prepared.File.SHA256+`"`)
		if prepared.DisableRange {
			info, err := prepared.BlobFile.Stat()
			if err != nil {
				WriteError(w, err)
				return
			}
			w.Header().Set("Accept-Ranges", "none")
			w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
			w.WriteHeader(http.StatusOK)
			if _, err := io.Copy(w, prepared.BlobFile); err != nil {
				logger := h.logger
				if logger == nil {
					logger = slog.Default()
				}
				logger.Error("shared file download streaming failed",
					"token", token,
					"file_id", prepared.File.ID,
					"error", err,
				)
			}
			return
		}
		http.ServeContent(w, r, prepared.File.Name, prepared.File.UpdatedAt, prepared.BlobFile)

	case domain.ShareTargetFolder:
		zipFilename := prepared.FolderName + ".zip"
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", formatContentDisposition("attachment", zipFilename))
		if prepared.DisableRange {
			w.Header().Set("Accept-Ranges", "none")
		}
		w.WriteHeader(http.StatusOK)
		if err := prepared.StreamZIP(w); err != nil {
			logger := h.logger
			if logger == nil {
				logger = slog.Default()
			}
			logger.Error("shared folder zip streaming failed",
				"token", token,
				"folder", prepared.FolderName,
				"error", err,
			)
		}
	}
}

func (h *shareHandler) shouldSetSecureCookie(r *http.Request) bool {
	switch h.cookieSecure {
	case "true":
		return true
	case "false":
		return false
	default:
		if r.TLS != nil {
			return true
		}
		if h.trustProxy && isFromTrustedProxy(r) && isForwardedHTTPS(r) {
			return true
		}
		return false
	}
}
