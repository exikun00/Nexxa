package service

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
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

	// 1. Expired share returns 410 SHARE_EXPIRED (create in future, then advance clock past expires_at)
	baseNow := time.Now().UTC()
	shareSvc.nowFn = func() time.Time { return baseNow }
	futureExp := baseNow.Add(time.Minute)
	expLink, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
		ExpiresAt:  &futureExp,
	})
	if err != nil {
		t.Fatalf("Create future share: %v", err)
	}
	shareSvc.nowFn = func() time.Time { return baseNow.Add(2 * time.Minute) }
	var appErr *domain.AppError
	if _, err := shareSvc.InspectPublic(ctx, expLink.Token); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusGone {
		t.Fatalf("expected 410 for expired share, got: %v", err)
	}
	shareSvc.nowFn = time.Now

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
	// 1. Suffix Range (bytes=-999999) MUST consume max_downloads=1 and disable Range serving.
	suffixLink, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType:   domain.ShareTargetFile,
		TargetID:     doc.ID,
		MaxDownloads: &maxDL,
	})
	if err != nil {
		t.Fatalf("Create suffixLink: %v", err)
	}
	prepSuffix, err := shareSvc.PrepareDownloadWithRange(ctx, suffixLink.Token, "", "bytes=-999999")
	if err != nil {
		t.Fatalf("first download with suffix Range failed: %v", err)
	}
	if !prepSuffix.DisableRange {
		t.Fatalf("expected DisableRange=true when max_downloads != nil")
	}
	_ = prepSuffix.BlobFile.Close()

	var appErr *domain.AppError
	if _, err := shareSvc.PrepareDownloadWithRange(ctx, suffixLink.Token, "", "bytes=-999999"); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusGone {
		t.Fatalf("expected 410 on second suffix Range download, got: %v", err)
	}

	// 2. Probe + offset bypass (bytes=0-1 followed by bytes=2-) MUST NOT bypass max_downloads=1.
	splitLink, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType:   domain.ShareTargetFile,
		TargetID:     doc.ID,
		MaxDownloads: &maxDL,
	})
	if err != nil {
		t.Fatalf("Create splitLink: %v", err)
	}
	prepProbe, err := shareSvc.PrepareDownloadWithRange(ctx, splitLink.Token, "", "bytes=0-1")
	if err != nil {
		t.Fatalf("first download with bytes=0-1 failed: %v", err)
	}
	if !prepProbe.DisableRange {
		t.Fatalf("expected DisableRange=true for max_downloads link")
	}
	_ = prepProbe.BlobFile.Close()

	if _, err := shareSvc.PrepareDownloadWithRange(ctx, splitLink.Token, "", "bytes=2-"); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusGone {
		t.Fatalf("expected 410 on bytes=2- after bytes=0-1 consumed max_downloads=1, got: %v", err)
	}

	// 3. Unlimited share (max_downloads == nil) preserves Range support (DisableRange=false)
	// and avoids inflating download_count on 2-byte probes or mid-file chunks.
	unlimitedLink, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
	})
	if err != nil {
		t.Fatalf("Create unlimitedLink: %v", err)
	}
	prepUnlimProbe, err := shareSvc.PrepareDownloadWithRange(ctx, unlimitedLink.Token, "", "bytes=0-1")
	if err != nil {
		t.Fatalf("unlimited probe failed: %v", err)
	}
	if prepUnlimProbe.DisableRange {
		t.Fatalf("expected DisableRange=false when max_downloads == nil")
	}
	_ = prepUnlimProbe.BlobFile.Close()

	prepUnlimMid, err := shareSvc.PrepareDownloadWithRange(ctx, unlimitedLink.Token, "", "bytes=10-20")
	if err != nil {
		t.Fatalf("unlimited mid range failed: %v", err)
	}
	_ = prepUnlimMid.BlobFile.Close()

	prepUnlimFull, err := shareSvc.PrepareDownloadWithRange(ctx, unlimitedLink.Token, "", "bytes=0-")
	if err != nil {
		t.Fatalf("unlimited full range failed: %v", err)
	}
	_ = prepUnlimFull.BlobFile.Close()

	allUnlim, err := shareSvc.ListByTarget(ctx, env.ownerID, domain.ShareTargetFile, doc.ID)
	if err != nil {
		t.Fatalf("ListByTarget: %v", err)
	}
	for _, l := range allUnlim {
		if l.ID == unlimitedLink.ID && l.DownloadCount != 1 {
			t.Fatalf("unlimited link download_count = %d, want 1", l.DownloadCount)
		}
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

func TestSharePasswordChangeInvalidatesPriorUnlockToken(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	shareSvc := newShareTestSvc(t, env)

	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "confidencial.txt", "dato secreto")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}

	oldPW := "ClaveVieja1!"
	link, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
		Password:   &oldPW,
	})
	if err != nil {
		t.Fatalf("Create share: %v", err)
	}

	oldUnlocked, err := shareSvc.UnlockPublic(ctx, link.Token, oldPW)
	if err != nil {
		t.Fatalf("UnlockPublic old password: %v", err)
	}

	// Prior unlock token works before password change.
	prep1, err := shareSvc.PrepareDownload(ctx, link.Token, oldUnlocked.UnlockToken)
	if err != nil {
		t.Fatalf("PrepareDownload with old token before change: %v", err)
	}
	_ = prep1.BlobFile.Close()

	// Change password -> old unlock token must fail immediately with 401.
	newPW := "ClaveNueva2!"
	if _, err := shareSvc.Update(ctx, env.ownerID, link.ID, UpdateShareInput{Password: &newPW}); err != nil {
		t.Fatalf("Update share password: %v", err)
	}

	var appErr *domain.AppError
	if _, err := shareSvc.PrepareDownload(ctx, link.Token, oldUnlocked.UnlockToken); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("expected 401 for prior unlock token after password change, got: %v", err)
	}

	// Unlock with new password succeeds.
	newUnlocked, err := shareSvc.UnlockPublic(ctx, link.Token, newPW)
	if err != nil {
		t.Fatalf("UnlockPublic new password: %v", err)
	}
	prep2, err := shareSvc.PrepareDownload(ctx, link.Token, newUnlocked.UnlockToken)
	if err != nil {
		t.Fatalf("PrepareDownload with new token: %v", err)
	}
	_ = prep2.BlobFile.Close()

	// Re-setting even the same password generates a new salt/hash and invalidates prior unlock token.
	if _, err := shareSvc.Update(ctx, env.ownerID, link.ID, UpdateShareInput{Password: &newPW}); err != nil {
		t.Fatalf("Update share re-hash same password: %v", err)
	}
	if _, err := shareSvc.PrepareDownload(ctx, link.Token, newUnlocked.UnlockToken); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("expected 401 after re-hashing password, got: %v", err)
	}
}

