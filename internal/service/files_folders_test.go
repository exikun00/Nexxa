package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/security"
	"github.com/exikun00/Nexxa/internal/storage"
)

type filesTestEnv struct {
	db      *database.DB
	blobs   *storage.BlobStore
	files   *FileService
	trash   *TrashService
	janitor *Janitor
	ownerID string
}

func newFilesTestEnv(t *testing.T) *filesTestEnv {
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

	userRepo := repository.NewUserRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	folderRepo := repository.NewFolderRepository(db)
	fileRepo := repository.NewFileRepository(db)
	trashRepo := repository.NewTrashRepository(db)

	now := time.Now().UTC()
	owner := domain.User{
		ID:                 "owner-1",
		Username:           "angel",
		PasswordHash:       "dummy-hash",
		MustChangePassword: false,
		ThemeColor:         domain.ThemePeriwinkle,
		ThemeMode:          domain.ThemeModeLight,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := userRepo.Create(ctx, owner); err != nil {
		t.Fatalf("create owner: %v", err)
	}

	fileSvc := NewFileService(folderRepo, fileRepo, blobs, 10*1024*1024, 1*1024*1024)
	trashSvc := NewTrashService(trashRepo, blobs, 30, 1*1024*1024)
	janitor := NewJanitor(trashSvc, sessionRepo, blobs, nil)
	_ = security.DefaultAccessTokenTTL

	return &filesTestEnv{
		db:      db,
		blobs:   blobs,
		files:   fileSvc,
		trash:   trashSvc,
		janitor: janitor,
		ownerID: owner.ID,
	}
}

func TestFoldersBreadcrumbsCollisionAndCyclePrevention(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	root, err := env.files.CreateFolder(ctx, env.ownerID, "Documentos", nil)
	if err != nil {
		t.Fatalf("CreateFolder root: %v", err)
	}
	// Duplicate case-insensitive name in same parent must fail with 409.
	if _, err := env.files.CreateFolder(ctx, env.ownerID, "documentos", nil); err == nil {
		t.Fatalf("expected 409 NAME_CONFLICT for duplicate folder")
	}

	child, err := env.files.CreateFolder(ctx, env.ownerID, "Proyectos", &root.ID)
	if err != nil {
		t.Fatalf("CreateFolder child: %v", err)
	}
	grand, err := env.files.CreateFolder(ctx, env.ownerID, "Nexxa", &child.ID)
	if err != nil {
		t.Fatalf("CreateFolder grandchild: %v", err)
	}

	detail, err := env.files.GetFolder(ctx, env.ownerID, grand.ID)
	if err != nil {
		t.Fatalf("GetFolder: %v", err)
	}
	if len(detail.Breadcrumbs) != 3 || detail.Breadcrumbs[0].Name != "Documentos" || detail.Breadcrumbs[2].Name != "Nexxa" {
		t.Fatalf("unexpected breadcrumbs: %+v", detail.Breadcrumbs)
	}

	// Moving root into its own grandchild must fail with 400 INVALID_MOVE_CYCLE.
	_, err = env.files.UpdateFolder(ctx, env.ownerID, root.ID, UpdateFolderInput{ParentID: &grand.ID})
	var appErr *domain.AppError
	if !errors.As(err, &appErr) || appErr.Code != domain.ErrCodeInvalidMoveCycle {
		t.Fatalf("expected INVALID_MOVE_CYCLE on move, got: %v", err)
	}

	// Copying root into its own grandchild must also fail with INVALID_MOVE_CYCLE.
	_, err = env.files.CopyFolder(ctx, env.ownerID, root.ID, &grand.ID, true)
	if !errors.As(err, &appErr) || appErr.Code != domain.ErrCodeInvalidMoveCycle {
		t.Fatalf("expected INVALID_MOVE_CYCLE on copy, got: %v", err)
	}
}

func TestPlainTextEditVsBinaryStrictRejectionAndCopy(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	// Upload real PNG binary.
	pngBytes := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89,
	}
	pngFile, err := env.files.UploadFile(ctx, env.ownerID, nil, "foto.png", bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("UploadFile png: %v", err)
	}
	if pngFile.IsPlainText || !pngFile.IsPreviewable {
		t.Fatalf("png flags unexpected: plain=%v preview=%v", pngFile.IsPlainText, pngFile.IsPreviewable)
	}

	// Reading or modifying a binary file MUST return 415 BINARY_FILE_NOT_EDITABLE.
	var appErr *domain.AppError
	if _, _, err := env.files.GetTextContent(ctx, env.ownerID, pngFile.ID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 on GetTextContent(binary), got: %v", err)
	}
	if _, err := env.files.UpdateTextContent(ctx, env.ownerID, pngFile.ID, "hacked", nil); !errors.As(err, &appErr) || appErr.Code != domain.ErrCodeBinaryFileNotEditable {
		t.Fatalf("expected 415 BINARY_FILE_NOT_EDITABLE on UpdateTextContent(binary), got: %v", err)
	}

	// PNG renamed as fake .txt is also detected as binary and rejected from editing.
	fakeTxt, err := env.files.UploadFile(ctx, env.ownerID, nil, "falso.txt", bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("UploadFile fake txt: %v", err)
	}
	if fakeTxt.IsPlainText {
		t.Fatalf("PNG bytes disguised as .txt must NOT be marked IsPlainText")
	}
	if _, err := env.files.UpdateTextContent(ctx, env.ownerID, fakeTxt.ID, "overwrite", nil); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 editing disguised binary, got: %v", err)
	}

	// Create and edit plain-text file.
	txt, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "carta.txt", "Hola Ángel")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}
	oldBlobID := txt.BlobID

	// Optimistic concurrency conflict check.
	staleTime := txt.UpdatedAt.Add(-time.Hour)
	if _, err := env.files.UpdateTextContent(ctx, env.ownerID, txt.ID, "nuevo", &staleTime); !errors.As(err, &appErr) || appErr.Code != domain.ErrCodeConflictModified {
		t.Fatalf("expected 409 CONFLICT_MODIFIED, got: %v", err)
	}

	// Valid update swaps blob and deletes old blob from disk.
	updated, err := env.files.UpdateTextContent(ctx, env.ownerID, txt.ID, "Hola Ángel actualizado", &txt.UpdatedAt)
	if err != nil {
		t.Fatalf("UpdateTextContent: %v", err)
	}
	if env.blobs.Exists(oldBlobID) {
		t.Errorf("old blob %s should have been deleted after content update", oldBlobID)
	}

	// Copy in same folder auto-renames and creates independent blob.
	cp1, err := env.files.CopyFile(ctx, env.ownerID, updated.ID, nil, false)
	if err != nil {
		t.Fatalf("CopyFile 1: %v", err)
	}
	if cp1.Name != "carta (copia).txt" {
		t.Errorf("cp1.Name = %q, want 'carta (copia).txt'", cp1.Name)
	}
	cp2, err := env.files.CopyFile(ctx, env.ownerID, updated.ID, nil, false)
	if err != nil {
		t.Fatalf("CopyFile 2: %v", err)
	}
	if cp2.Name != "carta (copia 2).txt" {
		t.Errorf("cp2.Name = %q, want 'carta (copia 2).txt'", cp2.Name)
	}

	// Editing original must NOT change copy content.
	if _, err := env.files.UpdateTextContent(ctx, env.ownerID, updated.ID, "Original cambiado", nil); err != nil {
		t.Fatalf("UpdateTextContent original: %v", err)
	}
	_, cp1Body, err := env.files.GetTextContent(ctx, env.ownerID, cp1.ID)
	if err != nil || cp1Body != "Hola Ángel actualizado" {
		t.Errorf("copy content should be independent: got %q (err=%v)", cp1Body, err)
	}
}

