package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/exikun00/Nexxa/internal/domain"
)

const sampleMaxBytes = 8 * 1024 // 8 KiB initial sample for MIME / plain-text sniffing

var validBlobIDRegex = regexp.MustCompile(`^[0-9a-fA-F-]{32,64}$`)

// BlobStore manages sharded content-addressable file blobs on the local filesystem.
type BlobStore struct {
	baseDir     string
	lifecycleMu sync.Mutex
}

// Lock acquires the blob reference lifecycle lock (used to synchronize quota checks,
// blob commits, and zero-reference physical deletions).
func (s *BlobStore) Lock() {
	s.lifecycleMu.Lock()
}

// Unlock releases the blob reference lifecycle lock.
func (s *BlobStore) Unlock() {
	s.lifecycleMu.Unlock()
}

// StagedBlob represents an uploaded/hashed temporary file ready to be committed into CAS
// or discarded if an existing blob with the same SHA-256 is reused.
type StagedBlob struct {
	store       *BlobStore
	tempPath    string
	SizeBytes   int64
	SHA256      string
	Sample      []byte
	done        bool
	releaseOnce sync.Once
	onRelease   func()
}

// SetOnRelease registers a cleanup callback (such as releasing in-flight quota bytes)
// that executes at most once when ReleaseReservation or Discard is called.
func (b *StagedBlob) SetOnRelease(fn func()) {
	if b == nil {
		return
	}
	b.onRelease = fn
}

// ReleaseReservation invokes the registered onRelease callback at most once.
func (b *StagedBlob) ReleaseReservation() {
	if b == nil {
		return
	}
	b.releaseOnce.Do(func() {
		if b.onRelease != nil {
			b.onRelease()
		}
	})
}

// Discard removes the staged temp file if it has not yet been committed or discarded
// and releases any associated reservation.
func (b *StagedBlob) Discard() {
	if b == nil {
		return
	}
	defer b.ReleaseReservation()
	if b.done {
		return
	}
	b.done = true
	_ = os.Remove(b.tempPath)
}