func TestSoftDeleteRevokesSharesPublishesSSEAndPreventsResurrection(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	shareRepo := repository.NewShareRepository(env.db)
	shareSvc := newShareTestSvc(t, env)

	hub := NewEventHub()
	defer hub.Close()
	env.files.SetEventHub(hub)
	env.files.SetShareRepository(shareRepo)
	shareSvc.SetEventHub(hub)

	subscribeShare := func(token string) <-chan RealtimeEvent {
		t.Helper()
		ch, unsub, err := hub.SubscribePublicShare(token, env.ownerID, "127.0.0.1")
		if err != nil {
			t.Fatalf("SubscribePublicShare(%s): %v", token, err)
		}
		t.Cleanup(unsub)
		return ch
	}

	expectShareRevoked := func(ch <-chan RealtimeEvent, label string) {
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

	// 1. DeleteFile revokes share immediately, emits share.revoked, and RestoreItem does NOT resurrect it.
	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "resurreccion.txt", "no resucitar")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}
	fileShare, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
	})
	if err != nil {
		t.Fatalf("Create file share: %v", err)
	}
	fileCh := subscribeShare(fileShare.Token)

	if err := env.files.DeleteFile(ctx, env.ownerID, doc.ID); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	expectShareRevoked(fileCh, "DeleteFile")

	// Restore file from Trash -> old public link MUST stay dead.
	if err := env.trash.Restore(ctx, env.ownerID, "file", doc.ID); err != nil {
		t.Fatalf("Restore file: %v", err)
	}
	var appErr *domain.AppError
	if _, err := shareSvc.InspectPublic(ctx, fileShare.Token); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 after restoring trashed file (share must not resurrect), got: %v", err)
	}
	remFileLinks, err := shareSvc.ListByTarget(ctx, env.ownerID, domain.ShareTargetFile, doc.ID)
	if err != nil || len(remFileLinks) != 0 {
		t.Fatalf("expected 0 share links for restored file, got %d err=%v", len(remFileLinks), err)
	}

	// 2. DeleteFolder revokes shares on root folder, nested subfolder, and files in subtree,
	// publishes share.revoked for each, leaves unrelated sibling share intact, and never resurrects on restore.
	rootDir, err := env.files.CreateFolder(ctx, env.ownerID, "Proyecto", nil)
	if err != nil {
		t.Fatalf("CreateFolder root: %v", err)
	}
	subDir, err := env.files.CreateFolder(ctx, env.ownerID, "Sub", &rootDir.ID)
	if err != nil {
		t.Fatalf("CreateFolder sub: %v", err)
	}
	rootFile, err := env.files.CreateTextFile(ctx, env.ownerID, &rootDir.ID, "a.txt", "root file")
	if err != nil {
		t.Fatalf("CreateTextFile rootFile: %v", err)
	}
	subFile, err := env.files.CreateTextFile(ctx, env.ownerID, &subDir.ID, "b.txt", "sub file")
	if err != nil {
		t.Fatalf("CreateTextFile subFile: %v", err)
	}
	siblingDir, err := env.files.CreateFolder(ctx, env.ownerID, "Otro", nil)
	if err != nil {
		t.Fatalf("CreateFolder sibling: %v", err)
	}
	siblingFile, err := env.files.CreateTextFile(ctx, env.ownerID, &siblingDir.ID, "c.txt", "sibling file")
	if err != nil {
		t.Fatalf("CreateTextFile siblingFile: %v", err)
	}

	shRoot, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{TargetType: domain.ShareTargetFolder, TargetID: rootDir.ID})
	if err != nil {
		t.Fatalf("Create shRoot: %v", err)
	}
	shSub, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{TargetType: domain.ShareTargetFolder, TargetID: subDir.ID})
	if err != nil {
		t.Fatalf("Create shSub: %v", err)
	}
	shRootFile, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{TargetType: domain.ShareTargetFile, TargetID: rootFile.ID})
	if err != nil {
		t.Fatalf("Create shRootFile: %v", err)
	}
	shSubFile, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{TargetType: domain.ShareTargetFile, TargetID: subFile.ID})
	if err != nil {
		t.Fatalf("Create shSubFile: %v", err)
	}
	shSibling, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{TargetType: domain.ShareTargetFile, TargetID: siblingFile.ID})
	if err != nil {
		t.Fatalf("Create shSibling: %v", err)
	}

	chRoot := subscribeShare(shRoot.Token)
	chSub := subscribeShare(shSub.Token)
	chRootFile := subscribeShare(shRootFile.Token)
	chSubFile := subscribeShare(shSubFile.Token)
	chSibling := subscribeShare(shSibling.Token)

	if err := env.files.DeleteFolder(ctx, env.ownerID, rootDir.ID); err != nil {
		t.Fatalf("DeleteFolder: %v", err)
	}

	expectShareRevoked(chRoot, "DeleteFolder(root)")
	expectShareRevoked(chSub, "DeleteFolder(sub)")
	expectShareRevoked(chRootFile, "DeleteFolder(rootFile)")
	expectShareRevoked(chSubFile, "DeleteFolder(subFile)")

	// Unrelated sibling share MUST NOT be revoked.
	select {
	case ev := <-chSibling:
		t.Fatalf("unrelated sibling share unexpectedly received event: %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
	if _, err := shareSvc.InspectPublic(ctx, shSibling.Token); err != nil {
		t.Fatalf("unrelated sibling share should remain active, got: %v", err)
	}

	// Restore root folder -> none of the 4 subtree shares may resurrect.
	if err := env.trash.Restore(ctx, env.ownerID, "folder", rootDir.ID); err != nil {
		t.Fatalf("Restore folder: %v", err)
	}
	for _, tok := range []string{shRoot.Token, shSub.Token, shRootFile.Token, shSubFile.Token} {
		if _, err := shareSvc.InspectPublic(ctx, tok); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
			t.Fatalf("expected 404 after restoring folder for revoked token %s, got: %v", tok, err)
		}
	}
}