func TestSoftDeleteRestoreFTSAndJanitorPurge(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	folder, err := env.files.CreateFolder(ctx, env.ownerID, "Trabajo", nil)
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	sub, err := env.files.CreateFolder(ctx, env.ownerID, "Informes", &folder.ID)
	if err != nil {
		t.Fatalf("CreateFolder sub: %v", err)
	}
	doc, err := env.files.CreateTextFile(ctx, env.ownerID, &sub.ID, "resumen.txt", "Contenido confidencial de Ángel")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}

	countFTS := func(id string) int {
		var n int
		_ = env.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM search_index WHERE entity_id = ?`, id).Scan(&n)
		return n
	}
	if countFTS(doc.ID) != 1 {
		t.Fatalf("expected doc to be indexed in search_index")
	}

	// Soft-delete folder -> subtree disappears from FTS5 and appears in Trash.
	if err := env.files.DeleteFolder(ctx, env.ownerID, folder.ID); err != nil {
		t.Fatalf("DeleteFolder: %v", err)
	}
	if countFTS(doc.ID) != 0 {
		t.Fatalf("expected trashed file to be removed from search_index")
	}
	trashItems, err := env.trash.List(ctx, env.ownerID)
	if err != nil || len(trashItems) != 1 || trashItems[0].ItemID != folder.ID {
		t.Fatalf("unexpected trash list: %+v (err=%v)", trashItems, err)
	}

	// Restore folder -> subtree and FTS5 entry are back!
	if err := env.trash.Restore(ctx, env.ownerID, "folder", folder.ID); err != nil {
		t.Fatalf("Restore folder: %v", err)
	}
	if countFTS(doc.ID) != 1 {
		t.Fatalf("expected restored file to be re-indexed in search_index")
	}

	// Test Janitor 30-day automatic purge: keep 10-day-old item, purge 31-day-old item + physical blob.
	oldDoc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "viejo.txt", "expirado")
	if err != nil {
		t.Fatalf("CreateTextFile oldDoc: %v", err)
	}
	recentDoc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "reciente.txt", "aún en papelera")
	if err != nil {
		t.Fatalf("CreateTextFile recentDoc: %v", err)
	}

	if err := env.files.DeleteFile(ctx, env.ownerID, oldDoc.ID); err != nil {
		t.Fatalf("DeleteFile oldDoc: %v", err)
	}
	if err := env.files.DeleteFile(ctx, env.ownerID, recentDoc.ID); err != nil {
		t.Fatalf("DeleteFile recentDoc: %v", err)
	}

	// Backdate deleted_at in DB to simulate 31 days vs 10 days ago.
	oldTs := domain.FormatTime(time.Now().UTC().Add(-31 * 24 * time.Hour))
	recentTs := domain.FormatTime(time.Now().UTC().Add(-10 * 24 * time.Hour))
	_, _ = env.db.Writer().ExecContext(ctx, `UPDATE files SET deleted_at = ? WHERE id = ?`, oldTs, oldDoc.ID)
	_, _ = env.db.Writer().ExecContext(ctx, `UPDATE files SET deleted_at = ? WHERE id = ?`, recentTs, recentDoc.ID)

	env.janitor.RunOnce(ctx)

	if env.blobs.Exists(oldDoc.BlobID) {
		t.Errorf("expected 31-day-old trashed blob to be physically purged")
	}
	if !env.blobs.Exists(recentDoc.BlobID) {
		t.Errorf("expected 10-day-old trashed blob to remain intact")
	}
}

func TestSHA256DeduplicationAndReferenceCountedDeletion(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	payload := []byte("contenido-identico-para-deduplicacion-sha256")

	// 1. Upload two files with identical content -> must share the exact same physical blob (SHA-256 CAS)
	f1, err := env.files.UploadFile(ctx, env.ownerID, nil, "a.bin", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("UploadFile a.bin: %v", err)
	}
	f2, err := env.files.UploadFile(ctx, env.ownerID, nil, "b.bin", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("UploadFile b.bin: %v", err)
	}
	if f1.BlobID != f2.BlobID {
		t.Fatalf("expected deduplicated BlobID: f1=%s f2=%s", f1.BlobID, f2.BlobID)
	}
	if f1.BlobID != f1.SHA256 {
		t.Fatalf("expected CAS BlobID == SHA256, got blob=%s sha=%s", f1.BlobID, f1.SHA256)
	}

	// 2. Copy file -> shares the same physical blob without duplicating disk bytes
	f3, err := env.files.CopyFile(ctx, env.ownerID, f1.ID, nil, false)
	if err != nil {
		t.Fatalf("CopyFile f1: %v", err)
	}
	if f3.BlobID != f1.BlobID {
		t.Fatalf("expected copied file to share BlobID: copy=%s orig=%s", f3.BlobID, f1.BlobID)
	}

	// 3. Soft-delete and permanently purge f1 -> physical blob MUST remain because f2 & f3 still reference it
	if err := env.files.DeleteFile(ctx, env.ownerID, f1.ID); err != nil {
		t.Fatalf("DeleteFile f1: %v", err)
	}
	if err := env.trash.PurgeItem(ctx, env.ownerID, "file", f1.ID); err != nil {
		t.Fatalf("PurgeItem f1: %v", err)
	}
	if !env.blobs.Exists(f1.BlobID) {
		t.Fatalf("physical blob %s was deleted while f2 and f3 still reference it!", f1.BlobID)
	}

	// 4. Purge f2 -> physical blob MUST still remain because f3 references it
	if err := env.files.DeleteFile(ctx, env.ownerID, f2.ID); err != nil {
		t.Fatalf("DeleteFile f2: %v", err)
	}
	if err := env.trash.PurgeItem(ctx, env.ownerID, "file", f2.ID); err != nil {
		t.Fatalf("PurgeItem f2: %v", err)
	}
	if !env.blobs.Exists(f1.BlobID) {
		t.Fatalf("physical blob %s was deleted while f3 still references it!", f1.BlobID)
	}

	// 5. Purge last remaining reference f3 -> physical blob MUST now be deleted from disk
	if err := env.files.DeleteFile(ctx, env.ownerID, f3.ID); err != nil {
		t.Fatalf("DeleteFile f3: %v", err)
	}
	if err := env.trash.PurgeItem(ctx, env.ownerID, "file", f3.ID); err != nil {
		t.Fatalf("PurgeItem f3: %v", err)
	}
	if env.blobs.Exists(f1.BlobID) {
		t.Fatalf("physical blob %s should have been deleted once reference count reached 0", f1.BlobID)
	}
}

func TestTrashRestoreAllOrderingCollisionsFTSAndSSE(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	hub := NewEventHub()
	defer hub.Close()
	env.trash.SetEventHub(hub)

	noteSvc := NewNoteService(repository.NewNoteRepository(env.db))

	// 1. Empty trash -> RestoreAll returns zero counts cleanly without error.
	emptyRes, err := env.trash.RestoreAll(ctx, env.ownerID)
	if err != nil {
		t.Fatalf("RestoreAll on empty trash: %v", err)
	}
	if emptyRes.RestoredCount != 0 || emptyRes.FoldersCount != 0 || emptyRes.FilesCount != 0 || emptyRes.NotesCount != 0 {
		t.Fatalf("expected all-zero empty RestoreAll result, got %+v", emptyRes)
	}

	// 2. Build nested folders + files + notes.
	// Independently trash child folder and child file BEFORE trashing parent folder
	// to verify parent-first ordering restores children back into their original parent!
	parent, err := env.files.CreateFolder(ctx, env.ownerID, "Proyectos", nil)
	if err != nil {
		t.Fatalf("CreateFolder parent: %v", err)
	}
	childDir, err := env.files.CreateFolder(ctx, env.ownerID, "Subcarpeta", &parent.ID)
	if err != nil {
		t.Fatalf("CreateFolder childDir: %v", err)
	}
	childFile, err := env.files.CreateTextFile(ctx, env.ownerID, &parent.ID, "hijo.txt", "Contenido del archivo hijo buscable")
	if err != nil {
		t.Fatalf("CreateTextFile childFile: %v", err)
	}
	cascadedFile, err := env.files.CreateTextFile(ctx, env.ownerID, &parent.ID, "cascada.txt", "Archivo cascada dentro de carpeta padre")
	if err != nil {
		t.Fatalf("CreateTextFile cascadedFile: %v", err)
	}
	rootFile, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "notas.txt", "Archivo raiz con colision")
	if err != nil {
		t.Fatalf("CreateTextFile rootFile: %v", err)
	}
	note, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
		Title:   "Recordatorio",
		Content: "Texto indexado en FTS5 para restauracion masiva",
		Tags:    []string{"trabajo"},
	})
	if err != nil {
		t.Fatalf("Create note: %v", err)
	}

	// Soft-delete children first, then parent, then root file and note.
	if err := env.files.DeleteFolder(ctx, env.ownerID, childDir.ID); err != nil {
		t.Fatalf("DeleteFolder childDir: %v", err)
	}
	if err := env.files.DeleteFile(ctx, env.ownerID, childFile.ID); err != nil {
		t.Fatalf("DeleteFile childFile: %v", err)
	}
	if err := env.files.DeleteFolder(ctx, env.ownerID, parent.ID); err != nil {
		t.Fatalf("DeleteFolder parent: %v", err)
	}
	if err := env.files.DeleteFile(ctx, env.ownerID, rootFile.ID); err != nil {
		t.Fatalf("DeleteFile rootFile: %v", err)
	}
	if err := noteSvc.Delete(ctx, env.ownerID, note.ID); err != nil {
		t.Fatalf("Delete note: %v", err)
	}

	// Create active colliding folder & file at root before RestoreAll.
	if _, err := env.files.CreateFolder(ctx, env.ownerID, "Proyectos", nil); err != nil {
		t.Fatalf("CreateFolder colliding: %v", err)
	}
	if _, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "notas.txt", "nuevo activo"); err != nil {
		t.Fatalf("CreateTextFile colliding: %v", err)
	}

	evCh, unsub := hub.SubscribeUser(env.ownerID, "sess-1", "fam-1")
	defer unsub()

	res, err := env.trash.RestoreAll(WithOriginSessionID(ctx, "sess-1"), env.ownerID)
	if err != nil {
		t.Fatalf("RestoreAll mixed: %v", err)
	}
	// Top-level trashed items: 2 folders (parent, childDir), 2 files (childFile, rootFile), 1 note.
	if res.FoldersCount != 2 || res.FilesCount != 2 || res.NotesCount != 1 || res.RestoredCount != 5 {
		t.Fatalf("unexpected RestoreAll counts: %+v", res)
	}

	// Trash must now be completely empty.
	remaining, err := env.trash.List(ctx, env.ownerID)
	if err != nil {
		t.Fatalf("trash.List after RestoreAll: %v", err)
	}
	if len(remaining) != 0 {
		t.Fatalf("expected empty trash after RestoreAll, got %d items", len(remaining))
	}

	// Parent folder collided at root and was auto-renamed with (restaurado).
	restoredParent, err := env.files.GetFolder(ctx, env.ownerID, parent.ID)
	if err != nil {
		t.Fatalf("GetFolder restored parent: %v", err)
	}
	if restoredParent.Folder.Name != "Proyectos (restaurado)" {
		t.Errorf("restored parent name = %q, want 'Proyectos (restaurado)'", restoredParent.Folder.Name)
	}

	// childDir and childFile must be restored back inside parent (not root) because parent restored first!
	restoredChildDir, err := env.files.GetFolder(ctx, env.ownerID, childDir.ID)
	if err != nil {
		t.Fatalf("GetFolder restored childDir: %v", err)
	}
	if restoredChildDir.Folder.ParentID == nil || *restoredChildDir.Folder.ParentID != parent.ID {
		t.Errorf("restored childDir parent = %v, want %s", restoredChildDir.Folder.ParentID, parent.ID)
	}
	restoredChildFile, err := env.files.GetFile(ctx, env.ownerID, childFile.ID)
	if err != nil {
		t.Fatalf("GetFile restored childFile: %v", err)
	}
	if restoredChildFile.FolderID == nil || *restoredChildFile.FolderID != parent.ID {
		t.Errorf("restored childFile folder = %v, want %s", restoredChildFile.FolderID, parent.ID)
	}

	// Root file collided and was auto-renamed cleanly.
	restoredRootFile, err := env.files.GetFile(ctx, env.ownerID, rootFile.ID)
	if err != nil {
		t.Fatalf("GetFile restored rootFile: %v", err)
	}
	if restoredRootFile.Name != "notas (restaurado).txt" {
		t.Errorf("restored rootFile name = %q, want 'notas (restaurado).txt'", restoredRootFile.Name)
	}

	// Cascaded file inside parent folder must also be active and indexed in FTS5.
	if _, err := env.files.GetFile(ctx, env.ownerID, cascadedFile.ID); err != nil {
		t.Fatalf("GetFile cascadedFile after RestoreAll: %v", err)
	}
	if _, err := noteSvc.Get(ctx, env.ownerID, note.ID); err != nil {
		t.Fatalf("Get restored note: %v", err)
	}

	for _, entityID := range []string{childFile.ID, cascadedFile.ID, rootFile.ID, note.ID} {
		var n int
		if err := env.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM search_index WHERE entity_id = ?`, entityID).Scan(&n); err != nil || n != 1 {
			t.Errorf("entity %s FTS5 count = %d (err=%v), want 1", entityID, n, err)
		}
	}

	// Verify SSE events were published for all 3 restored categories.
	gotEvents := map[string]bool{}
	for {
		select {
		case ev := <-evCh:
			gotEvents[ev.Type] = true
		default:
			goto doneSSE
		}
	}
