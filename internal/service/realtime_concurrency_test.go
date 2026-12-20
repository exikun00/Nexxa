package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
)

func TestConcurrentSameNameUploadsAutoRenameWithout409(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	hub := NewEventHub()
	defer hub.Close()
	env.files.SetEventHub(hub)

	evCh, unsub := hub.SubscribeUser(env.ownerID, "sess-1", "fam-1")
	defer unsub()

	const n = 10
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		names []string
		errs  []error
	)

	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload := fmt.Sprintf("imagen-concurrente-%d", idx)
			f, err := env.files.UploadFile(ctx, env.ownerID, nil, "foto.jpg", strings.NewReader(payload))
			mu.Lock()
			if err != nil {
				errs = append(errs, err)
			} else {
				names = append(names, f.Name)
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()

	if len(errs) > 0 {
		t.Fatalf("expected 0 errors across %d concurrent same-name uploads, got: %v", n, errs)
	}
	if len(names) != n {
		t.Fatalf("uploaded count = %d, want %d", len(names), n)
	}

	sort.Strings(names)
	want := []string{
		"foto (1).jpg", "foto (2).jpg", "foto (3).jpg",
		"foto (4).jpg", "foto (5).jpg", "foto (6).jpg",
		"foto (7).jpg", "foto (8).jpg", "foto (9).jpg",
		"foto.jpg",
	}
	sort.Strings(want)
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("names = %v, want %v", names, want)
		}
	}

	// Verify file.created SSE events were broadcast for all 10 uploads.
	createdEvents := 0
	for {
		select {
		case ev := <-evCh:
			if ev.Type == "file.created" {
				createdEvents++
			}
		default:
			goto doneDrain
		}
	}
doneDrain:
	if createdEvents != n {
		t.Errorf("file.created SSE events = %d, want %d", createdEvents, n)
	}
}

func TestFileRenameExtensionRecalculatesMetadataAndTrashSubtreeGuard(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	// 1. Rename .txt -> .png recalculates mime_type, is_plain_text=false, is_previewable=true.
	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "archivo.txt", "hola mundo buscable")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}
	if !doc.IsPlainText || doc.Version != 1 {
		t.Fatalf("unexpected initial doc: plain=%v ver=%d", doc.IsPlainText, doc.Version)
	}

	pngName := "archivo.png"
	renamed, err := env.files.UpdateFile(ctx, env.ownerID, doc.ID, UpdateFileInput{Name: &pngName})
	if err != nil {
		t.Fatalf("UpdateFile rename to .png: %v", err)
	}
	if renamed.IsPlainText || renamed.MimeType != "image/png" || !renamed.IsPreviewable || renamed.Version != 2 {
		t.Fatalf("unexpected metadata after .png rename: plain=%v mime=%q preview=%v ver=%d",
			renamed.IsPlainText, renamed.MimeType, renamed.IsPreviewable, renamed.Version)
	}

	// Rename back to .txt restores is_plain_text=true and re-indexes text body.
	txtName := "archivo.txt"
	renamedBack, err := env.files.UpdateFile(ctx, env.ownerID, doc.ID, UpdateFileInput{Name: &txtName})
	if err != nil {
		t.Fatalf("UpdateFile rename back to .txt: %v", err)
	}
	if !renamedBack.IsPlainText || renamedBack.Version != 3 {
		t.Fatalf("expected plain text restored with ver=3, got plain=%v ver=%d", renamedBack.IsPlainText, renamedBack.Version)
	}

	// 2. Trash subtree guard: child file/subfolder inside a trashed folder cannot be independently restored or purged.
	parent, err := env.files.CreateFolder(ctx, env.ownerID, "Padre", nil)
	if err != nil {
		t.Fatalf("CreateFolder parent: %v", err)
	}
	childFolder, err := env.files.CreateFolder(ctx, env.ownerID, "Hijo", &parent.ID)
	if err != nil {
		t.Fatalf("CreateFolder child: %v", err)
	}
	childFile, err := env.files.CreateTextFile(ctx, env.ownerID, &parent.ID, "interno.txt", "hijo")
	if err != nil {
		t.Fatalf("CreateTextFile child: %v", err)
	}
	if err := env.files.DeleteFolder(ctx, env.ownerID, parent.ID); err != nil {
		t.Fatalf("DeleteFolder parent: %v", err)
	}

	var appErr *domain.AppError
	if err := env.trash.Restore(ctx, env.ownerID, "file", childFile.ID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 restoring child file inside trashed folder, got: %v", err)
	}
	if err := env.trash.Restore(ctx, env.ownerID, "folder", childFolder.ID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 restoring child folder inside trashed folder, got: %v", err)
	}
	if err := env.trash.PurgeItem(ctx, env.ownerID, "file", childFile.ID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 purging child file inside trashed folder, got: %v", err)
	}
	if err := env.trash.PurgeItem(ctx, env.ownerID, "folder", childFolder.ID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 purging child folder inside trashed folder, got: %v", err)
	}

	// Restoring the top-level trashed parent folder succeeds and brings back children.
	if err := env.trash.Restore(ctx, env.ownerID, "folder", parent.ID); err != nil {
		t.Fatalf("Restore parent folder failed: %v", err)
	}
	if _, err := env.files.GetFile(ctx, env.ownerID, childFile.ID); err != nil {
		t.Fatalf("childFile should be active after parent restore: %v", err)
	}
}

