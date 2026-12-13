package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/exikun00/Nexxa/internal/domain"
)

func TestBlobStoreStageCommitCASReadStatAndDelete(t *testing.T) {
	store, err := NewBlobStore(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatalf("NewBlobStore: %v", err)
	}

	payload := []byte("Hola Nexxa — almacenamiento atómico CAS de prueba!")
	expectedHash := sha256.Sum256(payload)
	expectedHex := hex.EncodeToString(expectedHash[:])

	staged, err := store.StageStream(bytes.NewReader(payload), 1024)
	if err != nil {
		t.Fatalf("StageStream: %v", err)
	}
	if staged.SizeBytes != int64(len(payload)) {
		t.Errorf("SizeBytes = %d, want %d", staged.SizeBytes, len(payload))
	}
	if staged.SHA256 != expectedHex {
		t.Errorf("SHA256 mismatch: got %s, want %s", staged.SHA256, expectedHex)
	}

	// ReadAll on staged temp file before commit works.
	stagedData, err := staged.ReadAll(1024)
	if err != nil || !bytes.Equal(stagedData, payload) {
		t.Fatalf("staged.ReadAll = (%q, %v), want %q", stagedData, err, payload)
	}

	blobID, dedup, err := staged.CommitCAS()
	if err != nil {
		t.Fatalf("CommitCAS 1: %v", err)
	}
	if dedup {
		t.Errorf("first CommitCAS should not report deduplicated=true")
	}
	if blobID != expectedHex {
		t.Errorf("blobID = %q, want %q", blobID, expectedHex)
	}
	if !store.Exists(blobID) {
		t.Fatalf("expected blob %s to exist on disk", blobID)
	}

	// StatSize reports exact physical size on disk.
	sz, ok := store.StatSize(blobID)
	if !ok || sz != int64(len(payload)) {
		t.Fatalf("StatSize = (%d, %v), want (%d, true)", sz, ok, len(payload))
	}

	// Committing identical payload deduplicates and cleans up its temp file.
	staged2, err := store.StageBytes(payload, 1024)
	if err != nil {
		t.Fatalf("StageBytes 2: %v", err)
	}
	blobID2, dedup2, err := staged2.CommitCAS()
	if err != nil {
		t.Fatalf("CommitCAS 2: %v", err)
	}
	if !dedup2 || blobID2 != blobID {
		t.Fatalf("second CommitCAS = (%q, %v), want (%q, true)", blobID2, dedup2, blobID)
	}

	got, err := store.ReadAll(blobID, 1024)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Errorf("ReadAll = %q, want %q", got, payload)
	}

	// Deleting removes blob cleanly.
	if err := store.Delete(blobID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if store.Exists(blobID) {
		t.Fatalf("blob should be removed")
	}
	if _, ok := store.StatSize(blobID); ok {
		t.Fatalf("StatSize should report false after Delete")
	}
}

func TestBlobStoreSizeLimitSecurityAndListOlderThan(t *testing.T) {
	store, err := NewBlobStore(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatalf("NewBlobStore: %v", err)
	}

	// Exceeding maxBytes must return 413 PAYLOAD_TOO_LARGE and leave no temp files behind.
	_, err = store.StageStream(bytes.NewReader(bytes.Repeat([]byte("a"), 100)), 50)
	var appErr *domain.AppError
	if !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 PAYLOAD_TOO_LARGE, got: %v", err)
	}

	// Path traversal blobID must be rejected.
	if _, err := store.Open("../../etc/passwd"); err == nil {
		t.Fatalf("expected error for invalid traversal blobID")
	}

	// Stale temp file cleanup removes old .tmp-* files.
	stale := filepath.Join(store.baseDir, ".tmp-stale-upload")
	if err := os.WriteFile(stale, []byte("abandoned"), 0o600); err != nil {
		t.Fatalf("write stale tmp: %v", err)
	}
	oldTime := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(stale, oldTime, oldTime)

	removed, err := store.CleanupStaleTempFiles(24 * time.Hour)
	if err != nil {
		t.Fatalf("CleanupStaleTempFiles: %v", err)
	}
	if removed != 1 {
		t.Errorf("removed = %d, want 1", removed)
	}

	// ListBlobsOlderThan returns only blobs older than threshold.
	sOld, err := store.StageBytes([]byte("old blob"), 1024)
	if err != nil {
		t.Fatalf("StageBytes old: %v", err)
	}
	oldID, _, err := sOld.CommitCAS()
	if err != nil {
		t.Fatalf("CommitCAS old: %v", err)
	}
	_ = os.Chtimes(store.blobPath(oldID), oldTime, oldTime)

	sFresh, err := store.StageBytes([]byte("fresh blob"), 1024)
	if err != nil {
		t.Fatalf("StageBytes fresh: %v", err)
	}
	_, _, err = sFresh.CommitCAS()
	if err != nil {
		t.Fatalf("CommitCAS fresh: %v", err)
	}

	oldIDs, err := store.ListBlobsOlderThan(time.Hour)
	if err != nil {
		t.Fatalf("ListBlobsOlderThan: %v", err)
	}
	if len(oldIDs) != 1 || oldIDs[0] != oldID {
		t.Fatalf("ListBlobsOlderThan = %v, want [%s]", oldIDs, oldID)
	}
}