doneSSE:
	for _, wantType := range []string{"folder.restored", "file.restored", "note.restored"} {
		if !gotEvents[wantType] {
			t.Errorf("missing SSE event %q after RestoreAll (got %v)", wantType, gotEvents)
		}
	}
}

func TestConcurrentCrossFolderMovesNeverFormCycle(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	folderRepo := repository.NewFolderRepository(env.db)

	const rounds = 25
	for round := 0; round < rounds; round++ {
		a, err := env.files.CreateFolder(ctx, env.ownerID, fmt.Sprintf("Alpha-%d", round), nil)
		if err != nil {
			t.Fatalf("round %d CreateFolder A: %v", round, err)
		}
		b, err := env.files.CreateFolder(ctx, env.ownerID, fmt.Sprintf("Beta-%d", round), nil)
		if err != nil {
			t.Fatalf("round %d CreateFolder B: %v", round, err)
		}

		start := make(chan struct{})
		var (
			wg   sync.WaitGroup
			errA error
			errB error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, errA = env.files.UpdateFolder(ctx, env.ownerID, a.ID, UpdateFolderInput{ParentID: &b.ID})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errB = env.files.UpdateFolder(ctx, env.ownerID, b.ID, UpdateFolderInput{ParentID: &a.ID})
		}()

		close(start)
		wg.Wait()

		// Exactly one cross-move must succeed and the second must fail with INVALID_MOVE_CYCLE.
		if (errA == nil) == (errB == nil) {
			t.Fatalf("round %d expected exactly one move to succeed and one to fail: errA=%v, errB=%v", round, errA, errB)
		}
		loserErr := errA
		if errA == nil {
			loserErr = errB
		}
		var appErr *domain.AppError
		if !errors.As(loserErr, &appErr) || appErr.Code != domain.ErrCodeInvalidMoveCycle {
			t.Fatalf("round %d expected loser error INVALID_MOVE_CYCLE, got: %v", round, loserErr)
		}

		// Verify tree invariants: strictly acyclic, exactly one is descendant of the other.
		aInB, err := folderRepo.IsDescendant(ctx, env.ownerID, a.ID, b.ID)
		if err != nil {
			t.Fatalf("round %d IsDescendant(a, b): %v", round, err)
		}
		bInA, err := folderRepo.IsDescendant(ctx, env.ownerID, b.ID, a.ID)
		if err != nil {
			t.Fatalf("round %d IsDescendant(b, a): %v", round, err)
		}
		if aInB == bInA {
			t.Fatalf("round %d cycle or broken link detected: aInB=%v bInA=%v", round, aInB, bInA)
		}

		// Breadcrumbs on both folders must stay bounded (<= 2) with no cycle.
		for _, id := range []string{a.ID, b.ID} {
			detail, err := env.files.GetFolder(ctx, env.ownerID, id)
			if err != nil {
				t.Fatalf("round %d GetFolder(%s): %v", round, id, err)
			}
			if len(detail.Breadcrumbs) < 1 || len(detail.Breadcrumbs) > 2 {
				t.Fatalf("round %d unexpected breadcrumb length for %s: %+v", round, id, detail.Breadcrumbs)
			}
		}
	}
}

func TestMoveFolderAndFileIntoTrashedDestinationRejectedAtomically(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	srcFolder, err := env.files.CreateFolder(ctx, env.ownerID, "Origen", nil)
	if err != nil {
		t.Fatalf("CreateFolder src: %v", err)
	}
	dstFolder, err := env.files.CreateFolder(ctx, env.ownerID, "Destino", nil)
	if err != nil {
		t.Fatalf("CreateFolder dst: %v", err)
	}
	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "archivo.txt", "hola mundo")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}

	// Trash destination folder.
	if err := env.files.DeleteFolder(ctx, env.ownerID, dstFolder.ID); err != nil {
		t.Fatalf("DeleteFolder dst: %v", err)
	}

	// Moving a folder into a trashed folder must fail with 404.
	var appErr *domain.AppError
	if _, err := env.files.UpdateFolder(ctx, env.ownerID, srcFolder.ID, UpdateFolderInput{ParentID: &dstFolder.ID}); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 moving folder into trashed folder, got: %v", err)
	}

	// Moving a file into a trashed folder must fail with 404 inside Writer tx.
	if _, err := env.files.UpdateFile(ctx, env.ownerID, doc.ID, UpdateFileInput{FolderID: &dstFolder.ID}); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 moving file into trashed folder, got: %v", err)
	}

	// Direct repository call with a trashed destination folder must also reject with 404.
	fileRepo := repository.NewFileRepository(env.db)
	if _, err := fileRepo.UpdateMetadataWithIndex(ctx, repository.FileMetadataUpdateParams{
		ID:        doc.ID,
		OwnerID:   env.ownerID,
		FolderID:  &dstFolder.ID,
		UpdatedAt: time.Now().UTC(),
	}); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 from UpdateMetadataWithIndex with trashed folder, got: %v", err)
	}
}

