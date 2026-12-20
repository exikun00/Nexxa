package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/security"
	"github.com/exikun00/Nexxa/internal/service"
	"github.com/exikun00/Nexxa/internal/storage"
	"github.com/exikun00/Nexxa/internal/thumbnails"
)

type filesHandler struct {
	files   *service.FileService
	trash   *service.TrashService
	thumbs  *thumbnails.Manager
	auth    *service.AuthService
	tokens  *security.TokenManager
	tickets *security.DownloadTicketStore
}

// ============================================================================
// Folders
// ============================================================================

type createFolderRequest struct {
	Name     string  `json:"name"`
	ParentID *string `json:"parent_id"`
}

type updateFolderRequest struct {
	Name       *string `json:"name"`
	ParentID   *string `json:"parent_id"`
	MoveToRoot bool    `json:"move_to_root"`
}

func (h *filesHandler) handleListFolderContents(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())

	var parentID *string
	if raw := strings.TrimSpace(r.URL.Query().Get("parent_id")); raw != "" {
		parentID = &raw
	}

	dateFrom, err := parseQueryTime(r.URL.Query().Get("date_from"), false)
	if err != nil {
		WriteError(w, err)
		return
	}
	dateTo, err := parseQueryTime(r.URL.Query().Get("date_to"), true)
	if err != nil {
		WriteError(w, err)
		return
	}

	res, err := h.files.ListFolderContents(r.Context(), ac.UserID, parentID, repository.FolderListFilter{
		DateField: r.URL.Query().Get("date_field"),
		DateFrom:  dateFrom,
		DateTo:    dateTo,
		Sort:      r.URL.Query().Get("sort"),
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

func (h *filesHandler) handleListFolderTree(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	items, err := h.files.ListFolderTree(r.Context(), ac.UserID)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *filesHandler) handleCreateFolder(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	var req createFolderRequest
	if err := decodeJSON(r, &req); err != nil {
		WriteError(w, err)
		return
	}
	folder, err := h.files.CreateFolder(r.Context(), ac.UserID, req.Name, normalizeOptionalID(req.ParentID))
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusCreated, folder)
}

func (h *filesHandler) handleGetFolder(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	detail, err := h.files.GetFolder(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, detail)
}

func (h *filesHandler) handleUpdateFolder(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	var req updateFolderRequest
	if err := decodeJSON(r, &req); err != nil {
		WriteError(w, err)
		return
	}
	updated, err := h.files.UpdateFolder(r.Context(), ac.UserID, chi.URLParam(r, "id"), service.UpdateFolderInput{
		Name:       req.Name,
		ParentID:   normalizeOptionalID(req.ParentID),
		MoveToRoot: req.MoveToRoot,
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, updated)
}

func (h *filesHandler) handleCopyFolder(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())

	var (
		targetID  *string
		hasTarget bool
	)
	if r.Body != nil && r.ContentLength != 0 {
		var raw map[string]json.RawMessage
		if err := decodeJSONAllowEmpty(r, &raw); err != nil {
			WriteError(w, err)
			return
		}
		if v, ok := raw["target_parent_id"]; ok {
			hasTarget = true
			if string(v) != "null" {
				var s string
				if err := json.Unmarshal(v, &s); err != nil {
					WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "target_parent_id inválido."))
					return
				}
				targetID = normalizeOptionalID(&s)
			}
		}
	}

	copied, err := h.files.CopyFolder(r.Context(), ac.UserID, chi.URLParam(r, "id"), targetID, hasTarget)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusCreated, copied)
}