func TestShareServiceStrictValidationBlobPrecheckZIPStoreAndDBErrors(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	shareSvc := newShareTestSvc(t, env)

	fixedNow := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	shareSvc.nowFn = func() time.Time { return fixedNow }

	// 1. Create and Update MUST reject expires_at <= now with 400 VALIDATION_ERROR.
	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "exp.txt", "contenido")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}

	var appErr *domain.AppError
	for _, badTime := range []time.Time{fixedNow, fixedNow.Add(-time.Second), fixedNow.Add(-time.Hour)} {
		tCopy := badTime
		if _, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
			TargetType: domain.ShareTargetFile,
			TargetID:   doc.ID,
			ExpiresAt:  &tCopy,
		}); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusBadRequest || appErr.Code != domain.ErrCodeValidation {
			t.Fatalf("Create with expires_at=%v: want 400 VALIDATION_ERROR, got %v", tCopy, err)
		}
	}

	futureExp := fixedNow.Add(time.Hour)
	link, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
		ExpiresAt:  &futureExp,
	})
	if err != nil {
		t.Fatalf("Create with future expires_at: %v", err)
	}

	for _, badTime := range []time.Time{fixedNow, fixedNow.Add(-time.Minute)} {
		tCopy := badTime
		if _, err := shareSvc.Update(ctx, env.ownerID, link.ID, UpdateShareInput{
			HasExpiresAt: true,
			ExpiresAt:    &tCopy,
		}); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusBadRequest || appErr.Code != domain.ErrCodeValidation {
			t.Fatalf("Update with expires_at=%v: want 400 VALIDATION_ERROR, got %v", tCopy, err)
		}
	}
	// Clearing expires_at (nil) and setting a later future expires_at still work.
	if _, err := shareSvc.Update(ctx, env.ownerID, link.ID, UpdateShareInput{HasExpiresAt: true, ExpiresAt: nil}); err != nil {
		t.Fatalf("Update clear expires_at: %v", err)
	}

	// 2. Folder ZIP: precompressed files use zip.Store while plain text/JSON use zip.Deflate,
	// AND missing physical blob returns 404 WITHOUT burning max_downloads.
	folder, err := env.files.CreateFolder(ctx, env.ownerID, "PaqueteZIP", nil)
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	if _, err := env.files.CreateTextFile(ctx, env.ownerID, &folder.ID, "notas.txt", "texto plano repetitivo repetitivo repetitivo"); err != nil {
		t.Fatalf("CreateTextFile txt: %v", err)
	}
	if _, err := env.files.CreateTextFile(ctx, env.ownerID, &folder.ID, "config.json", `{"hello":"world","hello2":"world"}`); err != nil {
		t.Fatalf("CreateTextFile json: %v", err)
	}
	jpgFile, err := env.files.UploadFile(ctx, env.ownerID, &folder.ID, "FOTO.JPG", bytes.NewReader([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}))
	if err != nil {
		t.Fatalf("UploadFile jpg: %v", err)
	}
	if _, err := env.files.UploadFile(ctx, env.ownerID, &folder.ID, "video.mp4", bytes.NewReader([]byte("fake-mp4-data"))); err != nil {
		t.Fatalf("UploadFile mp4: %v", err)
	}
	if _, err := env.files.UploadFile(ctx, env.ownerID, &folder.ID, "doc.pdf", bytes.NewReader([]byte("%PDF-1.7\nbody"))); err != nil {
		t.Fatalf("UploadFile pdf: %v", err)
	}
	if _, err := env.files.UploadFile(ctx, env.ownerID, &folder.ID, "archivo.zip", bytes.NewReader([]byte("PK\x03\x04dummy"))); err != nil {
		t.Fatalf("UploadFile zip: %v", err)
	}

	maxOne := 1
	folderLink, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType:   domain.ShareTargetFolder,
		TargetID:     folder.ID,
		MaxDownloads: &maxOne,
	})
	if err != nil {
		t.Fatalf("Create folder share: %v", err)
	}

	// Delete physical blob of jpgFile -> PrepareDownloadWithRange MUST return 404 and NOT burn download_count!
	jpgPayload := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}
	if err := env.blobs.Delete(jpgFile.BlobID); err != nil {
		t.Fatalf("delete jpg blob: %v", err)
	}
	if _, err := shareSvc.PrepareDownloadWithRange(ctx, folderLink.Token, "", ""); !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusNotFound {
		t.Fatalf("expected 404 when folder ZIP blob is missing, got: %v", err)
	}
	pubInfo, err := shareSvc.InspectPublic(ctx, folderLink.Token)
	if err != nil {
		t.Fatalf("InspectPublic after missing-blob folder download: %v", err)
	}
	if pubInfo.RemainingDownloads == nil || *pubInfo.RemainingDownloads != 1 {
		t.Fatalf("remaining_downloads was burned on missing blob: got %v, want 1", pubInfo.RemainingDownloads)
	}

	// Restore physical blob -> download succeeds and uses zip.Store / zip.Deflate accurately.
	stagedRestore, err := env.blobs.StageBytes(jpgPayload, 1024)
	if err != nil {
		t.Fatalf("StageBytes restore: %v", err)
	}
	if _, _, err := stagedRestore.CommitCAS(); err != nil {
		t.Fatalf("CommitCAS restore: %v", err)
	}

	prep, err := shareSvc.PrepareDownloadWithRange(ctx, folderLink.Token, "", "")
	if err != nil {
		t.Fatalf("PrepareDownloadWithRange after restoring blob: %v", err)
	}
	var zipBuf bytes.Buffer
	if err := prep.StreamZIP(&zipBuf); err != nil {
		t.Fatalf("StreamZIP: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	methods := make(map[string]uint16, len(zr.File))
	for _, zf := range zr.File {
		methods[zf.Name] = zf.Method
	}
	for _, storeName := range []string{"FOTO.JPG", "video.mp4", "doc.pdf", "archivo.zip"} {
		if methods[storeName] != zip.Store {
			t.Errorf("zip entry %q method = %d, want zip.Store (%d)", storeName, methods[storeName], zip.Store)
		}
	}
	for _, deflateName := range []string{"notas.txt", "config.json"} {
		if methods[deflateName] != zip.Deflate {
			t.Errorf("zip entry %q method = %d, want zip.Deflate (%d)", deflateName, methods[deflateName], zip.Deflate)
		}
	}

	// 3. List, ListByTarget, and Update return "(eliminado)" ONLY on ErrCodeNotFound,
	// and MUST propagate real SQLite errors instead of masking them as "(eliminado)".
	env2 := newFilesTestEnv(t)
	shareSvc2 := newShareTestSvc(t, env2)
	targetDoc, err := env2.files.CreateTextFile(ctx, env2.ownerID, nil, "real.txt", "hola")
	if err != nil {
		t.Fatalf("CreateTextFile env2: %v", err)
	}
	link2, err := shareSvc2.Create(ctx, env2.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   targetDoc.ID,
	})
	if err != nil {
		t.Fatalf("Create link2: %v", err)
	}

	// Simulate soft-deleted/missing target directly in files table (without revoking share_links) -> "(eliminado)".
	if _, err := env2.db.Writer().ExecContext(ctx, `UPDATE files SET deleted_at = ? WHERE id = ?`, domain.FormatTime(time.Now().UTC()), targetDoc.ID); err != nil {
		t.Fatalf("soft-delete targetDoc in SQL: %v", err)
	}
	listedDeleted, err := shareSvc2.List(ctx, env2.ownerID)
	if err != nil || len(listedDeleted) != 1 || listedDeleted[0].TargetName != "(eliminado)" {
		t.Fatalf("List with not-found target = (%+v, %v), want TargetName='(eliminado)'", listedDeleted, err)
	}
	byTargetDeleted, err := shareSvc2.ListByTarget(ctx, env2.ownerID, domain.ShareTargetFile, targetDoc.ID)
	if err != nil || len(byTargetDeleted) != 1 || byTargetDeleted[0].TargetName != "(eliminado)" {
		t.Fatalf("ListByTarget with not-found target = (%+v, %v), want TargetName='(eliminado)'", byTargetDeleted, err)
	}
	maxTwo := 2
	updatedDeleted, err := shareSvc2.Update(ctx, env2.ownerID, link2.ID, UpdateShareInput{HasMaxDownloads: true, MaxDownloads: &maxTwo})
	if err != nil || updatedDeleted.TargetName != "(eliminado)" {
		t.Fatalf("Update with not-found target = (%+v, %v), want TargetName='(eliminado)'", updatedDeleted, err)
	}

	// Now simulate a real SQLite failure on files table while share_links queries still work.
	if _, err := env2.db.Writer().ExecContext(ctx, `PRAGMA foreign_keys = OFF; DROP TABLE files;`); err != nil {
		t.Fatalf("drop files table to simulate DB error: %v", err)
	}
	if _, err := shareSvc2.List(ctx, env2.ownerID); err == nil {
		t.Fatalf("List MUST propagate real SQLite error instead of falling back to '(eliminado)'")
	}
	if _, err := shareSvc2.ListByTarget(ctx, env2.ownerID, domain.ShareTargetFile, targetDoc.ID); err == nil {
		t.Fatalf("ListByTarget MUST propagate real SQLite error instead of falling back to '(eliminado)'")
	}
	maxThree := 3
	if _, err := shareSvc2.Update(ctx, env2.ownerID, link2.ID, UpdateShareInput{HasMaxDownloads: true, MaxDownloads: &maxThree}); err == nil {
		t.Fatalf("Update MUST propagate real SQLite error instead of falling back to '(eliminado)'")
	}
}