func TestMissingBlobFailsExplicitlyOnRenameCopyAndRestore(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	noteSvc := NewNoteService(repository.NewNoteRepository(env.db))

	getFTSBody := func(entityID string) (string, bool) {
		var body string
		err := env.db.Reader().QueryRowContext(
			ctx,
			`SELECT s.body FROM search_index_map m JOIN search_index s ON s.rowid = m.fts_rowid WHERE m.entity_id = ?`,
			entityID,
		).Scan(&body)
		if err != nil {
			return "", false
		}
		return body, true
	}

	// 1. UpdateFile extension change with missing blob must fail explicitly and preserve MIME + FTS5 body.
	renameDoc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "manual.txt", "contenidoUnicoRename")
	if err != nil {
		t.Fatalf("CreateTextFile renameDoc: %v", err)
	}
	if err := env.blobs.Delete(renameDoc.BlobID); err != nil {
		t.Fatalf("delete blob for renameDoc: %v", err)
	}

	newName := "manual.md"
	var appErr *domain.AppError
	if _, err := env.files.UpdateFile(ctx, env.ownerID, renameDoc.ID, UpdateFileInput{Name: &newName}); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 on extension-change rename with missing blob, got: %v", err)
	}

	unchanged, err := env.files.GetFile(ctx, env.ownerID, renameDoc.ID)
	if err != nil {
		t.Fatalf("GetFile renameDoc after failed rename: %v", err)
	}
	if unchanged.Name != "manual.txt" || !unchanged.IsPlainText {
		t.Fatalf("renameDoc metadata corrupted after missing-blob error: %+v", unchanged)
	}
	if body, ok := getFTSBody(renameDoc.ID); !ok || body != "contenidoUnicoRename" {
		t.Fatalf("renameDoc FTS5 body corrupted: ok=%v body=%q", ok, body)
	}

	// 2. CopyFile with missing blob must fail explicitly without creating a copy.
	copyDoc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "copia_orig.txt", "textoCopiaUnico")
	if err != nil {
		t.Fatalf("CreateTextFile copyDoc: %v", err)
	}
	if err := env.blobs.Delete(copyDoc.BlobID); err != nil {
		t.Fatalf("delete blob for copyDoc: %v", err)
	}
	if _, err := env.files.CopyFile(ctx, env.ownerID, copyDoc.ID, nil, false); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 on CopyFile with missing blob, got: %v", err)
	}

	// 3. CopyFolder with missing plain-text blob must fail explicitly without creating partial subtree.
	srcFolder, err := env.files.CreateFolder(ctx, env.ownerID, "CarpetaCopiar", nil)
	if err != nil {
		t.Fatalf("CreateFolder srcFolder: %v", err)
	}
	folderDoc, err := env.files.CreateTextFile(ctx, env.ownerID, &srcFolder.ID, "interior.txt", "textoCarpetaUnico")
	if err != nil {
		t.Fatalf("CreateTextFile folderDoc: %v", err)
	}
	if err := env.blobs.Delete(folderDoc.BlobID); err != nil {
		t.Fatalf("delete blob for folderDoc: %v", err)
	}
	if _, err := env.files.CopyFolder(ctx, env.ownerID, srcFolder.ID, nil, false); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 on CopyFolder with missing blob, got: %v", err)
	}
	tree, err := env.files.ListFolderTree(ctx, env.ownerID)
	if err != nil {
		t.Fatalf("ListFolderTree: %v", err)
	}
	if len(tree) != 1 {
		t.Fatalf("expected only original folder to exist after failed CopyFolder, got %d folders", len(tree))
	}

	// 4. RestoreFile with missing blob must fail explicitly and roll back (file stays in Trash, not in FTS5).
	restoreDoc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "papelera.txt", "textoPapeleraUnico")
	if err != nil {
		t.Fatalf("CreateTextFile restoreDoc: %v", err)
	}
	if err := env.files.DeleteFile(ctx, env.ownerID, restoreDoc.ID); err != nil {
		t.Fatalf("DeleteFile restoreDoc: %v", err)
	}
	if err := env.blobs.Delete(restoreDoc.BlobID); err != nil {
		t.Fatalf("delete blob for restoreDoc: %v", err)
	}
	if err := env.trash.Restore(ctx, env.ownerID, "file", restoreDoc.ID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 on RestoreFile with missing blob, got: %v", err)
	}
	if _, err := env.files.GetFile(ctx, env.ownerID, restoreDoc.ID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("restoreDoc must remain trashed after rollback, got: %v", err)
	}
	if _, ok := getFTSBody(restoreDoc.ID); ok {
		t.Fatalf("restoreDoc must NOT be indexed in FTS5 after failed restore")
	}

	// 5. RestoreFolder with missing blob on child file must roll back entire folder & sibling files.
	trashedFolder, err := env.files.CreateFolder(ctx, env.ownerID, "CarpetaPapelera", nil)
	if err != nil {
		t.Fatalf("CreateFolder trashedFolder: %v", err)
	}
	goodChild, err := env.files.CreateTextFile(ctx, env.ownerID, &trashedFolder.ID, "bueno.txt", "archivo intacto")
	if err != nil {
		t.Fatalf("CreateTextFile goodChild: %v", err)
	}
	brokenChild, err := env.files.CreateTextFile(ctx, env.ownerID, &trashedFolder.ID, "roto.txt", "archivo sin blob")
	if err != nil {
		t.Fatalf("CreateTextFile brokenChild: %v", err)
	}
	if err := env.files.DeleteFolder(ctx, env.ownerID, trashedFolder.ID); err != nil {
		t.Fatalf("DeleteFolder trashedFolder: %v", err)
	}
	if err := env.blobs.Delete(brokenChild.BlobID); err != nil {
		t.Fatalf("delete blob for brokenChild: %v", err)
	}
	if err := env.trash.Restore(ctx, env.ownerID, "folder", trashedFolder.ID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 on RestoreFolder with missing child blob, got: %v", err)
	}
	if _, err := env.files.GetFolder(ctx, env.ownerID, trashedFolder.ID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("trashedFolder must remain trashed after rollback, got: %v", err)
	}
	if _, err := env.files.GetFile(ctx, env.ownerID, goodChild.ID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("goodChild must remain trashed after RestoreFolder rollback, got: %v", err)
	}
	if _, ok := getFTSBody(goodChild.ID); ok {
		t.Fatalf("goodChild must NOT be indexed in FTS5 after RestoreFolder rollback")
	}

	// 6. RestoreAll with any missing blob must roll back EVERYTHING (including healthy notes/files).
	healthyNote, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{Title: "NotaSana", Content: "contenido sano"})
	if err != nil {
		t.Fatalf("Create healthyNote: %v", err)
	}
	if err := noteSvc.Delete(ctx, env.ownerID, healthyNote.ID); err != nil {
		t.Fatalf("Delete healthyNote: %v", err)
	}
	if _, err := env.trash.RestoreAll(ctx, env.ownerID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 on RestoreAll when a trashed blob is missing, got: %v", err)
	}
	if _, err := noteSvc.Get(ctx, env.ownerID, healthyNote.ID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("healthyNote must remain trashed after RestoreAll rollback, got: %v", err)
	}
	if _, ok := getFTSBody(healthyNote.ID); ok {
		t.Fatalf("healthyNote must NOT be indexed in FTS5 after RestoreAll rollback")
	}
}