func (h *filesHandler) handleDeleteFolder(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	if err := h.files.DeleteFolder(r.Context(), ac.UserID, chi.URLParam(r, "id")); err != nil {
		WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ============================================================================
// Files
// ============================================================================

type createTextFileRequest struct {
	FolderID *string `json:"folder_id"`
	Name     string  `json:"name"`
	Content  string  `json:"content"`
}

type updateFileRequest struct {
	Name       *string `json:"name"`
	FolderID   *string `json:"folder_id"`
	MoveToRoot bool    `json:"move_to_root"`
}

type updateTextContentRequest struct {
	Content           string  `json:"content"`
	ExpectedVersion   *int    `json:"expected_version"`
	ExpectedUpdatedAt *string `json:"expected_updated_at"`
}

func (h *filesHandler) handleListFiles(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	q := r.URL.Query()

	var folderID *string
	if raw := strings.TrimSpace(q.Get("folder_id")); raw != "" {
		folderID = &raw
	}

	var onlyPlain *bool
	if raw := strings.TrimSpace(q.Get("only_plain_text")); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "only_plain_text debe ser booleano."))
			return
		}
		onlyPlain = &b
	}

	dateFrom, err := parseQueryTime(q.Get("date_from"), false)
	if err != nil {
		WriteError(w, err)
		return
	}
	dateTo, err := parseQueryTime(q.Get("date_to"), true)
	if err != nil {
		WriteError(w, err)
		return
	}

	limit, offset, err := parsePagination(q.Get("limit"), q.Get("offset"))
	if err != nil {
		WriteError(w, err)
		return
	}

	items, total, err := h.files.ListFiles(r.Context(), ac.UserID, repository.FileListFilter{
		FolderID:      folderID,
		OnlyPlainText: onlyPlain,
		DateField:     q.Get("date_field"),
		DateFrom:      dateFrom,
		DateTo:        dateTo,
		Sort:          q.Get("sort"),
		Limit:         limit,
		Offset:        offset,
	})
	if err != nil {
		WriteError(w, err)
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

func (h *filesHandler) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())

	const multipartOverheadBytes int64 = 2 << 20 // 2 MiB allowance for multipart framing & fields
	maxUpload := h.files.MaxUploadBytes()
	if maxUpload > 0 {
		limitMB := maxUpload / (1024 * 1024)
		tooLargeMsg := fmt.Sprintf("El archivo supera el límite máximo permitido (%d MB).", limitMB)
		if limitMB == 0 {
			tooLargeMsg = fmt.Sprintf("El archivo supera el límite máximo permitido (%d bytes).", maxUpload)
		}
		if r.ContentLength > maxUpload+multipartOverheadBytes {
			WriteError(w, domain.NewError(
				http.StatusRequestEntityTooLarge,
				domain.ErrCodePayloadTooLarge,
				tooLargeMsg,
			))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxUpload+multipartOverheadBytes)
	}

	var estimatedPayload int64
	if r.ContentLength > multipartOverheadBytes {
		estimatedPayload = r.ContentLength - multipartOverheadBytes
	}
	if err := h.files.PreCheckUpload(r.Context(), estimatedPayload); err != nil {
		WriteError(w, err)
		return
	}

	releaseSlot, err := h.files.AcquireUploadSlot(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}
	defer releaseSlot()

	mr, err := r.MultipartReader()
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteError(w, domain.NewError(http.StatusRequestEntityTooLarge, domain.ErrCodePayloadTooLarge, "El archivo supera el límite máximo permitido."))
			return
		}
		WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Se requiere multipart/form-data."))
		return
	}

	var (
		folderID *string
		staged   *storage.StagedBlob
		filename string
	)
	defer func() {
		if staged != nil {
			staged.Discard()
		}
	}()

	if qf := strings.TrimSpace(r.URL.Query().Get("folder_id")); qf != "" {
		folderID = &qf
	}

	// Read all multipart parts so folder_id is honored regardless of whether it arrives
	// before or after the file part, while still streaming file bytes to disk in O(1) RAM.
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				WriteError(w, domain.NewError(http.StatusRequestEntityTooLarge, domain.ErrCodePayloadTooLarge, "El archivo supera el límite máximo permitido."))
				return
			}
			WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Error leyendo formulario multipart."))
			return
		}

		switch part.FormName() {
		case "folder_id":
			raw, rerr := io.ReadAll(io.LimitReader(part, 256))
			_ = part.Close()
			if rerr != nil {
				var maxErr *http.MaxBytesError
				if errors.As(rerr, &maxErr) {
					WriteError(w, domain.NewError(http.StatusRequestEntityTooLarge, domain.ErrCodePayloadTooLarge, "El archivo supera el límite máximo permitido."))
					return
				}
				WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Error leyendo el campo folder_id del formulario multipart."))
				return
			}
			if s := strings.TrimSpace(string(raw)); s != "" {
				folderID = &s
			}
		case "file":
			if staged != nil {
				_ = part.Close()
				continue
			}
			filename = part.FileName()
			s, serr := h.files.StageUploadContext(r.Context(), part)
			_ = part.Close()
			if serr != nil {
				var maxErr *http.MaxBytesError
				if errors.As(serr, &maxErr) {
					WriteError(w, domain.NewError(http.StatusRequestEntityTooLarge, domain.ErrCodePayloadTooLarge, "El archivo supera el límite máximo permitido."))
					return
				}
				WriteError(w, serr)
				return
			}
			staged = s
		default:
			_ = part.Close()
		}
	}

	if staged == nil {
		WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Campo 'file' requerido en multipart/form-data."))
		return
	}

	uploaded, uerr := h.files.CommitStagedUpload(r.Context(), ac.UserID, folderID, filename, staged)
	if uerr != nil {
		WriteError(w, uerr)
		return
	}
	WriteJSON(w, http.StatusCreated, uploaded)
}

