package service

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/security"
)

func newShareTestSvc(t *testing.T, env *filesTestEnv) *ShareService {
	t.Helper()
	hasher := security.NewPasswordHasher(security.Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
	tm, err := security.NewTokenManager("0123456789abcdef0123456789abcdef", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewTokenManager: %v", err)
	}
	return NewShareService(
		repository.NewShareRepository(env.db),
		repository.NewFileRepository(env.db),
		repository.NewFolderRepository(env.db),
		repository.NewUserRepository(env.db),
		env.blobs,
		hasher,
		tm,
	)
}

func TestShareFileOpenAndPasswordProtected(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	shareSvc := newShareTestSvc(t, env)

	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "secreto.txt", "Contenido privado Nexxa")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}

	// 1. Open file share
	openLink, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
	})
	if err != nil {
		t.Fatalf("Create open share: %v", err)
	}
	if openLink.HasPassword || openLink.URL != "/s/"+openLink.Token {
		t.Fatalf("unexpected open share: %+v", openLink)
	}

	info, err := shareSvc.InspectPublic(ctx, openLink.Token)
	if err != nil || info.RequiresPassword || info.Name == nil || *info.Name != "secreto.txt" {
		t.Fatalf("InspectPublic open share failed: info=%+v err=%v", info, err)
	}

	prep, err := shareSvc.PrepareDownload(ctx, openLink.Token, "")
	if err != nil {
		t.Fatalf("PrepareDownload open share: %v", err)
	}
	data, _ := io.ReadAll(prep.BlobFile)
	_ = prep.BlobFile.Close()
	if string(data) != "Contenido privado Nexxa" {
		t.Errorf("downloaded content = %q", string(data))
	}

	// 2. Password-protected share hides name and size before unlock
	pw := "Clave2026!"
	lockedLink, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
		Password:   &pw,
	})
	if err != nil {
		t.Fatalf("Create locked share: %v", err)
	}

	lockedInfo, err := shareSvc.InspectPublic(ctx, lockedLink.Token)
	if err != nil {
		t.Fatalf("InspectPublic locked: %v", err)
	}
	if !lockedInfo.RequiresPassword || lockedInfo.Name != nil || lockedInfo.SizeBytes != nil {
		t.Fatalf("locked share must hide name/size before unlock: %+v", lockedInfo)
	}

	// Direct download without unlock must fail 401.
	var appErr *domain.AppError
	if _, err := shareSvc.PrepareDownload(ctx, lockedLink.Token, ""); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("expected 401 downloading locked share without unlock, got: %v", err)
	}

	// Wrong password fails 401.
	if _, err := shareSvc.UnlockPublic(ctx, lockedLink.Token, "wrong"); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong share password, got: %v", err)
	}

	// Valid password returns unlock_token and reveals metadata.
	unlocked, err := shareSvc.UnlockPublic(ctx, lockedLink.Token, pw)
	if err != nil {
		t.Fatalf("UnlockPublic valid: %v", err)
	}
	if unlocked.UnlockToken == "" || unlocked.Share.Name == nil || *unlocked.Share.Name != "secreto.txt" {
		t.Fatalf("unexpected unlock result: %+v", unlocked)
	}

	// Download with valid unlock_token succeeds.
	prep2, err := shareSvc.PrepareDownload(ctx, lockedLink.Token, unlocked.UnlockToken)
	if err != nil {
		t.Fatalf("PrepareDownload with unlock token: %v", err)
	}
	_ = prep2.BlobFile.Close()

	// Update share: clear password converts it to open link.
	cleared, err := shareSvc.Update(ctx, env.ownerID, lockedLink.ID, UpdateShareInput{ClearPassword: true})
	if err != nil || cleared.HasPassword {
		t.Fatalf("ClearPassword failed: %+v err=%v", cleared, err)
	}
	afterClear, err := shareSvc.InspectPublic(ctx, lockedLink.Token)
	if err != nil || afterClear.RequiresPassword || afterClear.Name == nil {
		t.Fatalf("expected open metadata after ClearPassword: %+v err=%v", afterClear, err)
	}
}

