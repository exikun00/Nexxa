package service

import (
	"archive/zip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/security"
	"github.com/exikun00/Nexxa/internal/storage"
)

const (
	minSharePasswordLen = 4
	maxSharePasswordLen = 128
	// maxPinnedUniqueBlobs caps how many distinct blob file descriptors are held open
	// simultaneously before starting a shared folder ZIP stream, preventing TOCTOU truncation
	// without risking process FD exhaustion on huge folders.
	maxPinnedUniqueBlobs = 256
)

// ShareLinkView matches the ShareLink schema in docs/openapi.yaml.
type ShareLinkView struct {
	ID            string                 `json:"id"`
	Token         string                 `json:"token"`
	URL           string                 `json:"url"`
	TargetType    domain.ShareTargetType `json:"target_type"`
	TargetID      string                 `json:"target_id"`
	TargetName    string                 `json:"target_name"`
	HasPassword   bool                   `json:"has_password"`
	MaxDownloads  *int                   `json:"max_downloads"`
	DownloadCount int                    `json:"download_count"`
	ExpiresAt     *time.Time             `json:"expires_at"`
	IsRevoked     bool                   `json:"is_revoked"`
	CreatedAt     time.Time              `json:"created_at"`
}

// PublicShareInfo matches the PublicShareInfo schema in docs/openapi.yaml.
type PublicShareInfo struct {
	Token              string                 `json:"token"`
	TargetType         domain.ShareTargetType `json:"target_type"`
	RequiresPassword   bool                   `json:"requires_password"`
	Name               *string                `json:"name"`
	MimeType           *string                `json:"mime_type"`
	SizeBytes          *int64                 `json:"size_bytes"`
	FileCount          *int                   `json:"file_count"`
	ExpiresAt          *time.Time             `json:"expires_at"`
	RemainingDownloads *int                   `json:"remaining_downloads"`
	ThemeColor         domain.ThemeColor      `json:"theme_color"`
	ThemeMode          domain.ThemeMode       `json:"theme_mode"`
}

// UnlockShareResult is returned on successful password unlock.
type UnlockShareResult struct {
	UnlockToken      string          `json:"unlock_token"`
	ExpiresInSeconds int             `json:"expires_in_seconds"`
	Share            PublicShareInfo `json:"share"`
}

// CreateShareInput carries options for creating a share link.
type CreateShareInput struct {
	TargetType   domain.ShareTargetType
	TargetID     string
	Password     *string
	ExpiresAt    *time.Time
	MaxDownloads *int
}

// UpdateShareInput carries mutable options for PATCH /api/v1/shares/{id}.
type UpdateShareInput struct {
	Password        *string
	ClearPassword   bool
	ExpiresAt       *time.Time
	HasExpiresAt    bool
	MaxDownloads    *int
	HasMaxDownloads bool
}

// PreparedShareDownload holds either an open file blob or a streaming ZIP generator for a folder.
type PreparedShareDownload struct {
	TargetType   domain.ShareTargetType
	File         *domain.File
	BlobFile     *os.File
	FolderName   string
	StreamZIP    func(w io.Writer) error
	DisableRange bool
	closeFn      func()
}

// Close releases any underlying open file descriptors held by a prepared download.
func (p *PreparedShareDownload) Close() error {
	if p == nil {
		return nil
	}
	var firstErr error
	if p.BlobFile != nil {
		if err := p.BlobFile.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			firstErr = err
		}
	}
	if p.closeFn != nil {
		p.closeFn()
	}
	return firstErr
}

// ShareService manages private CRUD and public inspection/unlock/download for shared files and folders.
type ShareService struct {
	shares  *repository.ShareRepository
	files   *repository.FileRepository
	folders *repository.FolderRepository
	users   *repository.UserRepository
	blobs   *storage.BlobStore
	hasher  *security.PasswordHasher
	tokens  *security.TokenManager
	hub     *EventHub
	nowFn   func() time.Time
}

// SetEventHub attaches an EventHub to push share.revoked events to open public streams.
func (s *ShareService) SetEventHub(hub *EventHub) {
	if s != nil {
		s.hub = hub
	}
}

