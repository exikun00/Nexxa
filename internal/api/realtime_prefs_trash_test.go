package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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

func setupWave3APITest(t *testing.T) (chi.Router, *service.EventHub, string) {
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

	blobs, err := storage.NewBlobStore(filepath.Join(tmp, "blobs"))
	if err != nil {
		t.Fatalf("NewBlobStore: %v", err)
	}

	hasher := security.NewPasswordHasher(security.Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
	tm, _ := security.NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)
	eventHub := service.NewEventHub()
	t.Cleanup(func() { eventHub.Close() })

	userRepo := repository.NewUserRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	folderRepo := repository.NewFolderRepository(db)
	fileRepo := repository.NewFileRepository(db)
	trashRepo := repository.NewTrashRepository(db)
	noteRepo := repository.NewNoteRepository(db)
	shareRepo := repository.NewShareRepository(db)

	authSvc := service.NewAuthService(userRepo, sessionRepo, hasher, tm)
	authSvc.SetEventHub(eventHub)
	authSvc.SetPreferenceDefaults("es_DO", 30)

	fileSvc := service.NewFileService(folderRepo, fileRepo, blobs, 10<<20, 1<<20)
	fileSvc.SetEventHub(eventHub)

	trashSvc := service.NewTrashService(trashRepo, blobs, 30, 1<<20)
	trashSvc.SetUserRepository(userRepo)
	trashSvc.SetEventHub(eventHub)

	noteSvc := service.NewNoteService(noteRepo)
	noteSvc.SetEventHub(eventHub)

	shareSvc := service.NewShareService(shareRepo, fileRepo, folderRepo, userRepo, blobs, hasher, tm)
	shareSvc.SetEventHub(eventHub)

	_, tempPass, _ := authSvc.BootstrapAdmin(ctx)
	loginRes, _ := authSvc.Login(ctx, service.LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeMobile})
	claims, _ := tm.ParseAccessToken(loginRes.AccessToken)
	updated, _ := authSvc.UpdateCredentials(ctx, loginRes.User.ID, claims.SessionID, service.UpdateCredentialsInput{
		CurrentPassword: tempPass, NewUsername: "angel", NewPassword: "StrongPassword#1",
	})

	router := NewRouter(ServerConfig{
		Version:      "v1.0.0",
		CookieSecure: "false",
		Logger:       discardLogger(),
		DB:           db,
		AuthService:  authSvc,
		FileService:  fileSvc,
		TrashService: trashSvc,
		NoteService:  noteSvc,
		ShareService: shareSvc,
		EventHub:     eventHub,
		TokenManager: tm,
	})
	return router, eventHub, updated.AccessToken
}

func readSSEEvent(t *testing.T, r *bufio.Reader) (eventType, data string) {
	t.Helper()
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read SSE line: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if eventType != "" {
				return eventType, data
			}
			continue
		}
		if strings.HasPrefix(line, "event: ") {
			eventType = strings.TrimPrefix(line, "event: ")
		} else if strings.HasPrefix(line, "data: ") {
			data = strings.TrimPrefix(line, "data: ")
		}
	}
}

