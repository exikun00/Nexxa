package repository

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
)

// UserPreferencesUpdate holds persisted user preference columns.
type UserPreferencesUpdate struct {
	ThemeColor         domain.ThemeColor
	ThemeMode          domain.ThemeMode
	Locale             *string
	TimeFormat         string
	TimezoneOffsetMin  int
	TrashRetentionDays *int
}

// UserRepository manages persistence for Nexxa users.
type UserRepository struct {
	db *database.DB
}

// NewUserRepository creates a new UserRepository backed by SQLite.
func NewUserRepository(db *database.DB) *UserRepository {
	return &UserRepository{db: db}
}

// Count returns the total number of users in the database.
func (r *UserRepository) Count(ctx context.Context) (int, error) {
	var n int
	if err := r.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return n, nil
}

// Create inserts a new user row.
func (r *UserRepository) Create(ctx context.Context, u domain.User) error {
	mcp := 0
	if u.MustChangePassword {
		mcp = 1
	}
	timeFmt := u.TimeFormat
	if timeFmt == "" {
		timeFmt = "12h"
	}
	tzOffset := u.TimezoneOffsetMin
	if tzOffset == 0 && u.TimeFormat == "" {
		locale := u.Locale
		if u.LocaleOverride != nil && *u.LocaleOverride != "" {
			locale = *u.LocaleOverride
		}
		tzOffset = defaultTimezoneOffsetForLocale(locale)
	}
	var trashDays any
	if u.TrashOverride != nil {
		trashDays = *u.TrashOverride
	}
	_, err := r.db.Writer().ExecContext(
		ctx,
		`INSERT INTO users (id, username, password_hash, must_change_password, theme_color, theme_mode, locale, time_format, timezone_offset_min, trash_retention_days, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID,
		u.Username,
		u.PasswordHash,
		mcp,
		string(u.ThemeColor),
		string(u.ThemeMode),
		nullableString(u.LocaleOverride),
		timeFmt,
		tzOffset,
		trashDays,
		domain.FormatTime(u.CreatedAt),
		domain.FormatTime(u.UpdatedAt),
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return domain.NewError(http.StatusConflict, domain.ErrCodeConflict, "Ese nombre de usuario ya está en uso.")
		}
		return fmt.Errorf("create user: %w", err)
	}
	return nil
}

// GetByID retrieves a user by UUID. Returns sql.ErrNoRows if not found.
func (r *UserRepository) GetByID(ctx context.Context, id string) (domain.User, error) {
	row := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT id, username, password_hash, must_change_password, theme_color, theme_mode,
		        locale, time_format, timezone_offset_min, trash_retention_days, created_at, updated_at
		 FROM users WHERE id = ?`,
		id,
	)
	return scanUser(row)
}

// GetByUsername retrieves a user by username (case-insensitive). Returns sql.ErrNoRows if not found.
func (r *UserRepository) GetByUsername(ctx context.Context, username string) (domain.User, error) {
	row := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT id, username, password_hash, must_change_password, theme_color, theme_mode,
		        locale, time_format, timezone_offset_min, trash_retention_days, created_at, updated_at
		 FROM users WHERE username = ?`,
		username,
	)
	return scanUser(row)
}

// GetTrashRetentionDays returns COALESCE(users.trash_retention_days, defaultDays) for ownerID.
func (r *UserRepository) GetTrashRetentionDays(ctx context.Context, ownerID string, defaultDays int) (int, error) {
	var days int
	err := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT COALESCE(trash_retention_days, ?) FROM users WHERE id = ?`,
		defaultDays, ownerID,
	).Scan(&days)
	if err != nil {
		if err == sql.ErrNoRows {
			return defaultDays, nil
		}
		return defaultDays, fmt.Errorf("get user trash retention days: %w", err)
	}
	if days < 1 {
		return defaultDays, nil
	}
	return days, nil
}

// UpdateCredentials updates username, password_hash, and must_change_password for a user.
func (r *UserRepository) UpdateCredentials(
	ctx context.Context,
	id, username, passwordHash string,
	mustChangePassword bool,
	updatedAt time.Time,
) (domain.User, error) {
	mcp := 0
	if mustChangePassword {
		mcp = 1
	}
	res, err := r.db.Writer().ExecContext(
		ctx,
		`UPDATE users
		 SET username = ?, password_hash = ?, must_change_password = ?, updated_at = ?
		 WHERE id = ?`,
		username,
		passwordHash,
		mcp,
		domain.FormatTime(updatedAt),
		id,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return domain.User{}, domain.NewError(http.StatusConflict, domain.ErrCodeConflict, "Ese nombre de usuario ya está en uso.")
		}
		return domain.User{}, fmt.Errorf("update user credentials: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return domain.User{}, err
	}
	if rows == 0 {
		return domain.User{}, sql.ErrNoRows
	}
	return r.GetByID(ctx, id)
}