// NewShareService creates a ShareService.
func NewShareService(
	shares *repository.ShareRepository,
	files *repository.FileRepository,
	folders *repository.FolderRepository,
	users *repository.UserRepository,
	blobs *storage.BlobStore,
	hasher *security.PasswordHasher,
	tokens *security.TokenManager,
) *ShareService {
	return &ShareService{
		shares:  shares,
		files:   files,
		folders: folders,
		users:   users,
		blobs:   blobs,
		hasher:  hasher,
		tokens:  tokens,
		nowFn:   time.Now,
	}
}

// Create creates an open or password-protected public download link for an active file or folder.
func (s *ShareService) Create(ctx context.Context, ownerID string, in CreateShareInput) (ShareLinkView, error) {
	if in.TargetType != domain.ShareTargetFile && in.TargetType != domain.ShareTargetFolder {
		return ShareLinkView{}, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "target_type debe ser 'file' o 'folder'.")
	}
	if strings.TrimSpace(in.TargetID) == "" {
		return ShareLinkView{}, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "target_id es obligatorio.")
	}
	if in.MaxDownloads != nil && *in.MaxDownloads < 1 {
		return ShareLinkView{}, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "max_downloads debe ser al menos 1.")
	}

	targetName, err := s.resolveActiveTargetName(ctx, ownerID, in.TargetType, in.TargetID)
	if err != nil {
		return ShareLinkView{}, err
	}

	var passHash *string
	if in.Password != nil && *in.Password != "" {
		if len(*in.Password) < minSharePasswordLen || len(*in.Password) > maxSharePasswordLen {
			return ShareLinkView{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				fmt.Sprintf("La contraseña del enlace debe tener entre %d y %d caracteres.", minSharePasswordLen, maxSharePasswordLen),
			)
		}
		h, err := s.hasher.HashContext(ctx, *in.Password)
		if err != nil {
			return ShareLinkView{}, err
		}
		passHash = &h
	}

	token, err := security.GenerateOpaqueToken(16)
	if err != nil {
		return ShareLinkView{}, err
	}

	now := s.nowFn().UTC()
	var exp *time.Time
	if in.ExpiresAt != nil {
		t := in.ExpiresAt.UTC()
		if !t.After(now) {
			return ShareLinkView{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				"La fecha de expiración debe ser posterior al momento actual.",
			)
		}
		exp = &t
	}

	link := domain.ShareLink{
		ID:            uuid.NewString(),
		OwnerID:       ownerID,
		Token:         token,
		TargetType:    in.TargetType,
		TargetID:      in.TargetID,
		PasswordHash:  passHash,
		MaxDownloads:  in.MaxDownloads,
		DownloadCount: 0,
		ExpiresAt:     exp,
		IsRevoked:     false,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	if err := s.shares.Create(ctx, link); err != nil {
		return ShareLinkView{}, err
	}
	return toShareLinkView(link, targetName), nil
}

// List returns all share links created by ownerID with resolved target names.
func (s *ShareService) List(ctx context.Context, ownerID string) ([]ShareLinkView, error) {
	links, err := s.shares.ListByOwner(ctx, ownerID)
	if err != nil {
		return nil, err
	}

	out := make([]ShareLinkView, 0, len(links))
	for _, l := range links {
		name, err := s.resolveActiveTargetName(ctx, ownerID, l.TargetType, l.TargetID)
		if err != nil {
			if !isNotFoundAppError(err) {
				return nil, err
			}
			name = "(eliminado)"
		}
		out = append(out, toShareLinkView(l, name))
	}
	return out, nil
}

// ListByTarget returns all share links created by ownerID pointing to a specific file or folder.
func (s *ShareService) ListByTarget(ctx context.Context, ownerID string, targetType domain.ShareTargetType, targetID string) ([]ShareLinkView, error) {
	if targetType != domain.ShareTargetFile && targetType != domain.ShareTargetFolder {
		return nil, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "target_type debe ser 'file' o 'folder'.")
	}
	if strings.TrimSpace(targetID) == "" {
		return nil, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "target_id es obligatorio.")
	}

	links, err := s.shares.ListByTarget(ctx, ownerID, targetType, targetID)
	if err != nil {
		return nil, err
	}

	targetName, err := s.resolveActiveTargetName(ctx, ownerID, targetType, targetID)
	if err != nil {
		if !isNotFoundAppError(err) {
			return nil, err
		}
		targetName = "(eliminado)"
	}

	out := make([]ShareLinkView, 0, len(links))
	for _, l := range links {
		out = append(out, toShareLinkView(l, targetName))
	}
	return out, nil
}