func TestUnifiedEventsPublicShareThemeSSEPreferencesAndTrashPreviewHTTP(t *testing.T) {
	router, _, token := setupWave3APITest(t)
	ts := httptest.NewServer(router)
	defer ts.Close()

	// 1. GET /auth/me includes resolved preferences + server defaults.
	meRec := doJSONReq(t, router, http.MethodGet, "/api/v1/auth/me", nil, token)
	if meRec.Code != http.StatusOK {
		t.Fatalf("GET /auth/me status = %d", meRec.Code)
	}
	var profile domain.User
	_ = json.Unmarshal(meRec.Body.Bytes(), &profile)
	if profile.Locale != "es_DO" || profile.TimeFormat != "12h" || profile.TimezoneOffsetMin != -240 ||
		profile.TrashRetentionDays != 30 || profile.Defaults == nil ||
		profile.Defaults.DefaultLocale != "es_DO" || profile.Defaults.DefaultTrashRetentionDays != 30 {
		t.Fatalf("unexpected initial profile preferences: %+v", profile)
	}

	// 2. Open unified authenticated SSE stream GET /api/v1/events.
	sseCtx, cancelSSE := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelSSE()
	evReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/v1/events", nil)
	evReq.Header.Set("Authorization", "Bearer "+token)
	evRes, err := http.DefaultClient.Do(evReq)
	if err != nil || evRes.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/events failed: res=%v err=%v", evRes, err)
	}
	defer evRes.Body.Close()
	evReader := bufio.NewReader(evRes.Body)
	if evType, _ := readSSEEvent(t, evReader); evType != "connected" {
		t.Fatalf("expected connected event, got %q", evType)
	}

	// 3. Create a text file and verify file.created SSE event arrives.
	fileRec := doJSONReq(t, router, http.MethodPost, "/api/v1/files/text", map[string]any{
		"name":    "guia.txt",
		"content": "Hola desde texto editable",
	}, token)
	if fileRec.Code != http.StatusCreated {
		t.Fatalf("create text file status = %d", fileRec.Code)
	}
	var createdFile domain.File
	_ = json.Unmarshal(fileRec.Body.Bytes(), &createdFile)
	if createdFile.Version != 1 {
		t.Fatalf("created file version = %d, want 1", createdFile.Version)
	}
	if evType, _ := readSSEEvent(t, evReader); evType != "file.created" {
		t.Fatalf("expected file.created SSE event, got %q", evType)
	}
	// Drain storage.updated
	if evType, _ := readSSEEvent(t, evReader); evType != "storage.updated" {
		t.Fatalf("expected storage.updated SSE event, got %q", evType)
	}

	// 4. Create a public share link and subscribe to GET /api/v1/public/shares/{token}/events.
	shareRec := doJSONReq(t, router, http.MethodPost, "/api/v1/shares", map[string]any{
		"target_type": "file",
		"target_id":   createdFile.ID,
	}, token)
	if shareRec.Code != http.StatusCreated {
		t.Fatalf("create share status = %d", shareRec.Code)
	}
	var link service.ShareLinkView
	_ = json.Unmarshal(shareRec.Body.Bytes(), &link)

	pubCtx, cancelPub := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelPub()
	pubReq, _ := http.NewRequestWithContext(pubCtx, http.MethodGet, ts.URL+"/api/v1/public/shares/"+link.Token+"/events", nil)
	pubRes, err := http.DefaultClient.Do(pubReq)
	if err != nil || pubRes.StatusCode != http.StatusOK {
		t.Fatalf("GET /public/shares/{token}/events failed: res=%v err=%v", pubRes, err)
	}
	defer pubRes.Body.Close()
	pubReader := bufio.NewReader(pubRes.Body)
	if evType, _ := readSSEEvent(t, pubReader); evType != "connected" {
		t.Fatalf("expected public connected event, got %q", evType)
	}

	// 5. Update user preferences (theme + locale + 24h + GMT + trash retention) ->
	// broadcasts preferences.updated to authenticated stream AND theme.updated to public share stream!
	prefRec := doJSONReq(t, router, http.MethodPatch, "/api/v1/account/preferences", map[string]any{
		"theme_color":          "mint",
		"theme_mode":           "dark",
		"locale":               "es_ES",
		"time_format":          "24h",
		"timezone_offset_min":  60,
		"trash_retention_days": 14,
	}, token)
	if prefRec.Code != http.StatusOK {
		t.Fatalf("PATCH /account/preferences status = %d, body = %s", prefRec.Code, prefRec.Body.String())
	}
	var updatedUser domain.User
	_ = json.Unmarshal(prefRec.Body.Bytes(), &updatedUser)
	if updatedUser.Locale != "es_ES" || updatedUser.TimeFormat != "24h" || updatedUser.TimezoneOffsetMin != 60 || updatedUser.TrashRetentionDays != 14 {
		t.Fatalf("unexpected updated preferences: %+v", updatedUser)
	}

	if evType, data := readSSEEvent(t, evReader); evType != "preferences.updated" || !strings.Contains(data, `"locale":"es_ES"`) {
		t.Fatalf("expected preferences.updated on user stream, got %q data=%s", evType, data)
	}
	if evType, data := readSSEEvent(t, pubReader); evType != "theme.updated" || !strings.Contains(data, `"theme_color":"mint"`) || !strings.Contains(data, `"theme_mode":"dark"`) {
		t.Fatalf("expected theme.updated on public share stream, got %q data=%s", evType, data)
	}

	// Revoking the share pushes share.revoked to the public share stream!
	revRec := doJSONReq(t, router, http.MethodDelete, "/api/v1/shares/"+link.ID, nil, token)
	if revRec.Code != http.StatusNoContent {
		t.Fatalf("revoke share status = %d", revRec.Code)
	}
	if evType, _ := readSSEEvent(t, pubReader); evType != "share.revoked" {
		t.Fatalf("expected share.revoked on public share stream, got %q", evType)
	}

	// Invalid preference inputs return 400 (including removed legacy locales).
	badPref := doJSONReq(t, router, http.MethodPatch, "/api/v1/account/preferences", map[string]any{
		"timezone_offset_min": 7, // not multiple of 15
	}, token)
	if badPref.Code != http.StatusBadRequest {
		t.Fatalf("invalid timezone_offset_min status = %d, want 400", badPref.Code)
	}
	badLocale := doJSONReq(t, router, http.MethodPatch, "/api/v1/account/preferences", map[string]any{
		"locale": "es_MX",
	}, token)
	if badLocale.Code != http.StatusBadRequest {
		t.Fatalf("unsupported locale es_MX status = %d, want 400", badLocale.Code)
	}
	enLocale := doJSONReq(t, router, http.MethodPatch, "/api/v1/account/preferences", map[string]any{
		"locale": "en_US",
	}, token)
	if enLocale.Code != http.StatusOK {
		t.Fatalf("supported locale en_US status = %d, want 200 (body=%s)", enLocale.Code, enLocale.Body.String())
	}
	if evType, data := readSSEEvent(t, evReader); evType != "preferences.updated" || !strings.Contains(data, `"locale":"en_US"`) {
		t.Fatalf("expected preferences.updated for en_US, got %q data=%s", evType, data)
	}

	// 6. Optimistic version locking on PUT /files/{id}/content.
	putOK := doJSONReq(t, router, http.MethodPut, "/api/v1/files/"+createdFile.ID+"/content", map[string]any{
		"content":          "Contenido v2",
		"expected_version": 1,
	}, token)
	if putOK.Code != http.StatusOK {
		t.Fatalf("PUT content v1->v2 status = %d, body = %s", putOK.Code, putOK.Body.String())
	}
	putStale := doJSONReq(t, router, http.MethodPut, "/api/v1/files/"+createdFile.ID+"/content", map[string]any{
		"content":          "Contenido obsoleto",
		"expected_version": 1,
	}, token)
	if putStale.Code != http.StatusConflict {
		t.Fatalf("stale expected_version PUT content status = %d, want 409", putStale.Code)
	}

	// 7. Trash preview endpoints: GET /trash/files/{id}/content and GET /trash/files/{id}/preview.
	// Active file must return 404 on trash preview endpoints.
	activeTrashRec := doJSONReq(t, router, http.MethodGet, "/api/v1/trash/files/"+createdFile.ID+"/content", nil, token)
	if activeTrashRec.Code != http.StatusNotFound {
		t.Fatalf("active file on /trash/files/{id}/content status = %d, want 404", activeTrashRec.Code)
	}

	// Upload a tiny PNG and move both text file and PNG to Trash.
	pngBytes := []byte{
		0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n',
		0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R',
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde,
	}
	upPNG := doMultipartUpload(t, router, token, "", "foto.png", pngBytes)
	if upPNG.Code != http.StatusCreated {
		t.Fatalf("upload png status = %d", upPNG.Code)
	}
	var pngFile domain.File
	_ = json.Unmarshal(upPNG.Body.Bytes(), &pngFile)

	_ = doJSONReq(t, router, http.MethodDelete, "/api/v1/files/"+createdFile.ID, nil, token)
	_ = doJSONReq(t, router, http.MethodDelete, "/api/v1/files/"+pngFile.ID, nil, token)

	// Trashed text file content endpoint returns 200 with content + read_only=true.
	trashTxtRec := doJSONReq(t, router, http.MethodGet, "/api/v1/trash/files/"+createdFile.ID+"/content", nil, token)
	if trashTxtRec.Code != http.StatusOK {
		t.Fatalf("GET /trash/files/{txt}/content status = %d, body = %s", trashTxtRec.Code, trashTxtRec.Body.String())
	}
	var trashTxt struct {
		Content  string `json:"content"`
		ReadOnly bool   `json:"read_only"`
	}
	_ = json.Unmarshal(trashTxtRec.Body.Bytes(), &trashTxt)
	if trashTxt.Content != "Contenido v2" || !trashTxt.ReadOnly {
		t.Fatalf("unexpected trashed text content response: %+v", trashTxt)
	}

	// Trashed PNG preview endpoint returns 200 with CSP: sandbox and PNG bytes.
	trashPrevReq := httptest.NewRequest(http.MethodGet, "/api/v1/trash/files/"+pngFile.ID+"/preview", nil)
	trashPrevReq.Header.Set("Authorization", "Bearer "+token)
	trashPrevRec := httptest.NewRecorder()
	router.ServeHTTP(trashPrevRec, trashPrevReq)
	if trashPrevRec.Code != http.StatusOK {
		t.Fatalf("GET /trash/files/{png}/preview status = %d", trashPrevRec.Code)
	}
	if csp := trashPrevRec.Header().Get("Content-Security-Policy"); csp != "sandbox; frame-ancestors 'self'" {
		t.Errorf("trash preview CSP = %q, want %q", csp, "sandbox; frame-ancestors 'self'")
	}
	if !bytes.Equal(trashPrevRec.Body.Bytes(), pngBytes) {
		t.Errorf("trash preview body mismatch")
	}

	// Trashed binary PNG on /content returns 415.
	trashBinTxt := doJSONReq(t, router, http.MethodGet, "/api/v1/trash/files/"+pngFile.ID+"/content", nil, token)
	if trashBinTxt.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("binary file on /trash/files/{id}/content status = %d, want 415", trashBinTxt.Code)
	}

	// 8. POST /api/v1/trash/restore-all restores both trashed files + a trashed note and pushes SSE events.
	noteRec := doJSONReq(t, router, http.MethodPost, "/api/v1/notes", map[string]any{
		"title":   "Nota papelera",
		"content": "Contenido nota",
	}, token)
	if noteRec.Code != http.StatusCreated {
		t.Fatalf("create note status = %d", noteRec.Code)
	}
	var createdNote domain.Note
	_ = json.Unmarshal(noteRec.Body.Bytes(), &createdNote)
	_ = doJSONReq(t, router, http.MethodDelete, "/api/v1/notes/"+createdNote.ID, nil, token)

	restoreAllRec := doJSONReq(t, router, http.MethodPost, "/api/v1/trash/restore-all", nil, token)
	if restoreAllRec.Code != http.StatusOK {
		t.Fatalf("POST /trash/restore-all status = %d, body = %s", restoreAllRec.Code, restoreAllRec.Body.String())
	}
	var restoreAllResp struct {
		Status        string `json:"status"`
		RestoredCount int    `json:"restored_count"`
		FilesCount    int    `json:"files_count"`
		NotesCount    int    `json:"notes_count"`
	}
	_ = json.Unmarshal(restoreAllRec.Body.Bytes(), &restoreAllResp)
	if restoreAllResp.Status != "restored" || restoreAllResp.RestoredCount != 3 || restoreAllResp.FilesCount != 2 || restoreAllResp.NotesCount != 1 {
		t.Fatalf("unexpected restore-all response: %+v", restoreAllResp)
	}

	// Drain earlier SSE events until we observe both file.restored and note.restored with all_trash=true.
	sawFileRestored, sawNoteRestored := false, false
	for i := 0; i < 20 && (!sawFileRestored || !sawNoteRestored); i++ {
		evType, data := readSSEEvent(t, evReader)
		if evType == "file.restored" && strings.Contains(data, `"all_trash":true`) {
			sawFileRestored = true
		}
		if evType == "note.restored" && strings.Contains(data, `"all_trash":true`) {
			sawNoteRestored = true
		}
	}
	if !sawFileRestored || !sawNoteRestored {
		t.Fatalf("expected file.restored and note.restored all_trash SSE events, got file=%v note=%v", sawFileRestored, sawNoteRestored)
	}
}