func TestShareFolderZIPStreamingExcludesTrashedFiles(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	shareSvc := newShareTestSvc(t, env)

	root, _ := env.files.CreateFolder(ctx, env.ownerID, "Paquete", nil)
	sub, _ := env.files.CreateFolder(ctx, env.ownerID, "Subcarpeta", &root.ID)
	_, _ = env.files.CreateFolder(ctx, env.ownerID, "CarpetaVacia", &root.ID)

	_, _ = env.files.CreateTextFile(ctx, env.ownerID, &root.ID, "raiz.txt", "Hola desde la raíz")
	_, _ = env.files.CreateTextFile(ctx, env.ownerID, &sub.ID, "anidado.txt", "Hola desde subcarpeta")
	trashedDoc, _ := env.files.CreateTextFile(ctx, env.ownerID, &root.ID, "borrado.txt", "NO debo aparecer")
	if err := env.files.DeleteFile(ctx, env.ownerID, trashedDoc.ID); err != nil {
		t.Fatalf("DeleteFile trashedDoc: %v", err)
	}

	link, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFolder,
		TargetID:   root.ID,
	})
	if err != nil {
		t.Fatalf("Create folder share: %v", err)
	}

	prep, err := shareSvc.PrepareDownload(ctx, link.Token, "")
	if err != nil {
		t.Fatalf("PrepareDownload folder: %v", err)
	}
	if prep.TargetType != domain.ShareTargetFolder || prep.FolderName != "Paquete" {
		t.Fatalf("unexpected prepared folder download: %+v", prep)
	}

	var buf bytes.Buffer
	if err := prep.StreamZIP(&buf); err != nil {
		t.Fatalf("StreamZIP error: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader error: %v", err)
	}

	entries := make(map[string]string)
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatalf("open zip entry %s: %v", zf.Name, err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		entries[zf.Name] = string(b)
	}

	if entries["raiz.txt"] != "Hola desde la raíz" {
		t.Errorf("missing or wrong raiz.txt in zip: %+v", entries)
	}
	if entries["Subcarpeta/anidado.txt"] != "Hola desde subcarpeta" {
		t.Errorf("missing or wrong Subcarpeta/anidado.txt in zip: %+v", entries)
	}
	if _, ok := entries["CarpetaVacia/"]; !ok {
		t.Errorf("expected empty folder entry CarpetaVacia/ in zip: %+v", entries)
	}
	if _, exists := entries["borrado.txt"]; exists {
		t.Errorf("trashed file borrado.txt MUST NOT be included in shared folder ZIP")
	}
}

func TestShareExpirationLimitConcurrencyRevocationAndTrashedTarget(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	shareSvc := newShareTestSvc(t, env)

	doc, _ := env.files.CreateTextFile(ctx, env.ownerID, nil, "limitado.txt", "solo 3 descargas")

	// 1. Expired share returns 410 SHARE_EXPIRED
	past := time.Now().UTC().Add(-time.Minute)
	expLink, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
		ExpiresAt:  &past,
	})
	if err != nil {
		t.Fatalf("Create expired share: %v", err)
	}
	var appErr *domain.AppError
	if _, err := shareSvc.InspectPublic(ctx, expLink.Token); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusGone {
		t.Fatalf("expected 410 for expired share, got: %v", err)
	}

	// 2. Concurrent max_downloads=3 with 10 goroutines -> strictly 3 succeed, 7 fail with 410.
	maxDL := 3
	limLink, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType:   domain.ShareTargetFile,
		TargetID:     doc.ID,
		MaxDownloads: &maxDL,
	})
	if err != nil {
		t.Fatalf("Create limited share: %v", err)
	}

	var (
		wg        sync.WaitGroup
		succeeded int32
		goneCount int32
	)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			prep, err := shareSvc.PrepareDownload(ctx, limLink.Token, "")
			if err == nil {
				_ = prep.BlobFile.Close()
				atomic.AddInt32(&succeeded, 1)
				return
			}
			var ae *domain.AppError
			if errors.As(err, &ae) && ae.HTTPStatus == http.StatusGone {
				atomic.AddInt32(&goneCount, 1)
			}
		}()
	}
	wg.Wait()
	if succeeded != 3 || goneCount != 7 {
		t.Fatalf("concurrent max_downloads=3: succeeded=%d gone=%d, want (3, 7)", succeeded, goneCount)
	}

	// 3. Revocation permanently deletes the share link from DB and listing.
	revLink, _ := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
	})
	if err := shareSvc.Revoke(ctx, env.ownerID, revLink.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if _, err := shareSvc.InspectPublic(ctx, revLink.Token); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 after revoke, got: %v", err)
	}
	allLinks, err := shareSvc.List(ctx, env.ownerID)
	if err != nil {
		t.Fatalf("List after revoke: %v", err)
	}
	for _, l := range allLinks {
		if l.ID == revLink.ID {
			t.Fatalf("revoked link %s must be permanently deleted from DB and listing", revLink.ID)
		}
	}

	// 4. Sending target file to Trash makes active share return 404 immediately,
	// and permanently purging the file deletes the share link row from DB.
	activeLink, _ := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
	})
	if err := env.files.DeleteFile(ctx, env.ownerID, doc.ID); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	if _, err := shareSvc.InspectPublic(ctx, activeLink.Token); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 when target file is trashed, got: %v", err)
	}
	if err := env.trash.PurgeItem(ctx, env.ownerID, "file", doc.ID); err != nil {
		t.Fatalf("PurgeItem doc: %v", err)
	}
	afterPurgeLinks, err := shareSvc.ListByTarget(ctx, env.ownerID, domain.ShareTargetFile, doc.ID)
	if err != nil {
		t.Fatalf("ListByTarget after purge: %v", err)
	}
	if len(afterPurgeLinks) != 0 {
		t.Fatalf("expected 0 share links remaining after permanently purging target file, got %d", len(afterPurgeLinks))
	}
}