// Update modifies password protection, expiration, or download limits for an existing share link.
func (s *ShareService) Update(ctx context.Context, ownerID, shareID string, in UpdateShareInput) (ShareLinkView, error) {
	link, err := s.shares.GetByID(ctx, ownerID, shareID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ShareLinkView{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Enlace compartido no encontrado.")
		}
		return ShareLinkView{}, err
	}

	if in.ClearPassword {
		link.PasswordHash = nil
	} else if in.Password != nil && *in.Password != "" {
		if len(*in.Password) < minSharePasswordLen || len(*in.Password) > maxSharePasswordLen {
			return ShareLinkView{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				fmt.Sprintf("La contraseña del enlace debe tener entre %d y %d caracteres.", minSharePasswordLen, maxSharePasswordLen),
			)
		}
		h, err := s.hasher.HashContext(ctx, *in.Password)
		if err != nil {
			return ShareLinkView{}, err
		}
		link.PasswordHash = &h
	}

	now := s.nowFn().UTC()
	if in.HasExpiresAt {
		if in.ExpiresAt == nil {
			link.ExpiresAt = nil
		} else {
			t := in.ExpiresAt.UTC()
			if !t.After(now) {
				return ShareLinkView{}, domain.NewError(
					http.StatusBadRequest,
					domain.ErrCodeValidation,
					"La fecha de expiración debe ser posterior al momento actual.",
				)
			}
			link.ExpiresAt = &t
		}
	}

	if in.HasMaxDownloads {
		if in.MaxDownloads != nil && *in.MaxDownloads < 1 {
			return ShareLinkView{}, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "max_downloads debe ser al menos 1.")
		}
		link.MaxDownloads = in.MaxDownloads
	}

	link.UpdatedAt = now
	updated, err := s.shares.Update(ctx, link)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ShareLinkView{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Enlace compartido no encontrado.")
		}
		return ShareLinkView{}, err
	}

	name, err := s.resolveActiveTargetName(ctx, ownerID, updated.TargetType, updated.TargetID)
	if err != nil {
		if !isNotFoundAppError(err) {
			return ShareLinkView{}, err
		}
		name = "(eliminado)"
	}
	return toShareLinkView(updated, name), nil
}

// Revoke permanently deletes a share link and notifies connected public SSE listeners.
func (s *ShareService) Revoke(ctx context.Context, ownerID, shareID string) error {
	tok, err := s.shares.Revoke(ctx, ownerID, shareID, s.nowFn().UTC())
	if errors.Is(err, sql.ErrNoRows) {
		return domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Enlace compartido no encontrado.")
	}
	if err == nil && s.hub != nil && tok != "" {
		s.hub.PublishShareRevoked(tok)
	}
	return err
}

// RevokeByTarget permanently deletes every share link pointing to targetType/targetID.
func (s *ShareService) RevokeByTarget(ctx context.Context, ownerID string, targetType domain.ShareTargetType, targetID string) (int64, error) {
	if targetType != domain.ShareTargetFile && targetType != domain.ShareTargetFolder {
		return 0, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "target_type debe ser 'file' o 'folder'.")
	}
	if strings.TrimSpace(targetID) == "" {
		return 0, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "target_id es obligatorio.")
	}
	tokens, err := s.shares.RevokeByTarget(ctx, ownerID, targetType, targetID, s.nowFn().UTC())
	if err != nil {
		return 0, err
	}
	if s.hub != nil && len(tokens) > 0 {
		s.hub.PublishShareRevoked(tokens...)
	}
	return int64(len(tokens)), nil
}