func TestNoteOptimisticVersionLockingSkipFTSOnPinAndLargeNotePerf(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	noteRepo := repository.NewNoteRepository(env.db)
	searchRepo := repository.NewSearchRepository(env.db)
	noteSvc := NewNoteService(noteRepo)
	noteSvc.SetMaxContentBytes(10 * 1024 * 1024) // 10 MiB

	hub := NewEventHub()
	defer hub.Close()
	noteSvc.SetEventHub(hub)

	// 1. Optimistic locking with integer version.
	created, err := noteSvc.Create(WithOriginSessionID(ctx, "sess-A"), env.ownerID, CreateNoteInput{
		Title:   "Plan",
		Content: "Borrador inicial",
		Tags:    []string{"prod"},
	})
	if err != nil {
		t.Fatalf("Create note: %v", err)
	}
	if created.Version != 1 {
		t.Fatalf("initial note version = %d, want 1", created.Version)
	}

	var ftsRowIDBefore int64
	if err := env.db.Reader().QueryRowContext(ctx, `SELECT fts_rowid FROM search_index_map WHERE entity_id = ?`, created.ID).Scan(&ftsRowIDBefore); err != nil {
		t.Fatalf("lookup search_index_map before pin: %v", err)
	}

	// Toggling ONLY is_pinned must NOT overwrite content and must NOT re-index FTS5 (same fts_rowid).
	pinned := true
	v1 := 1
	afterPin, err := noteSvc.Update(ctx, env.ownerID, created.ID, UpdateNoteInput{
		IsPinned:        &pinned,
		ExpectedVersion: &v1,
	})
	if err != nil {
		t.Fatalf("Update is_pinned: %v", err)
	}
	if !afterPin.IsPinned || afterPin.Content != "Borrador inicial" || afterPin.Version != 2 {
		t.Fatalf("unexpected note after pin: pinned=%v content=%q ver=%d", afterPin.IsPinned, afterPin.Content, afterPin.Version)
	}
	var ftsRowIDAfter int64
	if err := env.db.Reader().QueryRowContext(ctx, `SELECT fts_rowid FROM search_index_map WHERE entity_id = ?`, created.ID).Scan(&ftsRowIDAfter); err != nil {
		t.Fatalf("lookup search_index_map after pin: %v", err)
	}
	if ftsRowIDAfter != ftsRowIDBefore {
		t.Errorf("FTS5 rowid changed on pin-only update (%d -> %d); expected FTS5 re-index to be skipped", ftsRowIDBefore, ftsRowIDAfter)
	}

	// Stale expected_version=1 must fail with 409 CONFLICT_MODIFIED and include current_version=2.
	staleContent := "Sobrescritura obsoleta"
	_, err = noteSvc.Update(ctx, env.ownerID, created.ID, UpdateNoteInput{
		Content:         &staleContent,
		ExpectedVersion: &v1,
	})
	var appErr *domain.AppError
	if !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusConflict || appErr.Code != domain.ErrCodeConflictModified {
		t.Fatalf("expected 409 CONFLICT_MODIFIED on stale expected_version, got: %v", err)
	}
	if gotVer, ok := appErr.Details["current_version"].(int); !ok || gotVer != 2 {
		t.Fatalf("conflict details current_version = %v, want 2", appErr.Details)
	}

	// 2. Large 6 MiB note performance: Create, List (without loading content), Update, Search.
	largeBody := "# Encabezado Principal\n\n" + strings.Repeat("Linea de prueba sobre arquitectura Nexxa sin bloqueos.\n", 110000) + "\nTokenFinalUnico2026\n"
	if len(largeBody) < 5*1024*1024 {
		t.Fatalf("expected largeBody >= 5 MiB, got %d bytes", len(largeBody))
	}

	startCreate := time.Now()
	bigNote, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
		Title:   "Nota Gigante",
		Content: largeBody,
		Tags:    []string{"grande"},
	})
	if err != nil {
		t.Fatalf("Create 6 MiB note failed: %v", err)
	}
	if time.Since(startCreate) > 5*time.Second {
		t.Errorf("Create 6 MiB note took too long: %v", time.Since(startCreate))
	}

	startList := time.Now()
	summaries, total, err := noteSvc.List(ctx, env.ownerID, repository.NoteListFilter{Limit: 20})
	if err != nil {
		t.Fatalf("List notes: %v", err)
	}
	if total != 2 || len(summaries) != 2 {
		t.Fatalf("List total=%d len=%d, want 2", total, len(summaries))
	}
	if time.Since(startList) > 500*time.Millisecond {
		t.Errorf("List with 6 MiB note took %v, expected <500ms using precomputed excerpt", time.Since(startList))
	}
	var foundBig bool
	for _, s := range summaries {
		if s.ID == bigNote.ID {
			foundBig = true
			if !strings.Contains(s.Excerpt, "Encabezado Principal") || len([]rune(s.Excerpt)) > noteExcerptRunes {
				t.Errorf("unexpected bigNote excerpt: len=%d val=%q", len([]rune(s.Excerpt)), s.Excerpt)
			}
		}
	}
	if !foundBig {
		t.Fatalf("bigNote missing from summaries")
	}

	// FTS5 search finds token at end of 6 MiB note cleanly.
	hits, hitTotal, err := searchRepo.Search(ctx, env.ownerID, repository.SearchFilter{
		Query: "TokenFinalUnico2026",
		Scope: "notes",
		Limit: 10,
	})
	if err != nil || hitTotal != 1 || len(hits) != 1 || hits[0].EntityID != bigNote.ID {
		t.Fatalf("search for end-of-large-note token failed: hits=%+v total=%d err=%v", hits, hitTotal, err)
	}
}