func TestShareServicePasswordContextCancellation(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	shareSvc := newShareTestSvc(t, env)

	doc, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "ctx.txt", "data")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}
	pass := "SecretPass#1"
	link, err := shareSvc.Create(ctx, env.ownerID, CreateShareInput{
		TargetType: domain.ShareTargetFile,
		TargetID:   doc.ID,
		Password:   &pass,
	})
	if err != nil {
		t.Fatalf("Create share: %v", err)
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	if _, err := shareSvc.UnlockPublic(canceledCtx, link.Token, pass); !errors.Is(err, context.Canceled) {
		t.Fatalf("UnlockPublic with cancelled ctx err = %v, want context.Canceled", err)
	}
}

func TestShareFolderZIPPinnedDescriptorsSurviveConcurrentBlobDeletion(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	shareSvc := newShareTestSvc(t, env)

	root, err := env.files.CreateFolder(ctx, env.ownerID, "PinnedZIP", nil)
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	// Two files with identical content share the exact same CAS blob, plus a second distinct blob.
	f1, err := env.files.CreateTextFile(ctx, env.ownerID, &root.ID, "copy1.txt", "contenido-compartido-estable")
	if err != nil {
		t.Fatalf("CreateTextFile f1: %v", err)
	}
	f2, err := env.files.CreateTextFile(ctx, env.ownerID, &root.ID, "copy2.txt", "contenido-compartido-estable")
	if err != nil {
		t.Fatalf("CreateTextFile f2: %v", err)
	}
	f3, err := env.files.CreateTextFile(ctx, env.ownerID, &root.ID, "unico.txt", "contenido-unico-intacto")
	if err != nil {
		t.Fatalf("CreateTextFile f3: %v", err)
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
		t.Fatalf("PrepareDownload: %v", err)
	}
	defer func() { _ = prep.Close() }()

	// Simulate owner purging every physical blob from disk AFTER prepare but BEFORE streaming ZIP.
	if err := env.blobs.Delete(f1.BlobID); err != nil {
		t.Fatalf("delete f1/f2 blob: %v", err)
	}
	if f2.BlobID != f1.BlobID {
		if err := env.blobs.Delete(f2.BlobID); err != nil {
			t.Fatalf("delete f2 blob: %v", err)
		}
	}
	if err := env.blobs.Delete(f3.BlobID); err != nil {
		t.Fatalf("delete f3 blob: %v", err)
	}

	var buf bytes.Buffer
	if err := prep.StreamZIP(&buf); err != nil {
		t.Fatalf("StreamZIP failed after concurrent blob deletion: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader failed (corrupt ZIP): %v", err)
	}
	got := make(map[string]string, len(zr.File))
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatalf("open %s: %v", zf.Name, err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", zf.Name, err)
		}
		got[zf.Name] = string(b)
	}
	if got["copy1.txt"] != "contenido-compartido-estable" ||
		got["copy2.txt"] != "contenido-compartido-estable" ||
		got["unico.txt"] != "contenido-unico-intacto" {
		t.Fatalf("unexpected ZIP contents after concurrent blob deletion: %+v", got)
	}
}

