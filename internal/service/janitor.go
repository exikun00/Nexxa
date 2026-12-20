package service

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/storage"
)

// Janitor runs periodic background maintenance: trash retention purge, expired session cleanup,
// stale temporary upload cleanup, orphaned share link cleanup, and orphan CAS blob GC.
type Janitor struct {
	trash            *TrashService
	sessions         *repository.SessionRepository
	files            *repository.FileRepository
	shares           *repository.ShareRepository
	blobs            *storage.BlobStore
	logger           *slog.Logger
	interval         time.Duration
	initialDelay     time.Duration
	orphanBlobMinAge time.Duration
	shareRetention   time.Duration
	nowFn            func() time.Time
	wg               sync.WaitGroup
}

// NewJanitor creates a background Janitor.
func NewJanitor(
	trash *TrashService,
	sessions *repository.SessionRepository,
	blobs *storage.BlobStore,
	logger *slog.Logger,
) *Janitor {
	if logger == nil {
		logger = slog.Default()
	}
	return &Janitor{
		trash:            trash,
		sessions:         sessions,
		blobs:            blobs,
		logger:           logger,
		interval:         time.Hour,
		initialDelay:     time.Minute,
		orphanBlobMinAge: time.Hour,
		shareRetention:   24 * time.Hour,
		nowFn:            time.Now,
	}
}

// SetFileRepository enables orphan CAS blob garbage collection in Janitor.
func (j *Janitor) SetFileRepository(files *repository.FileRepository) {
	if j != nil {
		j.files = files
	}
}

// SetShareRepository enables orphaned share link cleanup in Janitor.
func (j *Janitor) SetShareRepository(shares *repository.ShareRepository) {
	if j != nil {
		j.shares = shares
	}
}

// RunOnce executes one full maintenance pass synchronously.
func (j *Janitor) RunOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}

	if j.trash != nil {
		purgedBlobs, err := j.trash.PurgeExpired(ctx)
		if err != nil {
			j.logger.Error("janitor trash purge failed", "error", err)
		} else if purgedBlobs > 0 {
			j.logger.Info("janitor purged expired trash blobs", "blobs_deleted", purgedBlobs)
		}
	}

	if ctx.Err() != nil {
		return
	}

	if j.sessions != nil {
		cutoff := j.nowFn().UTC().Add(-7 * 24 * time.Hour)
		deleted, err := j.sessions.DeleteExpired(ctx, cutoff)
		if err != nil {
			j.logger.Error("janitor session cleanup failed", "error", err)
		} else if deleted > 0 {
			j.logger.Info("janitor cleaned expired sessions", "sessions_deleted", deleted)
		}
	}

	if ctx.Err() != nil {
		return
	}

	if j.shares != nil {
		deleted, err := j.shares.DeleteOrphaned(ctx)
		if err != nil {
			j.logger.Error("janitor orphaned share link cleanup failed", "error", err)
		} else if deleted > 0 {
			j.logger.Info("janitor cleaned orphaned share links", "shares_deleted", deleted)
		}
		staleCutoff := j.nowFn().UTC().Add(-j.shareRetention)
		staleDeleted, err := j.shares.DeleteExpiredOrExhausted(ctx, staleCutoff)
		if err != nil {
			j.logger.Error("janitor expired share link cleanup failed", "error", err)
		} else if staleDeleted > 0 {
			j.logger.Info("janitor cleaned expired or exhausted share links", "shares_deleted", staleDeleted)
		}
	}

	if ctx.Err() != nil {
		return
	}

	if j.blobs != nil {
		removed, err := j.blobs.CleanupStaleTempFiles(24 * time.Hour)
		if err != nil {
			j.logger.Error("janitor temp blob cleanup failed", "error", err)
		} else if removed > 0 {
			j.logger.Info("janitor removed stale temp files", "files_removed", removed)
		}
	}

	if ctx.Err() != nil {
		return
	}

	if j.blobs != nil && j.files != nil {
		gcDeleted, err := j.collectOrphanBlobs(ctx)
		if err != nil {
			j.logger.Error("janitor orphan cas blob gc failed", "error", err)
		} else if gcDeleted > 0 {
			j.logger.Info("janitor collected orphan cas blobs", "blobs_deleted", gcDeleted)
		}
	}
}

// collectOrphanBlobs deletes CAS blobs older than orphanBlobMinAge that have zero references in files.
func (j *Janitor) collectOrphanBlobs(ctx context.Context) (int, error) {
	candidates, err := j.blobs.ListBlobsOlderThan(j.orphanBlobMinAge)
	if err != nil {
		return 0, err
	}
	deleted := 0
	for _, blobID := range candidates {
		if ctx.Err() != nil {
			return deleted, ctx.Err()
		}
		j.blobs.Lock()
		refs, cerr := j.files.CountBlobReferences(ctx, blobID)
		if cerr == nil && refs == 0 {
			if derr := j.blobs.Delete(blobID); derr == nil {
				deleted++
			}
		}
		j.blobs.Unlock()
	}
	return deleted, nil
}

// Start runs the background janitor loop until ctx is canceled.
// Call Wait() after canceling ctx to ensure the goroutine exits before closing the database.
func (j *Janitor) Start(ctx context.Context) {
	j.wg.Add(1)
	go func() {
		defer j.wg.Done()

		if j.initialDelay > 0 {
			timer := time.NewTimer(j.initialDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				j.RunOnce(ctx)
			}
		}

		ticker := time.NewTicker(j.interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				j.RunOnce(ctx)
			}
		}
	}()
}

// Wait blocks until all background janitor goroutines started via Start have exited.
func (j *Janitor) Wait() {
	j.wg.Wait()
}