func (h *filesHandler) textJSONBodyLimit() int64 {
	const minLimit int64 = 10 << 20
	if h == nil || h.files == nil {
		return minLimit
	}
	limit := h.files.MaxTextEditBytes()*2 + (1 << 20)
	if limit < minLimit {
		return minLimit
	}
	return limit
}

func (h *filesHandler) handleCreateTextFile(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	var req createTextFileRequest
	if err := decodeJSONWithLimit(r, &req, h.textJSONBodyLimit()); err != nil {
		WriteError(w, err)
		return
	}

	created, err := h.files.CreateTextFile(r.Context(), ac.UserID, normalizeOptionalID(req.FolderID), req.Name, req.Content)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusCreated, created)
}

func (h *filesHandler) handleGetFile(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	file, err := h.files.GetFile(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, file)
}

func (h *filesHandler) handleUpdateFile(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	var req updateFileRequest
	if err := decodeJSON(r, &req); err != nil {
		WriteError(w, err)
		return
	}

	updated, err := h.files.UpdateFile(r.Context(), ac.UserID, chi.URLParam(r, "id"), service.UpdateFileInput{
		Name:       req.Name,
		FolderID:   normalizeOptionalID(req.FolderID),
		MoveToRoot: req.MoveToRoot,
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, updated)
}

func (h *filesHandler) handleCopyFile(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())

	var (
		targetID  *string
		hasTarget bool
	)
	if r.Body != nil && r.ContentLength != 0 {
		var raw map[string]json.RawMessage
		if err := decodeJSONAllowEmpty(r, &raw); err != nil {
			WriteError(w, err)
			return
		}
		if v, ok := raw["target_folder_id"]; ok {
			hasTarget = true
			if string(v) != "null" {
				var s string
				if err := json.Unmarshal(v, &s); err != nil {
					WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "target_folder_id inválido."))
					return
				}
				targetID = normalizeOptionalID(&s)
			}
		}
	}

	copied, err := h.files.CopyFile(r.Context(), ac.UserID, chi.URLParam(r, "id"), targetID, hasTarget)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusCreated, copied)
}

func (h *filesHandler) handleGetFileContent(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	file, content, err := h.files.GetTextContent(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":         file.ID,
		"name":       file.Name,
		"mime_type":  file.MimeType,
		"content":    content,
		"version":    file.Version,
		"updated_at": file.UpdatedAt,
	})
}

func (h *filesHandler) handleUpdateFileContent(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	var req updateTextContentRequest
	if err := decodeJSONWithLimit(r, &req, h.textJSONBodyLimit()); err != nil {
		WriteError(w, err)
		return
	}

	var expectedAt *time.Time
	rawExpected := ""
	if req.ExpectedUpdatedAt != nil && strings.TrimSpace(*req.ExpectedUpdatedAt) != "" {
		rawExpected = strings.TrimSpace(*req.ExpectedUpdatedAt)
	} else if ifMatch := strings.Trim(strings.TrimSpace(r.Header.Get("If-Match")), `"`); ifMatch != "" {
		rawExpected = ifMatch
	}
	if rawExpected != "" {
		t, err := parseISO8601(rawExpected)
		if err != nil {
			WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "expected_updated_at debe ser fecha ISO-8601 válida."))
			return
		}
		expectedAt = &t
	}

	updated, err := h.files.UpdateTextContentVersioned(r.Context(), ac.UserID, chi.URLParam(r, "id"), req.Content, req.ExpectedVersion, expectedAt)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, updated)
}

