package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/exikun00/Nexxa/internal/config"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/security"
)

const (
	RefreshTokenTTL            = 30 * 24 * time.Hour
	RefreshRotationGraceWindow = 10 * time.Second
	TempPasswordLength         = 16
	DefaultAdminUsername       = "admin"
	minPasswordLength          = 8
	maxPasswordLength          = 128
	maxDeviceNameLength        = 120
)

var usernameRegex = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,32}$`)

// AuthService implements first-boot admin creation, authentication, session rotation,
// credentials management, and user preferences.
type AuthService struct {
	users                     *repository.UserRepository
	sessions                  *repository.SessionRepository
	hasher                    *security.PasswordHasher
	tokens                    *security.TokenManager
	hub                       *EventHub
	dummyPasswordHash         string
	defaultLocale             string
	defaultTrashRetentionDays int
	nowFn                     func() time.Time
}

// NewAuthService creates an AuthService with default regional and trash-retention fallbacks.
func NewAuthService(
	users *repository.UserRepository,
	sessions *repository.SessionRepository,
	hasher *security.PasswordHasher,
	tokens *security.TokenManager,
) *AuthService {
	var dummyHash string
	if hasher != nil {
		if h, err := hasher.Hash("nexxa-dummy-timing-guard"); err == nil {
			dummyHash = h
		}
	}
	return &AuthService{
		users:                     users,
		sessions:                  sessions,
		hasher:                    hasher,
		tokens:                    tokens,
		hub:                       NewEventHub(),
		dummyPasswordHash:         dummyHash,
		defaultLocale:             config.DefaultLocale,
		defaultTrashRetentionDays: config.DefaultTrashRetentionDays,
		nowFn:                     time.Now,
	}
}

// SetEventHub attaches a shared EventHub instance across services.
func (s *AuthService) SetEventHub(hub *EventHub) {
	if s != nil && hub != nil {
		s.hub = hub
	}
}

// SetPreferenceDefaults configures effective server defaults for locale and trash retention.
func (s *AuthService) SetPreferenceDefaults(defaultLocale string, defaultTrashRetentionDays int) {
	if s == nil {
		return
	}
	if config.IsSupportedLocale(defaultLocale) {
		s.defaultLocale = defaultLocale
	}
	if defaultTrashRetentionDays >= 1 {
		s.defaultTrashRetentionDays = defaultTrashRetentionDays
	}
}

// EventHub returns the real-time event hub associated with this AuthService.
func (s *AuthService) EventHub() *EventHub {
	if s == nil {
		return nil
	}
	return s.hub
}

// GetSessionFamilyID returns the family_id for sessionID if owned by userID.
func (s *AuthService) GetSessionFamilyID(ctx context.Context, userID, sessionID string) (string, error) {
	if s == nil || s.sessions == nil || userID == "" || sessionID == "" {
		return "", nil
	}
	sess, err := s.sessions.GetByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	if sess.UserID != userID {
		return "", nil
	}
	return sess.FamilyID, nil
}

func (s *AuthService) hydrateUserPreferences(u domain.User) domain.User {
	if u.LocaleOverride != nil && config.IsSupportedLocale(*u.LocaleOverride) {
		u.Locale = strings.TrimSpace(*u.LocaleOverride)
	} else {
		u.Locale = s.defaultLocale
	}
	if u.TimeFormat == "" {
		u.TimeFormat = "12h"
	}
	if u.TrashOverride != nil && *u.TrashOverride >= 1 {
		u.TrashRetentionDays = *u.TrashOverride
	} else {
		u.TrashRetentionDays = s.defaultTrashRetentionDays
	}
	u.Defaults = &domain.UserDefaults{
		DefaultLocale:             s.defaultLocale,
		DefaultTrashRetentionDays: s.defaultTrashRetentionDays,
	}
	return u
}

// IsSessionActive reports whether the given session is still valid (not revoked and not expired).
func (s *AuthService) IsSessionActive(ctx context.Context, userID, sessionID string) (bool, error) {
	if s == nil || s.sessions == nil || userID == "" || sessionID == "" {
		return false, nil
	}
	return s.sessions.IsActive(ctx, userID, sessionID, s.nowFn().UTC())
}

// LoginInput carries credentials and client metadata for authentication.
type LoginInput struct {
	Username   string
	Password   string
	ClientType domain.ClientType
	DeviceName string
	IPAddress  string
}

// AuthResult holds freshly issued tokens and the authenticated user profile.
type AuthResult struct {
	AccessToken       string
	RefreshToken      string
	SkipRefreshCookie bool
	ClientType        domain.ClientType
	ExpiresInSeconds  int
	User              domain.User
}

// UpdateCredentialsInput carries fields for changing username and/or password.
type UpdateCredentialsInput struct {
	CurrentPassword string
	NewUsername     string
	NewPassword     string
	IPAddress       string
	DeviceName      string
}

// UpdatePreferencesInput carries optional theme, regional, time, and trash retention updates.
type UpdatePreferencesInput struct {
	ThemeColor         *domain.ThemeColor
	ThemeMode          *domain.ThemeMode
	Locale             *string
	TimeFormat         *string
	TimezoneOffsetMin  *int
	TrashRetentionDays *int
}

// SessionView represents an active session formatted for API consumers.
type SessionView struct {
	ID         string            `json:"id"`
	ClientType domain.ClientType `json:"client_type"`
	DeviceName string            `json:"device_name"`
	IPAddress  string            `json:"ip_address"`
	IsCurrent  bool              `json:"is_current"`
	LastUsedAt time.Time         `json:"last_used_at"`
	CreatedAt  time.Time         `json:"created_at"`
	ExpiresAt  time.Time         `json:"expires_at"`
}

// BootstrapAdmin creates the initial "admin" user with a cryptographically random temporary
// password if no users exist yet. Returns created=false on subsequent startups.
func (s *AuthService) BootstrapAdmin(ctx context.Context) (created bool, tempPassword string, err error) {
	count, err := s.users.Count(ctx)
	if err != nil {
		return false, "", err
	}
	if count > 0 {
		return false, "", nil
	}

	tempPassword, err = security.GenerateTempPassword(TempPasswordLength)
	if err != nil {
		return false, "", err
	}

	hash, err := s.hasher.HashContext(ctx, tempPassword)
	if err != nil {
		return false, "", err
	}

	now := s.nowFn().UTC()
	admin := domain.User{
		ID:                 uuid.NewString(),
		Username:           DefaultAdminUsername,
		PasswordHash:       hash,
		MustChangePassword: true,
		ThemeColor:         domain.ThemePeriwinkle,
		ThemeMode:          domain.ThemeModeLight,
		TimeFormat:         "12h",
		TimezoneOffsetMin:  defaultTimezoneOffsetForLocale(s.defaultLocale),
		CreatedAt:          now,
		UpdatedAt:          now,
	}

	if err := s.users.Create(ctx, admin); err != nil {
		return false, "", err
	}
	return true, tempPassword, nil
}

// Login authenticates a user and creates a new session family.
func (s *AuthService) Login(ctx context.Context, in LoginInput) (AuthResult, error) {
	username := strings.TrimSpace(in.Username)
	if username == "" || in.Password == "" {
		return AuthResult{}, domain.NewError(
			http.StatusBadRequest,
			domain.ErrCodeValidation,
			"Debes proporcionar usuario y contraseña.",
		)
	}
	if in.ClientType != domain.ClientTypeWeb && in.ClientType != domain.ClientTypeMobile {
		return AuthResult{}, domain.NewError(
			http.StatusBadRequest,
			domain.ErrCodeValidation,
			"client_type debe ser 'web' o 'mobile'.",
		)
	}

	user, err := s.users.GetByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			if s.hasher != nil && s.dummyPasswordHash != "" {
				if _, verr := s.hasher.VerifyContext(ctx, in.Password, s.dummyPasswordHash); verr != nil && ctx.Err() != nil {
					return AuthResult{}, verr
				}
			}
			return AuthResult{}, domain.NewError(
				http.StatusUnauthorized,
				domain.ErrCodeInvalidCredentials,
				"Usuario o contraseña incorrectos.",
			)
		}
		return AuthResult{}, err
	}

	ok, err := s.hasher.VerifyContext(ctx, in.Password, user.PasswordHash)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return AuthResult{}, err
		}
		return AuthResult{}, domain.NewError(
			http.StatusUnauthorized,
			domain.ErrCodeInvalidCredentials,
			"Usuario o contraseña incorrectos.",
		)
	}
	if !ok {
		return AuthResult{}, domain.NewError(
			http.StatusUnauthorized,
			domain.ErrCodeInvalidCredentials,
			"Usuario o contraseña incorrectos.",
		)
	}

	rawRefresh, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return AuthResult{}, err
	}

	now := s.nowFn().UTC()
	sess := domain.Session{
		ID:               uuid.NewString(),
		UserID:           user.ID,
		FamilyID:         uuid.NewString(),
		RefreshTokenHash: security.HashToken(rawRefresh),
		ClientType:       in.ClientType,
		DeviceName:       sanitizeDeviceName(in.DeviceName),
		IPAddress:        in.IPAddress,
		IsRevoked:        false,
		ExpiresAt:        now.Add(RefreshTokenTTL),
		LastUsedAt:       now,
		CreatedAt:        now,
	}

	if err := s.sessions.Create(ctx, sess); err != nil {
		return AuthResult{}, err
	}

	accessToken, err := s.tokens.IssueAccessToken(user.ID, sess.ID, user.MustChangePassword)
	if err != nil {
		return AuthResult{}, err
	}

	return AuthResult{
		AccessToken:      accessToken,
		RefreshToken:     rawRefresh,
		ClientType:       sess.ClientType,
		ExpiresInSeconds: int(s.tokens.TTL().Seconds()),
		User:             s.hydrateUserPreferences(user),
	}, nil
}

// Refresh rotates a refresh token and issues a new access token.
// Presenting an already-rotated refresh token revokes the entire session family.
func (s *AuthService) Refresh(ctx context.Context, rawRefreshToken, ipAddress string) (AuthResult, error) {
	if strings.TrimSpace(rawRefreshToken) == "" {
		return AuthResult{}, domain.NewError(
			http.StatusUnauthorized,
			domain.ErrCodeUnauthorized,
			"Refresh token ausente.",
		)
	}

	tokenHash := security.HashToken(rawRefreshToken)
	sess, err := s.sessions.GetByTokenHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AuthResult{}, domain.NewError(
				http.StatusUnauthorized,
				domain.ErrCodeUnauthorized,
				"Sesión inválida o expirada.",
			)
		}
		return AuthResult{}, err
	}

	now := s.nowFn().UTC()

	// Reuse detection vs bounded multi-tab concurrency grace:
	// If the session was legitimately rotated within RefreshRotationGraceWindow and its
	// immediate successor is still active, issue a fresh access token for the successor
	// without re-rotating or overwriting the browser cookie. Otherwise revoke the entire family.
	if sess.IsRevoked {
		return s.handleRevokedRefresh(ctx, sess, now)
	}

	if now.After(sess.ExpiresAt) {
		if _, rerr := s.sessions.RevokeByID(ctx, sess.UserID, sess.ID); rerr != nil {
			return AuthResult{}, rerr
		}
		return AuthResult{}, domain.NewError(
			http.StatusUnauthorized,
			domain.ErrCodeUnauthorized,
			"La sesión ha expirado. Inicia sesión nuevamente.",
		)
	}

	user, err := s.users.GetByID(ctx, sess.UserID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AuthResult{}, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Usuario no encontrado.")
		}
		return AuthResult{}, err
	}

	newRawRefresh, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return AuthResult{}, err
	}

	newSess := domain.Session{
		ID:               uuid.NewString(),
		UserID:           user.ID,
		FamilyID:         sess.FamilyID,
		RefreshTokenHash: security.HashToken(newRawRefresh),
		ClientType:       sess.ClientType,
		DeviceName:       sess.DeviceName,
		IPAddress:        ipAddress,
		IsRevoked:        false,
		ExpiresAt:        now.Add(RefreshTokenTTL),
		LastUsedAt:       now,
		CreatedAt:        now,
	}

	rotated, err := s.sessions.Rotate(ctx, sess.ID, newSess)
	if err != nil {
		return AuthResult{}, err
	}
	if !rotated {
		freshSess, lookupErr := s.sessions.GetByID(ctx, sess.ID)
		if lookupErr != nil {
			if errors.Is(lookupErr, sql.ErrNoRows) {
				return s.revokeFamilyForReuse(ctx, sess)
			}
			return AuthResult{}, lookupErr
		}
		return s.handleRevokedRefresh(ctx, freshSess, s.nowFn().UTC())
	}

	accessToken, err := s.tokens.IssueAccessToken(user.ID, newSess.ID, user.MustChangePassword)
	if err != nil {
		return AuthResult{}, err
	}

	return AuthResult{
		AccessToken:      accessToken,
		RefreshToken:     newRawRefresh,
		ClientType:       newSess.ClientType,
		ExpiresInSeconds: int(s.tokens.TTL().Seconds()),
		User:             s.hydrateUserPreferences(user),
	}, nil
}

func (s *AuthService) handleRevokedRefresh(ctx context.Context, sess domain.Session, now time.Time) (AuthResult, error) {
	if sess.RotatedAt != nil &&
		sess.ReplacedBySessionID != nil &&
		*sess.ReplacedBySessionID != "" &&
		!now.After(sess.RotatedAt.Add(RefreshRotationGraceWindow)) {
		successor, err := s.sessions.GetByID(ctx, *sess.ReplacedBySessionID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return AuthResult{}, err
		}
		if err == nil &&
			successor.UserID == sess.UserID &&
			successor.FamilyID == sess.FamilyID &&
			!successor.IsRevoked &&
			successor.ExpiresAt.After(now) {
			if sess.ClientType != domain.ClientTypeWeb {
				return AuthResult{}, domain.NewError(
					http.StatusConflict,
					domain.ErrCodeConflict,
					"La sesión ya está siendo rotada de forma concurrente; reintenta usando el refresh token más reciente.",
				)
			}

			user, userErr := s.users.GetByID(ctx, sess.UserID)
			if userErr != nil {
				if errors.Is(userErr, sql.ErrNoRows) {
					return AuthResult{}, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Usuario no encontrado.")
				}
				return AuthResult{}, userErr
			}

			accessToken, tokErr := s.tokens.IssueAccessToken(user.ID, successor.ID, user.MustChangePassword)
			if tokErr != nil {
				return AuthResult{}, tokErr
			}

			return AuthResult{
				AccessToken:       accessToken,
				RefreshToken:      "",
				SkipRefreshCookie: true,
				ClientType:        successor.ClientType,
				ExpiresInSeconds:  int(s.tokens.TTL().Seconds()),
				User:              s.hydrateUserPreferences(user),
			}, nil
		}
	}

	return s.revokeFamilyForReuse(ctx, sess)
}

func (s *AuthService) revokeFamilyForReuse(ctx context.Context, sess domain.Session) (AuthResult, error) {
	if err := s.sessions.RevokeFamily(ctx, sess.FamilyID); err != nil {
		return AuthResult{}, err
	}
	s.hub.NotifyFamilyRevoked(sess.UserID, sess.FamilyID, "token_reuse_detected")
	return AuthResult{}, domain.NewError(
		http.StatusUnauthorized,
		domain.ErrCodeTokenReuseDetected,
		"Se detectó reutilización de token; la sesión fue revocada por seguridad.",
	)
}

// Logout revokes the current session (and its browser family, including any recently rotated successor).
func (s *AuthService) Logout(ctx context.Context, userID, sessionID string) error {
	sess, err := s.sessions.GetByID(ctx, sessionID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && sess.UserID == userID && sess.FamilyID != "" {
		if err := s.sessions.RevokeFamily(ctx, sess.FamilyID); err != nil {
			return err
		}
		s.hub.NotifyFamilyRevoked(userID, sess.FamilyID, "logout")
		return nil
	}
	_, err = s.sessions.RevokeByID(ctx, userID, sessionID)
	if err == nil {
		s.hub.NotifySessionRevoked(sessionID, "logout")
	}
	return err
}

// GetProfile returns the authenticated user's profile with resolved preferences and server defaults.
func (s *AuthService) GetProfile(ctx context.Context, userID string) (domain.User, error) {
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.User{}, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Usuario no encontrado.")
		}
		return domain.User{}, err
	}
	return s.hydrateUserPreferences(u), nil
}

// UpdateCredentials updates username and/or password, clears must_change_password,
// revokes all previous sessions, and issues fresh tokens for the current client.
func (s *AuthService) UpdateCredentials(
	ctx context.Context,
	userID, currentSessionID string,
	in UpdateCredentialsInput,
) (AuthResult, error) {
	if in.CurrentPassword == "" {
		return AuthResult{}, domain.NewError(
			http.StatusBadRequest,
			domain.ErrCodeValidation,
			"Debes indicar tu contraseña actual.",
		)
	}

	user, err := s.users.GetByID(ctx, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AuthResult{}, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Usuario no encontrado.")
		}
		return AuthResult{}, err
	}

	ok, err := s.hasher.VerifyContext(ctx, in.CurrentPassword, user.PasswordHash)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return AuthResult{}, err
		}
		return AuthResult{}, domain.NewError(
			http.StatusUnauthorized,
			domain.ErrCodeInvalidCredentials,
			"La contraseña actual es incorrecta.",
		)
	}
	if !ok {
		return AuthResult{}, domain.NewError(
			http.StatusUnauthorized,
			domain.ErrCodeInvalidCredentials,
			"La contraseña actual es incorrecta.",
		)
	}

	newUsername := strings.TrimSpace(in.NewUsername)
	newPassword := in.NewPassword

	if user.MustChangePassword {
		if newPassword == "" {
			return AuthResult{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				"Debes definir una nueva contraseña para completar la configuración inicial.",
			)
		}
		if newPassword == in.CurrentPassword {
			return AuthResult{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				"La nueva contraseña debe ser diferente a la contraseña temporal.",
			)
		}
	} else if newUsername == "" && newPassword == "" {
		return AuthResult{}, domain.NewError(
			http.StatusBadRequest,
			domain.ErrCodeValidation,
			"Debes especificar un nuevo nombre de usuario o una nueva contraseña.",
		)
	}

	finalUsername := user.Username
	if newUsername != "" {
		if !usernameRegex.MatchString(newUsername) {
			return AuthResult{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				"El nombre de usuario debe tener entre 3 y 32 caracteres (letras, números, '.', '_' o '-').",
			)
		}
		finalUsername = newUsername
	}

	finalHash := user.PasswordHash
	if newPassword != "" {
		if len(newPassword) < minPasswordLength || len(newPassword) > maxPasswordLength {
			return AuthResult{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				fmt.Sprintf("La contraseña debe tener entre %d y %d caracteres.", minPasswordLength, maxPasswordLength),
			)
		}
		finalHash, err = s.hasher.HashContext(ctx, newPassword)
		if err != nil {
			return AuthResult{}, err
		}
	}

	// Preserve client metadata from the active session if available.
	clientType := domain.ClientTypeWeb
	deviceName := sanitizeDeviceName(in.DeviceName)
	if currentSessionID != "" {
		curSess, err := s.sessions.GetByID(ctx, currentSessionID)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return AuthResult{}, fmt.Errorf("load current session: %w", err)
			}
		} else {
			clientType = curSess.ClientType
			if curSess.DeviceName != "" {
				deviceName = curSess.DeviceName
			}
		}
	}

	newRawRefresh, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return AuthResult{}, err
	}

	now := s.nowFn().UTC()
	newSess := domain.Session{
		ID:               uuid.NewString(),
		UserID:           user.ID,
		FamilyID:         uuid.NewString(),
		RefreshTokenHash: security.HashToken(newRawRefresh),
		ClientType:       clientType,
		DeviceName:       deviceName,
		IPAddress:        in.IPAddress,
		IsRevoked:        false,
		ExpiresAt:        now.Add(RefreshTokenTTL),
		LastUsedAt:       now,
		CreatedAt:        now,
	}

	updatedUser, err := s.users.UpdateCredentialsAndReplaceSessions(ctx, user.ID, finalUsername, finalHash, false, now, newSess)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AuthResult{}, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Usuario no encontrado.")
		}
		return AuthResult{}, err
	}
	s.hub.NotifyUserSessionsRevokedExcept(updatedUser.ID, newSess.ID, "credentials_updated")

	accessToken, err := s.tokens.IssueAccessToken(updatedUser.ID, newSess.ID, false)
	if err != nil {
		return AuthResult{}, err
	}

	return AuthResult{
		AccessToken:      accessToken,
		RefreshToken:     newRawRefresh,
		ClientType:       newSess.ClientType,
		ExpiresInSeconds: int(s.tokens.TTL().Seconds()),
		User:             s.hydrateUserPreferences(updatedUser),
	}, nil
}

// UpdatePreferences updates theme, locale, time format, GMT offset, and/or trash retention days,
// broadcasting preferences.updated to authenticated sessions and theme.updated to public shares.
func (s *AuthService) UpdatePreferences(ctx context.Context, userID string, in UpdatePreferencesInput) (domain.User, error) {
	if in.ThemeColor == nil && in.ThemeMode == nil && in.Locale == nil &&
		in.TimeFormat == nil && in.TimezoneOffsetMin == nil && in.TrashRetentionDays == nil {
		return domain.User{}, domain.NewError(
			http.StatusBadRequest,
			domain.ErrCodeValidation,
			"Debes especificar al menos una preferencia para actualizar.",
		)
	}

	user, err := s.users.GetByID(ctx, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.User{}, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Usuario no encontrado.")
		}
		return domain.User{}, err
	}

	color := user.ThemeColor
	if in.ThemeColor != nil {
		if !in.ThemeColor.IsValid() {
			return domain.User{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				"theme_color debe ser uno de: rose, sakura, mint, sky, periwinkle.",
			)
		}
		color = *in.ThemeColor
	}

	mode := user.ThemeMode
	if in.ThemeMode != nil {
		if !in.ThemeMode.IsValid() {
			return domain.User{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				"theme_mode debe ser 'light' o 'dark'.",
			)
		}
		mode = *in.ThemeMode
	}

	localeOverride := user.LocaleOverride
	if localeOverride != nil && !config.IsSupportedLocale(*localeOverride) {
		localeOverride = nil
	}
	if in.Locale != nil {
		clean := strings.TrimSpace(*in.Locale)
		if !config.IsSupportedLocale(clean) {
			return domain.User{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				"La configuración regional seleccionada no es válida.",
			)
		}
		localeOverride = &clean
	}

	timeFormat := user.TimeFormat
	if timeFormat == "" {
		timeFormat = "12h"
	}
	if in.TimeFormat != nil {
		clean := strings.TrimSpace(*in.TimeFormat)
		if clean != "12h" && clean != "24h" {
			return domain.User{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				"time_format debe ser '12h' o '24h'.",
			)
		}
		timeFormat = clean
	}

	tzOffset := user.TimezoneOffsetMin
	if in.TimezoneOffsetMin != nil {
		v := *in.TimezoneOffsetMin
		if v < -720 || v > 840 || v%15 != 0 {
			return domain.User{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				"timezone_offset_min debe estar entre -720 y 840 en incrementos de 15 minutos.",
			)
		}
		tzOffset = v
	}

	trashOverride := user.TrashOverride
	if in.TrashRetentionDays != nil {
		v := *in.TrashRetentionDays
		if v < 1 || v > 3650 {
			return domain.User{}, domain.NewError(
				http.StatusBadRequest,
				domain.ErrCodeValidation,
				"trash_retention_days debe estar entre 1 y 3650 días.",
			)
		}
		trashOverride = &v
	}

	updated, err := s.users.UpdatePreferences(ctx, user.ID, repository.UserPreferencesUpdate{
		ThemeColor:         color,
		ThemeMode:          mode,
		Locale:             localeOverride,
		TimeFormat:         timeFormat,
		TimezoneOffsetMin:  tzOffset,
		TrashRetentionDays: trashOverride,
	}, s.nowFn().UTC())
	if err != nil {
		return domain.User{}, err
	}

	hydrated := s.hydrateUserPreferences(updated)
	if s.hub != nil {
		s.hub.PublishUser(user.ID, "preferences.updated", attachOriginClientID(ctx, map[string]any{
			"theme_color":          hydrated.ThemeColor,
			"theme_mode":           hydrated.ThemeMode,
			"locale":               hydrated.Locale,
			"time_format":          hydrated.TimeFormat,
			"timezone_offset_min":  hydrated.TimezoneOffsetMin,
			"trash_retention_days": hydrated.TrashRetentionDays,
		}))
		if color != user.ThemeColor || mode != user.ThemeMode {
			s.hub.PublishOwnerThemeUpdated(user.ID, hydrated.ThemeColor, hydrated.ThemeMode)
		}
	}

	return hydrated, nil
}

// ListSessions returns all active sessions for userID with is_current annotated.
func (s *AuthService) ListSessions(ctx context.Context, userID, currentSessionID string) ([]SessionView, error) {
	sessions, err := s.sessions.ListActiveByUser(ctx, userID, s.nowFn().UTC())
	if err != nil {
		return nil, err
	}

	views := make([]SessionView, 0, len(sessions))
	for _, sess := range sessions {
		views = append(views, SessionView{
			ID:         sess.ID,
			ClientType: sess.ClientType,
			DeviceName: sess.DeviceName,
			IPAddress:  sess.IPAddress,
			IsCurrent:  sess.ID == currentSessionID,
			LastUsedAt: sess.LastUsedAt,
			CreatedAt:  sess.CreatedAt,
			ExpiresAt:  sess.ExpiresAt,
		})
	}
	return views, nil
}

// RevokeSession revokes a specific active session (and its entire session family if recently rotated) owned by userID.
func (s *AuthService) RevokeSession(ctx context.Context, userID, sessionID string) error {
	revoked, familyID, err := s.sessions.RevokeByIDOrFamily(ctx, userID, sessionID)
	if err != nil {
		return err
	}
	if !revoked {
		return domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Sesión no encontrada.")
	}
	if familyID != "" {
		s.hub.NotifyFamilyRevoked(userID, familyID, "session_revoked")
	} else {
		s.hub.NotifySessionRevoked(sessionID, "session_revoked")
	}
	return nil
}

// RevokeOtherSessions revokes all active sessions except the current session's family.
func (s *AuthService) RevokeOtherSessions(ctx context.Context, userID, currentSessionID string) error {
	familyID, err := s.GetSessionFamilyID(ctx, userID, currentSessionID)
	if err != nil {
		return err
	}
	if familyID != "" {
		if err := s.sessions.RevokeAllExceptFamily(ctx, userID, familyID); err != nil {
			return err
		}
		s.hub.NotifyUserSessionsRevokedExceptFamily(userID, familyID, "session_revoked")
		return nil
	}
	if err := s.sessions.RevokeAllExcept(ctx, userID, currentSessionID); err != nil {
		return err
	}
	s.hub.NotifyUserSessionsRevokedExcept(userID, currentSessionID, "session_revoked")
	return nil
}

func sanitizeDeviceName(raw string) string {
	s := strings.TrimSpace(raw)
	runes := []rune(s)
	if len(runes) > maxDeviceNameLength {
		return string(runes[:maxDeviceNameLength])
	}
	return s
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