// UpdateCredentialsAndReplaceSessions atomically updates username, password_hash, and must_change_password,
// revokes every existing session for the user, and inserts newSess within a single SQLite Writer transaction.
func (r *UserRepository) UpdateCredentialsAndReplaceSessions(
	ctx context.Context,
	id, username, passwordHash string,
	mustChangePassword bool,
	updatedAt time.Time,
	newSess domain.Session,
) (domain.User, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return domain.User{}, fmt.Errorf("begin update credentials tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	mcp := 0
	if mustChangePassword {
		mcp = 1
	}
	res, err := tx.ExecContext(
		ctx,
		`UPDATE users
		 SET username = ?, password_hash = ?, must_change_password = ?, updated_at = ?
		 WHERE id = ?`,
		username,
		passwordHash,
		mcp,
		domain.FormatTime(updatedAt),
		id,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return domain.User{}, domain.NewError(http.StatusConflict, domain.ErrCodeConflict, "Ese nombre de usuario ya está en uso.")
		}
		return domain.User{}, fmt.Errorf("update user credentials: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return domain.User{}, err
	}
	if rows == 0 {
		return domain.User{}, sql.ErrNoRows
	}

	if err := replaceAllSessionsWithNewTx(ctx, tx, id, newSess); err != nil {
		return domain.User{}, err
	}

	row := tx.QueryRowContext(
		ctx,
		`SELECT id, username, password_hash, must_change_password, theme_color, theme_mode,
		        locale, time_format, timezone_offset_min, trash_retention_days, created_at, updated_at
		 FROM users WHERE id = ?`,
		id,
	)
	updatedUser, err := scanUser(row)
	if err != nil {
		return domain.User{}, fmt.Errorf("reload updated user: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return domain.User{}, fmt.Errorf("commit update credentials tx: %w", err)
	}
	return updatedUser, nil
}

// UpdatePreferences persists theme, regional locale, time format, GMT offset, and trash retention settings.
func (r *UserRepository) UpdatePreferences(
	ctx context.Context,
	id string,
	prefs UserPreferencesUpdate,
	updatedAt time.Time,
) (domain.User, error) {
	var trashDays any
	if prefs.TrashRetentionDays != nil {
		trashDays = *prefs.TrashRetentionDays
	}
	res, err := r.db.Writer().ExecContext(
		ctx,
		`UPDATE users
		 SET theme_color = ?, theme_mode = ?, locale = ?, time_format = ?, timezone_offset_min = ?, trash_retention_days = ?, updated_at = ?
		 WHERE id = ?`,
		string(prefs.ThemeColor),
		string(prefs.ThemeMode),
		nullableString(prefs.Locale),
		prefs.TimeFormat,
		prefs.TimezoneOffsetMin,
		trashDays,
		domain.FormatTime(updatedAt),
		id,
	)
	if err != nil {
		return domain.User{}, fmt.Errorf("update user preferences: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return domain.User{}, err
	}
	if rows == 0 {
		return domain.User{}, sql.ErrNoRows
	}
	return r.GetByID(ctx, id)
}

func scanUser(row *sql.Row) (domain.User, error) {
	var (
		u         domain.User
		mcp       int
		color     string
		mode      string
		locale    sql.NullString
		timeFmt   string
		tzOffset  int
		trashDays sql.NullInt64
		createdAt string
		updatedAt string
	)
	if err := row.Scan(
		&u.ID,
		&u.Username,
		&u.PasswordHash,
		&mcp,
		&color,
		&mode,
		&locale,
		&timeFmt,
		&tzOffset,
		&trashDays,
		&createdAt,
		&updatedAt,
	); err != nil {
		return domain.User{}, err
	}
	u.MustChangePassword = mcp == 1
	u.ThemeColor = domain.ThemeColor(color)
	u.ThemeMode = domain.ThemeMode(mode)
	u.TimeFormat = timeFmt
	u.TimezoneOffsetMin = tzOffset
	if locale.Valid && locale.String != "" {
		v := locale.String
		u.LocaleOverride = &v
		u.Locale = v
	}
	if trashDays.Valid && trashDays.Int64 >= 1 {
		v := int(trashDays.Int64)
		u.TrashOverride = &v
		u.TrashRetentionDays = v
	}

	var err error
	if u.CreatedAt, err = parseDBTime(createdAt); err != nil {
		return domain.User{}, fmt.Errorf("parse user created_at: %w", err)
	}
	if u.UpdatedAt, err = parseDBTime(updatedAt); err != nil {
		return domain.User{}, fmt.Errorf("parse user updated_at: %w", err)
	}
	return u, nil
}

func parseDBTime(raw string) (time.Time, error) {
	if t, err := time.Parse(domain.TimeFormatUTC, raw); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339Nano, raw)
}

func defaultTimezoneOffsetForLocale(locale string) int {
	switch strings.TrimSpace(locale) {
	case "es_DO":
		return -240
	case "es_ES":
		return 60
	case "en_US":
		return -300
	default:
		return -240
	}
}