func TestOriginClientIDPropagatedInRealtimeSSEEvents(t *testing.T) {
	router, _, token := setupWave3APITest(t)
	ts := httptest.NewServer(router)
	defer ts.Close()

	sseCtx, cancelSSE := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelSSE()
	evReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/v1/events", nil)
	evReq.Header.Set("Authorization", "Bearer "+token)
	evRes, err := http.DefaultClient.Do(evReq)
	if err != nil || evRes.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/events failed: res=%v err=%v", evRes, err)
	}
	defer evRes.Body.Close()
	evReader := bufio.NewReader(evRes.Body)
	if evType, _ := readSSEEvent(t, evReader); evType != "connected" {
		t.Fatalf("expected connected event, got %q", evType)
	}

	doReqWithClient := func(method, path string, body any, clientID string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		if clientID != "" {
			req.Header.Set("X-Client-ID", clientID)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	waitForEvent := func(wantType string) map[string]any {
		t.Helper()
		for i := 0; i < 10; i++ {
			evType, raw := readSSEEvent(t, evReader)
			if evType == wantType {
				var parsed map[string]any
				if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
					t.Fatalf("unmarshal %s SSE data: %v", wantType, err)
				}
				return parsed
			}
		}
		t.Fatalf("did not observe SSE event %q", wantType)
		return nil
	}

	const clientA = "tab-client-alpha-123"

	// 1. Note create + update + delete propagate origin_client_id
	createNote := doReqWithClient(http.MethodPost, "/api/v1/notes", map[string]any{
		"title":   "Nota SSE",
		"content": "v1",
	}, clientA)
	if createNote.Code != http.StatusCreated {
		t.Fatalf("create note status = %d", createNote.Code)
	}
	var note domain.Note
	_ = json.Unmarshal(createNote.Body.Bytes(), &note)
	if data := waitForEvent("note.created"); data["origin_client_id"] != clientA {
		t.Fatalf("note.created origin_client_id = %v, want %q", data["origin_client_id"], clientA)
	}

	patchNote := doReqWithClient(http.MethodPatch, "/api/v1/notes/"+note.ID, map[string]any{
		"content":          "v2",
		"expected_version": 1,
	}, clientA)
	if patchNote.Code != http.StatusOK {
		t.Fatalf("patch note status = %d", patchNote.Code)
	}
	if data := waitForEvent("note.updated"); data["origin_client_id"] != clientA {
		t.Fatalf("note.updated origin_client_id = %v, want %q", data["origin_client_id"], clientA)
	}

	delNote := doReqWithClient(http.MethodDelete, "/api/v1/notes/"+note.ID, nil, clientA)
	if delNote.Code != http.StatusNoContent {
		t.Fatalf("delete note status = %d", delNote.Code)
	}
	if data := waitForEvent("note.deleted"); data["origin_client_id"] != clientA {
		t.Fatalf("note.deleted origin_client_id = %v, want %q", data["origin_client_id"], clientA)
	}

	// 2. Text file content update propagates origin_client_id
	createFile := doReqWithClient(http.MethodPost, "/api/v1/files/text", map[string]any{
		"name":    "doc.txt",
		"content": "v1",
	}, clientA)
	if createFile.Code != http.StatusCreated {
		t.Fatalf("create file status = %d", createFile.Code)
	}
	var file domain.File
	_ = json.Unmarshal(createFile.Body.Bytes(), &file)
	if data := waitForEvent("file.created"); data["origin_client_id"] != clientA {
		t.Fatalf("file.created origin_client_id = %v, want %q", data["origin_client_id"], clientA)
	}

	putFile := doReqWithClient(http.MethodPut, "/api/v1/files/"+file.ID+"/content", map[string]any{
		"content":          "v2",
		"expected_version": 1,
	}, clientA)
	if putFile.Code != http.StatusOK {
		t.Fatalf("put file status = %d", putFile.Code)
	}
	if data := waitForEvent("file.updated"); data["origin_client_id"] != clientA {
		t.Fatalf("file.updated origin_client_id = %v, want %q", data["origin_client_id"], clientA)
	}

	// 3. Preferences update propagates origin_client_id
	patchPref := doReqWithClient(http.MethodPatch, "/api/v1/account/preferences", map[string]any{
		"theme_color": "sky",
	}, clientA)
	if patchPref.Code != http.StatusOK {
		t.Fatalf("patch preferences status = %d", patchPref.Code)
	}
	if data := waitForEvent("preferences.updated"); data["origin_client_id"] != clientA {
		t.Fatalf("preferences.updated origin_client_id = %v, want %q", data["origin_client_id"], clientA)
	}
}
