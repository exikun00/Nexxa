package service

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
)

func TestJanitorOrphanCASBlobGCAndCleanShutdown(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	fileRepo := repository.NewFileRepository(env.db)
	shareRepo := repository.NewShareRepository(env.db)
	env.janitor.SetFileRepository(fileRepo)
	env.janitor.SetShareRepository(shareRepo)

	// 1. Create a referenced file and backdate its blob > 2h (MUST NOT be deleted by GC).
	refFile, err := env.files.UploadFile(ctx, env.ownerID, nil, "activo.txt", bytes.NewReader([]byte("referenced content")))
	if err != nil {
		t.Fatalf("upload active file: %v", err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)

	// Backdate referenced blob directly via Blobs dir walk.
	setBlobMtime := func(blobID string, modTime time.Time) {
		t.Helper()
		f, err := env.blobs.Open(blobID)
		if err != nil {
			t.Fatalf("open blob %s: %v", blobID, err)
		}
		p := f.Name()
		_ = f.Close()
		if err := os.Chtimes(p, modTime, modTime); err != nil {
			t.Fatalf("chtimes %s: %v", p, err)
		}
	}
	setBlobMtime(refFile.BlobID, oldTime)

	// 2. Stage & commit an unreferenced orphan blob older than 1h (MUST be deleted by GC).
	sOrphanOld, err := env.blobs.StageBytes([]byte("old orphan cas blob"), 1024)
	if err != nil {
		t.Fatalf("StageBytes old orphan: %v", err)
	}
	orphanOldID, _, err := sOrphanOld.CommitCAS()
	if err != nil {
		t.Fatalf("CommitCAS old orphan: %v", err)
	}
	setBlobMtime(orphanOldID, oldTime)

	// 3. Stage & commit a fresh unreferenced blob (< 1h old) (MUST NOT be deleted to avoid upload race).
	sOrphanFresh, err := env.blobs.StageBytes([]byte("fresh orphan cas blob"), 1024)
	if err != nil {
		t.Fatalf("StageBytes fresh orphan: %v", err)
	}
	orphanFreshID, _, err := sOrphanFresh.CommitCAS()
	if err != nil {
		t.Fatalf("CommitCAS fresh orphan: %v", err)
	}

	// 4. Insert an orphaned share link pointing to a nonexistent file (MUST be cleaned up).
	now := time.Now().UTC()
	if err := shareRepo.Create(ctx, domain.ShareLink{
		ID:         "orphan-share-1",
		OwnerID:    env.ownerID,
		Token:      "orphan-token-1",
		TargetType: domain.ShareTargetFile,
		TargetID:   "nonexistent-file-id",
		CreatedAt:  now,
		UpdatedAt:  now,
	}); err != nil {
		t.Fatalf("create orphan share link: %v", err)
	}

	env.janitor.RunOnce(ctx)

	if env.blobs.Exists(orphanOldID) {
		t.Errorf("expected old orphan CAS blob %s to be garbage-collected", orphanOldID)
	}
	if !env.blobs.Exists(orphanFreshID) {
		t.Errorf("expected fresh unreferenced blob %s (<1h) to be preserved", orphanFreshID)
	}
	if !env.blobs.Exists(refFile.BlobID) {
		t.Errorf("expected referenced blob %s to be preserved", refFile.BlobID)
	}
	links, err := shareRepo.ListByOwner(ctx, env.ownerID)
	if err != nil {
		t.Fatalf("ListByOwner: %v", err)
	}
	if len(links) != 0 {
		t.Errorf("expected orphaned share link to be deleted, got %d links", len(links))
	}

	// 5. Verify Start + cancel + Wait drains goroutine cleanly under -race before DB closes.
	jCtx, cancel := context.WithCancel(ctx)
	env.janitor.initialDelay = 5 * time.Millisecond
	env.janitor.interval = 10 * time.Millisecond
	env.janitor.Start(jCtx)

	time.Sleep(25 * time.Millisecond)
	cancel()

	done := make(chan struct{})
	go func() {
		env.janitor.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("janitor.Wait() did not return promptly after context cancel")
	}
}

func TestJanitorCleansExpiredAndExhaustedShareLinks(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	shareRepo := repository.NewShareRepository(env.db)
	env.janitor.SetShareRepository(shareRepo)

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	env.janitor.nowFn = func() time.Time { return now }

	activeFile, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "vivo.txt", "activo")
	if err != nil {
		t.Fatalf("CreateTextFile activeFile: %v", err)
	}
	trashedFile, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "papelera.txt", "borrado")
	if err != nil {
		t.Fatalf("CreateTextFile trashedFile: %v", err)
	}
	if err := env.files.DeleteFile(ctx, env.ownerID, trashedFile.ID); err != nil {
		t.Fatalf("DeleteFile trashedFile: %v", err)
	}

	expOld := now.Add(-25 * time.Hour)
	expRecent := now.Add(-2 * time.Hour)
	expFuture := now.Add(24 * time.Hour)
	max1 := 1
	max5 := 5

	seed := []domain.ShareLink{
		{
			ID:         "keep-active",
			OwnerID:    env.ownerID,
			Token:      "tok-keep-active",
			TargetType: domain.ShareTargetFile,
			TargetID:   activeFile.ID,
			ExpiresAt:  &expFuture,
			CreatedAt:  now.Add(-48 * time.Hour),
			UpdatedAt:  now.Add(-48 * time.Hour),
		},
		{
			ID:         "keep-recent-expired",
			OwnerID:    env.ownerID,
			Token:      "tok-keep-recent-expired",
			TargetType: domain.ShareTargetFile,
			TargetID:   activeFile.ID,
			ExpiresAt:  &expRecent,
			CreatedAt:  now.Add(-48 * time.Hour),
			UpdatedAt:  now.Add(-48 * time.Hour),
		},
		{
			ID:         "purge-old-expired",
			OwnerID:    env.ownerID,
			Token:      "tok-purge-old-expired",
			TargetType: domain.ShareTargetFile,
			TargetID:   activeFile.ID,
			ExpiresAt:  &expOld,
			CreatedAt:  now.Add(-72 * time.Hour),
			UpdatedAt:  now.Add(-72 * time.Hour),
		},
		{
			ID:            "keep-recent-exhausted",
			OwnerID:       env.ownerID,
			Token:         "tok-keep-recent-exhausted",
			TargetType:    domain.ShareTargetFile,
			TargetID:      activeFile.ID,
			MaxDownloads:  &max1,
			DownloadCount: 1,
			CreatedAt:     now.Add(-48 * time.Hour),
			UpdatedAt:     now.Add(-2 * time.Hour),
		},
		{
			ID:            "purge-old-exhausted",
			OwnerID:       env.ownerID,
			Token:         "tok-purge-old-exhausted",
			TargetType:    domain.ShareTargetFile,
			TargetID:      activeFile.ID,
			MaxDownloads:  &max1,
			DownloadCount: 1,
			CreatedAt:     now.Add(-72 * time.Hour),
			UpdatedAt:     now.Add(-25 * time.Hour),
		},
		{
			ID:            "keep-partial-limit",
			OwnerID:       env.ownerID,
			Token:         "tok-keep-partial-limit",
			TargetType:    domain.ShareTargetFile,
			TargetID:      activeFile.ID,
			MaxDownloads:  &max5,
			DownloadCount: 2,
			CreatedAt:     now.Add(-72 * time.Hour),
			UpdatedAt:     now.Add(-48 * time.Hour),
		},
		{
			ID:         "purge-trashed-target",
			OwnerID:    env.ownerID,
			Token:      "tok-purge-trashed-target",
			TargetType: domain.ShareTargetFile,
			TargetID:   trashedFile.ID,
			CreatedAt:  now.Add(-2 * time.Hour),
			UpdatedAt:  now.Add(-2 * time.Hour),
		},
	}

	for _, s := range seed {
		if err := shareRepo.Create(ctx, s); err != nil {
			t.Fatalf("seed share %s: %v", s.ID, err)
		}
	}

	env.janitor.RunOnce(ctx)

	remaining, err := shareRepo.ListByOwner(ctx, env.ownerID)
	if err != nil {
		t.Fatalf("ListByOwner: %v", err)
	}
	got := make(map[string]bool, len(remaining))
	for _, l := range remaining {
		got[l.ID] = true
	}

	wantKeep := []string{"keep-active", "keep-recent-expired", "keep-recent-exhausted", "keep-partial-limit"}
	for _, id := range wantKeep {
		if !got[id] {
			t.Errorf("expected share link %q to be preserved, got remaining=%v", id, got)
		}
	}
	wantPurge := []string{"purge-old-expired", "purge-old-exhausted", "purge-trashed-target"}
	for _, id := range wantPurge {
		if got[id] {
			t.Errorf("expected share link %q to be purged, got remaining=%v", id, got)
		}
	}
}