func TestEventHubSelectiveFamilyRevocationOverflowAndUserCap(t *testing.T) {
	ctx := context.Background()
	svc, tm := newTestAuthService(t)
	_, tempPass, err := svc.BootstrapAdmin(ctx)
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	// Device A (family A) and Device B (family B).
	devA, err := svc.Login(ctx, LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeWeb, DeviceName: "DevA"})
	if err != nil {
		t.Fatalf("login A: %v", err)
	}
	devB, err := svc.Login(ctx, LoginInput{Username: "admin", Password: tempPass, ClientType: domain.ClientTypeWeb, DeviceName: "DevB"})
	if err != nil {
		t.Fatalf("login B: %v", err)
	}
	claimsA, _ := tm.ParseAccessToken(devA.AccessToken)
	claimsB, _ := tm.ParseAccessToken(devB.AccessToken)
	famA, _ := svc.GetSessionFamilyID(ctx, devA.User.ID, claimsA.SessionID)
	famB, _ := svc.GetSessionFamilyID(ctx, devB.User.ID, claimsB.SessionID)

	// Rotate Device A once so devA.RefreshToken becomes revoked (replaying it triggers family A reuse).
	rotA, err := svc.Refresh(ctx, devA.RefreshToken, "127.0.0.1")
	if err != nil {
		t.Fatalf("rotate A: %v", err)
	}
	claimsRotA, _ := tm.ParseAccessToken(rotA.AccessToken)

	chA, unsubA := svc.EventHub().SubscribeUser(devA.User.ID, claimsRotA.SessionID, famA)
	defer unsubA()
	chB, unsubB := svc.EventHub().SubscribeUser(devB.User.ID, claimsB.SessionID, famB)
	defer unsubB()

	// Advance clock past the multi-tab rotation grace window so replaying old refresh token
	// from Device A triggers token_reuse_detected on family A ONLY.
	pastGrace := time.Now().UTC().Add(RefreshRotationGraceWindow + time.Second)
	svc.nowFn = func() time.Time { return pastGrace }
	if _, err := svc.Refresh(ctx, devA.RefreshToken, "127.0.0.1"); err == nil {
		t.Fatalf("expected token reuse error")
	}

	select {
	case ev := <-chA:
		if ev.Type != "session.revoked" {
			t.Fatalf("Device A expected session.revoked, got %q", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatalf("Device A did not receive session.revoked on family reuse")
	}

	select {
	case ev := <-chB:
		t.Fatalf("unrelated Device B MUST NOT be revoked when Device A's family is compromised, got %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}

	// Verify buffer overflow delivers resync_required without blocking.
	hub := NewEventHub()
	defer hub.Close()
	slowCh, unsubSlow := hub.SubscribeUser("u1", "s1", "f1")
	defer unsubSlow()
	for i := 0; i < userEventBufferSize+10; i++ {
		hub.PublishUser("u1", "file.updated", map[string]int{"i": i})
	}
	foundResync := false
	for {
		select {
		case ev := <-slowCh:
			if ev.Type == "resync_required" {
				foundResync = true
			}
		default:
			goto doneSlow
		}
	}
doneSlow:
	if !foundResync {
		t.Errorf("expected resync_required on slow subscriber buffer overflow")
	}

	// Verify per-user stream cap (16): 17th stream evicts and closes the 1st stream.
	firstCh, unsubFirst := hub.SubscribeUser("u-cap", "s0", "f0")
	defer unsubFirst()
	var unsubs []func()
	for i := 1; i <= maxUserSSEStreams; i++ {
		_, u := hub.SubscribeUser("u-cap", fmt.Sprintf("s%d", i), "f0")
		unsubs = append(unsubs, u)
	}
	defer func() {
		for _, u := range unsubs {
			u()
		}
	}()
	select {
	case ev, open := <-firstCh:
		if !open {
			t.Fatalf("expected stream.evicted event before oldest stream closed")
		}
		if ev.Type != "stream.evicted" {
			t.Fatalf("evicted stream event type = %q, want stream.evicted", ev.Type)
		}
		data, _ := ev.Data.(map[string]string)
		if data["reason"] != "too_many_connections" {
			t.Fatalf("evicted stream reason = %q, want too_many_connections", data["reason"])
		}
	case <-time.After(time.Second):
		t.Fatalf("oldest stream was not evicted on cap overflow")
	}
	select {
	case _, open := <-firstCh:
		if open {
			t.Errorf("expected oldest stream to be closed right after stream.evicted")
		}
	case <-time.After(time.Second):
		t.Fatalf("oldest stream was not closed after stream.evicted")
	}
}

func TestPerUserTrashRetentionOverrideInListAndPurgeExpired(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	userRepo := repository.NewUserRepository(env.db)
	env.trash.SetUserRepository(userRepo)

	// Configure user override: 7 days instead of server default 30 days.
	seven := 7
	if _, err := userRepo.UpdatePreferences(ctx, env.ownerID, repository.UserPreferencesUpdate{
		ThemeColor:         domain.ThemePeriwinkle,
		ThemeMode:          domain.ThemeModeLight,
		TimeFormat:         "24h",
		TimezoneOffsetMin:  -240,
		TrashRetentionDays: &seven,
	}, time.Now().UTC()); err != nil {
		t.Fatalf("UpdatePreferences trash_retention_days: %v", err)
	}

	oldDoc, _ := env.files.UploadFile(ctx, env.ownerID, nil, "viejo.txt", bytes.NewReader([]byte("viejo")))
	recentDoc, _ := env.files.UploadFile(ctx, env.ownerID, nil, "reciente.txt", bytes.NewReader([]byte("reciente")))

	_ = env.files.DeleteFile(ctx, env.ownerID, oldDoc.ID)
	_ = env.files.DeleteFile(ctx, env.ownerID, recentDoc.ID)

	now := time.Now().UTC()
	tenDaysAgo := domain.FormatTime(now.Add(-10 * 24 * time.Hour))
	threeDaysAgo := domain.FormatTime(now.Add(-3 * 24 * time.Hour))
	_, _ = env.db.Writer().ExecContext(ctx, `UPDATE files SET deleted_at = ? WHERE id = ?`, tenDaysAgo, oldDoc.ID)
	_, _ = env.db.Writer().ExecContext(ctx, `UPDATE files SET deleted_at = ? WHERE id = ?`, threeDaysAgo, recentDoc.ID)

	items, err := env.trash.List(ctx, env.ownerID)
	if err != nil || len(items) != 2 {
		t.Fatalf("Trash List = (%d items, %v), want 2", len(items), err)
	}
	for _, it := range items {
		diff := it.PurgeAt.Sub(it.DeletedAt)
		if diff != 7*24*time.Hour {
			t.Errorf("item %s PurgeAt - DeletedAt = %v, want 7d", it.Name, diff)
		}
	}

	deletedBlobs, err := env.trash.PurgeExpired(ctx)
	if err != nil {
		t.Fatalf("PurgeExpired: %v", err)
	}
	if deletedBlobs != 1 {
		t.Errorf("deletedBlobs = %d, want 1 (only 10-day-old file > 7d user retention)", deletedBlobs)
	}

	remaining, err := env.trash.List(ctx, env.ownerID)
	if err != nil || len(remaining) != 1 || remaining[0].ItemID != recentDoc.ID {
		t.Fatalf("expected only recentDoc remaining after PurgeExpired, got: %+v err=%v", remaining, err)
	}
}

func drainEvents(ch <-chan RealtimeEvent) []RealtimeEvent {
	var out []RealtimeEvent
	for {
		select {
		case ev := <-ch:
			out = append(out, ev)
		default:
			return out
		}
	}
}

func TestRestoreFilePreservesThumbnailAndRenameCategoryEmitsStorageUpdated(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	hub := NewEventHub()
	defer hub.Close()
	env.files.SetEventHub(hub)
	env.trash.SetEventHub(hub)

	userCh, unsub := hub.SubscribeUser(env.ownerID, "sess-1", "fam-1")
	defer unsub()

	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "nota.txt", "contenido de prueba")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}
	// Seed a ready thumbnail row for doc.
	now := domain.FormatTime(time.Now().UTC())
	if _, err := env.db.Writer().ExecContext(
		ctx,
		`INSERT INTO file_thumbnails (file_id, status, rel_path, mime_type, size_bytes, width, height, version, updated_at)
		 VALUES (?, 'ready', 'aa/test.svg', 'image/svg+xml', 128, 320, 240, 3, ?)`,
		doc.ID, now,
	); err != nil {
		t.Fatalf("insert file_thumbnails: %v", err)
	}

	// Soft-delete and restore: file.restored SSE item must preserve has_thumbnail=true and thumbnail_version=3.
	if err := env.files.DeleteFile(ctx, env.ownerID, doc.ID); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	_ = drainEvents(userCh)

	if err := env.trash.Restore(ctx, env.ownerID, "file", doc.ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	var restoredItem domain.File
	foundRestored := false
	for _, ev := range drainEvents(userCh) {
		if ev.Type == "file.restored" {
			m, _ := ev.Data.(map[string]any)
			restoredItem, foundRestored = m["item"].(domain.File)
		}
	}
	if !foundRestored {
		t.Fatalf("expected file.restored event with item payload")
	}
	if !restoredItem.HasThumbnail || restoredItem.ThumbnailVersion != 3 {
		t.Fatalf("file.restored item thumbnail = (%v, %d), want (true, 3)", restoredItem.HasThumbnail, restoredItem.ThumbnailVersion)
	}

	// Same-extension rename does not emit storage.updated.
	sameExt := "nota-renombrada.txt"
	if _, err := env.files.UpdateFile(ctx, env.ownerID, doc.ID, UpdateFileInput{Name: &sameExt}); err != nil {
		t.Fatalf("UpdateFile same ext: %v", err)
	}
	for _, ev := range drainEvents(userCh) {
		if ev.Type == "storage.updated" {
			t.Fatalf("did not expect storage.updated on same-extension rename")
		}
	}

	// Cross-category extension rename (.txt -> .bin) emits storage.updated.
	binName := "nota-renombrada.bin"
	if _, err := env.files.UpdateFile(ctx, env.ownerID, doc.ID, UpdateFileInput{Name: &binName}); err != nil {
		t.Fatalf("UpdateFile .bin: %v", err)
	}
	gotStorageUpdated := false
	for _, ev := range drainEvents(userCh) {
		if ev.Type == "storage.updated" {
			gotStorageUpdated = true
		}
	}
	if !gotStorageUpdated {
		t.Fatalf("expected storage.updated on extension rename changing storage category")
	}
}

func TestTrashPurgesPublishShareRevokedAndPurgeExpiredEvents(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	hub := NewEventHub()
	defer hub.Close()
	env.files.SetEventHub(hub)
	env.trash.SetEventHub(hub)

	shareRepo := repository.NewShareRepository(env.db)
	noteRepo := repository.NewNoteRepository(env.db)
	noteSvc := NewNoteService(noteRepo)

	createShare := func(id, tok string, targetType domain.ShareTargetType, targetID string) <-chan RealtimeEvent {
		t.Helper()
		now := time.Now().UTC()
		if err := shareRepo.Create(ctx, domain.ShareLink{
			ID:         id,
			OwnerID:    env.ownerID,
			Token:      tok,
			TargetType: targetType,
			TargetID:   targetID,
			CreatedAt:  now,
			UpdatedAt:  now,
		}); err != nil {
			t.Fatalf("Create share %s: %v", tok, err)
		}
		ch, unsub, err := hub.SubscribePublicShare(tok, env.ownerID, "127.0.0.1")
		if err != nil {
			t.Fatalf("SubscribePublicShare %s: %v", tok, err)
		}
		t.Cleanup(unsub)
		return ch
	}

	expectRevoked := func(ch <-chan RealtimeEvent, label string) {
		t.Helper()
		select {
		case ev := <-ch:
			if ev.Type != "share.revoked" {
				t.Fatalf("%s: got event %q, want share.revoked", label, ev.Type)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s: timed out waiting for share.revoked", label)
		}
	}

	// 1. PurgeFile revokes file share.
	f1, _ := env.files.CreateTextFile(ctx, env.ownerID, nil, "f1.txt", "one")
	chF1 := createShare("sh-f1", "tok-f1", domain.ShareTargetFile, f1.ID)
	_ = env.files.DeleteFile(ctx, env.ownerID, f1.ID)
	if err := env.trash.PurgeItem(ctx, env.ownerID, "file", f1.ID); err != nil {
		t.Fatalf("PurgeItem file: %v", err)
	}
	expectRevoked(chF1, "PurgeFile")

	// 2. PurgeFolder revokes folder share and child file share.
	dir1, _ := env.files.CreateFolder(ctx, env.ownerID, "Dir1", nil)
	child1, _ := env.files.CreateTextFile(ctx, env.ownerID, &dir1.ID, "c1.txt", "child")
	chDir1 := createShare("sh-dir1", "tok-dir1", domain.ShareTargetFolder, dir1.ID)
	chChild1 := createShare("sh-child1", "tok-child1", domain.ShareTargetFile, child1.ID)
	_ = env.files.DeleteFolder(ctx, env.ownerID, dir1.ID)
	if err := env.trash.PurgeItem(ctx, env.ownerID, "folder", dir1.ID); err != nil {
		t.Fatalf("PurgeItem folder: %v", err)
	}
	expectRevoked(chDir1, "PurgeFolder(folder)")
	expectRevoked(chChild1, "PurgeFolder(child file)")

	// 3. EmptyTrash revokes shares for all trashed files/folders.
	f2, _ := env.files.CreateTextFile(ctx, env.ownerID, nil, "f2.txt", "two")
	chF2 := createShare("sh-f2", "tok-f2", domain.ShareTargetFile, f2.ID)
	_ = env.files.DeleteFile(ctx, env.ownerID, f2.ID)
	if err := env.trash.EmptyTrash(ctx, env.ownerID); err != nil {
		t.Fatalf("EmptyTrash: %v", err)
	}
	expectRevoked(chF2, "EmptyTrash")

	// 4. PurgeExpired revokes shares AND emits purged + storage.updated events to affected owner.
	userCh, unsubUser := hub.SubscribeUser(env.ownerID, "sess-exp", "fam-exp")
	defer unsubUser()

	expFile, _ := env.files.CreateTextFile(ctx, env.ownerID, nil, "exp.txt", "expired-file")
	expDir, _ := env.files.CreateFolder(ctx, env.ownerID, "ExpDir", nil)
	expNote, _ := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{Title: "ExpNote", Content: "body"})
	chExpFile := createShare("sh-exp-f", "tok-exp-f", domain.ShareTargetFile, expFile.ID)
	chExpDir := createShare("sh-exp-d", "tok-exp-d", domain.ShareTargetFolder, expDir.ID)

	_ = env.files.DeleteFile(ctx, env.ownerID, expFile.ID)
	_ = env.files.DeleteFolder(ctx, env.ownerID, expDir.ID)
	_ = noteSvc.Delete(ctx, env.ownerID, expNote.ID)

	oldTS := domain.FormatTime(time.Now().UTC().Add(-60 * 24 * time.Hour))
	_, _ = env.db.Writer().ExecContext(ctx, `UPDATE files SET deleted_at = ? WHERE id = ?`, oldTS, expFile.ID)
	_, _ = env.db.Writer().ExecContext(ctx, `UPDATE folders SET deleted_at = ? WHERE id = ?`, oldTS, expDir.ID)
	_, _ = env.db.Writer().ExecContext(ctx, `UPDATE notes SET deleted_at = ? WHERE id = ?`, oldTS, expNote.ID)
	_ = drainEvents(userCh)

	if _, err := env.trash.PurgeExpired(ctx); err != nil {
		t.Fatalf("PurgeExpired: %v", err)
	}
	expectRevoked(chExpFile, "PurgeExpired(file)")
	expectRevoked(chExpDir, "PurgeExpired(folder)")

	gotTypes := make(map[string]bool)
	for _, ev := range drainEvents(userCh) {
		gotTypes[ev.Type] = true
	}
	for _, want := range []string{"file.purged", "folder.purged", "note.purged", "storage.updated"} {
		if !gotTypes[want] {
			t.Errorf("PurgeExpired missing user SSE event %q (got %v)", want, gotTypes)
		}
	}
}

func TestUpdateContentWithIndexPropagatesMalformedTimeError(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "corrupt.txt", "v1")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}
	if _, err := env.db.Writer().ExecContext(ctx, `UPDATE files SET updated_at = 'not-a-timestamp' WHERE id = ?`, doc.ID); err != nil {
		t.Fatalf("corrupt updated_at: %v", err)
	}

	now := time.Now().UTC()
	fileRepo := repository.NewFileRepository(env.db)
	_, _, err = fileRepo.UpdateContentWithIndex(ctx, env.ownerID, doc.ID, doc.BlobID, doc.SizeBytes, doc.SHA256, now, nil, &now, "v2")
	if err == nil {
		t.Fatalf("expected parseDBTime error to propagate for malformed updated_at, got nil")
	}
}