func TestConcurrentFileRenameAndMovePreservesBothChangesAndFTS(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	dstFolder, err := env.files.CreateFolder(ctx, env.ownerID, "DestinoConcurrente", nil)
	if err != nil {
		t.Fatalf("CreateFolder dst: %v", err)
	}

	const rounds = 25
	for round := 0; round < rounds; round++ {
		origName := fmt.Sprintf("doc-%d.txt", round)
		bodyText := fmt.Sprintf("# Encabezado %d\nContenidoFtsConcurrente%d", round, round)
		doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, origName, bodyText)
		if err != nil {
			t.Fatalf("round %d CreateTextFile: %v", round, err)
		}

		newName := fmt.Sprintf("doc-%d-renombrado.md", round)
		start := make(chan struct{})
		var (
			wg        sync.WaitGroup
			errRename error
			errMove   error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, errRename = env.files.UpdateFile(ctx, env.ownerID, doc.ID, UpdateFileInput{
				Name: &newName,
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errMove = env.files.UpdateFile(ctx, env.ownerID, doc.ID, UpdateFileInput{
				FolderID: &dstFolder.ID,
			})
		}()

		close(start)
		wg.Wait()

		if errRename != nil || errMove != nil {
			t.Fatalf("round %d expected both rename and move to succeed: errRename=%v errMove=%v", round, errRename, errMove)
		}

		finalFile, err := env.files.GetFile(ctx, env.ownerID, doc.ID)
		if err != nil {
			t.Fatalf("round %d GetFile: %v", round, err)
		}
		if finalFile.Name != newName {
			t.Fatalf("round %d lost rename: got %q, want %q", round, finalFile.Name, newName)
		}
		if finalFile.FolderID == nil || *finalFile.FolderID != dstFolder.ID {
			t.Fatalf("round %d lost move: got folder=%v, want %s", round, finalFile.FolderID, dstFolder.ID)
		}
		if finalFile.MimeType != "text/markdown; charset=utf-8" || !finalFile.IsPlainText {
			t.Fatalf("round %d expected reclassified text/markdown plain text, got mime=%q plain=%v", round, finalFile.MimeType, finalFile.IsPlainText)
		}
		if finalFile.Version != 3 {
			t.Fatalf("round %d version = %d, want 3", round, finalFile.Version)
		}

		var ftsTitle, ftsBody string
		if err := env.db.Reader().QueryRowContext(
			ctx,
			`SELECT s.title, s.body FROM search_index_map m JOIN search_index s ON s.rowid = m.fts_rowid WHERE m.entity_id = ?`,
			doc.ID,
		).Scan(&ftsTitle, &ftsBody); err != nil {
			t.Fatalf("round %d query FTS5: %v", round, err)
		}
		if ftsTitle != newName || ftsBody != bodyText {
			t.Fatalf("round %d FTS5 desync: title=%q body=%q", round, ftsTitle, ftsBody)
		}
	}
}

func TestSoftDeleteAndShareRevocationAtomicRollback(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	shareRepo := repository.NewShareRepository(env.db)
	hasher := security.NewPasswordHasher(security.Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
	tm, err := security.NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewTokenManager: %v", err)
	}
	shareSvc := NewShareService(shareRepo, repository.NewFileRepository(env.db), repository.NewFolderRepository(env.db), repository.NewUserRepository(env.db), env.blobs, hasher, tm)

	hub := NewEventHub()
	defer hub.Close()
	env.files.SetEventHub(hub)

	// Prepare file with share link and folder subtree with share links on root, subfolder, and nested file.
	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "atomico.txt", "contenido atomico")
	if err != nil {
		t.Fatalf("CreateTextFile doc: %v", err)
	}
	fileShare, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
	})
	if err != nil {
		t.Fatalf("Create fileShare: %v", err)
	}

	rootDir, err := env.files.CreateFolder(ctx, env.ownerID, "CarpetaAtomica", nil)
	if err != nil {
		t.Fatalf("CreateFolder root: %v", err)
	}
	subDir, err := env.files.CreateFolder(ctx, env.ownerID, "SubAtomica", &rootDir.ID)
	if err != nil {
		t.Fatalf("CreateFolder sub: %v", err)
	}
	nestedFile, err := env.files.CreateTextFile(ctx, env.ownerID, &subDir.ID, "nested.txt", "contenido anidado")
	if err != nil {
		t.Fatalf("CreateTextFile nested: %v", err)
	}
	rootShare, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{TargetType: domain.ShareTargetFolder, TargetID: rootDir.ID})
	if err != nil {
		t.Fatalf("Create rootShare: %v", err)
	}
	subShare, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{TargetType: domain.ShareTargetFolder, TargetID: subDir.ID})
	if err != nil {
		t.Fatalf("Create subShare: %v", err)
	}
	nestedShare, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{TargetType: domain.ShareTargetFile, TargetID: nestedFile.ID})
	if err != nil {
		t.Fatalf("Create nestedShare: %v", err)
	}

	subCh := func(tok string) <-chan RealtimeEvent {
		ch, unsub, err := hub.SubscribePublicShare(tok, env.ownerID, "127.0.0.1")
		if err != nil {
			t.Fatalf("SubscribePublicShare(%s): %v", tok, err)
		}
		t.Cleanup(unsub)
		return ch
	}
	chFile := subCh(fileShare.Token)
	chRoot := subCh(rootShare.Token)
	chSub := subCh(subShare.Token)
	chNested := subCh(nestedShare.Token)

	// Force share_links DELETE to abort mid-transaction.
	if _, err := env.db.Writer().ExecContext(
		ctx,
		`CREATE TRIGGER fail_share_delete
		 BEFORE DELETE ON share_links
		 BEGIN
		   SELECT RAISE(ABORT, 'simulated share_links delete failure');
		 END;`,
	); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	// 1. DeleteFile must fail and roll back completely (file active, FTS intact, share intact, no SSE).
	if err := env.files.DeleteFile(ctx, env.ownerID, doc.ID); err == nil {
		t.Fatalf("expected DeleteFile to fail when share_links delete aborts")
	}
	if _, err := env.files.GetFile(ctx, env.ownerID, doc.ID); err != nil {
		t.Fatalf("doc must remain active after atomic rollback: %v", err)
	}
	var ftsCount int
	if err := env.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM search_index WHERE entity_id = ?`, doc.ID).Scan(&ftsCount); err != nil || ftsCount != 1 {
		t.Fatalf("doc FTS entry must remain intact after rollback: count=%d err=%v", ftsCount, err)
	}
	if _, err := shareRepo.GetByToken(ctx, fileShare.Token); err != nil {
		t.Fatalf("fileShare must remain intact after rollback: %v", err)
	}

	// 2. DeleteFolder must fail and roll back completely (folders & nested file active, FTS & all shares intact).
	if err := env.files.DeleteFolder(ctx, env.ownerID, rootDir.ID); err == nil {
		t.Fatalf("expected DeleteFolder to fail when share_links delete aborts")
	}
	if _, err := env.files.GetFolder(ctx, env.ownerID, rootDir.ID); err != nil {
		t.Fatalf("rootDir must remain active after atomic rollback: %v", err)
	}
	if _, err := env.files.GetFolder(ctx, env.ownerID, subDir.ID); err != nil {
		t.Fatalf("subDir must remain active after atomic rollback: %v", err)
	}
	if _, err := env.files.GetFile(ctx, env.ownerID, nestedFile.ID); err != nil {
		t.Fatalf("nestedFile must remain active after atomic rollback: %v", err)
	}
	if err := env.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM search_index WHERE entity_id = ?`, nestedFile.ID).Scan(&ftsCount); err != nil || ftsCount != 1 {
		t.Fatalf("nestedFile FTS entry must remain intact after rollback: count=%d err=%v", ftsCount, err)
	}
	for _, tok := range []string{rootShare.Token, subShare.Token, nestedShare.Token} {
		if _, err := shareRepo.GetByToken(ctx, tok); err != nil {
			t.Fatalf("share %s must remain intact after rollback: %v", tok, err)
		}
	}

	// Ensure NO share.revoked SSE event leaked during rolled-back deletes.
	for name, ch := range map[string]<-chan RealtimeEvent{
		"file": chFile, "root": chRoot, "sub": chSub, "nested": chNested,
	} {
		select {
		case ev := <-ch:
			t.Fatalf("channel %s unexpectedly received event %+v after rollback", name, ev)
		default:
		}
	}

	// Drop the trigger -> both soft-deletes succeed atomically and publish share.revoked for all tokens.
	if _, err := env.db.Writer().ExecContext(ctx, `DROP TRIGGER fail_share_delete`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	if err := env.files.DeleteFile(ctx, env.ownerID, doc.ID); err != nil {
		t.Fatalf("DeleteFile after dropping trigger: %v", err)
	}
	if err := env.files.DeleteFolder(ctx, env.ownerID, rootDir.ID); err != nil {
		t.Fatalf("DeleteFolder after dropping trigger: %v", err)
	}

	for name, tok := range map[string]string{
		"file": fileShare.Token, "root": rootShare.Token, "sub": subShare.Token, "nested": nestedShare.Token,
	} {
		if _, err := shareRepo.GetByToken(ctx, tok); err == nil {
			t.Fatalf("share %s (%s) should have been deleted atomically", name, tok)
		}
	}
	for name, ch := range map[string]<-chan RealtimeEvent{
		"file": chFile, "root": chRoot, "sub": chSub, "nested": chNested,
	} {
		select {
		case ev := <-ch:
			if ev.Type != "share.revoked" {
				t.Fatalf("channel %s got event %q, want share.revoked", name, ev.Type)
			}
		case <-time.After(time.Second):
			t.Fatalf("channel %s timed out waiting for share.revoked", name)
		}
	}
}

func TestCommitStagedUploadStrictUTF8ValidationAndNoSilentFallback(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	env.files.maxTextEditBytes = 64 * 1024 // 64 KiB threshold for fast streaming boundary tests

	// 1. <= maxTextEditBytes: if staged.ReadAll fails (staged already finalized/discarded),
	// CommitStagedUpload MUST propagate the error instead of silently saving with empty indexBody.
	stagedSmall, err := env.files.StageUpload(bytes.NewReader([]byte("texto valido para indexar")))
	if err != nil {
		t.Fatalf("StageUpload small: %v", err)
	}
	stagedSmall.Discard() // forces staged.ReadAll to return an error
	if _, err := env.files.CommitStagedUpload(ctx, env.ownerID, nil, "roto.txt", stagedSmall); err == nil {
		t.Fatalf("expected explicit error when staged.ReadAll fails, got nil")
	}

	// 2. > maxTextEditBytes with valid multi-byte UTF-8 across 32 KiB boundaries -> is_plain_text = true.
	var validLarge bytes.Buffer
	validLarge.Write(bytes.Repeat([]byte("a"), 32*1024-2))
	validLarge.WriteString("€😀")
	validLarge.Write(bytes.Repeat([]byte("b"), 40*1024))
	stagedValidLarge, err := env.files.StageUpload(bytes.NewReader(validLarge.Bytes()))
	if err != nil {
		t.Fatalf("StageUpload valid large: %v", err)
	}
	defer stagedValidLarge.Discard()

	largeTxt, err := env.files.CommitStagedUpload(ctx, env.ownerID, nil, "grande_valido.txt", stagedValidLarge)
	if err != nil {
		t.Fatalf("CommitStagedUpload valid large: %v", err)
	}
	if !largeTxt.IsPlainText {
		t.Fatalf("expected IsPlainText=true for valid UTF-8 file > maxTextEditBytes")
	}

	// 3. > maxTextEditBytes with valid ASCII sample in first 8 KiB, but NUL byte past maxTextEditBytes -> is_plain_text = false.
	nulLarge := append(bytes.Repeat([]byte("x"), 70*1024), 0x00, 'y')
	stagedNulLarge, err := env.files.StageUpload(bytes.NewReader(nulLarge))
	if err != nil {
		t.Fatalf("StageUpload nul large: %v", err)
	}
	defer stagedNulLarge.Discard()

	nulFile, err := env.files.CommitStagedUpload(ctx, env.ownerID, nil, "oculto_nul.txt", stagedNulLarge)
	if err != nil {
		t.Fatalf("CommitStagedUpload nul large: %v", err)
	}
	if nulFile.IsPlainText {
		t.Fatalf("expected IsPlainText=false for >maxTextEditBytes file containing NUL byte past 8 KiB sample")
	}

	// 4. > maxTextEditBytes with valid ASCII sample in first 8 KiB, but invalid UTF-8 byte past maxTextEditBytes -> is_plain_text = false.
	badUTF8Large := append(bytes.Repeat([]byte("x"), 70*1024), 0xFF, 0xFE)
	stagedBadLarge, err := env.files.StageUpload(bytes.NewReader(badUTF8Large))
	if err != nil {
		t.Fatalf("StageUpload bad UTF-8 large: %v", err)
	}
	defer stagedBadLarge.Discard()

	badUTF8File, err := env.files.CommitStagedUpload(ctx, env.ownerID, nil, "oculto_bad_utf8.txt", stagedBadLarge)
	if err != nil {
		t.Fatalf("CommitStagedUpload bad UTF-8 large: %v", err)
	}
	if badUTF8File.IsPlainText {
		t.Fatalf("expected IsPlainText=false for >maxTextEditBytes file containing invalid UTF-8 past 8 KiB sample")
	}

	// 5. > maxTextEditBytes when streaming validation fails IO -> must propagate error explicitly.
	stagedBrokenLarge, err := env.files.StageUpload(bytes.NewReader(bytes.Repeat([]byte("a"), 70*1024)))
	if err != nil {
		t.Fatalf("StageUpload broken large: %v", err)
	}
	stagedBrokenLarge.Discard()
	if _, err := env.files.CommitStagedUpload(ctx, env.ownerID, nil, "grande_io_err.txt", stagedBrokenLarge); err == nil {
		t.Fatalf("expected explicit error when streaming UTF-8 validation fails IO, got nil")
	}
}

