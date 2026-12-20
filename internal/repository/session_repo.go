package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
)

// SessionRotationActiveGraceWindow is the bounded window during which a legitimately
// rotated session's access token remains accepted for in-flight sibling-tab requests,
// strictly while its immediate successor session in the same family remains active.
const SessionRotationActiveGraceWindow = 15 * time.Second

// SessionRepository manages refresh-token sessions in SQLite.
type SessionRepository struct {
	db *database.DB
}

// NewSessionRepository creates a new SessionRepository backed by SQLite.
func NewSessionRepository(db *database.DB) *SessionRepository {
	return &SessionRepository{db: db}
}

// Create inserts a new session row.
func (r *SessionRepository) Create(ctx context.Context, s domain.Session) error {
	revoked := 0
	if s.IsRevoked {
		revoked = 1
	}
	_, err := r.db.Writer().ExecContext(
		ctx,
		`INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, client_type, device_name, ip_address, is_revoked, rotated_at, replaced_by_session_id, expires_at, last_used_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID,
		s.UserID,
		s.FamilyID,
		s.RefreshTokenHash,
		string(s.ClientType),
		s.DeviceName,
		s.IPAddress,
		revoked,
		nullableTime(s.RotatedAt),
		nullableString(s.ReplacedBySessionID),
		domain.FormatTime(s.ExpiresAt),
		domain.FormatTime(s.LastUsedAt),
		domain.FormatTime(s.CreatedAt),
	)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// GetByID retrieves a session by its ID. Returns sql.ErrNoRows if not found.
func (r *SessionRepository) GetByID(ctx context.Context, id string) (domain.Session, error) {
	row := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT id, user_id, family_id, refresh_token_hash, client_type, device_name, ip_address, is_revoked, rotated_at, replaced_by_session_id, expires_at, last_used_at, created_at
		 FROM sessions WHERE id = ?`,
		id,
	)
	return scanSession(row)
}

// IsActive reports whether sessionID exists for userID and is either currently active
// (not revoked and not expired) OR was legitimately rotated within SessionRotationActiveGraceWindow
// and its immediate successor session in the same family is currently active.
// Explicit revocations clear rotated_at=NULL and revoke the successor, taking effect immediately (0ms grace).
func (r *SessionRepository) IsActive(ctx context.Context, userID, sessionID string, now time.Time) (bool, error) {
	nowStr := domain.FormatTime(now)
	graceCutoffStr := domain.FormatTime(now.Add(-SessionRotationActiveGraceWindow))
	var exists int
	err := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT 1
		 FROM sessions s
		 WHERE s.id = ?
		   AND s.user_id = ?
		   AND (
		     (s.is_revoked = 0 AND s.expires_at > ?)
		     OR (
		       s.is_revoked = 1
		       AND s.rotated_at IS NOT NULL
		       AND s.rotated_at > ?
		       AND s.replaced_by_session_id IS NOT NULL
		       AND EXISTS (
		         SELECT 1
		         FROM sessions next_s
		         WHERE next_s.id = s.replaced_by_session_id
		           AND next_s.user_id = s.user_id
		           AND next_s.family_id = s.family_id
		           AND next_s.is_revoked = 0
		           AND next_s.expires_at > ?
		       )
		     )
		   )
		 LIMIT 1`,
		sessionID,
		userID,
		nowStr,
		graceCutoffStr,
		nowStr,
	).Scan(&exists)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, fmt.Errorf("check active session %s: %w", sessionID, err)
	}
	return exists == 1, nil
}

// GetByTokenHash looks up a session by its SHA-256 refresh token hash. Returns sql.ErrNoRows if not found.
func (r *SessionRepository) GetByTokenHash(ctx context.Context, tokenHash string) (domain.Session, error) {
	row := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT id, user_id, family_id, refresh_token_hash, client_type, device_name, ip_address, is_revoked, rotated_at, replaced_by_session_id, expires_at, last_used_at, created_at
		 FROM sessions WHERE refresh_token_hash = ?`,
		tokenHash,
	)
	return scanSession(row)
}