// RevokeAll permanently deletes every share link owned by ownerID.
func (s *ShareService) RevokeAll(ctx context.Context, ownerID string) (int64, error) {
	tokens, err := s.shares.RevokeAllByOwner(ctx, ownerID, s.nowFn().UTC())
	if err != nil {
		return 0, err
	}
	if s.hub != nil && len(tokens) > 0 {
		s.hub.PublishShareRevoked(tokens...)
	}
	return int64(len(tokens)), nil
}

// ValidatePublicEventStream verifies that token points to an active, non-expired share whose target exists,
// returning the link and current owner theme for initial SSE connection.
func (s *ShareService) ValidatePublicEventStream(ctx context.Context, token string) (domain.ShareLink, domain.ThemeColor, domain.ThemeMode, error) {
	link, err := s.validateActiveShare(ctx, token)
	if err != nil {
		return domain.ShareLink{}, "", "", err
	}
	if _, err := s.resolveActiveTargetName(ctx, link.OwnerID, link.TargetType, link.TargetID); err != nil {
		return domain.ShareLink{}, "", "", err
	}
	color, mode := s.resolveOwnerTheme(ctx, link.OwnerID)
	return link, color, mode, nil
}

// InspectPublic returns public metadata for a share token.
// Strictly hides real name and size when the link is password-protected, and checks password
// protection before executing any recursive folder subtree queries.
func (s *ShareService) InspectPublic(ctx context.Context, token string) (PublicShareInfo, error) {
	link, err := s.validateActiveShare(ctx, token)
	if err != nil {
		return PublicShareInfo{}, err
	}

	if link.PasswordHash != nil {
		// Lightweight existence check (no recursive subtree CTE) so trashed targets still return 404.
		if _, err := s.resolveActiveTargetName(ctx, link.OwnerID, link.TargetType, link.TargetID); err != nil {
			return PublicShareInfo{}, err
		}
		themeColor, themeMode := s.resolveOwnerTheme(ctx, link.OwnerID)
		return PublicShareInfo{
			Token:            link.Token,
			TargetType:       link.TargetType,
			RequiresPassword: true,
			ExpiresAt:        link.ExpiresAt,
			ThemeColor:       themeColor,
			ThemeMode:        themeMode,
		}, nil
	}

	return s.buildFullPublicInfo(ctx, link)
}

// UnlockPublic verifies the share password BEFORE querying folder subtrees,
// then issues a 10-minute ephemeral unlock token + full metadata.
func (s *ShareService) UnlockPublic(ctx context.Context, token, password string) (UnlockShareResult, error) {
	link, err := s.validateActiveShare(ctx, token)
	if err != nil {
		return UnlockShareResult{}, err
	}

	var passwordHash string
	if link.PasswordHash != nil {
		passwordHash = *link.PasswordHash
		ok, err := s.hasher.VerifyContext(ctx, password, passwordHash)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return UnlockShareResult{}, err
			}
			return UnlockShareResult{}, domain.NewError(
				http.StatusUnauthorized,
				domain.ErrCodeInvalidCredentials,
				"Contraseña incorrecta.",
			)
		}
		if !ok {
			return UnlockShareResult{}, domain.NewError(
				http.StatusUnauthorized,
				domain.ErrCodeInvalidCredentials,
				"Contraseña incorrecta.",
			)
		}
	}

	info, err := s.buildFullPublicInfo(ctx, link)
	if err != nil {
		return UnlockShareResult{}, err
	}

	unlockTok, err := s.tokens.IssueShareUnlockToken(link.ID, link.Token, passwordHash, security.ShareUnlockTokenTTL)
	if err != nil {
		return UnlockShareResult{}, err
	}

	return UnlockShareResult{
		UnlockToken:      unlockTok,
		ExpiresInSeconds: int(security.ShareUnlockTokenTTL.Seconds()),
		Share:            info,
	}, nil
}

// PrepareDownload validates unlock authorization (if password-protected), atomically increments
// download_count, and prepares either a direct file blob handle or a streaming ZIP folder closure.
func (s *ShareService) PrepareDownload(ctx context.Context, token, unlockToken string) (*PreparedShareDownload, error) {
	return s.PrepareDownloadWithRange(ctx, token, unlockToken, "")
}

