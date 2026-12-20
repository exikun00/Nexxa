package thumbnails

import (
	"context"
	"time"

	"github.com/exikun00/Nexxa/internal/domain"
)

// Start launches a bounded pool of background thumbnail worker goroutines.
// Call Stop() before closing the database to drain all in-flight work cleanly.
func (m *Manager) Start(ctx context.Context, workers int) {
	if m == nil || m.disabled {
		return
	}
	if workers <= 0 {
		workers = 2
	}

	m.workerMu.Lock()
	if m.started || m.stopped {
		m.workerMu.Unlock()
		return
	}
	wctx, cancel := context.WithCancel(ctx)
	m.workerCtx = wctx
	m.cancelFn = cancel
	m.started = true
	m.workerMu.Unlock()

	for i := 0; i < workers; i++ {
		m.workerWG.Add(1)
		go m.runWorker(wctx)
	}
}

// StartBackfill launches a non-blocking background pass that enqueues existing files
// missing a ready thumbnail (active files first, newest first), respecting the 90%
// storage threshold and stopping immediately if thumbnails are cleared or stopped.
func (m *Manager) StartBackfill() {
	if m == nil || m.disabled {
		return
	}

	m.mu.Lock()
	startEpoch := m.clearGeneration
	thresholdReached := m.usedBytes >= m.thresholdBytes
	m.mu.Unlock()
	if thresholdReached {
		return
	}

	m.workerMu.Lock()
	if !m.started || m.stopped || m.backfillActive {
		m.workerMu.Unlock()
		return
	}
	wctx := m.workerCtx
	m.backfillActive = true
	m.workerWG.Add(1)
	m.workerMu.Unlock()

	go m.runBackfill(wctx, startEpoch)
}

