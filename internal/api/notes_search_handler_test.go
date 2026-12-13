package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/security"
	"github.com/exikun00/Nexxa/internal/service"
	"github.com/exikun00/Nexxa/internal/storage"
)

func setupNotesSearchAPITest(t *testing.T) (chi.Router, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()

	db, err := database.Open(ctx, filepath.Join(tmp, "nexxa.db"))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}

	blobs, _ := storage.NewBlobStore(filepath.Join(tmp, "blobs"))
	hasher := security.NewPasswordHasher(security.Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
	tm, _ := security.NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)

	authSvc := service.NewAuthService(repository.NewUserRepository(db), repository.NewSessionRepository(db), hasher, tm)
	fileSvc := service.NewFileService(repository.NewFolderRepository(db), repository.NewFileRepository(db), blobs, 10<<20, 1<<20)
	trashSvc := service.NewTrashService(repository.NewTrashRepository(db), blobs, 30, 1<<20)
	noteSvc := service.NewNoteService(repository.NewNoteRepository(db))
	searchSvc := service.NewSearchService(repository.NewSearchRepository(db))

	_, tempPass, _ := authSvc.BootstrapAdmin(ctx)
	loginRes, _ := authSvc.Login(ctx, service.LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeMobile})
	claims, _ := tm.ParseAccessToken(loginRes.AccessToken)
	updated, _ := authSvc.UpdateCredentials(ctx, loginRes.User.ID, claims.SessionID, service.UpdateCredentialsInput{
		CurrentPassword: tempPass, NewUsername: "angel", NewPassword: "StrongPassword#1",
	})

	router := NewRouter(ServerConfig{
		Version:       "1.0.0-test",
		CookieSecure:  "false",
		Logger:        discardLogger(),
		DB:            db,
		AuthService:   authSvc,
		FileService:   fileSvc,
		TrashService:  trashSvc,
		NoteService:   noteSvc,
		SearchService: searchSvc,
		TokenManager:  tm,
	})
	return router, updated.AccessToken
}

func TestNotesAndSearchHTTPFlow(t *testing.T) {
	router, token := setupNotesSearchAPITest(t)

	// 1. Create a plain-text file with accented content
	txtRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"name":    "guia.txt",
		"content": "Manual escrito por Ángel",
	}, token)
	if txtRec.Code != http.StatusCreated {
		t.Fatalf("create text status = %d, body = %s", txtRec.Code, txtRec.Body.String())
	}

	// 2. Create a Markdown note with accented title & tags
	noteRec := doJSONReq(t, router, http.MethodPost, "/api/v1/notes", map[string]any{
		"title":     "Ideas de Ángel",
		"content":   "# Roadmap\n- [x] Buscador sin acentos",
		"is_pinned": true,
		"tags":      []string{"Nexxa", "Diseño"},
	}, token)
	if noteRec.Code != http.StatusCreated {
		t.Fatalf("create note status = %d, body = %s", noteRec.Code, noteRec.Body.String())
	}
	var note domain.Note
	_ = json.Unmarshal(noteRec.Body.Bytes(), &note)

	// 3. List notes & tags
	listRec := doJSONReq(t, router, http.MethodGet, "/api/v1/notes?pinned=true", nil, token)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list notes status = %d", listRec.Code)
	}
	tagsRec := doJSONReq(t, router, http.MethodGet, "/api/v1/notes/tags", nil, token)
	if tagsRec.Code != http.StatusOK {
		t.Fatalf("list tags status = %d", tagsRec.Code)
	}

	// 4. Patch note
	patchRec := doJSONReq(t, router, http.MethodPatch, "/api/v1/notes/"+note.ID, map[string]any{
		"content":             "# Roadmap actualizado\n- [x] Canción de prueba",
		"expected_updated_at": domain.FormatTime(note.UpdatedAt),
	}, token)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch note status = %d, body = %s", patchRec.Code, patchRec.Body.String())
	}

	// 5. Global search q=angel matches both file and note (total=2)
	today := time.Now().UTC().Format("2006-01-02")
	searchURL := "/api/v1/search?q=" + url.QueryEscape("angel") + "&scope=all&date_from=" + today + "&date_to=" + today
	sRec := doJSONReq(t, router, http.MethodGet, searchURL, nil, token)
	if sRec.Code != http.StatusOK {
		t.Fatalf("search status = %d, body = %s", sRec.Code, sRec.Body.String())
	}
	var sResp struct {
		Items  []repository.SearchResultItem `json:"items"`
		Total  int                           `json:"total"`
		Limit  int                           `json:"limit"`
		Offset int                           `json:"offset"`
	}
	_ = json.Unmarshal(sRec.Body.Bytes(), &sResp)
	if sResp.Total != 2 || len(sResp.Items) != 2 {
		t.Fatalf("search q=angel returned total=%d items=%+v, want 2", sResp.Total, sResp.Items)
	}

	// 6. Search with scope=notes & accent-insensitive word "cancion" finds only the updated note
	sNotesRec := doJSONReq(t, router, http.MethodGet, "/api/v1/search?q=cancion&scope=notes", nil, token)
	if sNotesRec.Code != http.StatusOK {
		t.Fatalf("search scope=notes status = %d", sNotesRec.Code)
	}
	_ = json.Unmarshal(sNotesRec.Body.Bytes(), &sResp)
	if sResp.Total != 1 || sResp.Items[0].EntityID != note.ID {
		t.Fatalf("search cancion scope=notes got total=%d items=%+v", sResp.Total, sResp.Items)
	}

	// 7. Delete note -> returns 204
	delRec := doJSONReq(t, router, http.MethodDelete, "/api/v1/notes/"+note.ID, nil, token)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("delete note status = %d, want 204", delRec.Code)
	}
}
