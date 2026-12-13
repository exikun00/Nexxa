package api

import (
	"net/http"

	"github.com/exikun00/Nexxa/internal/service"
	"github.com/exikun00/Nexxa/internal/thumbnails"
)

type storageHandler struct {
	storage *service.StorageService
	thumbs  *thumbnails.Manager
}

func (h *storageHandler) handleGetStorageStats(w http.ResponseWriter, r *http.Request) {
	stats, err := h.storage.GetStats(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, stats)
}

func (h *storageHandler) handleDeleteThumbnails(w http.ResponseWriter, r *http.Request) {
	ac, _ := AuthFromContext(r.Context())
	if h.thumbs != nil {
		if err := h.thumbs.ClearAll(r.Context(), ac.UserID); err != nil {
			WriteError(w, err)
			return
		}
	}
	stats, err := h.storage.GetStats(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, stats)
}