// Rotate atomically marks oldID as legitimately rotated (only if currently active) and inserts newSess.
// Returns rotated=false if oldID was already revoked (indicating concurrent rotation or replay reuse).
func (r *SessionRepository) Rotate(ctx context.Context, oldID string, newSess domain.Session) (bool, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin rotate session tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	rotatedAtStr := domain.FormatTime(newSess.LastUsedAt)
	res, err := tx.ExecContext(
		ctx,
		`UPDATE sessions
		 SET is_revoked = 1, rotated_at = ?, replaced_by_session_id = ?, last_used_at = ?
		 WHERE id = ? AND is_revoked = 0`,
		rotatedAtStr,
		newSess.ID,
		rotatedAtStr,
		oldID,
	)
	if err != nil {
		return false, fmt.Errorf("revoke old session during rotation: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if rows == 0 {
		return false, nil
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, client_type, device_name, ip_address, is_revoked, rotated_at, replaced_by_session_id, expires_at, last_used_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0, NULL, NULL, ?, ?, ?)`,
		newSess.ID,
		newSess.UserID,
		newSess.FamilyID,
		newSess.RefreshTokenHash,
		string(newSess.ClientType),
		newSess.DeviceName,
		newSess.IPAddress,
		domain.FormatTime(newSess.ExpiresAt),
		domain.FormatTime(newSess.LastUsedAt),
		domain.FormatTime(newSess.CreatedAt),
	); err != nil {
		return false, fmt.Errorf("insert rotated session: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit rotate session tx: %w", err)
	}
	return true, nil
}

// ReplaceAllWithNew revokes every existing session for userID and creates a single fresh session atomically.
func (r *SessionRepository) ReplaceAllWithNew(ctx context.Context, userID string, newSess domain.Session) error {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin replace sessions tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if err := replaceAllSessionsWithNewTx(ctx, tx, userID, newSess); err != nil {
		return err
	}

	return tx.Commit()
}

func replaceAllSessionsWithNewTx(ctx context.Context, tx *sql.Tx, userID string, newSess domain.Session) error {
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE sessions SET is_revoked = 1, rotated_at = NULL WHERE user_id = ? AND (is_revoked = 0 OR rotated_at IS NOT NULL)`,
		userID,
	); err != nil {
		return fmt.Errorf("revoke existing sessions: %w", err)
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, client_type, device_name, ip_address, is_revoked, rotated_at, replaced_by_session_id, expires_at, last_used_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0, NULL, NULL, ?, ?, ?)`,
		newSess.ID,
		newSess.UserID,
		newSess.FamilyID,
		newSess.RefreshTokenHash,
		string(newSess.ClientType),
		newSess.DeviceName,
		newSess.IPAddress,
		domain.FormatTime(newSess.ExpiresAt),
		domain.FormatTime(newSess.LastUsedAt),
		domain.FormatTime(newSess.CreatedAt),
	); err != nil {
		return fmt.Errorf("insert replacement session: %w", err)
	}

	return nil
}

// RevokeByID revokes a single session owned by userID and immediately invalidates any grace window
// pointing to it atomically inside a single Writer transaction. Returns true if an active row was revoked.
func (r *SessionRepository) RevokeByID(ctx context.Context, userID, sessionID string) (bool, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin revoke session tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	res, err := tx.ExecContext(
		ctx,
		`UPDATE sessions SET is_revoked = 1, rotated_at = NULL WHERE id = ? AND user_id = ? AND is_revoked = 0`,
		sessionID,
		userID,
	)
	if err != nil {
		return false, fmt.Errorf("revoke session %s: %w", sessionID, err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if rows > 0 {
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE sessions SET rotated_at = NULL WHERE user_id = ? AND replaced_by_session_id = ? AND rotated_at IS NOT NULL`,
			userID,
			sessionID,
		); err != nil {
			return false, fmt.Errorf("clear predecessor grace window for session %s: %w", sessionID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit revoke session tx: %w", err)
	}
	return rows > 0, nil
}