// PrepareDownloadWithRange behaves like PrepareDownload.
// When link.MaxDownloads != nil, Range partial transfers are disabled (DisableRange=true) and every
// download atomically consumes 1 download after confirming the blob opens cleanly, closing all
// Range-based max_downloads bypasses. When link.MaxDownloads == nil, Range transfers remain enabled
// and only full or initial range requests increment the download counter.
func (s *ShareService) PrepareDownloadWithRange(ctx context.Context, token, unlockToken, rangeHeader string) (*PreparedShareDownload, error) {
	return s.PrepareDownloadWithGate(ctx, token, unlockToken, rangeHeader, nil)
}

// PrepareDownloadWithGate behaves like PrepareDownloadWithRange and invokes onFolderBeforeQuota
// (when non-nil) for folder shares before pinning blobs or incrementing download_count.
func (s *ShareService) PrepareDownloadWithGate(
	ctx context.Context,
	token, unlockToken, rangeHeader string,
	onFolderBeforeQuota func() error,
) (*PreparedShareDownload, error) {
	link, err := s.validateActiveShare(ctx, token)
	if err != nil {
		return nil, err
	}

	if link.PasswordHash != nil {
		if err := s.tokens.VerifyShareUnlockToken(unlockToken, link.ID, link.Token, *link.PasswordHash); err != nil {
			return nil, domain.NewError(
				http.StatusUnauthorized,
				domain.ErrCodeUnauthorized,
				"Este enlace requiere desbloqueo con contraseña.",
			)
		}
	}

	disableRange := link.MaxDownloads != nil

	switch link.TargetType {
	case domain.ShareTargetFile:
		file, err := s.files.GetByID(ctx, link.OwnerID, link.TargetID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "El recurso compartido ya no está disponible.")
			}
			return nil, err
		}

		// Open physical blob BEFORE incrementing download_count so missing/unreadable blobs do not waste quota.
		blobFile, err := s.blobs.Open(file.BlobID)
		if err != nil {
			return nil, err
		}

		if disableRange || shouldCountShareDownload(rangeHeader) {
			ok, err := s.shares.IncrementDownloadCountAtomic(ctx, link.ID, s.nowFn().UTC())
			if err != nil {
				_ = blobFile.Close()
				return nil, err
			}
			if !ok {
				_ = blobFile.Close()
				return nil, domain.NewError(http.StatusGone, domain.ErrCodeShareExpired, "Este enlace ha expirado o alcanzó su límite de descargas.")
			}
		}

		return &PreparedShareDownload{
			TargetType:   domain.ShareTargetFile,
			File:         &file,
			BlobFile:     blobFile,
			DisableRange: disableRange,
		}, nil

	case domain.ShareTargetFolder:
		if onFolderBeforeQuota != nil {
			if err := onFolderBeforeQuota(); err != nil {
				return nil, err
			}
		}

		folders, files, err := s.folders.ListSubtreeActive(ctx, link.OwnerID, link.TargetID)
		if err != nil {
			return nil, err
		}
		if len(folders) == 0 {
			return nil, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "La carpeta compartida ya no está disponible.")
		}

		uniqueBlobIDs := make([]string, 0, len(files))
		seenBlobs := make(map[string]struct{}, len(files))
		for _, fi := range files {
			if _, seen := seenBlobs[fi.BlobID]; seen {
				continue
			}
			seenBlobs[fi.BlobID] = struct{}{}
			uniqueBlobIDs = append(uniqueBlobIDs, fi.BlobID)
		}

		// Pin open file descriptors for all unique blobs (up to maxPinnedUniqueBlobs) BEFORE
		// incrementing download_count and sending HTTP 200 OK. Keeping POSIX FDs open prevents
		// TOCTOU ZIP corruption/truncation if the owner modifies or purges files mid-stream.
		var (
			pinned      map[string]*os.File
			closeOnce   sync.Once
			closePinned func()
		)
		if len(uniqueBlobIDs) <= maxPinnedUniqueBlobs {
			pinned = make(map[string]*os.File, len(uniqueBlobIDs))
			closePinned = func() {
				closeOnce.Do(func() {
					for _, f := range pinned {
						if f != nil {
							_ = f.Close()
						}
					}
				})
			}
			for _, blobID := range uniqueBlobIDs {
				f, err := s.blobs.Open(blobID)
				if err != nil {
					closePinned()
					return nil, err
				}
				pinned[blobID] = f
			}
		} else {
			// Above maxPinnedUniqueBlobs, pre-verify all unique blobs exist before consuming quota
			// without risking RLIMIT_NOFILE exhaustion.
			for _, blobID := range uniqueBlobIDs {
				f, err := s.blobs.Open(blobID)
				if err != nil {
					return nil, err
				}
				_ = f.Close()
			}
			closePinned = func() {}
		}

		ok, err := s.shares.IncrementDownloadCountAtomic(ctx, link.ID, s.nowFn().UTC())
		if err != nil {
			closePinned()
			return nil, err
		}
		if !ok {
			closePinned()
			return nil, domain.NewError(http.StatusGone, domain.ErrCodeShareExpired, "Este enlace ha expirado o alcanzó su límite de descargas.")
		}

		rootFolder := folders[0]
		return &PreparedShareDownload{
			TargetType:   domain.ShareTargetFolder,
			FolderName:   rootFolder.Name,
			DisableRange: disableRange,
			closeFn:      closePinned,
			StreamZIP: func(w io.Writer) error {
				defer closePinned()
				return s.streamFolderZIP(w, folders, files, pinned)
			},
		}, nil

	default:
		return nil, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Enlace no encontrado.")
	}
}