func TestShareResolveOwnerThemeLogsDBErrorWithoutSwallowing(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	shareSvc := newShareTestSvc(t, env)

	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	// 1. Non-existent owner (sql.ErrNoRows) uses default theme silently with NO warning log.
	c, m := shareSvc.resolveOwnerTheme(ctx, "nonexistent-owner-id")
	if c != domain.ThemePeriwinkle || m != domain.ThemeModeLight {
		t.Fatalf("missing owner theme = (%q, %q), want (periwinkle, light)", c, m)
	}
	if logBuf.Len() != 0 {
		t.Fatalf("expected no warning log for sql.ErrNoRows, got: %s", logBuf.String())
	}

	// 2. Real SQLite error logs a structured WARN before returning default theme.
	if _, err := env.db.Writer().ExecContext(ctx, `PRAGMA foreign_keys = OFF; DROP TABLE users;`); err != nil {
		t.Fatalf("drop users table: %v", err)
	}
	c, m = shareSvc.resolveOwnerTheme(ctx, env.ownerID)
	if c != domain.ThemePeriwinkle || m != domain.ThemeModeLight {
		t.Fatalf("db-error theme = (%q, %q), want (periwinkle, light)", c, m)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "level=WARN") || !strings.Contains(logs, "failed to load share owner theme") || !strings.Contains(logs, env.ownerID) {
		t.Fatalf("expected structured WARN log on real DB error, got:\n%s", logs)
	}
}
