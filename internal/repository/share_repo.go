package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
)

// ShareRepository manages public share links in SQLite.
type ShareRepository struct {
	db *database.DB
}

// NewShareRepository creates a ShareRepository.
func NewShareRepository(db *database.DB) *ShareRepository {
	return &ShareRepository{db: db}
}

// Create inserts a new share_links row.
func (r *ShareRepository) Create(ctx context.Context, s domain.ShareLink) error {
	revoked := 0
	if s.IsRevoked {
		revoked = 1
	}
	var expiresAt any
	if s.ExpiresAt != nil {
		expiresAt = domain.FormatTime(*s.ExpiresAt)
	}
	var maxDownloads any
	if s.MaxDownloads != nil {
		maxDownloads = *s.MaxDownloads
	}

	_, err := r.db.Writer().ExecContext(
		ctx,
		`INSERT INTO share_links (id, owner_id, token, target_type, target_id, password_hash, max_downloads, download_count, expires_at, is_revoked, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.OwnerID, s.Token, string(s.TargetType), s.TargetID,
		nullableString(s.PasswordHash), maxDownloads, s.DownloadCount, expiresAt, revoked,
		domain.FormatTime(s.CreatedAt), domain.FormatTime(s.UpdatedAt),
	)
	if err != nil {
		return fmt.Errorf("create share link: %w", err)
	}
	return nil
}

// GetByID fetches a share link owned by ownerID.
func (r *ShareRepository) GetByID(ctx context.Context, ownerID, id string) (domain.ShareLink, error) {
	row := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT id, owner_id, token, target_type, target_id, password_hash, max_downloads, download_count, expires_at, is_revoked, created_at, updated_at
		 FROM share_links WHERE id = ? AND owner_id = ?`,
		id, ownerID,
	)
	return scanShareFrom(row)
}

