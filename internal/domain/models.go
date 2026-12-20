package domain

import "time"

// ThemeColor represents one of the 5 official Nexxa pastel palettes.
type ThemeColor string

const (
	ThemeRose       ThemeColor = "rose"       // #FDE2E4
	ThemeSakura     ThemeColor = "sakura"     // #FAD2E1
	ThemeMint       ThemeColor = "mint"       // #E2ECE9
	ThemeSky        ThemeColor = "sky"        // #BEE1E6
	ThemePeriwinkle ThemeColor = "periwinkle" // #DFE7FD
)

// IsValid reports whether the theme color is one of the 5 supported palettes.
func (t ThemeColor) IsValid() bool {
	switch t {
	case ThemeRose, ThemeSakura, ThemeMint, ThemeSky, ThemePeriwinkle:
		return true
	default:
		return false
	}
}

// ThemeMode represents light or dark appearance.
type ThemeMode string

const (
	ThemeModeLight ThemeMode = "light"
	ThemeModeDark  ThemeMode = "dark"
)

// IsValid reports whether the theme mode is valid.
func (m ThemeMode) IsValid() bool {
	return m == ThemeModeLight || m == ThemeModeDark
}

// ClientType differentiates web SPA sessions from mobile client sessions.
type ClientType string

const (
	ClientTypeWeb    ClientType = "web"
	ClientTypeMobile ClientType = "mobile"
)

// ShareTargetType identifies whether a share link points to a file or folder.
type ShareTargetType string

const (
	ShareTargetFile   ShareTargetType = "file"
	ShareTargetFolder ShareTargetType = "folder"
)

// UserDefaults conveys effective server defaults for user-overridable preferences.
type UserDefaults struct {
	DefaultLocale             string `json:"default_locale"`
	DefaultTrashRetentionDays int    `json:"default_trash_retention_days"`
}

// User represents the Nexxa account owner.
type User struct {
	ID                 string        `json:"id"`
	Username           string        `json:"username"`
	PasswordHash       string        `json:"-"`
	MustChangePassword bool          `json:"must_change_password"`
	ThemeColor         ThemeColor    `json:"theme_color"`
	ThemeMode          ThemeMode     `json:"theme_mode"`
	Locale             string        `json:"locale"`
	LocaleOverride     *string       `json:"-"`
	TimeFormat         string        `json:"time_format"`
	TimezoneOffsetMin  int           `json:"timezone_offset_min"`
	TrashRetentionDays int           `json:"trash_retention_days"`
	TrashOverride      *int          `json:"-"`
	Defaults           *UserDefaults `json:"defaults,omitempty"`
	CreatedAt          time.Time     `json:"created_at"`
	UpdatedAt          time.Time     `json:"updated_at"`
}

// Session represents an authenticated refresh-token session.
type Session struct {
	ID                  string     `json:"id"`
	UserID              string     `json:"user_id"`
	FamilyID            string     `json:"family_id"`
	RefreshTokenHash    string     `json:"-"`
	ClientType          ClientType `json:"client_type"`
	DeviceName          string     `json:"device_name"`
	IPAddress           string     `json:"ip_address"`
	IsRevoked           bool       `json:"is_revoked"`
	RotatedAt           *time.Time `json:"-"`
	ReplacedBySessionID *string    `json:"-"`
	ExpiresAt           time.Time  `json:"expires_at"`
	LastUsedAt          time.Time  `json:"last_used_at"`
	CreatedAt           time.Time  `json:"created_at"`
}

// Folder represents a virtual folder in the SQLite hierarchy.
type Folder struct {
	ID                string     `json:"id"`
	OwnerID           string     `json:"-"`
	ParentID          *string    `json:"parent_id"`
	Name              string     `json:"name"`
	NameNormalized    string     `json:"-"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	DeletedAt         *time.Time `json:"deleted_at,omitempty"`
	TrashedByFolderID *string    `json:"-"`
}

// File represents a stored file (plain-text or binary).
type File struct {
	ID                string     `json:"id"`
	OwnerID           string     `json:"-"`
	FolderID          *string    `json:"folder_id"`
	Name              string     `json:"name"`
	NameNormalized    string     `json:"-"`
	BlobID            string     `json:"-"`
	MimeType          string     `json:"mime_type"`
	SizeBytes         int64      `json:"size_bytes"`
	SHA256            string     `json:"sha256"`
	IsPlainText       bool       `json:"is_plain_text"`
	IsPreviewable     bool       `json:"is_previewable"`
	HasThumbnail      bool       `json:"has_thumbnail"`
	ThumbnailVersion  int        `json:"thumbnail_version"`
	Version           int        `json:"version"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	DeletedAt         *time.Time `json:"deleted_at,omitempty"`
	TrashedByFolderID *string    `json:"-"`
}

// Note represents a standalone Markdown note.
type Note struct {
	ID              string     `json:"id"`
	OwnerID         string     `json:"-"`
	Title           string     `json:"title"`
	TitleNormalized string     `json:"-"`
	Content         string     `json:"content"`
	Excerpt         string     `json:"excerpt,omitempty"`
	IsPinned        bool       `json:"is_pinned"`
	Tags            []string   `json:"tags"`
	Version         int        `json:"version"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	DeletedAt       *time.Time `json:"deleted_at,omitempty"`
}

// ShareLink represents a public download link for a file or folder.
type ShareLink struct {
	ID            string          `json:"id"`
	OwnerID       string          `json:"-"`
	Token         string          `json:"token"`
	TargetType    ShareTargetType `json:"target_type"`
	TargetID      string          `json:"target_id"`
	PasswordHash  *string         `json:"-"`
	MaxDownloads  *int            `json:"max_downloads"`
	DownloadCount int             `json:"download_count"`
	ExpiresAt     *time.Time      `json:"expires_at"`
	IsRevoked     bool            `json:"is_revoked"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

// TimeFormatUTC is the canonical ISO-8601 UTC format with milliseconds stored in SQLite.
const TimeFormatUTC = "2006-01-02T15:04:05.000Z"

// FormatTime formats a time.Time in canonical ISO-8601 UTC milliseconds.
func FormatTime(t time.Time) string {
	return t.UTC().Format(TimeFormatUTC)
}
