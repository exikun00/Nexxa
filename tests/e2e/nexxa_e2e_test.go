package e2e

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func findFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("findFreePort: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func resolveBinaryPath(t *testing.T) string {
	t.Helper()
	binPath, err := filepath.Abs(filepath.Join("..", "..", "bin", "nexxa"))
	if err != nil {
		t.Fatalf("resolve binary path: %v", err)
	}
	if _, err := os.Stat(binPath); err != nil {
		t.Fatalf("compiled binary not found at %s (run 'make build' first): %v", binPath, err)
	}
	return binPath
}

func TestNexxaEndToEndFullLifecycle(t *testing.T) {
	binPath := resolveBinaryPath(t)
	port := findFreePort(t)
	dataDir := filepath.Join(t.TempDir(), "data")
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := exec.CommandContext(ctx, binPath,
		"--host", "127.0.0.1",
		"--port", fmt.Sprintf("%d", port),
		"--data-dir", dataDir,
		"--cookie-secure", "false",
	)
	var stdoutBuf syncBuffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stdoutBuf

	if err := cmd.Start(); err != nil {
		t.Fatalf("start nexxa binary: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
		}
	})

	client := &http.Client{Timeout: 10 * time.Second}

	// Wait for /api/v1/health to respond 200 OK.
	ready := false
	for i := 0; i < 60; i++ {
		resp, err := client.Get(baseURL + "/api/v1/health")
		if err == nil && resp.StatusCode == http.StatusOK {
			_ = resp.Body.Close()
			ready = true
			break
		}
		if resp != nil {
			_ = resp.Body.Close()
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("nexxa binary did not become healthy; logs:\n%s", stdoutBuf.String())
	}

	// =========================================================================
	// 1. First Boot: capture temporary password from stdout & enforce change
	// =========================================================================
	passRe := regexp.MustCompile(`Contraseña temporal:\s+([A-Za-z0-9]+)`)
	matches := passRe.FindStringSubmatch(stdoutBuf.String())
	if len(matches) < 2 {
		t.Fatalf("could not capture temporary admin password from stdout:\n%s", stdoutBuf.String())
	}
	tempPass := matches[1]

	// Login as admin (mobile client -> gets access_token + refresh_token)
	var loginResp struct {
		AccessToken  string  `json:"access_token"`
		RefreshToken *string `json:"refresh_token"`
		User         struct {
			Username           string `json:"username"`
			MustChangePassword bool   `json:"must_change_password"`
		} `json:"user"`
	}
	status := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    tempPass,
		"client_type": "mobile",
		"device_name": "E2E Mobile",
	}, "", &loginResp)
	if status != http.StatusOK || !loginResp.User.MustChangePassword || loginResp.RefreshToken == nil {
		t.Fatalf("initial admin login failed: status=%d resp=%+v", status, loginResp)
	}

	// Verify business endpoint is blocked with 403 PASSWORD_CHANGE_REQUIRED
	var errEnv struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	status = doHTTPJSON(t, client, http.MethodGet, baseURL+"/api/v1/folders", nil, loginResp.AccessToken, &errEnv)
	if status != http.StatusForbidden || errEnv.Error.Code != "PASSWORD_CHANGE_REQUIRED" {
		t.Fatalf("expected 403 PASSWORD_CHANGE_REQUIRED, got status=%d code=%q", status, errEnv.Error.Code)
	}

	// Change credentials to angel_owner + new strong password
	var credResp struct {
		AccessToken string `json:"access_token"`
		User        struct {
			Username           string `json:"username"`
			MustChangePassword bool   `json:"must_change_password"`
		} `json:"user"`
	}
	status = doHTTPJSON(t, client, http.MethodPut, baseURL+"/api/v1/account/credentials", map[string]any{
		"current_password": tempPass,
		"new_username":     "angel_owner",
		"new_password":     "NexxaStrong#2026",
	}, loginResp.AccessToken, &credResp)
	if status != http.StatusOK || credResp.User.Username != "angel_owner" || credResp.User.MustChangePassword {
		t.Fatalf("credential update failed: status=%d resp=%+v", status, credResp)
	}
	token := credResp.AccessToken

	// Old admin username must fail
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    tempPass,
		"client_type": "web",
	}, "", nil); st != http.StatusUnauthorized {
		t.Fatalf("expected 401 for old admin username, got %d", st)
	}

	// =========================================================================
	// 2. Theme Preferences (5 pastels x Light/Dark)
	// =========================================================================
	if st := doHTTPJSON(t, client, http.MethodPatch, baseURL+"/api/v1/account/preferences", map[string]any{
		"theme_color": "sakura",
		"theme_mode":  "dark",
	}, token, nil); st != http.StatusOK {
		t.Fatalf("update preferences status = %d, want 200", st)
	}
	var meResp struct {
		ThemeColor string `json:"theme_color"`
		ThemeMode  string `json:"theme_mode"`
	}
	if st := doHTTPJSON(t, client, http.MethodGet, baseURL+"/api/v1/auth/me", nil, token, &meResp); st != http.StatusOK || meResp.ThemeColor != "sakura" || meResp.ThemeMode != "dark" {
		t.Fatalf("unexpected /auth/me theme: status=%d resp=%+v", st, meResp)
	}

	// =========================================================================
	// 3. Folders, Binary Upload vs Plain-Text Edit, Move, Copy, Range Download
	// =========================================================================
	var docsFolder, projFolder struct {
		ID string `json:"id"`
	}
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/folders", map[string]any{"name": "Documentos"}, token, &docsFolder); st != http.StatusCreated {
		t.Fatalf("create Documentos status = %d", st)
	}
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/folders", map[string]any{"name": "Proyectos", "parent_id": docsFolder.ID}, token, &projFolder); st != http.StatusCreated {
		t.Fatalf("create Proyectos status = %d", st)
	}

	// Upload valid PNG binary ("foto_ángel.png")
	pngBytes := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89,
	}
	var pngFile struct {
		ID          string `json:"id"`
		IsPlainText bool   `json:"is_plain_text"`
	}
	if st := doMultipartHTTP(t, client, baseURL+"/api/v1/files/upload", token, docsFolder.ID, "foto_ángel.png", pngBytes, &pngFile); st != http.StatusCreated || pngFile.IsPlainText {
		t.Fatalf("upload png failed: status=%d file=%+v", st, pngFile)
	}

	// Strict check: GET /content and PUT /content on binary PNG MUST return 415 BINARY_FILE_NOT_EDITABLE
	if st := doHTTPJSON(t, client, http.MethodGet, baseURL+"/api/v1/files/"+pngFile.ID+"/content", nil, token, nil); st != http.StatusUnsupportedMediaType {
		t.Fatalf("GET /content on binary PNG = %d, want 415", st)
	}
	if st := doHTTPJSON(t, client, http.MethodPut, baseURL+"/api/v1/files/"+pngFile.ID+"/content", map[string]any{"content": "nope"}, token, nil); st != http.StatusUnsupportedMediaType {
		t.Fatalf("PUT /content on binary PNG = %d, want 415", st)
	}

	// Create & edit plain-text file ("carta.txt")
	var txtFile struct {
		ID string `json:"id"`
	}
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/files/text", map[string]any{
		"folder_id": docsFolder.ID,
		"name":      "carta.txt",
		"content":   "Estimado Ángel, reunión mañana",
	}, token, &txtFile); st != http.StatusCreated {
		t.Fatalf("create carta.txt status = %d", st)
	}
	if st := doHTTPJSON(t, client, http.MethodPut, baseURL+"/api/v1/files/"+txtFile.ID+"/content", map[string]any{
		"content": "Estimado Ángel, reunión confirmada para mañana",
	}, token, nil); st != http.StatusOK {
		t.Fatalf("edit carta.txt status = %d", st)
	}

	// Duplicate carta.txt and move copy into Proyectos
	var copiedTxt struct {
		ID string `json:"id"`
	}
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/files/"+txtFile.ID+"/copy", map[string]any{}, token, &copiedTxt); st != http.StatusCreated {
		t.Fatalf("copy carta.txt status = %d", st)
	}
	if st := doHTTPJSON(t, client, http.MethodPatch, baseURL+"/api/v1/files/"+copiedTxt.ID, map[string]any{"folder_id": projFolder.ID}, token, nil); st != http.StatusOK {
		t.Fatalf("move copy to Proyectos status = %d", st)
	}

	// Download foto_ángel.png with HTTP Range -> 206 Partial Content
	rangeReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/files/"+pngFile.ID+"/download", nil)
	rangeReq.Header.Set("Authorization", "Bearer "+token)
	rangeReq.Header.Set("Range", "bytes=0-15")
	rangeResp, err := client.Do(rangeReq)
	if err != nil {
		t.Fatalf("range download error: %v", err)
	}
	rangeBody, _ := io.ReadAll(rangeResp.Body)
	_ = rangeResp.Body.Close()
	if rangeResp.StatusCode != http.StatusPartialContent || len(rangeBody) != 16 {
		t.Fatalf("Range download = (status=%d, len=%d), want (206, 16)", rangeResp.StatusCode, len(rangeBody))
	}

	// =========================================================================
	// 4. Markdown Notes + Accent-Insensitive Global Search + Date Filter
	// =========================================================================
	var note struct {
		ID string `json:"id"`
	}
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/notes", map[string]any{
		"title":   "Apuntes de Ángel",
		"content": "Revisar canción y archivo técnico",
		"tags":    []string{"personal"},
	}, token, &note); st != http.StatusCreated {
		t.Fatalf("create note status = %d", st)
	}

	searchIDs := func(rawQuery string) map[string]bool {
		var sResp struct {
			Items []struct {
				EntityID string `json:"entity_id"`
			} `json:"items"`
		}
		st := doHTTPJSON(t, client, http.MethodGet, baseURL+"/api/v1/search?"+rawQuery, nil, token, &sResp)
		if st != http.StatusOK {
			t.Fatalf("search %s status = %d", rawQuery, st)
		}
		m := make(map[string]bool)
		for _, it := range sResp.Items {
			m[it.EntityID] = true
		}
		return m
	}

	// q=angel must match foto_ángel.png, carta.txt, AND Apuntes de Ángel
	idsAngel := searchIDs("q=angel")
	for _, want := range []string{pngFile.ID, txtFile.ID, note.ID} {
		if !idsAngel[want] {
			t.Errorf("search q=angel missing entity %s (got %+v)", want, idsAngel)
		}
	}

	// q=ÁNGEL and q=cancion
	if !searchIDs("q=" + url.QueryEscape("ÁNGEL"))[txtFile.ID] {
		t.Errorf("search q=ÁNGEL did not match carta.txt")
	}
	if !searchIDs("q=cancion")[note.ID] {
		t.Errorf("search q=cancion did not match note")
	}

	// Future date_from returns 0 results
	futureDate := time.Now().UTC().Add(48 * time.Hour).Format("2006-01-02")
	if got := searchIDs("q=angel&date_from=" + futureDate); len(got) != 0 {
		t.Errorf("future date_from returned %d results, want 0", len(got))
	}

	// =========================================================================
	// 5. Public Shares: Open File + Password-Protected Folder ZIP (max_downloads=1)
	// =========================================================================
	var openShare struct {
		Token string `json:"token"`
	}
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/shares", map[string]any{
		"target_type": "file",
		"target_id":   txtFile.ID,
	}, token, &openShare); st != http.StatusCreated {
		t.Fatalf("create open share status = %d", st)
	}
	openDL, err := client.Get(baseURL + "/api/v1/public/shares/" + openShare.Token + "/download")
	if err != nil {
		t.Fatalf("open share download error: %v", err)
	}
	openBytes, _ := io.ReadAll(openDL.Body)
	_ = openDL.Body.Close()
	if openDL.StatusCode != http.StatusOK || !strings.Contains(string(openBytes), "Estimado Ángel") {
		t.Fatalf("open share download failed: status=%d body=%q", openDL.StatusCode, string(openBytes))
	}

	// Password-protected folder share with max_downloads=1
	var lockedShare struct {
		Token string `json:"token"`
	}
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/shares", map[string]any{
		"target_type":   "folder",
		"target_id":     docsFolder.ID,
		"password":      "ZipSecret99",
		"max_downloads": 1,
	}, token, &lockedShare); st != http.StatusCreated {
		t.Fatalf("create locked folder share status = %d", st)
	}

	// Inspect hides folder name before unlock
	var pubInfo struct {
		RequiresPassword bool    `json:"requires_password"`
		Name             *string `json:"name"`
	}
	if st := doHTTPJSON(t, client, http.MethodGet, baseURL+"/api/v1/public/shares/"+lockedShare.Token, nil, "", &pubInfo); st != http.StatusOK || !pubInfo.RequiresPassword || pubInfo.Name != nil {
		t.Fatalf("locked inspect failed privacy check: status=%d info=%+v", st, pubInfo)
	}

	// Wrong password -> 401
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/public/shares/"+lockedShare.Token+"/unlock", map[string]any{"password": "wrong"}, "", nil); st != http.StatusUnauthorized {
		t.Fatalf("wrong share password status = %d, want 401", st)
	}

	// Valid password -> unlock token -> query ?unlock= must be rejected (401),
	// while X-Share-Unlock-Token header (or HttpOnly cookie) downloads the ZIP cleanly.
	var unlockResp struct {
		UnlockToken string `json:"unlock_token"`
	}
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/public/shares/"+lockedShare.Token+"/unlock", map[string]any{"password": "ZipSecret99"}, "", &unlockResp); st != http.StatusOK || unlockResp.UnlockToken == "" {
		t.Fatalf("valid share unlock failed: status=%d", st)
	}

	queryRejectResp, err := client.Get(baseURL + "/api/v1/public/shares/" + lockedShare.Token + "/download?unlock=" + url.QueryEscape(unlockResp.UnlockToken))
	if err != nil {
		t.Fatalf("query unlock rejection check error: %v", err)
	}
	_ = queryRejectResp.Body.Close()
	if queryRejectResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("query ?unlock= download status = %d, want 401", queryRejectResp.StatusCode)
	}

	zipReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/public/shares/"+lockedShare.Token+"/download", nil)
	zipReq.Header.Set("X-Share-Unlock-Token", unlockResp.UnlockToken)
	zipResp, err := client.Do(zipReq)
	if err != nil {
		t.Fatalf("download folder zip error: %v", err)
	}
	zipBytes, _ := io.ReadAll(zipResp.Body)
	_ = zipResp.Body.Close()
	if zipResp.StatusCode != http.StatusOK {
		t.Fatalf("folder zip download status = %d, want 200", zipResp.StatusCode)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("invalid folder ZIP archive: %v", err)
	}
	zipNames := make(map[string]bool)
	for _, zf := range zr.File {
		zipNames[zf.Name] = true
	}
	if !zipNames["carta.txt"] || !zipNames["foto_ángel.png"] {
		t.Errorf("folder ZIP missing expected files: %+v", zipNames)
	}

	// Second download exceeds max_downloads=1 -> 410 SHARE_EXPIRED
	zipReq2, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/public/shares/"+lockedShare.Token+"/download", nil)
	zipReq2.Header.Set("X-Share-Unlock-Token", unlockResp.UnlockToken)
	zipResp2, err := client.Do(zipReq2)
	if err != nil {
		t.Fatalf("second zip download error: %v", err)
	}
	_ = zipResp2.Body.Close()
	if zipResp2.StatusCode != http.StatusGone {
		t.Fatalf("2nd download status = %d, want 410 SHARE_EXPIRED", zipResp2.StatusCode)
	}

	// =========================================================================
	// 6. Trash & Restore + Search Synchronization
	// =========================================================================
	if st := doHTTPJSON(t, client, http.MethodDelete, baseURL+"/api/v1/files/"+txtFile.ID, nil, token, nil); st != http.StatusNoContent {
		t.Fatalf("delete carta.txt status = %d, want 204", st)
	}
	if searchIDs("q=angel")[txtFile.ID] {
		t.Errorf("trashed carta.txt should disappear from /api/v1/search")
	}
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/trash/restore", map[string]any{
		"item_type": "file",
		"item_id":   txtFile.ID,
	}, token, nil); st != http.StatusOK {
		t.Fatalf("restore carta.txt status = %d, want 200", st)
	}
	if !searchIDs("q=angel")[txtFile.ID] {
		t.Errorf("restored carta.txt should reappear in /api/v1/search")
	}

	// =========================================================================
	// 7. Embedded SPA, Brand Assets, API 404 JSON, and OpenAPI Endpoint
	// =========================================================================
	for _, spaPath := range []string{"/", "/notes/123", "/s/cualquier-token"} {
		resp, err := client.Get(baseURL + spaPath)
		if err != nil {
			t.Fatalf("GET %s error: %v", spaPath, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "text/html") || !strings.Contains(string(body), `id="root"`) {
			t.Errorf("SPA route %s unexpected: status=%d ct=%q", spaPath, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}

	for _, assetPath := range []string{"/favicon.svg", "/manifest.webmanifest"} {
		resp, err := client.Get(baseURL + assetPath)
		if err != nil {
			t.Fatalf("GET %s error: %v", assetPath, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200", assetPath, resp.StatusCode)
		}
	}

	// /api/v1/openapi.yaml requires authentication by default (401 without Bearer, 200 with Bearer).
	openapiUnauth, err := client.Get(baseURL + "/api/v1/openapi.yaml")
	if err != nil {
		t.Fatalf("GET /api/v1/openapi.yaml unauth error: %v", err)
	}
	_ = openapiUnauth.Body.Close()
	if openapiUnauth.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /api/v1/openapi.yaml without auth status = %d, want 401", openapiUnauth.StatusCode)
	}

	openapiReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/openapi.yaml", nil)
	openapiReq.Header.Set("Authorization", "Bearer "+token)
	openapiAuth, err := client.Do(openapiReq)
	if err != nil {
		t.Fatalf("GET /api/v1/openapi.yaml auth error: %v", err)
	}
	_ = openapiAuth.Body.Close()
	if openapiAuth.StatusCode != http.StatusOK {
		t.Errorf("GET /api/v1/openapi.yaml with auth status = %d, want 200", openapiAuth.StatusCode)
	}

	api404, err := client.Get(baseURL + "/api/v1/no-existe")
	if err != nil {
		t.Fatalf("GET /api/v1/no-existe error: %v", err)
	}
	_ = api404.Body.Close()
	if api404.StatusCode != http.StatusNotFound || !strings.Contains(api404.Header.Get("Content-Type"), "application/json") {
		t.Errorf("/api/v1/no-existe = (status=%d, ct=%q), want (404, application/json)", api404.StatusCode, api404.Header.Get("Content-Type"))
	}
}

func startBootstrappedNexxa(t *testing.T, binPath string, extraArgs ...string) (string, string, *http.Client) {
	t.Helper()
	port := findFreePort(t)
	dataDir := filepath.Join(t.TempDir(), "data")
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	args := []string{
		"--host", "127.0.0.1",
		"--port", fmt.Sprintf("%d", port),
		"--data-dir", dataDir,
		"--cookie-secure", "false",
	}
	args = append(args, extraArgs...)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cmd := exec.CommandContext(ctx, binPath, args...)
	var stdoutBuf syncBuffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stdoutBuf

	if err := cmd.Start(); err != nil {
		t.Fatalf("start nexxa binary: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
		}
	})

	client := &http.Client{Timeout: 10 * time.Second}
	ready := false
	for i := 0; i < 60; i++ {
		resp, err := client.Get(baseURL + "/api/v1/health")
		if err == nil && resp.StatusCode == http.StatusOK {
			_ = resp.Body.Close()
			ready = true
			break
		}
		if resp != nil {
			_ = resp.Body.Close()
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("nexxa binary did not become healthy; logs:\n%s", stdoutBuf.String())
	}

	passRe := regexp.MustCompile(`Contraseña temporal:\s+([A-Za-z0-9]+)`)
	matches := passRe.FindStringSubmatch(stdoutBuf.String())
	if len(matches) < 2 {
		t.Fatalf("could not capture temporary admin password:\n%s", stdoutBuf.String())
	}
	tempPass := matches[1]

	var loginResp struct {
		AccessToken string `json:"access_token"`
	}
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/auth/login", map[string]any{
		"username":    "admin",
		"password":    tempPass,
		"client_type": "mobile",
		"device_name": "E2E Client",
	}, "", &loginResp); st != http.StatusOK {
		t.Fatalf("bootstrap login status = %d", st)
	}

	var credResp struct {
		AccessToken string `json:"access_token"`
	}
	if st := doHTTPJSON(t, client, http.MethodPut, baseURL+"/api/v1/account/credentials", map[string]any{
		"current_password": tempPass,
		"new_username":     "owner_e2e",
		"new_password":     "NexxaStrong#2026",
	}, loginResp.AccessToken, &credResp); st != http.StatusOK || credResp.AccessToken == "" {
		t.Fatalf("bootstrap credentials update failed: status=%d", st)
	}

	return baseURL, credResp.AccessToken, client
}