// GetByToken fetches a share link by its public URL token.
func (r *ShareRepository) GetByToken(ctx context.Context, token string) (domain.ShareLink, error) {
	row := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT id, owner_id, token, target_type, target_id, password_hash, max_downloads, download_count, expires_at, is_revoked, created_at, updated_at
		 FROM share_links WHERE token = ?`,
		token,
	)
	return scanShareFrom(row)
}

// ListByOwner returns all share links created by ownerID, newest first.
func (r *ShareRepository) ListByOwner(ctx context.Context, ownerID string) ([]domain.ShareLink, error) {
	rows, err := r.db.Reader().QueryContext(
		ctx,
		`SELECT id, owner_id, token, target_type, target_id, password_hash, max_downloads, download_count, expires_at, is_revoked, created_at, updated_at
		 FROM share_links WHERE owner_id = ?
		 ORDER BY created_at DESC`,
		ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("list share links: %w", err)
	}
	defer rows.Close()

	out := make([]domain.ShareLink, 0)
	for rows.Next() {
		s, err := scanShareFrom(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ListByTarget returns all share links created by ownerID for a specific file or folder, newest first.
func (r *ShareRepository) ListByTarget(ctx context.Context, ownerID string, targetType domain.ShareTargetType, targetID string) ([]domain.ShareLink, error) {
	rows, err := r.db.Reader().QueryContext(
		ctx,
		`SELECT id, owner_id, token, target_type, target_id, password_hash, max_downloads, download_count, expires_at, is_revoked, created_at, updated_at
		 FROM share_links WHERE owner_id = ? AND target_type = ? AND target_id = ?
		 ORDER BY created_at DESC`,
		ownerID, string(targetType), targetID,
	)
	if err != nil {
		return nil, fmt.Errorf("list share links by target: %w", err)
	}
	defer rows.Close()

	out := make([]domain.ShareLink, 0)
	for rows.Next() {
		s, err := scanShareFrom(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Update updates mutable share link settings (password_hash, max_downloads, expires_at).
func (r *ShareRepository) Update(ctx context.Context, s domain.ShareLink) (domain.ShareLink, error) {
	var expiresAt any
	if s.ExpiresAt != nil {
		expiresAt = domain.FormatTime(*s.ExpiresAt)
	}
	var maxDownloads any
	if s.MaxDownloads != nil {
		maxDownloads = *s.MaxDownloads
	}

	res, err := r.db.Writer().ExecContext(
		ctx,
		`UPDATE share_links
		 SET password_hash = ?, max_downloads = ?, expires_at = ?, updated_at = ?
		 WHERE id = ? AND owner_id = ?`,
		nullableString(s.PasswordHash), maxDownloads, expiresAt, domain.FormatTime(s.UpdatedAt),
		s.ID, s.OwnerID,
	)
	if err != nil {
		return domain.ShareLink{}, fmt.Errorf("update share link: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return domain.ShareLink{}, err
	}
	if rows == 0 {
		return domain.ShareLink{}, sql.ErrNoRows
	}
	return r.GetByID(ctx, s.OwnerID, s.ID)
}

// Revoke permanently deletes a share link owned by ownerID and returns its public token.
func (r *ShareRepository) Revoke(ctx context.Context, ownerID, id string, _ time.Time) (string, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin delete share link tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var token string
	if err := tx.QueryRowContext(
		ctx,
		`SELECT token FROM share_links WHERE id = ? AND owner_id = ?`,
		id, ownerID,
	).Scan(&token); err != nil {
		return "", err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM share_links WHERE id = ? AND owner_id = ?`, id, ownerID); err != nil {
		return "", fmt.Errorf("delete share link: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return token, nil
}

// RevokeByTarget permanently deletes all share links owned by ownerID pointing to targetType/targetID
// and returns the deleted public tokens.
func (r *ShareRepository) RevokeByTarget(ctx context.Context, ownerID string, targetType domain.ShareTargetType, targetID string, _ time.Time) ([]string, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin delete shares by target tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(
		ctx,
		`SELECT token FROM share_links WHERE owner_id = ? AND target_type = ? AND target_id = ?`,
		ownerID, string(targetType), targetID,
	)
	if err != nil {
		return nil, fmt.Errorf("query shares by target: %w", err)
	}
	var tokens []string
	for rows.Next() {
		var tok string
		if err := rows.Scan(&tok); err != nil {
			rows.Close()
			return nil, err
		}
		tokens = append(tokens, tok)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM share_links WHERE owner_id = ? AND target_type = ? AND target_id = ?`,
		ownerID, string(targetType), targetID,
	); err != nil {
		return nil, fmt.Errorf("delete share links by target: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return tokens, nil
}

// RevokeAllByOwner permanently deletes all share links owned by ownerID and returns their tokens.
func (r *ShareRepository) RevokeAllByOwner(ctx context.Context, ownerID string, _ time.Time) ([]string, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin delete all shares tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `SELECT token FROM share_links WHERE owner_id = ?`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("query all share tokens: %w", err)
	}
	var tokens []string
	for rows.Next() {
		var tok string
		if err := rows.Scan(&tok); err != nil {
			rows.Close()
			return nil, err
		}
		tokens = append(tokens, tok)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM share_links WHERE owner_id = ?`, ownerID); err != nil {
		return nil, fmt.Errorf("delete all share links: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return tokens, nil
}

// RevokeByFolderSubtree permanently deletes all share links owned by ownerID pointing to
// rootFolderID, any descendant folder in its subtree, or any file belonging to that subtree,
// and returns the deleted public tokens.
// Invariant: active folder depth is capped at MaxFolderDepth (64), so depth < 128 covers 100%
// of valid trees (with a 2x margin for any legacy data) without silent truncation.
func (r *ShareRepository) RevokeByFolderSubtree(ctx context.Context, ownerID, rootFolderID string) ([]string, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin delete shares by folder subtree tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(
		ctx,
		`WITH RECURSIVE sub(id, depth) AS (
			SELECT id, 0 FROM folders WHERE id = ? AND owner_id = ?
			UNION ALL
			SELECT f.id, s.depth + 1
			FROM folders f
			JOIN sub s ON f.parent_id = s.id
			WHERE f.owner_id = ? AND s.depth < 128
		)
		SELECT id, token FROM share_links
		WHERE owner_id = ?
		  AND (
			(target_type = 'folder' AND target_id IN (SELECT id FROM sub))
			OR (target_type = 'file' AND target_id IN (
				SELECT id FROM files
				WHERE owner_id = ?
				  AND (folder_id IN (SELECT id FROM sub) OR trashed_by_folder_id = ?)
			))
		  )`,
		rootFolderID, ownerID, ownerID, ownerID, ownerID, rootFolderID,
	)
	if err != nil {
		return nil, fmt.Errorf("query shares by folder subtree: %w", err)
	}

	var (
		ids    []string
		tokens []string
	)
	for rows.Next() {
		var id, tok string
		if err := rows.Scan(&id, &tok); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
		tokens = append(tokens, tok)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM share_links WHERE id = ? AND owner_id = ?`, id, ownerID); err != nil {
			return nil, fmt.Errorf("delete share link %s for folder subtree: %w", id, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return tokens, nil
}

// DeleteOrphaned permanently deletes share links whose target file or folder no longer exists or is in Trash.
func (r *ShareRepository) DeleteOrphaned(ctx context.Context) (int64, error) {
	res, err := r.db.Writer().ExecContext(
		ctx,
		`DELETE FROM share_links
		 WHERE is_revoked = 1
		    OR (target_type = 'file' AND target_id NOT IN (SELECT id FROM files WHERE deleted_at IS NULL))
		    OR (target_type = 'folder' AND target_id NOT IN (SELECT id FROM folders WHERE deleted_at IS NULL))`,
	)
	if err != nil {
		return 0, fmt.Errorf("delete orphaned share links: %w", err)
	}
	return res.RowsAffected()
}

// DeleteExpiredOrExhausted permanently deletes share links whose expires_at is older than cutoff
// or that reached max_downloads and have remained inactive (updated_at older than cutoff).
func (r *ShareRepository) DeleteExpiredOrExhausted(ctx context.Context, cutoff time.Time) (int64, error) {
	ts := domain.FormatTime(cutoff)
	res, err := r.db.Writer().ExecContext(
		ctx,
		`DELETE FROM share_links
		 WHERE (expires_at IS NOT NULL AND expires_at < ?)
		    OR (max_downloads IS NOT NULL AND download_count >= max_downloads AND updated_at < ?)`,
		ts, ts,
	)
	if err != nil {
		return 0, fmt.Errorf("delete expired or exhausted share links: %w", err)
	}
	return res.RowsAffected()
}

// IncrementDownloadCountAtomic atomically increments download_count only if the share is not revoked,
// has not expired, and has not reached max_downloads. Prevents concurrent race conditions.
func (r *ShareRepository) IncrementDownloadCountAtomic(ctx context.Context, shareID string, now time.Time) (bool, error) {
	ts := domain.FormatTime(now)
	res, err := r.db.Writer().ExecContext(
		ctx,
		`UPDATE share_links
		 SET download_count = download_count + 1, updated_at = ?
		 WHERE id = ?
		   AND is_revoked = 0
		   AND (expires_at IS NULL OR expires_at > ?)
		   AND (max_downloads IS NULL OR download_count < max_downloads)`,
		ts, shareID, ts,
	)
	if err != nil {
		return false, fmt.Errorf("increment share download count: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return rows == 1, nil
}

func scanShareFrom(sc rowScanner) (domain.ShareLink, error) {
	var (
		s          domain.ShareLink
		targetType string
		passHash   sql.NullString
		maxDL      sql.NullInt64
		expiresStr sql.NullString
		revoked    int
		createdStr string
		updatedStr string
	)
	if err := sc.Scan(
		&s.ID, &s.OwnerID, &s.Token, &targetType, &s.TargetID,
		&passHash, &maxDL, &s.DownloadCount, &expiresStr, &revoked,
		&createdStr, &updatedStr,
	); err != nil {
		return domain.ShareLink{}, err
	}
	s.TargetType = domain.ShareTargetType(targetType)
	s.IsRevoked = revoked == 1
	if passHash.Valid {
		v := passHash.String
		s.PasswordHash = &v
	}
	if maxDL.Valid {
		v := int(maxDL.Int64)
		s.MaxDownloads = &v
	}

	var err error
	if expiresStr.Valid {
		t, err := parseDBTime(expiresStr.String)
		if err != nil {
			return domain.ShareLink{}, err
		}
		s.ExpiresAt = &t
	}
	if s.CreatedAt, err = parseDBTime(createdStr); err != nil {
		return domain.ShareLink{}, err
	}
	if s.UpdatedAt, err = parseDBTime(updatedStr); err != nil {
		return domain.ShareLink{}, err
	}
	return s, nil
}