// shouldCountShareDownload returns true for full downloads (no Range header) and initial range
// transfers starting at byte 0 (excluding 1-2 byte probes like bytes=0-0 or bytes=0-1).
func shouldCountShareDownload(rangeHeader string) bool {
	trimmed := strings.TrimSpace(rangeHeader)
	if trimmed == "" {
		return true
	}
	lower := strings.ToLower(trimmed)
	if !strings.HasPrefix(lower, "bytes=") {
		return true
	}
	spec := strings.TrimSpace(trimmed[len("bytes="):])
	if comma := strings.IndexByte(spec, ','); comma != -1 {
		spec = strings.TrimSpace(spec[:comma])
	}
	dash := strings.IndexByte(spec, '-')
	if dash == -1 {
		return true
	}
	startStr := strings.TrimSpace(spec[:dash])
	endStr := strings.TrimSpace(spec[dash+1:])

	// Suffix range (e.g. bytes=-500) or non-zero offset range (e.g. bytes=1024-2047)
	if startStr == "" {
		return false
	}
	start, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || start != 0 {
		return false
	}
	if endStr == "" {
		// bytes=0-
		return true
	}
	end, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil {
		return true
	}
	// Exclude 1-2 byte probes such as bytes=0-0 and bytes=0-1.
	return end > 1
}

func (s *ShareService) validateActiveShare(ctx context.Context, token string) (domain.ShareLink, error) {
	link, err := s.shares.GetByToken(ctx, strings.TrimSpace(token))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ShareLink{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Enlace compartido no encontrado.")
		}
		return domain.ShareLink{}, err
	}

	if link.IsRevoked {
		return domain.ShareLink{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Este enlace compartido fue revocado.")
	}

	now := s.nowFn().UTC()
	if link.ExpiresAt != nil && !now.Before(*link.ExpiresAt) {
		return domain.ShareLink{}, domain.NewError(http.StatusGone, domain.ErrCodeShareExpired, "Este enlace compartido ha expirado.")
	}
	if link.MaxDownloads != nil && link.DownloadCount >= *link.MaxDownloads {
		return domain.ShareLink{}, domain.NewError(http.StatusGone, domain.ErrCodeShareExpired, "Este enlace alcanzó el límite máximo de descargas.")
	}
	return link, nil
}