func (h *filesHandler) handleCreateDownloadTicket(w http.ResponseWriter, r *http.Request) {
	ac, ok := AuthFromContext(r.Context())
	if !ok {
		WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "No autenticado."))
		return
	}
	if h.tickets == nil {
		WriteError(w, domain.NewError(http.StatusInternalServerError, domain.ErrCodeInternalError, "Gestor de tickets de descarga no disponible."))
		return
	}

	file, blobFile, err := h.files.OpenFileBlob(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	_ = blobFile.Close()

	ticket, expiresAt, err := h.tickets.Issue(ac.UserID, ac.SessionID, file.ID, security.TicketScopeDownload)
	if err != nil {
		WriteError(w, domain.WrapError(http.StatusInternalServerError, domain.ErrCodeInternalError, "No se pudo emitir el ticket de descarga.", err))
		return
	}

	expiresIn := int(math.Round(time.Until(expiresAt).Seconds()))
	if expiresIn < 1 {
		expiresIn = 1
	}

	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, map[string]any{
		"ticket":             ticket,
		"expires_in_seconds": expiresIn,
		"download_url":       fmt.Sprintf("/api/v1/files/%s/download?ticket=%s", url.PathEscape(file.ID), url.QueryEscape(ticket)),
	})
}

func (h *filesHandler) handleCreatePreviewTicket(w http.ResponseWriter, r *http.Request) {
	h.issuePreviewTicket(w, r, false)
}

func (h *filesHandler) handleCreateTrashedPreviewTicket(w http.ResponseWriter, r *http.Request) {
	h.issuePreviewTicket(w, r, true)
}

func (h *filesHandler) issuePreviewTicket(w http.ResponseWriter, r *http.Request, trashed bool) {
	ac, ok := AuthFromContext(r.Context())
	if !ok {
		WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "No autenticado."))
		return
	}
	if h.tickets == nil {
		WriteError(w, domain.NewError(http.StatusInternalServerError, domain.ErrCodeInternalError, "Gestor de tickets de previsualización no disponible."))
		return
	}

	var (
		file     domain.File
		blobFile io.Closer
		err      error
	)
	if trashed {
		file, blobFile, err = h.files.OpenTrashedFileBlob(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	} else {
		file, blobFile, err = h.files.OpenFileBlob(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	}
	if err != nil {
		WriteError(w, err)
		return
	}
	_ = blobFile.Close()

	if !file.IsPreviewable {
		WriteError(w, domain.NewError(
			http.StatusUnsupportedMediaType,
			domain.ErrCodePreviewNotSupported,
			"Este archivo no admite vista previa integrada.",
		))
		return
	}

	scope := security.TicketScopePreview
	previewURLFmt := "/api/v1/files/%s/preview?ticket=%s"
	if trashed {
		scope = security.TicketScopeTrashPreview
		previewURLFmt = "/api/v1/trash/files/%s/preview?ticket=%s"
	}

	ticket, expiresAt, err := h.tickets.Issue(ac.UserID, ac.SessionID, file.ID, scope)
	if err != nil {
		WriteError(w, domain.WrapError(http.StatusInternalServerError, domain.ErrCodeInternalError, "No se pudo emitir el ticket de previsualización.", err))
		return
	}

	expiresIn := int(math.Round(time.Until(expiresAt).Seconds()))
	if expiresIn < 1 {
		expiresIn = 1
	}

	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, map[string]any{
		"ticket":             ticket,
		"expires_in_seconds": expiresIn,
		"preview_url":        fmt.Sprintf(previewURLFmt, url.PathEscape(file.ID), url.QueryEscape(ticket)),
	})
}