// RevokeByIDOrFamily revokes sessionID and, if it belongs to a session family, atomically revokes
// every active or grace-window session in that family owned by userID so concurrent rotations
// (S1 -> S2) cannot survive revocation. Returns (revoked, familyID, err).
func (r *SessionRepository) RevokeByIDOrFamily(ctx context.Context, userID, sessionID string) (bool, string, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return false, "", fmt.Errorf("begin revoke session or family tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	var familyID string
	err = tx.QueryRowContext(
		ctx,
		`SELECT family_id FROM sessions WHERE id = ? AND user_id = ?`,
		sessionID,
		userID,
	).Scan(&familyID)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, "", nil
		}
		return false, "", fmt.Errorf("lookup session %s for revoke: %w", sessionID, err)
	}

	var rows int64
	if familyID != "" {
		res, err := tx.ExecContext(
			ctx,
			`UPDATE sessions
			 SET is_revoked = 1, rotated_at = NULL
			 WHERE user_id = ? AND family_id = ? AND (is_revoked = 0 OR rotated_at IS NOT NULL)`,
			userID,
			familyID,
		)
		if err != nil {
			return false, "", fmt.Errorf("revoke session family %s: %w", familyID, err)
		}
		rows, err = res.RowsAffected()
		if err != nil {
			return false, "", err
		}
	} else {
		res, err := tx.ExecContext(
			ctx,
			`UPDATE sessions SET is_revoked = 1, rotated_at = NULL WHERE id = ? AND user_id = ? AND is_revoked = 0`,
			sessionID,
			userID,
		)
		if err != nil {
			return false, "", fmt.Errorf("revoke session %s: %w", sessionID, err)
		}
		rows, err = res.RowsAffected()
		if err != nil {
			return false, "", err
		}
		if rows > 0 {
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE sessions SET rotated_at = NULL WHERE user_id = ? AND replaced_by_session_id = ? AND rotated_at IS NOT NULL`,
				userID,
				sessionID,
			); err != nil {
				return false, "", fmt.Errorf("clear predecessor grace window for session %s: %w", sessionID, err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return false, "", fmt.Errorf("commit revoke session or family tx: %w", err)
	}
	return rows > 0, familyID, nil
}

// RevokeFamily revokes every session belonging to familyID and clears rotated_at so any grace window
// ends immediately (used on refresh-token reuse detection and family logout).
func (r *SessionRepository) RevokeFamily(ctx context.Context, familyID string) error {
	if _, err := r.db.Writer().ExecContext(
		ctx,
		`UPDATE sessions SET is_revoked = 1, rotated_at = NULL WHERE family_id = ? AND (is_revoked = 0 OR rotated_at IS NOT NULL)`,
		familyID,
	); err != nil {
		return fmt.Errorf("revoke session family %s: %w", familyID, err)
	}
	return nil
}

// RevokeAllExceptFamily revokes all active and grace-window sessions for userID outside keepFamilyID,
// preserving the entire current browser family (including any concurrently rotated successor).
func (r *SessionRepository) RevokeAllExceptFamily(ctx context.Context, userID, keepFamilyID string) error {
	if _, err := r.db.Writer().ExecContext(
		ctx,
		`UPDATE sessions SET is_revoked = 1, rotated_at = NULL WHERE user_id = ? AND family_id != ? AND (is_revoked = 0 OR rotated_at IS NOT NULL)`,
		userID,
		keepFamilyID,
	); err != nil {
		return fmt.Errorf("revoke other session families: %w", err)
	}
	return nil
}

// RevokeAllExcept revokes all active sessions for userID except keepSessionID and clears grace timestamps.
func (r *SessionRepository) RevokeAllExcept(ctx context.Context, userID, keepSessionID string) error {
	if _, err := r.db.Writer().ExecContext(
		ctx,
		`UPDATE sessions SET is_revoked = 1, rotated_at = NULL WHERE user_id = ? AND id != ? AND (is_revoked = 0 OR rotated_at IS NOT NULL)`,
		userID,
		keepSessionID,
	); err != nil {
		return fmt.Errorf("revoke other sessions: %w", err)
	}
	return nil
}

// ListActiveByUser lists all non-revoked, non-expired sessions for userID.
func (r *SessionRepository) ListActiveByUser(ctx context.Context, userID string, now time.Time) ([]domain.Session, error) {
	rows, err := r.db.Reader().QueryContext(
		ctx,
		`SELECT id, user_id, family_id, refresh_token_hash, client_type, device_name, ip_address, is_revoked, rotated_at, replaced_by_session_id, expires_at, last_used_at, created_at
		 FROM sessions
		 WHERE user_id = ? AND is_revoked = 0 AND expires_at > ?
		 ORDER BY last_used_at DESC`,
		userID,
		domain.FormatTime(now),
	)
	if err != nil {
		return nil, fmt.Errorf("list active sessions: %w", err)
	}
	defer rows.Close()

	var list []domain.Session
	for rows.Next() {
		s, err := scanSessionRows(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return list, nil
}

// DeleteExpired deletes sessions expired or revoked before cutoff.
func (r *SessionRepository) DeleteExpired(ctx context.Context, cutoff time.Time) (int64, error) {
	cutoffStr := domain.FormatTime(cutoff)
	res, err := r.db.Writer().ExecContext(
		ctx,
		`DELETE FROM sessions WHERE expires_at < ? OR (is_revoked = 1 AND last_used_at < ?)`,
		cutoffStr,
		cutoffStr,
	)
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return res.RowsAffected()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSession(row *sql.Row) (domain.Session, error) {
	return scanSessionFrom(row)
}

func scanSessionRows(rows *sql.Rows) (domain.Session, error) {
	return scanSessionFrom(rows)
}

func scanSessionFrom(sc rowScanner) (domain.Session, error) {
	var (
		s          domain.Session
		clientType string
		revoked    int
		rotatedAt  sql.NullString
		replacedBy sql.NullString
		expiresAt  string
		lastUsedAt string
		createdAt  string
	)
	if err := sc.Scan(
		&s.ID,
		&s.UserID,
		&s.FamilyID,
		&s.RefreshTokenHash,
		&clientType,
		&s.DeviceName,
		&s.IPAddress,
		&revoked,
		&rotatedAt,
		&replacedBy,
		&expiresAt,
		&lastUsedAt,
		&createdAt,
	); err != nil {
		return domain.Session{}, err
	}
	s.ClientType = domain.ClientType(clientType)
	s.IsRevoked = revoked == 1

	var err error
	if rotatedAt.Valid && rotatedAt.String != "" {
		t, err := parseDBTime(rotatedAt.String)
		if err != nil {
			return domain.Session{}, fmt.Errorf("parse session rotated_at: %w", err)
		}
		s.RotatedAt = &t
	}
	if replacedBy.Valid && replacedBy.String != "" {
		v := replacedBy.String
		s.ReplacedBySessionID = &v
	}
	if s.ExpiresAt, err = parseDBTime(expiresAt); err != nil {
		return domain.Session{}, fmt.Errorf("parse session expires_at: %w", err)
	}
	if s.LastUsedAt, err = parseDBTime(lastUsedAt); err != nil {
		return domain.Session{}, fmt.Errorf("parse session last_used_at: %w", err)
	}
	if s.CreatedAt, err = parseDBTime(createdAt); err != nil {
		return domain.Session{}, fmt.Errorf("parse session created_at: %w", err)
	}
	return s, nil
}

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return domain.FormatTime(*t)
}