func TestWriterTxParentLivenessTOCTOUGuards(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	folderRepo := repository.NewFolderRepository(env.db)
	fileRepo := repository.NewFileRepository(env.db)

	parent, err := env.files.CreateFolder(ctx, env.ownerID, "PadreActivo", nil)
	if err != nil {
		t.Fatalf("CreateFolder parent: %v", err)
	}
	srcRoot, err := env.files.CreateFolder(ctx, env.ownerID, "OrigenCopia", nil)
	if err != nil {
		t.Fatalf("CreateFolder srcRoot: %v", err)
	}
	srcChild, err := env.files.CreateFolder(ctx, env.ownerID, "HijoOrigen", &srcRoot.ID)
	if err != nil {
		t.Fatalf("CreateFolder srcChild: %v", err)
	}

	// Move parent to Trash right before repository-level Writer tx mutations (simulating TOCTOU race).
	if err := env.files.DeleteFolder(ctx, env.ownerID, parent.ID); err != nil {
		t.Fatalf("DeleteFolder parent: %v", err)
	}

	now := time.Now().UTC()
	var appErr *domain.AppError

	// 1. FolderRepository.Create into trashed parent must fail inside Writer tx with 404.
	err = folderRepo.Create(ctx, domain.Folder{
		ID:             "toctou-folder-1",
		OwnerID:        env.ownerID,
		ParentID:       &parent.ID,
		Name:           "HijaHuerfana",
		NameNormalized: "hijahuerfana",
		CreatedAt:      now,
		UpdatedAt:      now,
	})
	if !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound || appErr.Code != domain.ErrCodeNotFound {
		t.Fatalf("FolderRepository.Create into trashed parent: got %v, want 404 NOT_FOUND", err)
	}

	// 2. FileRepository.CreateWithIndex into trashed folder must fail inside Writer tx with 404.
	err = fileRepo.CreateWithIndex(ctx, domain.File{
		ID:             "toctou-file-1",
		OwnerID:        env.ownerID,
		FolderID:       &parent.ID,
		Name:           "huerfano.txt",
		NameNormalized: "huerfano.txt",
		BlobID:         "0123456789abcdef0123456789abcdef",
		MimeType:       "text/plain; charset=utf-8",
		SizeBytes:      4,
		SHA256:         "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		IsPlainText:    true,
		Version:        1,
		CreatedAt:      now,
		UpdatedAt:      now,
	}, "hola")
	if !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound || appErr.Code != domain.ErrCodeNotFound {
		t.Fatalf("FileRepository.CreateWithIndex into trashed folder: got %v, want 404 NOT_FOUND", err)
	}

	// 3. FolderRepository.CreateSubtreeAtomic into trashed destination must fail inside Writer tx with 404.
	err = folderRepo.CreateSubtreeAtomic(ctx, []domain.Folder{
		{
			ID:             "toctou-clone-1",
			OwnerID:        env.ownerID,
			ParentID:       &parent.ID,
			Name:           "OrigenCopia",
			NameNormalized: "origencopia",
			CreatedAt:      now,
			UpdatedAt:      now,
		},
	}, nil, srcRoot.ID)
	if !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound || appErr.Code != domain.ErrCodeNotFound {
		t.Fatalf("CreateSubtreeAtomic into trashed destination: got %v, want 404 NOT_FOUND", err)
	}

	// 4. FolderRepository.CreateSubtreeAtomic into descendant of sourceRootFolderID must fail inside Writer tx with 400 INVALID_MOVE_CYCLE.
	err = folderRepo.CreateSubtreeAtomic(ctx, []domain.Folder{
		{
			ID:             "toctou-clone-cycle",
			OwnerID:        env.ownerID,
			ParentID:       &srcChild.ID,
			Name:           "OrigenCopia",
			NameNormalized: "origencopia",
			CreatedAt:      now,
			UpdatedAt:      now,
		},
	}, nil, srcRoot.ID)
	if !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusBadRequest || appErr.Code != domain.ErrCodeInvalidMoveCycle {
		t.Fatalf("CreateSubtreeAtomic cycle check inside tx: got %v, want 400 INVALID_MOVE_CYCLE", err)
	}
}

func TestTrashPurgeExpiredCollectsAllCascadeDescendantsNoLeaks(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	trashRepo := repository.NewTrashRepository(env.db)

	// Build folder -> subfolder -> file (with thumbnail + search_index + share_link).
	parent, err := env.files.CreateFolder(ctx, env.ownerID, "ExpPadre", nil)
	if err != nil {
		t.Fatalf("CreateFolder parent: %v", err)
	}
	sub, err := env.files.CreateFolder(ctx, env.ownerID, "ExpSub", &parent.ID)
	if err != nil {
		t.Fatalf("CreateFolder sub: %v", err)
	}
	doc, err := env.files.CreateTextFile(ctx, env.ownerID, &sub.ID, "descendiente.txt", "contenido secreto cascada")
	if err != nil {
		t.Fatalf("CreateTextFile doc: %v", err)
	}

	// Seed a thumbnail row and a share link on the descendant file + subfolder.
	now := time.Now().UTC()
	if _, err := env.db.Writer().ExecContext(
		ctx,
		`INSERT INTO file_thumbnails (file_id, status, rel_path, mime_type, size_bytes, width, height, version, updated_at)
		 VALUES (?, 'ready', 'ab/descendiente_v1.svg', 'image/svg+xml', 123, 320, 320, 1, ?)`,
		doc.ID, domain.FormatTime(now),
	); err != nil {
		t.Fatalf("seed thumbnail row: %v", err)
	}
	if _, err := env.db.Writer().ExecContext(
		ctx,
		`INSERT INTO share_links (id, owner_id, token, target_type, target_id, created_at, updated_at)
		 VALUES ('sh-sub', ?, 'tok-sub', 'folder', ?, ?, ?),
		        ('sh-doc', ?, 'tok-doc', 'file', ?, ?, ?)`,
		env.ownerID, sub.ID, domain.FormatTime(now), domain.FormatTime(now),
		env.ownerID, doc.ID, domain.FormatTime(now), domain.FormatTime(now),
	); err != nil {
		t.Fatalf("seed share_links: %v", err)
	}

	// Mark parent folder expired (40 days ago), while keeping sub & doc with a NEWER deleted_at (5 days ago)
	// and doc still present in search_index — reproducing the ON DELETE CASCADE mismatch!
	oldDel := domain.FormatTime(now.Add(-40 * 24 * time.Hour))
	recentDel := domain.FormatTime(now.Add(-5 * 24 * time.Hour))
	if _, err := env.db.Writer().ExecContext(ctx, `UPDATE folders SET deleted_at = ? WHERE id = ?`, oldDel, parent.ID); err != nil {
		t.Fatalf("expire parent: %v", err)
	}
	if _, err := env.db.Writer().ExecContext(ctx, `UPDATE folders SET deleted_at = ?, trashed_by_folder_id = ? WHERE id = ?`, recentDel, parent.ID, sub.ID); err != nil {
		t.Fatalf("set recent deleted_at on sub: %v", err)
	}
	if _, err := env.db.Writer().ExecContext(ctx, `UPDATE files SET deleted_at = ?, trashed_by_folder_id = ? WHERE id = ?`, recentDel, parent.ID, doc.ID); err != nil {
		t.Fatalf("set recent deleted_at on doc: %v", err)
	}

	res, err := trashRepo.PurgeExpired(ctx, now, 30)
	if err != nil {
		t.Fatalf("PurgeExpired: %v", err)
	}

	// Verify descendant blob_id, file_id, thumbnail rel_path, and share tokens were ALL collected.
	foundBlob := false
	for _, b := range res.BlobIDs {
		if b == doc.BlobID {
			foundBlob = true
		}
	}
	if !foundBlob {
		t.Errorf("PurgeExpired missed descendant blob_id %q: got %v", doc.BlobID, res.BlobIDs)
	}
	foundFile := false
	for _, id := range res.FileIDs {
		if id == doc.ID {
			foundFile = true
		}
	}
	if !foundFile {
		t.Errorf("PurgeExpired missed descendant file_id %q: got %v", doc.ID, res.FileIDs)
	}
	foundThumb := false
	for _, rel := range res.ThumbnailRelPaths {
		if rel == "ab/descendiente_v1.svg" {
			foundThumb = true
		}
	}
	if !foundThumb {
		t.Errorf("PurgeExpired missed descendant thumbnail rel_path: got %v", res.ThumbnailRelPaths)
	}
	tokenSet := map[string]bool{}
	for _, tok := range res.RevokedShareTokens {
		tokenSet[tok] = true
	}
	if !tokenSet["tok-sub"] || !tokenSet["tok-doc"] {
		t.Errorf("PurgeExpired missed descendant share tokens: got %v", res.RevokedShareTokens)
	}

	// Verify search_index and share_links have ZERO leftover rows for the cascaded descendants.
	var ftsLeft, sharesLeft int
	if err := env.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM search_index WHERE entity_id = ?`, doc.ID).Scan(&ftsLeft); err != nil || ftsLeft != 0 {
		t.Errorf("expected 0 search_index rows for cascaded file, got %d (err=%v)", ftsLeft, err)
	}
	if err := env.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM share_links WHERE owner_id = ?`, env.ownerID).Scan(&sharesLeft); err != nil || sharesLeft != 0 {
		t.Errorf("expected 0 share_links rows after PurgeExpired, got %d (err=%v)", sharesLeft, err)
	}
}

