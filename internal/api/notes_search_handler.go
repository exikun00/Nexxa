package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/service"
)

type notesSearchHandler struct {
	notes  *service.NoteService
	search *service.SearchService
}

type createNoteRequest struct {
	Title    string   `json:"title"`
	Content  string   `json:"content"`
	IsPinned bool     `json:"is_pinned"`
	Tags     []string `json:"tags"`
}

type updateNoteRequest struct {
	Title             *string   `json:"title"`
	Content           *string   `json:"content"`
	IsPinned          *bool     `json:"is_pinned"`
	Tags              *[]string `json:"tags"`
	ExpectedVersion   *int      `json:"expected_version"`
	ExpectedUpdatedAt *string   `json:"expected_updated_at"`
}

func (h *notesSearchHandler) handleListNotes(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	q := r.URL.Query()

	var pinned *bool
	if raw := strings.TrimSpace(q.Get("pinned")); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			WriteError(w, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "pinned debe ser booleano."))
			return
		}
		pinned = &b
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

	items, total, err := h.notes.List(r.Context(), ac.UserID, repository.NoteListFilter{
		Tag:       q.Get("tag"),
		Pinned:    pinned,
		DateField: q.Get("date_field"),
		DateFrom:  dateFrom,
		DateTo:    dateTo,
		Sort:      q.Get("sort"),
		Limit:     limit,
		Offset:    offset,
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

func (h *notesSearchHandler) handleListNoteTags(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	items, err := h.notes.ListTags(r.Context(), ac.UserID)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *notesSearchHandler) handleCreateNote(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	var req createNoteRequest
	jsonLimit := h.notes.MaxContentBytes()*2 + (1 << 20)
	if err := decodeJSONWithLimit(r, &req, jsonLimit); err != nil {
		WriteError(w, err)
		return
	}

	note, err := h.notes.Create(r.Context(), ac.UserID, service.CreateNoteInput{
		Title:    req.Title,
		Content:  req.Content,
		IsPinned: req.IsPinned,
		Tags:     req.Tags,
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusCreated, note)
}

func (h *notesSearchHandler) handleGetNote(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	note, err := h.notes.Get(r.Context(), ac.UserID, chi.URLParam(r, "id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, note)
}

func (h *notesSearchHandler) handleUpdateNote(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	var req updateNoteRequest
	jsonLimit := h.notes.MaxContentBytes()*2 + (1 << 20)
	if err := decodeJSONWithLimit(r, &req, jsonLimit); err != nil {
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

	updated, err := h.notes.Update(r.Context(), ac.UserID, chi.URLParam(r, "id"), service.UpdateNoteInput{
		Title:             req.Title,
		Content:           req.Content,
		IsPinned:          req.IsPinned,
		Tags:              req.Tags,
		ExpectedVersion:   req.ExpectedVersion,
		ExpectedUpdatedAt: expectedAt,
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, updated)
}

func (h *notesSearchHandler) handleDeleteNote(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	if err := h.notes.Delete(r.Context(), ac.UserID, chi.URLParam(r, "id")); err != nil {
		WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *notesSearchHandler) handleSearch(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	q := r.URL.Query()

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

	items, total, err := h.search.Search(r.Context(), ac.UserID, repository.SearchFilter{
		Query:         q.Get("q"),
		Scope:         q.Get("scope"),
		OnlyPlainText: onlyPlain,
		Tag:           q.Get("tag"),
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