type sseMessage struct {
	Event string
	Data  string
}

func openSSEStream(t *testing.T, endpoint, bearer string) (<-chan sseMessage, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		cancel()
		t.Fatalf("NewRequest SSE %s: %v", endpoint, err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}

	streamClient := &http.Client{}
	resp, err := streamClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("SSE connect %s failed: %v", endpoint, err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("SSE %s status = %d, want 200 (body=%s)", endpoint, resp.StatusCode, string(body))
	}

	ch := make(chan sseMessage, 32)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		scanner := bufio.NewScanner(resp.Body)
		var curEvent string
		var dataLines []string
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				if curEvent != "" || len(dataLines) > 0 {
					ch <- sseMessage{Event: curEvent, Data: strings.Join(dataLines, "\n")}
					curEvent = ""
					dataLines = nil
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue
			}
			if strings.HasPrefix(line, "event:") {
				curEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
	}()

	return ch, cancel
}

func waitForSSEEvent(t *testing.T, ch <-chan sseMessage, wantEvent string, timeout time.Duration) sseMessage {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case msg, ok := <-ch:
			if !ok {
				t.Fatalf("SSE stream closed before receiving event %q", wantEvent)
			}
			if msg.Event == wantEvent {
				return msg
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for SSE event %q", wantEvent)
		}
	}
}

func makeValidPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 0xDE, G: 0xA5, B: 0xB8, A: 0xFF})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestNexxaE2EStartupFlagsAndZeroModes(t *testing.T) {
	binPath := resolveBinaryPath(t)

	// 1. Negative storage or thumbnail limits MUST abort startup with non-zero exit code.
	for _, tc := range []struct {
		name string
		flag string
		val  string
	}{
		{"negative max-storage-gb", "--max-storage-gb", "-1"},
		{"negative max-thumbnail-mb", "--max-thumbnail-mb", "-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(binPath, "--data-dir", filepath.Join(t.TempDir(), "data"), tc.flag, tc.val)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("expected non-zero exit for %s %s, got success; output:\n%s", tc.flag, tc.val, string(out))
			}
		})
	}

	// 2. Zero storage & thumbnail limits MUST boot cleanly, disable uploads with 507, and disable thumbnails.
	baseURL, token, client := startBootstrappedNexxa(t, binPath, "--max-storage-gb", "0", "--max-thumbnail-mb", "0")

	var stats struct {
		Files struct {
			MaxBytes        int64 `json:"max_bytes"`
			UploadsDisabled bool  `json:"uploads_disabled"`
		} `json:"files"`
		Thumbnails struct {
			MaxBytes int64 `json:"max_bytes"`
			Disabled bool  `json:"disabled"`
		} `json:"thumbnails"`
	}
	if st := doHTTPJSON(t, client, http.MethodGet, baseURL+"/api/v1/storage/stats", nil, token, &stats); st != http.StatusOK {
		t.Fatalf("GET /storage/stats status = %d, want 200", st)
	}
	if !stats.Files.UploadsDisabled || stats.Files.MaxBytes != 0 {
		t.Errorf("expected uploads_disabled=true & max_bytes=0, got %+v", stats.Files)
	}
	if !stats.Thumbnails.Disabled || stats.Thumbnails.MaxBytes != 0 {
		t.Errorf("expected thumbnails disabled=true & max_bytes=0, got %+v", stats.Thumbnails)
	}

	var errEnv struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	stUp := doMultipartHTTP(t, client, baseURL+"/api/v1/files/upload", token, "", "blocked.txt", []byte("blocked"), &errEnv)
	if stUp != http.StatusInsufficientStorage || errEnv.Error.Code != "STORAGE_QUOTA_EXCEEDED" {
		t.Fatalf("upload with max-storage-gb=0 = (status=%d, code=%q), want (507, STORAGE_QUOTA_EXCEEDED)", stUp, errEnv.Error.Code)
	}

	errEnv.Error.Code = ""
	stTxt := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/files/text", map[string]any{
		"name":    "blocked.txt",
		"content": "hello",
	}, token, &errEnv)
	if stTxt != http.StatusInsufficientStorage || errEnv.Error.Code != "STORAGE_QUOTA_EXCEEDED" {
		t.Fatalf("create text with max-storage-gb=0 = (status=%d, code=%q), want (507, STORAGE_QUOTA_EXCEEDED)", stTxt, errEnv.Error.Code)
	}
}