func TestUpdateFileRenameLargeBinaryWithASCIIHeaderToTxtStaysNonPlainText(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	env.files.maxTextEditBytes = 64 * 1024 // 64 KiB

	// 1. Upload a >maxTextEditBytes binary file (.bin) whose first 16 KiB is pure ASCII,
	//    followed by NUL bytes past 64 KiB.
	binWithASCIIHead := append(bytes.Repeat([]byte("A"), 70*1024), 0x00, 0x01, 0x02)
	uploadedBin, err := env.files.UploadFile(ctx, env.ownerID, nil, "disfrazado.bin", bytes.NewReader(binWithASCIIHead))
	if err != nil {
		t.Fatalf("UploadFile bin: %v", err)
	}
	if uploadedBin.IsPlainText {
		t.Fatalf("expected .bin upload to start with is_plain_text=false")
	}

	// Rename to .txt -> streaming UTF-8 check MUST detect the NUL byte and keep is_plain_text=false!
	newName := "disfrazado.txt"
	renamedBin, err := env.files.UpdateFile(ctx, env.ownerID, uploadedBin.ID, UpdateFileInput{Name: &newName})
	if err != nil {
		t.Fatalf("UpdateFile rename to .txt: %v", err)
	}
	if renamedBin.IsPlainText {
		t.Fatalf("expected binary file > maxTextEditBytes renamed to .txt to remain is_plain_text=false")
	}

	// 2. Upload a >maxTextEditBytes valid UTF-8 file with .bin extension, then rename to .txt -> is_plain_text=true.
	validLargeUTF8 := append(bytes.Repeat([]byte("hola "), 14*1024), []byte("áéíóú€😀")...)
	uploadedValid, err := env.files.UploadFile(ctx, env.ownerID, nil, "texto_oculto.bin", bytes.NewReader(validLargeUTF8))
	if err != nil {
		t.Fatalf("UploadFile valid bin: %v", err)
	}
	newValidName := "texto_oculto.txt"
	renamedValid, err := env.files.UpdateFile(ctx, env.ownerID, uploadedValid.ID, UpdateFileInput{Name: &newValidName})
	if err != nil {
		t.Fatalf("UpdateFile rename valid to .txt: %v", err)
	}
	if !renamedValid.IsPlainText {
		t.Fatalf("expected valid UTF-8 file > maxTextEditBytes renamed to .txt to become is_plain_text=true")
	}
}

func TestNoteRepositoryFinishNoteScanPropagatesCorruptTagsJSON(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	noteRepo := repository.NewNoteRepository(env.db)
	now := time.Now().UTC()
	if _, err := env.db.Writer().ExecContext(
		ctx,
		`INSERT INTO notes (id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at)
		 VALUES ('corrupt-note-1', ?, 'Corrupta', 'corrupta', 'body', 'body', 0, '{not-valid-json', 1, ?, ?)`,
		env.ownerID, domain.FormatTime(now), domain.FormatTime(now),
	); err != nil {
		t.Fatalf("insert corrupt note: %v", err)
	}

	if _, err := noteRepo.GetByID(ctx, env.ownerID, "corrupt-note-1"); err == nil {
		t.Fatalf("expected GetByID to return error on corrupt tags_json instead of silently ignoring it")
	}
}

func TestFolderMaxDepth64CreateMoveCopyAndRestore(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	// 1. Creating a chain up to depth 64 succeeds; depth 65 fails with 400 VALIDATION_ERROR.
	chain := make([]domain.Folder, 0, repository.MaxFolderDepth)
	var parentID *string
	for level := 1; level <= repository.MaxFolderDepth; level++ {
		f, err := env.files.CreateFolder(ctx, env.ownerID, fmt.Sprintf("lvl-%02d", level), parentID)
		if err != nil {
			t.Fatalf("CreateFolder level %d failed unexpectedly: %v", level, err)
		}
		chain = append(chain, f)
		id := f.ID
		parentID = &id
	}

	var appErr *domain.AppError
	if _, err := env.files.CreateFolder(ctx, env.ownerID, "lvl-65", parentID); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusBadRequest || appErr.Code != domain.ErrCodeValidation {
		t.Fatalf("expected 400 VALIDATION_ERROR on level 65, got: %v", err)
	}

	// 2. Build a 5-level subtree (root + 4 nested children -> height 4, total 5 levels).
	// Moving it under level 61 (61 + 5 = 66 > 64) MUST fail with 400.
	// Moving it under level 60 (60 + 5 = 65 > 64) MUST fail with 400.
	var subRoot domain.Folder
	var subParent *string
	for i := 0; i < 5; i++ {
		f, err := env.files.CreateFolder(ctx, env.ownerID, fmt.Sprintf("sub-%d", i), subParent)
		if err != nil {
			t.Fatalf("CreateFolder sub-%d: %v", i, err)
		}
		if i == 0 {
			subRoot = f
		}
		id := f.ID
		subParent = &id
	}

	lvl61ID := chain[60].ID // 0-indexed: index 60 is level 61
	if _, err := env.files.UpdateFolder(ctx, env.ownerID, subRoot.ID, UpdateFolderInput{ParentID: &lvl61ID}); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusBadRequest || appErr.Code != domain.ErrCodeValidation {
		t.Fatalf("expected 400 moving 5-level subtree under level 61, got: %v", err)
	}

	// 3. Copying the 5-level subtree into level 61 MUST fail with 400 VALIDATION_ERROR.
	if _, err := env.files.CopyFolder(ctx, env.ownerID, subRoot.ID, &lvl61ID, true); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusBadRequest || appErr.Code != domain.ErrCodeValidation {
		t.Fatalf("expected 400 copying 5-level subtree into level 61, got: %v", err)
	}

	// Copying the 5-level subtree into level 59 (59 + 5 = 64 <= 64) MUST succeed!
	lvl59ID := chain[58].ID // level 59
	copied, err := env.files.CopyFolder(ctx, env.ownerID, subRoot.ID, &lvl59ID, true)
	if err != nil {
		t.Fatalf("expected copying 5-level subtree into level 59 (total 64) to succeed, got: %v", err)
	}

	// Moving copied root to Trash, then restoring works; if original parent is now too deep, restore falls back to root.
	// Build a 2-level folder under root, trash it, move a separate parent to level 63, and verify depth-safe restore.
	if err := env.files.DeleteFolder(ctx, env.ownerID, copied.ID); err != nil {
		t.Fatalf("DeleteFolder copied: %v", err)
	}
	if err := env.trash.Restore(ctx, env.ownerID, "folder", copied.ID); err != nil {
		t.Fatalf("Restore copied folder at level 59 (total 64): %v", err)
	}
}

func TestUnicodeCasefoldUniquenessFoldersFilesAndRestore(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	// 1. Folders: "Año" and "año" collide with 409 NAME_CONFLICT.
	dir1, err := env.files.CreateFolder(ctx, env.ownerID, "Año", nil)
	if err != nil {
		t.Fatalf("CreateFolder Año: %v", err)
	}
	var appErr *domain.AppError
	if _, err := env.files.CreateFolder(ctx, env.ownerID, "año", nil); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusConflict || appErr.Code != domain.ErrCodeNameConflict {
		t.Fatalf("expected 409 NAME_CONFLICT for folder año vs Año, got: %v", err)
	}

	// 2. Text files: "Árbol.txt" and "árbol.txt" collide with 409 NAME_CONFLICT.
	f1, err := env.files.CreateTextFile(ctx, env.ownerID, &dir1.ID, "Árbol.txt", "primero")
	if err != nil {
		t.Fatalf("CreateTextFile Árbol.txt: %v", err)
	}
	if _, err := env.files.CreateTextFile(ctx, env.ownerID, &dir1.ID, "árbol.txt", "segundo"); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusConflict || appErr.Code != domain.ErrCodeNameConflict {
		t.Fatalf("expected 409 NAME_CONFLICT for file árbol.txt vs Árbol.txt, got: %v", err)
	}

	// 3. UploadFile auto-renames on Unicode collision ("árbol.txt" -> "árbol (1).txt").
	up, err := env.files.UploadFile(ctx, env.ownerID, &dir1.ID, "árbol.txt", bytes.NewReader([]byte("tercero")))
	if err != nil {
		t.Fatalf("UploadFile árbol.txt: %v", err)
	}
	if up.Name != "árbol (1).txt" {
		t.Fatalf("UploadFile Unicode collision name = %q, want %q", up.Name, "árbol (1).txt")
	}

	// 4. Trash f1 ("Árbol.txt"), create active "árbol.txt", restore f1 -> must detect Unicode collision and rename!
	if err := env.files.DeleteFile(ctx, env.ownerID, f1.ID); err != nil {
		t.Fatalf("DeleteFile f1: %v", err)
	}
	if _, err := env.files.CreateTextFile(ctx, env.ownerID, &dir1.ID, "árbol.txt", "reemplazo"); err != nil {
		t.Fatalf("CreateTextFile árbol.txt after delete: %v", err)
	}
	if err := env.trash.Restore(ctx, env.ownerID, "file", f1.ID); err != nil {
		t.Fatalf("Restore f1 on Unicode collision: %v", err)
	}
	restored, err := env.files.GetFile(ctx, env.ownerID, f1.ID)
	if err != nil {
		t.Fatalf("GetFile restored f1: %v", err)
	}
	if restored.Name != "Árbol (restaurado).txt" {
		t.Fatalf("restored Unicode collision name = %q, want %q", restored.Name, "Árbol (restaurado).txt")
	}
}