func (s *ShareService) resolveOwnerTheme(ctx context.Context, ownerID string) (domain.ThemeColor, domain.ThemeMode) {
	themeColor := domain.ThemePeriwinkle
	themeMode := domain.ThemeModeLight
	if s.users != nil {
		owner, err := s.users.GetByID(ctx, ownerID)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				slog.WarnContext(ctx, "failed to load share owner theme; falling back to default theme",
					"owner_id", ownerID,
					"error", err,
				)
			}
			return themeColor, themeMode
		}
		if owner.ThemeColor.IsValid() {
			themeColor = owner.ThemeColor
		}
		if owner.ThemeMode.IsValid() {
			themeMode = owner.ThemeMode
		}
	}
	return themeColor, themeMode
}

func (s *ShareService) buildFullPublicInfo(ctx context.Context, link domain.ShareLink) (PublicShareInfo, error) {
	themeColor, themeMode := s.resolveOwnerTheme(ctx, link.OwnerID)

	info := PublicShareInfo{
		Token:            link.Token,
		TargetType:       link.TargetType,
		RequiresPassword: link.PasswordHash != nil,
		ExpiresAt:        link.ExpiresAt,
		ThemeColor:       themeColor,
		ThemeMode:        themeMode,
	}
	if link.MaxDownloads != nil {
		rem := *link.MaxDownloads - link.DownloadCount
		if rem < 0 {
			rem = 0
		}
		info.RemainingDownloads = &rem
	}

	switch link.TargetType {
	case domain.ShareTargetFile:
		f, err := s.files.GetByID(ctx, link.OwnerID, link.TargetID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return PublicShareInfo{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "El archivo compartido ya no está disponible.")
			}
			return PublicShareInfo{}, err
		}
		name := f.Name
		mime := f.MimeType
		sz := f.SizeBytes
		info.Name = &name
		info.MimeType = &mime
		info.SizeBytes = &sz
		return info, nil

	case domain.ShareTargetFolder:
		folders, files, err := s.folders.ListSubtreeActive(ctx, link.OwnerID, link.TargetID)
		if err != nil {
			return PublicShareInfo{}, err
		}
		if len(folders) == 0 {
			return PublicShareInfo{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "La carpeta compartida ya no está disponible.")
		}
		name := folders[0].Name
		mime := "application/zip"
		var totalSize int64
		for _, fi := range files {
			totalSize += fi.SizeBytes
		}
		count := len(files)
		info.Name = &name
		info.MimeType = &mime
		info.SizeBytes = &totalSize
		info.FileCount = &count
		return info, nil

	default:
		return PublicShareInfo{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Recurso no encontrado.")
	}
}

func (s *ShareService) resolveActiveTargetName(ctx context.Context, ownerID string, targetType domain.ShareTargetType, targetID string) (string, error) {
	switch targetType {
	case domain.ShareTargetFile:
		f, err := s.files.GetByID(ctx, ownerID, targetID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Archivo no encontrado.")
			}
			return "", err
		}
		return f.Name, nil
	case domain.ShareTargetFolder:
		f, err := s.folders.GetByID(ctx, ownerID, targetID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Carpeta no encontrada.")
			}
			return "", err
		}
		return f.Name, nil
	default:
		return "", domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "target_type inválido.")
	}
}