func (h *filesHandler) requireScopedTicketAuth(scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		bearerChain := RequireAuth(h.tokens, h.auth)(RequirePasswordChanged(next))

		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawAuth := strings.TrimSpace(r.Header.Get("Authorization"))
			rawTicket := strings.TrimSpace(r.URL.Query().Get("ticket"))

			if rawAuth != "" || rawTicket == "" {
				bearerChain.ServeHTTP(w, r)
				return
			}

			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")

			if h.tickets == nil {
				WriteError(w, domain.NewError(http.StatusInternalServerError, domain.ErrCodeInternalError, "Gestor de tickets de descarga no disponible."))
				return
			}

			fileID := chi.URLParam(r, "id")
			claim, ok := h.tickets.Validate(rawTicket, fileID, scope)
			if !ok {
				WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Ticket inválido o expirado."))
				return
			}

			if h.auth != nil {
				active, err := h.auth.IsSessionActive(r.Context(), claim.UserID, claim.SessionID)
				if err != nil {
					WriteError(w, domain.WrapError(http.StatusInternalServerError, domain.ErrCodeInternalError, "No se pudo verificar el estado de la sesión.", err))
					return
				}
				if !active {
					h.tickets.RevokeBySession(claim.SessionID)
					WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Tu sesión fue cerrada o ha expirado."))
					return
				}

				user, err := h.auth.GetProfile(r.Context(), claim.UserID)
				if err != nil {
					WriteError(w, err)
					return
				}
				if user.MustChangePassword {
					WriteError(w, domain.NewError(
						http.StatusForbidden,
						domain.ErrCodePasswordChangeRequired,
						"Debes cambiar la contraseña temporal inicial antes de acceder a Nexxa.",
					))
					return
				}
			}

			ctx := context.WithValue(r.Context(), authContextKey{}, AuthContext{
				UserID:             claim.UserID,
				SessionID:          claim.SessionID,
				MustChangePassword: false,
			})
			ctx = service.WithOriginSessionID(ctx, claim.SessionID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func (h *filesHandler) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	h.serveFileStream(w, r, true)
}

func (h *filesHandler) handlePreviewFile(w http.ResponseWriter, r *http.Request) {
	h.serveFileStream(w, r, false)
}

func (h *filesHandler) handleGetFileThumbnail(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	if h.thumbs == nil {
		WriteError(w, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Miniatura no disponible."))
		return
	}

	content, err := h.thumbs.OpenThumbnail(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	defer content.File.Close()

	w.Header().Set("Content-Type", content.MimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", fmt.Sprintf(`"thumb-%s-v%d"`, content.FileID, content.Version))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if strings.EqualFold(content.MimeType, "image/svg+xml") {
		w.Header().Set("Content-Security-Policy", previewCSPSVG)
	}

	http.ServeContent(w, r, content.FileID, content.UpdatedAt, content.File)
}

func (h *filesHandler) serveFileStream(w http.ResponseWriter, r *http.Request, asAttachment bool) {
	ac, _ := AuthFromContext(r.Context())
	file, blobFile, err := h.files.OpenFileBlob(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	defer blobFile.Close()

	if !asAttachment {
		if !file.IsPreviewable {
			WriteError(w, domain.NewError(
				http.StatusUnsupportedMediaType,
				domain.ErrCodePreviewNotSupported,
				"Este archivo no admite vista previa integrada.",
			))
			return
		}
		w.Header().Set("Content-Security-Policy", previewCSP(file.MimeType))
		w.Header().Set("X-Content-Type-Options", "nosniff")
	}

	disposition := "inline"
	if asAttachment {
		disposition = "attachment"
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Disposition", formatContentDisposition(disposition, file.Name))
	w.Header().Set("Content-Type", file.MimeType)
	w.Header().Set("ETag", `"`+file.SHA256+`"`)

	http.ServeContent(w, r, file.Name, file.UpdatedAt, blobFile)
}

func (h *filesHandler) handleListZipEntries(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	res, err := h.files.ListZipEntries(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

func (h *filesHandler) handleListTrashedZipEntries(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	res, err := h.files.ListTrashedZipEntries(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

func (h *filesHandler) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	if err := h.files.DeleteFile(r.Context(), ac.UserID, chi.URLParam(r, "id")); err != nil {
		WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ============================================================================
// Trash
// ============================================================================

type restoreTrashRequest struct {
	ItemType string `json:"item_type"`
	ItemID   string `json:"item_id"`
}

func (h *filesHandler) handleListTrash(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	items, err := h.trash.List(r.Context(), ac.UserID)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *filesHandler) handleRestoreTrash(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	var req restoreTrashRequest
	if err := decodeJSON(r, &req); err != nil {
		WriteError(w, err)
		return
	}
	if err := h.trash.Restore(r.Context(), ac.UserID, req.ItemType, req.ItemID); err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]string{"status": "restored"})
}

func (h *filesHandler) handleRestoreAllTrash(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	res, err := h.trash.RestoreAll(r.Context(), ac.UserID)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"status":         "restored",
		"restored_count": res.RestoredCount,
		"folders_count":  res.FoldersCount,
		"files_count":    res.FilesCount,
		"notes_count":    res.NotesCount,
	})
}

func (h *filesHandler) handlePurgeTrashItem(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	if err := h.trash.PurgeItem(r.Context(), ac.UserID, chi.URLParam(r, "type"), chi.URLParam(r, "id")); err != nil {
		WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *filesHandler) handleEmptyTrash(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	if err := h.trash.EmptyTrash(r.Context(), ac.UserID); err != nil {
		WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *filesHandler) handlePreviewTrashedFile(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	file, blobFile, err := h.files.OpenTrashedFileBlob(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	defer blobFile.Close()

	if !file.IsPreviewable {
		WriteError(w, domain.NewError(
			http.StatusUnsupportedMediaType,
			domain.ErrCodePreviewNotSupported,
			"Este archivo no admite vista previa integrada.",
		))
		return
	}

	w.Header().Set("Content-Security-Policy", previewCSP(file.MimeType))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Disposition", formatContentDisposition("inline", file.Name))
	w.Header().Set("Content-Type", file.MimeType)
	w.Header().Set("ETag", `"`+file.SHA256+`"`)

	http.ServeContent(w, r, file.Name, file.UpdatedAt, blobFile)
}

func (h *filesHandler) handleGetTrashedFileContent(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	file, content, err := h.files.GetTrashedTextContent(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":         file.ID,
		"name":       file.Name,
		"mime_type":  file.MimeType,
		"content":    content,
		"version":    file.Version,
		"updated_at": file.UpdatedAt,
		"read_only":  true,
	})
}

// ============================================================================
// Helpers
// ============================================================================

const (
	previewCSPPDF     = "default-src 'none'; object-src 'self'; frame-ancestors 'self'"
	previewCSPSVG     = "sandbox; default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'"
	previewCSPSandbox = "sandbox; frame-ancestors 'self'"
)

func previewCSP(mimeType string) string {
	mimeBase := mimeType
	if idx := strings.IndexByte(mimeBase, ';'); idx != -1 {
		mimeBase = mimeBase[:idx]
	}
	base := strings.TrimSpace(mimeBase)
	if strings.EqualFold(base, "application/pdf") {
		return previewCSPPDF
	}
	if strings.EqualFold(base, "image/svg+xml") {
		return previewCSPSVG
	}
	return previewCSPSandbox
}

func normalizeOptionalID(p *string) *string {
	if p == nil {
		return nil
	}
	s := strings.TrimSpace(*p)
	if s == "" {
		return nil
	}
	return &s
}

func parseQueryTime(raw string, endOfDay bool) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if len(raw) == 10 {
		t, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return nil, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Formato de fecha inválido (usa YYYY-MM-DD o ISO-8601).")
		}
		t = t.UTC()
		if endOfDay {
			t = t.Add(23*time.Hour + 59*time.Minute + 59*time.Second + 999*time.Millisecond)
		}
		return &t, nil
	}
	t, err := parseISO8601(raw)
	if err != nil {
		return nil, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Formato de fecha inválido (usa YYYY-MM-DD o ISO-8601).")
	}
	return &t, nil
}

func parseISO8601(raw string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC(), nil
	}
	return time.Parse(time.RFC3339, raw)
}

func parsePagination(rawLimit, rawOffset string) (limit, offset int, err error) {
	limit = 50
	offset = 0
	if s := strings.TrimSpace(rawLimit); s != "" {
		v, perr := strconv.Atoi(s)
		if perr != nil || v < 1 || v > 200 {
			return 0, 0, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "limit debe estar entre 1 y 200.")
		}
		limit = v
	}
	if s := strings.TrimSpace(rawOffset); s != "" {
		v, perr := strconv.Atoi(s)
		if perr != nil || v < 0 {
			return 0, 0, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "offset debe ser >= 0.")
		}
		offset = v
	}
	return limit, offset, nil
}

func decodeJSONWithLimit(r *http.Request, dst any, maxBytes int64) error {
	if r.Body == nil {
		return domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Cuerpo JSON requerido.")
	}
	if r.ContentLength > maxBytes {
		return domain.NewError(http.StatusRequestEntityTooLarge, domain.ErrCodePayloadTooLarge, "El cuerpo de la petición excede el tamaño máximo permitido.")
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return domain.NewError(http.StatusRequestEntityTooLarge, domain.ErrCodePayloadTooLarge, "El cuerpo de la petición excede el tamaño máximo permitido.")
		}
		return domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "No se pudo leer el cuerpo JSON.")
	}
	if int64(len(raw)) > maxBytes {
		return domain.NewError(http.StatusRequestEntityTooLarge, domain.ErrCodePayloadTooLarge, "El cuerpo de la petición excede el tamaño máximo permitido.")
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Cuerpo JSON requerido.")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Cuerpo JSON inválido.")
	}
	return nil
}

func formatContentDisposition(disposition, filename string) string {
	asciiFallback := strings.Map(func(r rune) rune {
		if r < 32 || r > 126 || r == '"' || r == '\\' || r == ';' {
			return '_'
		}
		return r
	}, filename)
	if asciiFallback == "" {
		asciiFallback = "download"
	}
	encoded := url.PathEscape(filename)
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, disposition, asciiFallback, encoded)
}