func TestNexxaE2EQuotasThumbnailsRealtimeTrashPreviewAndZip(t *testing.T) {
	binPath := resolveBinaryPath(t)
	baseURL, token, client := startBootstrappedNexxa(
		t, binPath,
		"--default-locale", "es_DO",
		"--trash-retention-days", "21",
		"--max-storage-gb", "1",
		"--max-thumbnail-mb", "16",
	)

	pngBytes := makeValidPNG(t, 48, 48)

	// =========================================================================
	// 1. Concurrent same-name uploads -> atomic auto-rename
	// =========================================================================
	const parallelUploads = 4
	var wg sync.WaitGroup
	namesCh := make(chan string, parallelUploads)
	idsCh := make(chan string, parallelUploads)
	errCh := make(chan error, parallelUploads)

	for i := 0; i < parallelUploads; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload := makeValidPNG(t, 40+idx, 40+idx)
			var uploaded struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}
			st := doMultipartHTTP(t, client, baseURL+"/api/v1/files/upload", token, "", "foto.png", payload, &uploaded)
			if st != http.StatusCreated {
				errCh <- fmt.Errorf("upload %d returned status %d", idx, st)
				return
			}
			namesCh <- uploaded.Name
			idsCh <- uploaded.ID
		}(i)
	}
	wg.Wait()
	close(namesCh)
	close(idsCh)
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}
	var uploadedNames []string
	for n := range namesCh {
		uploadedNames = append(uploadedNames, n)
	}
	sort.Strings(uploadedNames)
	wantNames := []string{"foto (1).png", "foto (2).png", "foto (3).png", "foto.png"}
	if strings.Join(uploadedNames, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("concurrent auto-rename names = %v, want %v", uploadedNames, wantNames)
	}
	firstImageID := <-idsCh

	// =========================================================================
	// 2. Storage stats breakdown
	// =========================================================================
	var stats struct {
		Files struct {
			UsedBytes int64 `json:"used_bytes"`
			MaxBytes  int64 `json:"max_bytes"`
		} `json:"files"`
		Thumbnails struct {
			UsedBytes int64 `json:"used_bytes"`
			MaxBytes  int64 `json:"max_bytes"`
		} `json:"thumbnails"`
		Categories struct {
			ImagesBytes int64 `json:"images_bytes"`
			VideosBytes int64 `json:"videos_bytes"`
			TextBytes   int64 `json:"text_bytes"`
			OtherBytes  int64 `json:"other_bytes"`
		} `json:"categories"`
	}
	if st := doHTTPJSON(t, client, http.MethodGet, baseURL+"/api/v1/storage/stats", nil, token, &stats); st != http.StatusOK {
		t.Fatalf("GET /storage/stats status = %d", st)
	}
	sumCats := stats.Categories.ImagesBytes + stats.Categories.VideosBytes + stats.Categories.TextBytes + stats.Categories.OtherBytes
	if stats.Files.UsedBytes <= 0 || stats.Categories.ImagesBytes <= 0 || sumCats != stats.Files.UsedBytes {
		t.Fatalf("unexpected storage stats breakdown: %+v", stats)
	}
	if stats.Files.MaxBytes != 1<<30 || stats.Thumbnails.MaxBytes != 16<<20 {
		t.Fatalf("unexpected configured limits in stats: %+v", stats)
	}

	// =========================================================================
	// 3. Thumbnails lifecycle (PNG + text, persist in Trash, delete on purge, manual clear)
	// =========================================================================
	var txtFile struct {
		ID string `json:"id"`
	}
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/files/text", map[string]any{
		"name":    "notas_e2e.txt",
		"content": "Contenido E2E para miniatura y vista previa en papelera",
	}, token, &txtFile); st != http.StatusCreated {
		t.Fatalf("create text file status = %d", st)
	}

	pollThumbStatus := func(fileID string, wantStatus int) string {
		deadline := time.Now().Add(4 * time.Second)
		var lastStatus int
		var lastCT string
		for time.Now().Before(deadline) {
			req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/files/"+fileID+"/thumbnail", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := client.Do(req)
			if err == nil {
				lastStatus = resp.StatusCode
				lastCT = resp.Header.Get("Content-Type")
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				if lastStatus == wantStatus {
					return lastCT
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("GET /files/%s/thumbnail stayed at status %d, want %d", fileID, lastStatus, wantStatus)
		return ""
	}

	if ct := pollThumbStatus(firstImageID, http.StatusOK); !strings.HasPrefix(ct, "image/") {
		t.Errorf("image thumbnail content-type = %q, want image/*", ct)
	}
	if ct := pollThumbStatus(txtFile.ID, http.StatusOK); ct != "image/svg+xml" {
		t.Errorf("text thumbnail content-type = %q, want image/svg+xml", ct)
	}

	// Move image & text file to Trash -> thumbnail persists AND Trash preview/content work read-only
	if st := doHTTPJSON(t, client, http.MethodDelete, baseURL+"/api/v1/files/"+firstImageID, nil, token, nil); st != http.StatusNoContent {
		t.Fatalf("trash image status = %d", st)
	}
	if st := doHTTPJSON(t, client, http.MethodDelete, baseURL+"/api/v1/files/"+txtFile.ID, nil, token, nil); st != http.StatusNoContent {
		t.Fatalf("trash text status = %d", st)
	}

	pollThumbStatus(firstImageID, http.StatusOK)

	// GET /trash/files/{id}/preview -> 200 with sandbox CSP & nosniff
	tpReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/trash/files/"+firstImageID+"/preview", nil)
	tpReq.Header.Set("Authorization", "Bearer "+token)
	tpResp, err := client.Do(tpReq)
	if err != nil {
		t.Fatalf("GET /trash/files/{id}/preview error: %v", err)
	}
	_, _ = io.Copy(io.Discard, tpResp.Body)
	_ = tpResp.Body.Close()
	if tpResp.StatusCode != http.StatusOK || tpResp.Header.Get("Content-Security-Policy") != "sandbox; frame-ancestors 'self'" || tpResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("trash preview headers/status unexpected: status=%d csp=%q nosniff=%q",
			tpResp.StatusCode, tpResp.Header.Get("Content-Security-Policy"), tpResp.Header.Get("X-Content-Type-Options"))
	}

	// GET /trash/files/{id}/content -> 200 read_only=true
	var trashContent struct {
		Content  string `json:"content"`
		ReadOnly bool   `json:"read_only"`
	}
	if st := doHTTPJSON(t, client, http.MethodGet, baseURL+"/api/v1/trash/files/"+txtFile.ID+"/content", nil, token, &trashContent); st != http.StatusOK || !trashContent.ReadOnly || !strings.Contains(trashContent.Content, "papelera") {
		t.Fatalf("trash text content unexpected: status=%d resp=%+v", st, trashContent)
	}

	// Permanently purge trashed image -> thumbnail deleted (404)
	if st := doHTTPJSON(t, client, http.MethodDelete, baseURL+"/api/v1/trash/file/"+firstImageID, nil, token, nil); st != http.StatusNoContent {
		t.Fatalf("purge trashed image status = %d", st)
	}
	pollThumbStatus(firstImageID, http.StatusNotFound)

	// Clear all thumbnails via DELETE /api/v1/storage/thumbnails
	var clearedStats struct {
		Thumbnails struct {
			UsedBytes int64 `json:"used_bytes"`
		} `json:"thumbnails"`
	}
	if st := doHTTPJSON(t, client, http.MethodDelete, baseURL+"/api/v1/storage/thumbnails", nil, token, &clearedStats); st != http.StatusOK || clearedStats.Thumbnails.UsedBytes != 0 {
		t.Fatalf("DELETE /storage/thumbnails unexpected: status=%d stats=%+v", st, clearedStats)
	}

	// =========================================================================
	// 4. User Preferences + Live SSE (/api/v1/events)
	// =========================================================================
	userEvents, closeUserEvents := openSSEStream(t, baseURL+"/api/v1/events", token)
	defer closeUserEvents()
	waitForSSEEvent(t, userEvents, "connected", 3*time.Second)

	if st := doHTTPJSON(t, client, http.MethodPatch, baseURL+"/api/v1/account/preferences", map[string]any{
		"theme_color":          "mint",
		"theme_mode":           "dark",
		"locale":               "en_US",
		"time_format":          "24h",
		"timezone_offset_min":  -240,
		"trash_retention_days": 14,
	}, token, nil); st != http.StatusOK {
		t.Fatalf("PATCH /account/preferences status = %d", st)
	}

	prefEvt := waitForSSEEvent(t, userEvents, "preferences.updated", 3*time.Second)
	if !strings.Contains(prefEvt.Data, `"locale":"en_US"`) || !strings.Contains(prefEvt.Data, `"time_format":"24h"`) {
		t.Errorf("preferences.updated SSE payload missing fields: %s", prefEvt.Data)
	}

	var me struct {
		Locale             string `json:"locale"`
		TimeFormat         string `json:"time_format"`
		TimezoneOffsetMin  int    `json:"timezone_offset_min"`
		TrashRetentionDays int    `json:"trash_retention_days"`
		Defaults           struct {
			DefaultLocale             string `json:"default_locale"`
			DefaultTrashRetentionDays int    `json:"default_trash_retention_days"`
		} `json:"defaults"`
	}
	if st := doHTTPJSON(t, client, http.MethodGet, baseURL+"/api/v1/auth/me", nil, token, &me); st != http.StatusOK {
		t.Fatalf("GET /auth/me status = %d", st)
	}
	if me.Locale != "en_US" || me.TimeFormat != "24h" || me.TimezoneOffsetMin != -240 || me.TrashRetentionDays != 14 {
		t.Errorf("unexpected /auth/me preferences: %+v", me)
	}
	if me.Defaults.DefaultLocale != "es_DO" || me.Defaults.DefaultTrashRetentionDays != 21 {
		t.Errorf("unexpected /auth/me defaults: %+v", me.Defaults)
	}

	// =========================================================================
	// 5. Hard-deleted Share Link + Public Share SSE (theme.updated + share.revoked)
	// =========================================================================
	var shareTarget struct {
		ID string `json:"id"`
	}
	if st := doMultipartHTTP(t, client, baseURL+"/api/v1/files/upload", token, "", "shared.png", pngBytes, &shareTarget); st != http.StatusCreated {
		t.Fatalf("upload share target status = %d", st)
	}

	var share struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if st := doHTTPJSON(t, client, http.MethodPost, baseURL+"/api/v1/shares", map[string]any{
		"target_type": "file",
		"target_id":   shareTarget.ID,
	}, token, &share); st != http.StatusCreated {
		t.Fatalf("create share status = %d", st)
	}

	pubEvents, closePubEvents := openSSEStream(t, baseURL+"/api/v1/public/shares/"+share.Token+"/events", "")
	defer closePubEvents()
	waitForSSEEvent(t, pubEvents, "connected", 3*time.Second)

	// Change owner theme -> public share SSE receives theme.updated
	if st := doHTTPJSON(t, client, http.MethodPatch, baseURL+"/api/v1/account/preferences", map[string]any{
		"theme_color": "sky",
		"theme_mode":  "light",
	}, token, nil); st != http.StatusOK {
		t.Fatalf("update theme for share SSE status = %d", st)
	}
	themeEvt := waitForSSEEvent(t, pubEvents, "theme.updated", 3*time.Second)
	if !strings.Contains(themeEvt.Data, `"theme_color":"sky"`) {
		t.Errorf("theme.updated payload unexpected: %s", themeEvt.Data)
	}

	// Revoke share -> public share SSE receives share.revoked AND share is hard-deleted from GET /shares
	if st := doHTTPJSON(t, client, http.MethodDelete, baseURL+"/api/v1/shares/"+share.ID, nil, token, nil); st != http.StatusNoContent {
		t.Fatalf("revoke share status = %d", st)
	}
	waitForSSEEvent(t, pubEvents, "share.revoked", 3*time.Second)

	var sharesList struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if st := doHTTPJSON(t, client, http.MethodGet, baseURL+"/api/v1/shares", nil, token, &sharesList); st != http.StatusOK {
		t.Fatalf("GET /shares status = %d", st)
	}
	for _, it := range sharesList.Items {
		if it.ID == share.ID {
			t.Fatalf("revoked share %s must be hard-deleted from GET /shares", share.ID)
		}
	}

	// =========================================================================
	// 6. ZIP archive listing endpoint + unsupported /preview error code
	// =========================================================================
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	_, _ = zw.Create("folder/")
	zf1, _ := zw.Create("folder/hello.txt")
	_, _ = zf1.Write([]byte("hola zip"))
	zf2, _ := zw.Create("root.md")
	_, _ = zf2.Write([]byte("# Nexxa"))
	_ = zw.Close()

	var zipFile struct {
		ID string `json:"id"`
	}
	if st := doMultipartHTTP(t, client, baseURL+"/api/v1/files/upload", token, "", "archive.zip", zipBuf.Bytes(), &zipFile); st != http.StatusCreated {
		t.Fatalf("upload zip status = %d", st)
	}

	var zipListing struct {
		Entries []struct {
			Name      string `json:"name"`
			SizeBytes int64  `json:"size_bytes"`
			IsDir     bool   `json:"is_dir"`
		} `json:"entries"`
		Truncated    bool `json:"truncated"`
		TotalEntries int  `json:"total_entries"`
	}
	if st := doHTTPJSON(t, client, http.MethodGet, baseURL+"/api/v1/files/"+zipFile.ID+"/zip-entries", nil, token, &zipListing); st != http.StatusOK {
		t.Fatalf("GET /zip-entries status = %d", st)
	}
	if zipListing.TotalEntries != 3 || zipListing.Truncated || len(zipListing.Entries) != 3 {
		t.Fatalf("unexpected zip entries: %+v", zipListing)
	}

	var pvErr struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if st := doHTTPJSON(t, client, http.MethodGet, baseURL+"/api/v1/files/"+zipFile.ID+"/preview", nil, token, &pvErr); st != http.StatusUnsupportedMediaType || pvErr.Error.Code != "PREVIEW_NOT_SUPPORTED" {
		t.Fatalf("GET /preview on zip = (status=%d, code=%q), want (415, PREVIEW_NOT_SUPPORTED)", st, pvErr.Error.Code)
	}
}

func doHTTPJSON(t *testing.T, client *http.Client, method, endpoint string, body any, bearer string, out any) int {
	t.Helper()
	var r io.Reader
	if body != nil {
		var buf bytes.Buffer
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode request body: %v", err)
		}
		r = &buf
	}
	req, err := http.NewRequest(method, endpoint, r)
	if err != nil {
		t.Fatalf("NewRequest %s %s: %v", method, endpoint, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("HTTP %s %s failed: %v", method, endpoint, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, out)
	}
	return resp.StatusCode
}

func doMultipartHTTP(t *testing.T, client *http.Client, endpoint, bearer, folderID, filename string, data []byte, out any) int {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if folderID != "" {
		_ = w.WriteField("folder_id", folderID)
	}
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write(data)
	_ = w.Close()

	req, err := http.NewRequest(http.MethodPost, endpoint, &buf)
	if err != nil {
		t.Fatalf("NewRequest upload: %v", err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, out)
	}
	return resp.StatusCode
}