func TestShareRangeDownloadCountingAndBlobOpenBeforeIncrement(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	shareSvc := newShareTestSvc(t, env)

	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "video.txt", "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}

	maxDL := 1
	link, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType:   domain.ShareTargetFile,
		TargetID:     doc.ID,
		MaxDownloads: &maxDL,
	})
	if err != nil {
		t.Fatalf("Create share: %v", err)
	}

	// 1. 2-byte Range probe (bytes=0-1) must NOT consume max_downloads.
	prepProbe, err := shareSvc.PrepareDownloadWithRange(ctx, link.Token, "", "bytes=0-1")
	if err != nil {
		t.Fatalf("Range probe failed: %v", err)
	}
	_ = prepProbe.BlobFile.Close()

	// Mid-file range (bytes=10-20) must NOT consume max_downloads.
	prepMid, err := shareSvc.PrepareDownloadWithRange(ctx, link.Token, "", "bytes=10-20")
	if err != nil {
		t.Fatalf("Mid-file range failed: %v", err)
	}
	_ = prepMid.BlobFile.Close()

	// 2. Full Range (bytes=0-) consumes the single allowed download.
	prepFull, err := shareSvc.PrepareDownloadWithRange(ctx, link.Token, "", "bytes=0-")
	if err != nil {
		t.Fatalf("Initial full range failed: %v", err)
	}
	_ = prepFull.BlobFile.Close()

	// 3. Subsequent download must now return 410 SHARE_EXPIRED.
	var appErr *domain.AppError
	if _, err := shareSvc.PrepareDownloadWithRange(ctx, link.Token, "", ""); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusGone {
		t.Fatalf("expected 410 after 1 counted download, got: %v", err)
	}

	// 4. Missing physical blob must fail WITHOUT incrementing download_count.
	doc2, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "perdido.txt", "contenido temporal")
	if err != nil {
		t.Fatalf("CreateTextFile doc2: %v", err)
	}
	link2, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType:   domain.ShareTargetFile,
		TargetID:     doc2.ID,
		MaxDownloads: &maxDL,
	})
	if err != nil {
		t.Fatalf("Create share 2: %v", err)
	}
	_ = env.blobs.Delete(doc2.BlobID)
	if _, err := shareSvc.PrepareDownload(ctx, link2.Token, ""); err == nil {
		t.Fatalf("expected error opening deleted blob")
	}
	links, _ := shareSvc.ListByTarget(ctx, env.ownerID, domain.ShareTargetFile, doc2.ID)
	if len(links) != 1 || links[0].DownloadCount != 0 {
		t.Fatalf("download_count should remain 0 when blobs.Open fails, got: %+v", links)
	}
}