// streamFolderZIP writes an active folder subtree directly to w as a standard ZIP archive
// without creating any temporary files on disk. When pinned contains an open descriptor for a
// blob, that descriptor is rewound and read directly to prevent TOCTOU truncation.
func (s *ShareService) streamFolderZIP(w io.Writer, folders []domain.Folder, files []domain.File, pinned map[string]*os.File) error {
	zw := zip.NewWriter(w)

	// Build folderID -> relative path inside ZIP (root folder maps to "").
	folderRel := make(map[string]string, len(folders))
	hasChildren := make(map[string]bool, len(folders))

	rootID := folders[0].ID
	folderRel[rootID] = ""

	for _, f := range folders[1:] {
		parentRel := ""
		if f.ParentID != nil {
			parentRel = folderRel[*f.ParentID]
			hasChildren[*f.ParentID] = true
		}
		seg := sanitizeZipSegment(f.Name)
		if parentRel == "" {
			folderRel[f.ID] = seg
		} else {
			folderRel[f.ID] = path.Join(parentRel, seg)
		}
	}

	for _, fi := range files {
		if fi.FolderID != nil {
			hasChildren[*fi.FolderID] = true
		}
	}

	// Emit explicit directory entries for empty subfolders so unzipping preserves them.
	for _, f := range folders[1:] {
		if !hasChildren[f.ID] {
			rel := folderRel[f.ID]
			if rel != "" {
				hdr := &zip.FileHeader{
					Name:     rel + "/",
					Method:   zip.Store,
					Modified: f.UpdatedAt,
				}
				if _, err := zw.CreateHeader(hdr); err != nil {
					return fmt.Errorf("create empty dir zip entry %s: %w", rel, err)
				}
			}
		}
	}

	// Stream each active file directly from BlobStore into the ZIP writer.
	for _, fi := range files {
		dirRel := ""
		if fi.FolderID != nil {
			dirRel = folderRel[*fi.FolderID]
		}
		entryName := sanitizeZipSegment(fi.Name)
		if dirRel != "" {
			entryName = path.Join(dirRel, entryName)
		}

		hdr := &zip.FileHeader{
			Name:     entryName,
			Method:   zipMethodForFile(entryName),
			Modified: fi.UpdatedAt,
		}
		entryWriter, err := zw.CreateHeader(hdr)
		if err != nil {
			return fmt.Errorf("create zip file entry %s: %w", entryName, err)
		}

		if pinnedFile, ok := pinned[fi.BlobID]; ok && pinnedFile != nil {
			if _, err := pinnedFile.Seek(0, io.SeekStart); err != nil {
				return fmt.Errorf("seek pinned blob for zip entry %s: %w", entryName, err)
			}
			if _, err := io.Copy(entryWriter, pinnedFile); err != nil {
				return fmt.Errorf("stream zip entry %s: %w", entryName, err)
			}
			continue
		}

		blobFile, err := s.blobs.Open(fi.BlobID)
		if err != nil {
			return fmt.Errorf("open blob for zip entry %s: %w", entryName, err)
		}
		_, copyErr := io.Copy(entryWriter, blobFile)
		_ = blobFile.Close()
		if copyErr != nil {
			return fmt.Errorf("stream zip entry %s: %w", entryName, copyErr)
		}
	}

	return zw.Close()
}

func sanitizeZipSegment(name string) string {
	clean := strings.ReplaceAll(name, "/", "_")
	clean = strings.ReplaceAll(clean, "\\", "_")
	clean = strings.ReplaceAll(clean, "\x00", "")
	clean = strings.TrimSpace(clean)
	if clean == "" || clean == "." || clean == ".." {
		return "item"
	}
	return clean
}

var precompressedZIPExtensions = map[string]bool{
	".mp4": true, ".mkv": true, ".mov": true, ".webm": true,
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".avif": true, ".gif": true,
	".zip": true, ".gz": true, ".tgz": true, ".7z": true, ".rar": true, ".bz2": true, ".xz": true, ".zst": true,
	".mp3": true, ".aac": true, ".m4a": true, ".ogg": true, ".opus": true,
	".pdf": true, ".woff2": true,
}

func zipMethodForFile(filename string) uint16 {
	ext := strings.ToLower(path.Ext(filename))
	if precompressedZIPExtensions[ext] {
		return zip.Store
	}
	return zip.Deflate
}

func isNotFoundAppError(err error) bool {
	var appErr *domain.AppError
	return errors.As(err, &appErr) && appErr.Code == domain.ErrCodeNotFound
}

func toShareLinkView(l domain.ShareLink, targetName string) ShareLinkView {
	return ShareLinkView{
		ID:            l.ID,
		Token:         l.Token,
		URL:           "/s/" + l.Token,
		TargetType:    l.TargetType,
		TargetID:      l.TargetID,
		TargetName:    targetName,
		HasPassword:   l.PasswordHash != nil,
		MaxDownloads:  l.MaxDownloads,
		DownloadCount: l.DownloadCount,
		ExpiresAt:     l.ExpiresAt,
		IsRevoked:     l.IsRevoked,
		CreatedAt:     l.CreatedAt,
	}
}
