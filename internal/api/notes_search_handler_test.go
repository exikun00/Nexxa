package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/security"
	"github.com/exikun00/Nexxa/internal/service"
	"github.com/exikun00/Nexxa/internal/storage"
	"github.com/exikun00/Nexxa/internal/textnorm"
)

func setupNotesSearchAPITestWithDB(t *testing.T) (chi.Router, *database.DB, string, string) {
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
	return router, db, loginRes.User.ID, updated.AccessToken
}

func setupNotesSearchAPITest(t *testing.T) (chi.Router, string) {
	t.Helper()
	router, _, _, token := setupNotesSearchAPITestWithDB(t)
	return router, token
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

func TestSearchAndNotesPaginationExactTotalHTTP(t *testing.T) {
	ctx := context.Background()
	router, db, ownerID, token := setupNotesSearchAPITestWithDB(t)

	baseTime := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	const (
		oldHighBM25 = 240
		newLowBM25  = 20
		totalMatch  = oldHighBM25 + newLowBM25 // 260 > 200
	)

	newestUpdatedIDs := make(map[string]bool, newLowBM25)
	tx, err := db.Writer().BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin seed tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	// 240 older high-BM25 notes with accented tag "gestión"
	for i := 0; i < oldHighBM25; i++ {
		id := uuid.NewString()
		ts := baseTime.Add(time.Duration(i) * time.Minute)
		title := fmt.Sprintf("Proyecto proyecto clave %03d", i)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO notes (id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at)
			 VALUES (?, ?, ?, ?, 'proyecto proyecto importante', 'extracto', 0, '["gestión"]', 1, ?, ?)`,
			id, ownerID, title, textnorm.Normalize(title), domain.FormatTime(ts), domain.FormatTime(ts),
		); err != nil {
			t.Fatalf("insert high-BM25 note %d: %v", i, err)
		}
		if err := repository.UpsertSearchIndexTx(ctx, tx, id, "note", title, "proyecto proyecto importante", "gestión"); err != nil {
			t.Fatalf("index high-BM25 note %d: %v", i, err)
		}
	}

	// 20 newest low-BM25 notes (outside top-200 BM25) with plain tag "gestion"
	filler := strings.Repeat("texto neutro de relleno sin coincidencia ", 80)
	for i := 0; i < newLowBM25; i++ {
		id := uuid.NewString()
		createdAt := baseTime.Add(time.Duration(5000+i) * time.Minute)
		updatedAt := baseTime.Add(time.Duration(10000+i) * time.Minute)
		title := fmt.Sprintf("Minuta operativa %02d", i)
		body := filler + "proyecto " + filler
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO notes (id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, 'extracto', 0, '["gestion"]', 1, ?, ?)`,
			id, ownerID, title, textnorm.Normalize(title), body, domain.FormatTime(createdAt), domain.FormatTime(updatedAt),
		); err != nil {
			t.Fatalf("insert low-BM25 note %d: %v", i, err)
		}
		if err := repository.UpsertSearchIndexTx(ctx, tx, id, "note", title, body, "gestion"); err != nil {
			t.Fatalf("index low-BM25 note %d: %v", i, err)
		}
		newestUpdatedIDs[id] = true
	}

	if err := tx.Commit(); err != nil {
		t.Fatalf("commit seed tx: %v", err)
	}

	// 1. GET /api/v1/search?q=proyecto&limit=20&offset=... returns exact total=260 and full 260 unique items
	seenSearch := make(map[string]bool, totalMatch)
	for offset := 0; offset < totalMatch; offset += 20 {
		u := fmt.Sprintf("/api/v1/search?q=proyecto&limit=20&offset=%d", offset)
		rec := doJSONReq(t, router, http.MethodGet, u, nil, token)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, body = %s", u, rec.Code, rec.Body.String())
		}
		var resp struct {
			Items  []repository.SearchResultItem `json:"items"`
			Total  int                           `json:"total"`
			Limit  int                           `json:"limit"`
			Offset int                           `json:"offset"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode search response: %v", err)
		}
		if resp.Total != totalMatch || len(resp.Items) != 20 {
			t.Fatalf("GET %s got total=%d len=%d, want %d / 20", u, resp.Total, len(resp.Items), totalMatch)
		}
		for _, it := range resp.Items {
			seenSearch[it.EntityID] = true
		}
	}
	if len(seenSearch) != totalMatch {
		t.Fatalf("HTTP paginated search collected %d unique items, want %d", len(seenSearch), totalMatch)
	}

	// 2. GET /api/v1/search?q=proyecto&sort=updated_desc&limit=20&offset=0 returns the 20 newest low-BM25 notes first
	recSort := doJSONReq(t, router, http.MethodGet, "/api/v1/search?q=proyecto&sort=updated_desc&limit=20&offset=0", nil, token)
	if recSort.Code != http.StatusOK {
		t.Fatalf("search updated_desc status = %d", recSort.Code)
	}
	var sortResp struct {
		Items []repository.SearchResultItem `json:"items"`
		Total int                           `json:"total"`
	}
	if err := json.Unmarshal(recSort.Body.Bytes(), &sortResp); err != nil {
		t.Fatalf("decode sorted search response: %v", err)
	}
	if sortResp.Total != totalMatch || len(sortResp.Items) != 20 {
		t.Fatalf("search updated_desc got total=%d len=%d, want %d / 20", sortResp.Total, len(sortResp.Items), totalMatch)
	}
	for i, it := range sortResp.Items {
		if !newestUpdatedIDs[it.EntityID] {
			t.Errorf("HTTP sort=updated_desc item[%d]=%s not in newest 20 low-BM25 set", i, it.EntityID)
		}
	}

	// 3. GET /api/v1/notes?tag=gestion&limit=20&offset=0 matches both "gestión" and "gestion" with exact total=260
	recNotes := doJSONReq(t, router, http.MethodGet, "/api/v1/notes?tag="+url.QueryEscape("gestion")+"&limit=20&offset=0", nil, token)
	if recNotes.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/notes?tag=gestion status = %d, body = %s", recNotes.Code, recNotes.Body.String())
	}
	var notesResp struct {
		Items []service.NoteSummary `json:"items"`
		Total int                   `json:"total"`
	}
	if err := json.Unmarshal(recNotes.Body.Bytes(), &notesResp); err != nil {
		t.Fatalf("decode notes response: %v", err)
	}
	if notesResp.Total != totalMatch || len(notesResp.Items) != 20 {
		t.Fatalf("GET /api/v1/notes?tag=gestion got total=%d len=%d, want %d / 20", notesResp.Total, len(notesResp.Items), totalMatch)
	}
}

func TestSearchHighlightAccentInsensitiveCollapsesMultipleSpaces(t *testing.T) {
	router, token := setupNotesSearchAPITest(t)

	// Upload a file whose name contains multiple consecutive spaces and an accent.
	// Querying a mid-word substring across the spaces triggers the LIKE branch (source_priority=2)
	// which runs highlightAccentInsensitive(title, normQ).
	upRec := doMultipartUpload(t, router, token, "", "Mi   documento   económico.pdf", []byte("%PDF-1.7\n%%EOF\n"))
	if upRec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", upRec.Code, upRec.Body.String())
	}

	// Substring "i documento economico" does not match FTS prefix tokens ("i"* won't match "mi"),
	// so it hits the LIKE substring path and calls highlightAccentInsensitive.
	searchURL := "/api/v1/search?q=" + url.QueryEscape("i documento economico")
	rec := doJSONReq(t, router, http.MethodGet, searchURL, nil, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status = %d, body = %s", searchURL, rec.Code, rec.Body.String())
	}

	var resp struct {
		Items []repository.SearchResultItem `json:"items"`
		Total int                           `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode search response: %v", err)
	}
	if resp.Total != 1 || len(resp.Items) != 1 {
		t.Fatalf("expected 1 search result, got total=%d items=%+v", resp.Total, resp.Items)
	}
	if resp.Items[0].TitleSnippet == nil {
		t.Fatalf("expected non-nil title_snippet")
	}
	wantSnippet := "M[[MATCH]]i   documento   económico[[/MATCH]].pdf"
	if *resp.Items[0].TitleSnippet != wantSnippet {
		t.Fatalf("title_snippet = %q, want %q", *resp.Items[0].TitleSnippet, wantSnippet)
	}
}