// ReadAll reads the staged temporary file up to maxBytes into memory before committing.
func (b *StagedBlob) ReadAll(maxBytes int64) ([]byte, error) {
	if b == nil || b.done {
		return nil, errors.New("staged blob already finalized")
	}
	f, err := os.Open(b.tempPath)
	if err != nil {
		return nil, fmt.Errorf("open staged blob: %w", err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read staged blob: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, domain.NewError(
			http.StatusRequestEntityTooLarge,
			domain.ErrCodePayloadTooLarge,
			"El archivo es demasiado grande para leerse en línea.",
		)
	}
	return data, nil
}

// IsValidUTF8Stream validates in streaming fashion (32 KiB chunks, preserving up to 3-byte
// UTF-8 rune boundaries across reads) that the entire staged file contains no NUL bytes
// and is valid UTF-8 without loading the file into memory.
func (b *StagedBlob) IsValidUTF8Stream() (bool, error) {
	if b == nil || b.done {
		return false, errors.New("staged blob already finalized")
	}
	f, err := os.Open(b.tempPath)
	if err != nil {
		return false, fmt.Errorf("open staged blob: %w", err)
	}
	defer f.Close()

	valid, err := isValidUTF8Stream(f)
	if err != nil {
		return false, fmt.Errorf("read staged blob: %w", err)
	}
	return valid, nil
}

func isValidUTF8Stream(r io.Reader) (bool, error) {
	const chunkSize = 32 * 1024
	buf := make([]byte, chunkSize+3)
	carryLen := 0

	for {
		n, readErr := r.Read(buf[carryLen : carryLen+chunkSize])
		data := buf[:carryLen+n]

		if len(data) > 0 && bytes.IndexByte(data, 0) != -1 {
			return false, nil
		}

		if readErr == io.EOF {
			if !utf8.Valid(data) {
				return false, nil
			}
			return true, nil
		}
		if readErr != nil {
			return false, readErr
		}

		split := len(data)
		for i := 1; i <= 3 && i <= len(data); i++ {
			c := data[len(data)-i]
			if c&0xC0 != 0x80 {
				if !utf8.FullRune(data[len(data)-i:]) {
					split = len(data) - i
				}
				break
			}
		}

		if !utf8.Valid(data[:split]) {
			return false, nil
		}

		carryLen = len(data) - split
		if carryLen > 0 {
			copy(buf[:carryLen], data[split:])
		}
	}
}

// CommitCAS atomically moves the staged file into blobs/<sha256[:2]>/<sha256> if not already
// present on disk, or discards the temp file when deduplicated.
func (b *StagedBlob) CommitCAS() (blobID string, deduplicated bool, err error) {
	if b == nil || b.done {
		return "", false, errors.New("staged blob already finalized")
	}
	b.done = true
	blobID = b.SHA256
	if b.store.Exists(blobID) {
		_ = os.Remove(b.tempPath)
		return blobID, true, nil
	}
	shardDir := b.store.shardDir(blobID)
	if err := os.MkdirAll(shardDir, 0o700); err != nil {
		_ = os.Remove(b.tempPath)
		return "", false, fmt.Errorf("create cas shard dir: %w", err)
	}
	finalPath := b.store.blobPath(blobID)
	if err := os.Rename(b.tempPath, finalPath); err != nil {
		_ = os.Remove(b.tempPath)
		return "", false, fmt.Errorf("atomic rename cas blob: %w", err)
	}
	return blobID, false, nil
}

// StageStream streams r to a temporary file while computing SHA-256, size, and an 8 KiB sample.
// Rejects payloads exceeding maxBytes with 413 PAYLOAD_TOO_LARGE.
func (s *BlobStore) StageStream(r io.Reader, maxBytes int64) (*StagedBlob, error) {
	return s.StageStreamBounded(r, maxBytes, nil)
}

// StageStreamBounded streams r to a temporary file while computing SHA-256, size, and an 8 KiB sample.
// When onWrite is non-nil, it is invoked before/during writing each chunk with the chunk byte count;
// returning an error from onWrite aborts staging immediately and removes the temporary file.
// Rejects payloads exceeding maxBytes with 413 PAYLOAD_TOO_LARGE.
func (s *BlobStore) StageStreamBounded(r io.Reader, maxBytes int64, onWrite func(delta int64) error) (*StagedBlob, error) {
	if maxBytes <= 0 {
		return nil, errors.New("maxBytes must be positive")
	}

	tmpFile, err := os.CreateTemp(s.baseDir, ".tmp-*")
	if err != nil {
		return nil, fmt.Errorf("create staged temp blob: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	sampleBuf := &limitedBuffer{max: sampleMaxBytes}
	writers := []io.Writer{tmpFile, hasher, sampleBuf}
	if onWrite != nil {
		// Check chunk budget BEFORE writing bytes to disk.
		writers = []io.Writer{chunkGuardWriter{onWrite: onWrite}, tmpFile, hasher, sampleBuf}
	}
	mw := io.MultiWriter(writers...)

	limitedReader := io.LimitReader(r, maxBytes+1)
	written, err := io.Copy(mw, limitedReader)
	if err != nil {
		var appErr *domain.AppError
		if errors.As(err, &appErr) {
			return nil, err
		}
		return nil, fmt.Errorf("stream staged blob write: %w", err)
	}
	if written > maxBytes {
		return nil, domain.NewError(
			http.StatusRequestEntityTooLarge,
			domain.ErrCodePayloadTooLarge,
			fmt.Sprintf("El archivo excede el tamaño máximo permitido (%s).", formatLimitBytes(maxBytes)),
		)
	}

	if err := tmpFile.Sync(); err != nil {
		return nil, fmt.Errorf("fsync staged blob: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return nil, fmt.Errorf("close staged blob: %w", err)
	}
	cleanupTmp = false

	return &StagedBlob{
		store:     s,
		tempPath:  tmpPath,
		SizeBytes: written,
		SHA256:    hex.EncodeToString(hasher.Sum(nil)),
		Sample:    sampleBuf.Bytes(),
	}, nil
}

type chunkGuardWriter struct {
	onWrite func(delta int64) error
}

func (g chunkGuardWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := g.onWrite(int64(len(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// StageBytes stages an in-memory byte slice for CAS deduplication.
func (s *BlobStore) StageBytes(data []byte, maxBytes int64) (*StagedBlob, error) {
	if int64(len(data)) > maxBytes {
		return nil, domain.NewError(
			http.StatusRequestEntityTooLarge,
			domain.ErrCodePayloadTooLarge,
			fmt.Sprintf("El contenido excede el tamaño máximo permitido (%s).", formatLimitBytes(maxBytes)),
		)
	}
	return s.StageStream(bytes.NewReader(data), maxBytes)
}

func formatLimitBytes(b int64) string {
	const mib = 1024 * 1024
	if b >= mib && b%mib == 0 {
		return fmt.Sprintf("%d MB", b/mib)
	}
	if b >= mib {
		return fmt.Sprintf("%.1f MB", float64(b)/float64(mib))
	}
	if b >= 1024 {
		return fmt.Sprintf("%d KB", b/1024)
	}
	return fmt.Sprintf("%d B", b)
}

// NewBlobStore creates a BlobStore rooted at baseDir (e.g. <data_dir>/blobs).
func NewBlobStore(baseDir string) (*BlobStore, error) {
	if strings.TrimSpace(baseDir) == "" {
		return nil, errors.New("blob store baseDir must not be empty")
	}
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return nil, fmt.Errorf("create blobs base dir: %w", err)
	}
	return &BlobStore{baseDir: baseDir}, nil
}

// Open opens an existing blob for reading/seeking (compatible with http.ServeContent).
func (s *BlobStore) Open(blobID string) (*os.File, error) {
	if err := validateBlobID(blobID); err != nil {
		return nil, err
	}
	f, err := os.Open(s.blobPath(blobID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Contenido de archivo no encontrado.")
		}
		return nil, fmt.Errorf("open blob %s: %w", blobID, err)
	}
	return f, nil
}

// BlobPath validates blobID and returns the filesystem path of the stored blob.
func (s *BlobStore) BlobPath(blobID string) (string, error) {
	if err := validateBlobID(blobID); err != nil {
		return "", err
	}
	return s.blobPath(blobID), nil
}

// ReadAll reads the entire blob up to maxBytes into memory (used for plain-text editing & indexing).
func (s *BlobStore) ReadAll(blobID string, maxBytes int64) ([]byte, error) {
	f, err := s.Open(blobID)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read blob %s: %w", blobID, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, domain.NewError(
			http.StatusRequestEntityTooLarge,
			domain.ErrCodePayloadTooLarge,
			"El archivo es demasiado grande para editarse en línea.",
		)
	}
	return data, nil
}

// IsValidUTF8Stream validates in streaming fashion (32 KiB chunks) that the stored blob
// contains no NUL bytes and is valid UTF-8 without loading the file into memory.
func (s *BlobStore) IsValidUTF8Stream(blobID string) (bool, error) {
	f, err := s.Open(blobID)
	if err != nil {
		return false, err
	}
	defer f.Close()

	valid, err := isValidUTF8Stream(f)
	if err != nil {
		return false, fmt.Errorf("read blob %s: %w", blobID, err)
	}
	return valid, nil
}

// Delete removes a blob from disk. Missing files are ignored.
func (s *BlobStore) Delete(blobID string) error {
	if err := validateBlobID(blobID); err != nil {
		return err
	}
	err := os.Remove(s.blobPath(blobID))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete blob %s: %w", blobID, err)
	}
	return nil
}

// Exists reports whether blobID currently exists on disk.
func (s *BlobStore) Exists(blobID string) bool {
	if err := validateBlobID(blobID); err != nil {
		return false
	}
	_, err := os.Stat(s.blobPath(blobID))
	return err == nil
}

// StatSize returns the physical byte size of blobID on disk and whether it exists.
func (s *BlobStore) StatSize(blobID string) (int64, bool) {
	if err := validateBlobID(blobID); err != nil {
		return 0, false
	}
	info, err := os.Stat(s.blobPath(blobID))
	if err != nil || info.IsDir() {
		return 0, false
	}
	return info.Size(), true
}

// ListBlobsOlderThan returns all valid stored blob IDs whose modification time is older than olderThan.
func (s *BlobStore) ListBlobsOlderThan(olderThan time.Duration) ([]string, error) {
	cutoff := time.Now().Add(-olderThan)
	var ids []string
	err := filepath.WalkDir(s.baseDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".tmp-") || !validBlobIDRegex.MatchString(name) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		if info.ModTime().Before(cutoff) {
			ids = append(ids, name)
		}
		return nil
	})
	return ids, err
}

// CleanupStaleTempFiles deletes abandoned .tmp-* upload files older than olderThan.
func (s *BlobStore) CleanupStaleTempFiles(olderThan time.Duration) (int, error) {
	cutoff := time.Now().Add(-olderThan)
	removed := 0
	err := filepath.WalkDir(s.baseDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasPrefix(d.Name(), ".tmp-") {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		if info.ModTime().Before(cutoff) {
			if rerr := os.Remove(path); rerr == nil {
				removed++
			}
		}
		return nil
	})
	return removed, err
}

func (s *BlobStore) shardDir(blobID string) string {
	return filepath.Join(s.baseDir, strings.ToLower(blobID[:2]))
}

func (s *BlobStore) blobPath(blobID string) string {
	return filepath.Join(s.shardDir(blobID), blobID)
}

func validateBlobID(blobID string) error {
	if !validBlobIDRegex.MatchString(blobID) {
		return domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Identificador de blob inválido.")
	}
	return nil
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	remaining := l.max - l.buf.Len()
	if remaining > 0 {
		toCopy := p
		if len(toCopy) > remaining {
			toCopy = toCopy[:remaining]
		}
		_, _ = l.buf.Write(toCopy)
	}
	return len(p), nil
}

func (l *limitedBuffer) Bytes() []byte {
	out := make([]byte, l.buf.Len())
	copy(out, l.buf.Bytes())
	return out
}
