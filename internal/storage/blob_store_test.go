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

func TestStagedBlobIsValidUTF8Stream(t *testing.T) {
	store, err := NewBlobStore(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatalf("NewBlobStore: %v", err)
	}

	const chunk = 32 * 1024

	// 1. Valid multi-chunk UTF-8 with 2-, 3-, and 4-byte runes straddling 32 KiB boundaries.
	for _, tc := range []struct {
		name   string
		prefix int
		runeB  []byte
	}{
		{"2byte_at_boundary", chunk - 1, []byte("é")},       // 1 byte before, 1 after
		{"3byte_1_2_split", chunk - 1, []byte("€")},         // 1 byte before, 2 after
		{"3byte_2_1_split", chunk - 2, []byte("€")},         // 2 bytes before, 1 after
		{"4byte_1_3_split", chunk - 1, []byte("😀")},        // 1 byte before, 3 after
		{"4byte_2_2_split", chunk - 2, []byte("😀")},        // 2 bytes before, 2 after
		{"4byte_3_1_split", chunk - 3, []byte("😀")},        // 3 bytes before, 1 after
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			buf.Write(bytes.Repeat([]byte("a"), tc.prefix))
			buf.Write(tc.runeB)
			buf.Write(bytes.Repeat([]byte("z"), chunk+1024))

			staged, err := store.StageBytes(buf.Bytes(), int64(buf.Len()+1024))
			if err != nil {
				t.Fatalf("StageBytes: %v", err)
			}
			defer staged.Discard()

			ok, err := staged.IsValidUTF8Stream()
			if err != nil {
				t.Fatalf("IsValidUTF8Stream error: %v", err)
			}
			if !ok {
				t.Fatalf("expected valid UTF-8 stream for %s", tc.name)
			}
		})
	}

	// 2. NUL byte past the first 32 KiB chunk must be rejected as non-plain-text.
	nulPayload := append(bytes.Repeat([]byte("a"), chunk+512), 0x00, 'b')
	stagedNul, err := store.StageBytes(nulPayload, int64(len(nulPayload)+1024))
	if err != nil {
		t.Fatalf("StageBytes nul: %v", err)
	}
	defer stagedNul.Discard()
	if ok, err := stagedNul.IsValidUTF8Stream(); err != nil || ok {
		t.Fatalf("expected (false, nil) for stream with NUL byte, got (%v, %v)", ok, err)
	}

	// 3. Invalid UTF-8 byte past the first 32 KiB chunk must be rejected.
	badUTF8 := append(bytes.Repeat([]byte("a"), chunk+512), 0xFF, 'b')
	stagedBad, err := store.StageBytes(badUTF8, int64(len(badUTF8)+1024))
	if err != nil {
		t.Fatalf("StageBytes bad UTF-8: %v", err)
	}
	defer stagedBad.Discard()
	if ok, err := stagedBad.IsValidUTF8Stream(); err != nil || ok {
		t.Fatalf("expected (false, nil) for stream with invalid UTF-8 byte, got (%v, %v)", ok, err)
	}

	// 4. Truncated multi-byte rune at EOF must be rejected.
	truncEOF := append(bytes.Repeat([]byte("a"), chunk-1), 0xE2, 0x82) // incomplete '€' at EOF
	stagedTrunc, err := store.StageBytes(truncEOF, int64(len(truncEOF)+1024))
	if err != nil {
		t.Fatalf("StageBytes trunc EOF: %v", err)
	}
	defer stagedTrunc.Discard()
	if ok, err := stagedTrunc.IsValidUTF8Stream(); err != nil || ok {
		t.Fatalf("expected (false, nil) for truncated UTF-8 at EOF, got (%v, %v)", ok, err)
	}

	// 5. Missing/removed temp file returns an explicit IO error (never silent false/true).
	stagedMissing, err := store.StageBytes([]byte("hello"), 1024)
	if err != nil {
		t.Fatalf("StageBytes missing: %v", err)
	}
	if err := os.Remove(stagedMissing.tempPath); err != nil {
		t.Fatalf("remove tempPath: %v", err)
	}
	if ok, err := stagedMissing.IsValidUTF8Stream(); err == nil || ok {
		t.Fatalf("expected IO error for missing temp file, got (%v, %v)", ok, err)
	}
	stagedMissing.Discard()
}

func TestBlobStoreIsValidUTF8Stream(t *testing.T) {
	store, err := NewBlobStore(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatalf("NewBlobStore: %v", err)
	}

	const chunk = 32 * 1024

	// 1. Committed valid UTF-8 blob straddling 32 KiB boundary -> true.
	var validBuf bytes.Buffer
	validBuf.Write(bytes.Repeat([]byte("a"), chunk-2))
	validBuf.WriteString("€😀")
	validBuf.Write(bytes.Repeat([]byte("b"), chunk+256))
	sValid, err := store.StageBytes(validBuf.Bytes(), int64(validBuf.Len()+1024))
	if err != nil {
		t.Fatalf("StageBytes valid: %v", err)
	}
	validID, _, err := sValid.CommitCAS()
	if err != nil {
		t.Fatalf("CommitCAS valid: %v", err)
	}
	if ok, err := store.IsValidUTF8Stream(validID); err != nil || !ok {
		t.Fatalf("BlobStore.IsValidUTF8Stream(valid) = (%v, %v), want (true, nil)", ok, err)
	}

	// 2. Committed blob with ASCII prefix and NUL byte past 32 KiB -> false.
	nulPayload := append(bytes.Repeat([]byte("x"), chunk+512), 0x00, 'y')
	sNul, err := store.StageBytes(nulPayload, int64(len(nulPayload)+1024))
	if err != nil {
		t.Fatalf("StageBytes nul: %v", err)
	}
	nulID, _, err := sNul.CommitCAS()
	if err != nil {
		t.Fatalf("CommitCAS nul: %v", err)
	}
	if ok, err := store.IsValidUTF8Stream(nulID); err != nil || ok {
		t.Fatalf("BlobStore.IsValidUTF8Stream(nul) = (%v, %v), want (false, nil)", ok, err)
	}

	// 3. Committed blob with ASCII prefix and invalid UTF-8 past 32 KiB -> false.
	badPayload := append(bytes.Repeat([]byte("x"), chunk+512), 0xFF, 0xFE)
	sBad, err := store.StageBytes(badPayload, int64(len(badPayload)+1024))
	if err != nil {
		t.Fatalf("StageBytes bad: %v", err)
	}
	badID, _, err := sBad.CommitCAS()
	if err != nil {
		t.Fatalf("CommitCAS bad: %v", err)
	}
	if ok, err := store.IsValidUTF8Stream(badID); err != nil || ok {
		t.Fatalf("BlobStore.IsValidUTF8Stream(badUTF8) = (%v, %v), want (false, nil)", ok, err)
	}
}