func (m *Manager) runBackfill(ctx context.Context, startEpoch uint64) {
	defer func() {
		m.workerMu.Lock()
		m.backfillActive = false
		if len(m.pending) == 0 && len(m.inFlight) == 0 && len(m.rerun) == 0 {
			m.idleCond.Broadcast()
		}
		m.workerMu.Unlock()
		m.workerWG.Done()
	}()

	canRetryAnyUnsupported := m.generator.caps.PDFMode() != "fallback" || m.generator.caps.VideoMode() != "fallback"
	statusFilter := "ft.file_id IS NULL OR ft.status = 'pending'"
	if canRetryAnyUnsupported {
		statusFilter = "ft.file_id IS NULL OR ft.status IN ('pending', 'unsupported')"
	}

	rows, err := m.db.Reader().QueryContext(
		ctx,
		`SELECT f.id, f.owner_id, f.name, f.blob_id, f.mime_type, f.size_bytes, f.is_plain_text, COALESCE(ft.status, '')
		 FROM files f
		 LEFT JOIN file_thumbnails ft ON ft.file_id = f.id
		 WHERE `+statusFilter+`
		 ORDER BY (CASE WHEN f.deleted_at IS NULL THEN 0 ELSE 1 END) ASC, f.updated_at DESC`,
	)
	if err != nil {
		if ctx.Err() == nil {
			m.logger.Warn("thumbnail backfill query failed", "error", err)
		}
		return
	}

	var candidates []domain.File
	for rows.Next() {
		var f domain.File
		var isPlainInt int
		var existingStatus string
		if err := rows.Scan(&f.ID, &f.OwnerID, &f.Name, &f.BlobID, &f.MimeType, &f.SizeBytes, &isPlainInt, &existingStatus); err != nil {
			rows.Close()
			m.logger.Warn("thumbnail backfill scan failed", "error", err)
			return
		}
		f.IsPlainText = isPlainInt == 1
		if existingStatus == string(StatusUnsupported) {
			if m.generator.canRetryUnsupported(f) {
				candidates = append(candidates, f)
			}
			continue
		}
		if m.generator.CanGenerate(f) {
			candidates = append(candidates, f)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		if ctx.Err() == nil {
			m.logger.Warn("thumbnail backfill rows failed", "error", err)
		}
		return
	}
	if len(candidates) == 0 {
		return
	}

	enqueued := 0
	highWater := (cap(m.queue) * 3) / 4
	if highWater < 1 {
		highWater = 1
	}

	for _, file := range candidates {
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		stopEarly := m.disabled || m.clearGeneration != startEpoch || m.usedBytes >= m.thresholdBytes
		m.mu.Unlock()
		if stopEarly {
			break
		}

		// Yield gently when the queue is busy so live uploads always keep priority.
		for len(m.queue) >= highWater {
			select {
			case <-ctx.Done():
				return
			case <-time.After(25 * time.Millisecond):
			}
		}

		m.Enqueue(file)
		enqueued++
	}

	m.logger.Info("thumbnail backfill scheduled", "enqueued", enqueued)
}

// Enqueue schedules a file for background thumbnail generation without ever blocking the caller.
// Concurrent requests for the same file_id are coalesced into a single latest regeneration.
func (m *Manager) Enqueue(file domain.File) {
	if m == nil || m.disabled || file.ID == "" {
		return
	}

	m.workerMu.Lock()
	defer m.workerMu.Unlock()

	if !m.started || m.stopped {
		return
	}
	if m.inFlight[file.ID] {
		m.rerun[file.ID] = file
		return
	}
	if _, alreadyQueued := m.pending[file.ID]; alreadyQueued {
		m.pending[file.ID] = file
		return
	}

	select {
	case m.queue <- file.ID:
		m.pending[file.ID] = file
	default:
		// Bounded queue is momentarily full; never block HTTP request handlers.
		m.logger.Debug("thumbnail queue full, skipping enqueue", "file_id", file.ID)
	}
}

// Stop cancels background workers and blocks until all in-flight jobs have exited.
func (m *Manager) Stop() {
	if m == nil {
		return
	}

	m.workerMu.Lock()
	if m.stopped {
		m.workerMu.Unlock()
		return
	}
	m.stopped = true
	cancel := m.cancelFn
	m.pending = make(map[string]domain.File)
	m.rerun = make(map[string]domain.File)
	m.idleCond.Broadcast()
	m.workerMu.Unlock()

	if cancel != nil {
		cancel()
	}
	m.workerWG.Wait()
}

// WaitIdle blocks until all currently queued and in-flight thumbnail jobs complete or ctx expires.
func (m *Manager) WaitIdle(ctx context.Context) error {
	if m == nil {
		return nil
	}

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			m.workerMu.Lock()
			m.idleCond.Broadcast()
			m.workerMu.Unlock()
		case <-done:
		}
	}()
	defer close(done)

	m.workerMu.Lock()
	defer m.workerMu.Unlock()
	for m.backfillActive || len(m.pending) > 0 || len(m.inFlight) > 0 || len(m.rerun) > 0 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if m.stopped {
			return nil
		}
		m.idleCond.Wait()
	}
	return nil
}

func (m *Manager) drainQueuedJobs() {
	m.workerMu.Lock()
	defer m.workerMu.Unlock()

	m.pending = make(map[string]domain.File)
	m.rerun = make(map[string]domain.File)
	for {
		select {
		case <-m.queue:
		default:
			if len(m.inFlight) == 0 {
				m.idleCond.Broadcast()
			}
			return
		}
	}
}

func (m *Manager) runWorker(ctx context.Context) {
	defer m.workerWG.Done()

	for {
		select {
		case <-ctx.Done():
			return
		case fileID := <-m.queue:
			if ctx.Err() != nil {
				return
			}
			m.workerMu.Lock()
			file, ok := m.pending[fileID]
			if !ok {
				m.workerMu.Unlock()
				continue
			}
			delete(m.pending, fileID)
			m.inFlight[fileID] = true
			m.workerMu.Unlock()

			m.ProcessFile(ctx, file)

			m.workerMu.Lock()
			delete(m.inFlight, fileID)
			if nextFile, shouldRerun := m.rerun[fileID]; shouldRerun {
				delete(m.rerun, fileID)
				if !m.stopped && ctx.Err() == nil {
					select {
					case m.queue <- fileID:
						m.pending[fileID] = nextFile
					default:
					}
				}
			}
			if len(m.pending) == 0 && len(m.inFlight) == 0 && len(m.rerun) == 0 {
				m.idleCond.Broadcast()
			}
			m.workerMu.Unlock()
		}
	}
}