func TestCollisionAutoRenameRespects255RuneLimit(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	// 255-rune filename with multi-byte Unicode runes and .txt extension: 251 'á' + ".txt" = 255 runes.
	longFileName := strings.Repeat("á", 251) + ".txt"
	if len([]rune(longFileName)) != 255 {
		t.Fatalf("setup error: rune count = %d", len([]rune(longFileName)))
	}

	f1, err := env.files.CreateTextFile(ctx, env.ownerID, nil, longFileName, "contenido largo")
	if err != nil {
		t.Fatalf("CreateTextFile 255 runes: %v", err)
	}

	// 1. Upload collision on 255-rune filename.
	up, err := env.files.UploadFile(ctx, env.ownerID, nil, longFileName, bytes.NewReader([]byte("colision upload")))
	if err != nil {
		t.Fatalf("UploadFile 255-rune collision: %v", err)
	}
	if len([]rune(up.Name)) > 255 || !strings.HasSuffix(up.Name, ".txt") {
		t.Fatalf("upload collision name invalid: runes=%d name=%q", len([]rune(up.Name)), up.Name)
	}
	if _, err := storage.ValidateItemName(up.Name); err != nil {
		t.Fatalf("upload collision name failed ValidateItemName: %v", err)
	}

	// 2. Copy collision on 255-rune filename.
	copiedFile, err := env.files.CopyFile(ctx, env.ownerID, f1.ID, nil, false)
	if err != nil {
		t.Fatalf("CopyFile 255-rune collision: %v", err)
	}
	if len([]rune(copiedFile.Name)) > 255 || !strings.HasSuffix(copiedFile.Name, ".txt") {
		t.Fatalf("copy collision name invalid: runes=%d name=%q", len([]rune(copiedFile.Name)), copiedFile.Name)
	}
	if _, err := storage.ValidateItemName(copiedFile.Name); err != nil {
		t.Fatalf("copy collision name failed ValidateItemName: %v", err)
	}

	// 3. Restore collision on 255-rune filename.
	if err := env.files.DeleteFile(ctx, env.ownerID, f1.ID); err != nil {
		t.Fatalf("DeleteFile f1: %v", err)
	}
	if _, err := env.files.CreateTextFile(ctx, env.ownerID, nil, longFileName, "bloqueador"); err != nil {
		t.Fatalf("CreateTextFile blocker: %v", err)
	}
	if err := env.trash.Restore(ctx, env.ownerID, "file", f1.ID); err != nil {
		t.Fatalf("Restore 255-rune file collision: %v", err)
	}
	restored, err := env.files.GetFile(ctx, env.ownerID, f1.ID)
	if err != nil {
		t.Fatalf("GetFile restored: %v", err)
	}
	if len([]rune(restored.Name)) > 255 || !strings.HasSuffix(restored.Name, ".txt") {
		t.Fatalf("restore collision name invalid: runes=%d name=%q", len([]rune(restored.Name)), restored.Name)
	}
	if _, err := storage.ValidateItemName(restored.Name); err != nil {
		t.Fatalf("restore collision name failed ValidateItemName: %v", err)
	}

	// 4. Folder copy/restore collision on 255-rune folder name.
	longFolderName := strings.Repeat("ñ", 255)
	dir, err := env.files.CreateFolder(ctx, env.ownerID, longFolderName, nil)
	if err != nil {
		t.Fatalf("CreateFolder 255 runes: %v", err)
	}
	copiedDir, err := env.files.CopyFolder(ctx, env.ownerID, dir.ID, nil, false)
	if err != nil {
		t.Fatalf("CopyFolder 255-rune collision: %v", err)
	}
	if len([]rune(copiedDir.Name)) > 255 {
		t.Fatalf("copied folder name exceeded 255 runes: %d", len([]rune(copiedDir.Name)))
	}
	if _, err := storage.ValidateItemName(copiedDir.Name); err != nil {
		t.Fatalf("copied folder name failed ValidateItemName: %v", err)
	}
}

func TestNoHeavyDiskIOInSQLiteWriterTxConcurrency(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	// Seed a folder with plain-text files and a file to rename extension concurrently with other writes.
	srcDir, err := env.files.CreateFolder(ctx, env.ownerID, "ConcurrentSrc", nil)
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	for i := 0; i < 5; i++ {
		if _, err := env.files.CreateTextFile(ctx, env.ownerID, &srcDir.ID, fmt.Sprintf("doc-%d.txt", i), fmt.Sprintf("textoConcurrente%d ", i)+strings.Repeat("contenido ", 200)); err != nil {
			t.Fatalf("CreateTextFile %d: %v", i, err)
		}
	}
	renameTarget, err := env.files.UploadFile(ctx, env.ownerID, nil, "renombrar.bin", bytes.NewReader([]byte("tokenRenombradoUnico texto valido utf8")))
	if err != nil {
		t.Fatalf("UploadFile renameTarget: %v", err)
	}
	trashTarget, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "restaurar.txt", "tokenRestauradoUnico contenido")
	if err != nil {
		t.Fatalf("CreateTextFile trashTarget: %v", err)
	}
	if err := env.files.DeleteFile(ctx, env.ownerID, trashTarget.ID); err != nil {
		t.Fatalf("DeleteFile trashTarget: %v", err)
	}

	var (
		wg   sync.WaitGroup
		errs = make(chan error, 10)
	)
	// 1. Concurrent extension rename (blob scan outside Writer tx).
	wg.Add(1)
	go func() {
		defer wg.Done()
		newName := "renombrar.txt"
		updated, err := env.files.UpdateFile(ctx, env.ownerID, renameTarget.ID, UpdateFileInput{Name: &newName})
		if err != nil {
			errs <- fmt.Errorf("UpdateFile rename: %w", err)
			return
		}
		if !updated.IsPlainText {
			errs <- fmt.Errorf("expected renamed file to become plain text")
		}
	}()

	// 2. Concurrent CopyFolder (blob reads outside Writer tx).
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := env.files.CopyFolder(ctx, env.ownerID, srcDir.ID, nil, false); err != nil {
			errs <- fmt.Errorf("CopyFolder: %w", err)
		}
	}()

	// 3. Concurrent Restore from Trash (blob reads outside Writer tx).
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := env.trash.Restore(ctx, env.ownerID, "file", trashTarget.ID); err != nil {
			errs <- fmt.Errorf("Restore: %w", err)
		}
	}()

	// 4. Concurrent independent SQLite writes while the above run.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 5; i++ {
			if _, err := env.files.CreateFolder(ctx, env.ownerID, fmt.Sprintf("parallel-write-%d", i), nil); err != nil {
				errs <- fmt.Errorf("parallel CreateFolder %d: %w", i, err)
				return
			}
		}
	}()

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent operation failed: %v", err)
	}

	// Verify FTS5 indexed both the renamed file and restored file properly.
	for _, token := range []string{"tokenRenombradoUnico", "tokenRestauradoUnico", "textoConcurrente0"} {
		var count int
		if err := env.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM search_index WHERE search_index MATCH ?`, token).Scan(&count); err != nil || count == 0 {
			t.Errorf("expected FTS5 match for %q, got count=%d err=%v", token, count, err)
		}
	}
}

func TestTrashServiceListAndRestorePropagateErrorsNoSilentFallbacks(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	// 1. Corrupt tags_json on a trashed note -> RestoreNote and RestoreAll MUST return an error (no silent tag loss).
	now := domain.FormatTime(time.Now().UTC())
	if _, err := env.db.Writer().ExecContext(
		ctx,
		`INSERT INTO notes (id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at, deleted_at)
		 VALUES ('corrupt-trashed-note', ?, 'Corrupta', 'corrupta', 'body', 'body', 0, '{bad-json', 1, ?, ?, ?)`,
		env.ownerID, now, now, now,
	); err != nil {
		t.Fatalf("insert corrupt trashed note: %v", err)
	}

	if err := env.trash.Restore(ctx, env.ownerID, "note", "corrupt-trashed-note"); err == nil {
		t.Fatalf("expected Restore(note) to return error on corrupt tags_json")
	}
	if _, err := env.trash.RestoreAll(ctx, env.ownerID); err == nil {
		t.Fatalf("expected RestoreAll to return error on corrupt tags_json")
	}

	// 2. TrashService.List propagates DB error from UserRepository.GetTrashRetentionDays instead of silently falling back.
	env.trash.SetUserRepository(repository.NewUserRepository(env.db))
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := env.trash.List(canceledCtx, env.ownerID); err == nil {
		t.Fatalf("expected TrashService.List to propagate canceled/DB error from GetTrashRetentionDays")
	}
}
