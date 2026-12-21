package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultHost               = "0.0.0.0"
	DefaultPort               = 8080
	DefaultDataDir            = "./data"
	DefaultMaxUploadMB        = int64(512)
	DefaultMaxTextEditMB      = int64(5)
	DefaultMaxStorageGB       = float64(15)
	DefaultMaxThumbnailMB     = float64(256)
	DefaultMaxNoteMB          = float64(2)
	DefaultLocale             = "es_DO"
	DefaultTrashRetentionDays = 30
	DefaultCookieSecure       = "auto"
	DefaultTrustProxy         = false
	DefaultExposeOpenAPI      = false
	DefaultLogLevel           = "info"
)

const (
	bytesPerMiB = 1024 * 1024
	bytesPerGiB = 1024 * 1024 * 1024
	// maxSafeQuotaBytes caps byte quotas at 1 PiB (2^50 bytes), well below both
	// math.MaxInt64/2 and the 2^53 exact-integer precision boundary of float64,
	// preventing float64->int64 overflow or negative wraparound.
	maxSafeQuotaBytes = int64(1) << 50
	maxGiBValue       = float64(maxSafeQuotaBytes) / float64(bytesPerGiB)
	maxMiBValue       = float64(maxSafeQuotaBytes) / float64(bytesPerMiB)
	maxInt64MiB       = maxSafeQuotaBytes / bytesPerMiB
)

var supportedLocales = map[string]bool{
	"es_DO": true,
	"es_ES": true,
	"en_US": true,
}

// IsSupportedLocale reports whether locale belongs to the catalog of supported regional locales.
func IsSupportedLocale(locale string) bool {
	return supportedLocales[strings.TrimSpace(locale)]
}

// Config holds all runtime settings for the Nexxa server.
type Config struct {
	Host               string
	Port               int
	DataDir            string
	JWTSecret          string
	MaxUploadMB        int64
	MaxTextEditMB      int64
	MaxStorageGB       float64
	MaxThumbnailMB     float64
	MaxNoteMB          float64
	DefaultLocale      string
	TrashRetentionDays int
	CookieSecure       string
	TrustProxy         bool
	TrustedProxies     []string
	ExposeOpenAPI      bool
	LogLevel           string
	CORSOrigins        []string
	ShowVersion        bool
}

// Load parses configuration from defaults, environment variables, and CLI flags.
// CLI flags take precedence over environment variables.
func Load(args []string, getenv func(string) string) (Config, error) {
	return LoadWithOutput(args, getenv, os.Stderr)
}

// LoadWithOutput parses configuration writing flag help and parse messages to out.
func LoadWithOutput(args []string, getenv func(string) string, out io.Writer) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if out == nil {
		out = os.Stderr
	}

	cfg := Config{
		Host:               DefaultHost,
		Port:               DefaultPort,
		DataDir:            DefaultDataDir,
		MaxUploadMB:        DefaultMaxUploadMB,
		MaxTextEditMB:      DefaultMaxTextEditMB,
		MaxStorageGB:       DefaultMaxStorageGB,
		MaxThumbnailMB:     DefaultMaxThumbnailMB,
		MaxNoteMB:          DefaultMaxNoteMB,
		DefaultLocale:      DefaultLocale,
		TrashRetentionDays: DefaultTrashRetentionDays,
		CookieSecure:       DefaultCookieSecure,
		TrustProxy:         DefaultTrustProxy,
		ExposeOpenAPI:      DefaultExposeOpenAPI,
		LogLevel:           DefaultLogLevel,
	}

	if v := strings.TrimSpace(getenv("NEXXA_HOST")); v != "" {
		cfg.Host = v
	}
	if v := strings.TrimSpace(getenv("NEXXA_PORT")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid NEXXA_PORT %q: %w", v, err)
		}
		cfg.Port = n
	}
	if v := strings.TrimSpace(getenv("NEXXA_DATA_DIR")); v != "" {
		cfg.DataDir = v
	}
	if v := getenv("NEXXA_JWT_SECRET"); v != "" {
		cfg.JWTSecret = v
	}
	if v := strings.TrimSpace(getenv("NEXXA_MAX_UPLOAD_MB")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return Config{}, fmt.Errorf("invalid NEXXA_MAX_UPLOAD_MB %q: %w", v, err)
		}
		cfg.MaxUploadMB = n
	}
	if v := strings.TrimSpace(getenv("NEXXA_MAX_TEXT_EDIT_MB")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return Config{}, fmt.Errorf("invalid NEXXA_MAX_TEXT_EDIT_MB %q: %w", v, err)
		}
		cfg.MaxTextEditMB = n
	}
	if v := strings.TrimSpace(getenv("NEXXA_MAX_STORAGE_GB")); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return Config{}, fmt.Errorf("invalid NEXXA_MAX_STORAGE_GB %q: %w", v, err)
		}
		cfg.MaxStorageGB = f
	}
	if v := strings.TrimSpace(getenv("NEXXA_MAX_THUMBNAIL_MB")); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return Config{}, fmt.Errorf("invalid NEXXA_MAX_THUMBNAIL_MB %q: %w", v, err)
		}
		cfg.MaxThumbnailMB = f
	}
	if v := strings.TrimSpace(getenv("NEXXA_MAX_NOTE_MB")); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return Config{}, fmt.Errorf("invalid NEXXA_MAX_NOTE_MB %q: %w", v, err)
		}
		cfg.MaxNoteMB = f
	}
	if v := strings.TrimSpace(getenv("NEXXA_DEFAULT_LOCALE")); v != "" {
		cfg.DefaultLocale = v
	}
	if v := strings.TrimSpace(getenv("NEXXA_TRASH_RETENTION_DAYS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid NEXXA_TRASH_RETENTION_DAYS %q: %w", v, err)
		}
		cfg.TrashRetentionDays = n
	}
	if v := strings.TrimSpace(getenv("NEXXA_COOKIE_SECURE")); v != "" {
		cfg.CookieSecure = strings.ToLower(v)
	}
	if v := strings.TrimSpace(getenv("NEXXA_TRUST_PROXY")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid NEXXA_TRUST_PROXY %q: %w", v, err)
		}
		cfg.TrustProxy = b
	}
	if v := strings.TrimSpace(getenv("NEXXA_EXPOSE_OPENAPI")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid NEXXA_EXPOSE_OPENAPI %q: %w", v, err)
		}
		cfg.ExposeOpenAPI = b
	}
	if v := strings.TrimSpace(getenv("NEXXA_LOG_LEVEL")); v != "" {
		cfg.LogLevel = strings.ToLower(v)
	}

	corsRaw := strings.TrimSpace(getenv("NEXXA_CORS_ORIGINS"))
	trustedProxiesRaw := strings.TrimSpace(getenv("NEXXA_TRUSTED_PROXIES"))

	fs := flag.NewFlagSet("nexxa", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() {
		fmt.Fprintf(out, "Nexxa — Personal self-hosted file & Markdown notes server\nAuthor: exikun00 <frankcedano64@gmail.com> | https://github.com/exikun00/Nexxa\n\nUsage: nexxa [flags]\n\nFlags (take precedence over NEXXA_* environment variables):\n")
		fs.PrintDefaults()
	}

	fs.StringVar(&cfg.Host, "host", cfg.Host, "Network interface to bind")
	fs.IntVar(&cfg.Port, "port", cfg.Port, "HTTP server port")
	fs.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "Directory for SQLite database, blobs, and thumbnails")
	fs.StringVar(&cfg.JWTSecret, "jwt-secret", cfg.JWTSecret, "HS256 JWT signing secret (min 32 bytes)")
	fs.Int64Var(&cfg.MaxUploadMB, "max-upload-mb", cfg.MaxUploadMB, "Max upload size per file in MiB")
	fs.Int64Var(&cfg.MaxTextEditMB, "max-text-edit-mb", cfg.MaxTextEditMB, "Max plain-text editable file size in MiB")
	fs.Float64Var(&cfg.MaxStorageGB, "max-storage-gb", cfg.MaxStorageGB, "Max total physical storage for uploaded files in GiB (0 disables uploads)")
	fs.Float64Var(&cfg.MaxThumbnailMB, "max-thumbnail-mb", cfg.MaxThumbnailMB, "Max total storage for generated thumbnails in MiB (0 disables thumbnails)")
	fs.Float64Var(&cfg.MaxNoteMB, "max-note-mb", cfg.MaxNoteMB, "Max size per Markdown note in MiB (> 0)")
	fs.StringVar(&cfg.DefaultLocale, "default-locale", cfg.DefaultLocale, "Default regional locale (e.g. es_DO, es_ES, en_US)")
	fs.IntVar(&cfg.TrashRetentionDays, "trash-retention-days", cfg.TrashRetentionDays, "Default days before automatic trash purge (>= 1)")
	fs.StringVar(&cfg.CookieSecure, "cookie-secure", cfg.CookieSecure, "Cookie Secure flag: auto, true, or false")
	fs.BoolVar(&cfg.TrustProxy, "trust-proxy", cfg.TrustProxy, "Trust X-Forwarded-* headers from reverse proxy")
	fs.StringVar(&trustedProxiesRaw, "trusted-proxies", trustedProxiesRaw, "Comma-separated trusted reverse proxy IPs or CIDRs (requires --trust-proxy)")
	fs.BoolVar(&cfg.ExposeOpenAPI, "expose-openapi", cfg.ExposeOpenAPI, "Expose /api/v1/openapi.yaml without authentication")
	fs.StringVar(&cfg.LogLevel, "log-level", cfg.LogLevel, "Log level: debug, info, warn, error")
	fs.StringVar(&corsRaw, "cors-origins", corsRaw, "Comma-separated allowed CORS origins")
	fs.BoolVar(&cfg.ShowVersion, "version", false, "Print version, author, license, and repository information and exit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return Config{}, flag.ErrHelp
		}
		return Config{}, fmt.Errorf("parse flags: %w", err)
	}

	if cfg.ShowVersion {
		return cfg, nil
	}

	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.DataDir = strings.TrimSpace(cfg.DataDir)
	cfg.DefaultLocale = strings.TrimSpace(cfg.DefaultLocale)
	cfg.CookieSecure = strings.ToLower(strings.TrimSpace(cfg.CookieSecure))
	cfg.LogLevel = strings.ToLower(strings.TrimSpace(cfg.LogLevel))
	cfg.CORSOrigins = parseCSV(corsRaw)
	cfg.TrustedProxies = parseCSV(trustedProxiesRaw)

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// Validate checks that all configuration values are within valid ranges.
func (c Config) Validate() error {
	if c.Host == "" {
		return errors.New("host must not be empty")
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535, got %d", c.Port)
	}
	if c.DataDir == "" {
		return errors.New("data-dir must not be empty")
	}
	if c.JWTSecret != "" && len(c.JWTSecret) < 32 {
		return errors.New("jwt-secret must be at least 32 bytes when explicitly configured")
	}
	if c.MaxUploadMB <= 0 || c.MaxUploadMB > maxInt64MiB || c.MaxUploadBytes() <= 0 {
		return fmt.Errorf("max-upload-mb must be between 1 and %d, got %d", maxInt64MiB, c.MaxUploadMB)
	}
	if c.MaxTextEditMB <= 0 || c.MaxTextEditMB > maxInt64MiB || c.MaxTextEditBytes() <= 0 {
		return fmt.Errorf("max-text-edit-mb must be between 1 and %d, got %d", maxInt64MiB, c.MaxTextEditMB)
	}
	if storageBytes, ok := safeFloatToBytes(c.MaxStorageGB, bytesPerGiB, maxGiBValue); !ok || (c.MaxStorageGB > 0 && storageBytes <= 0) {
		return fmt.Errorf("max-storage-gb must be between 0 and %.0f, got %v", maxGiBValue, c.MaxStorageGB)
	}
	if thumbBytes, ok := safeFloatToBytes(c.MaxThumbnailMB, bytesPerMiB, maxMiBValue); !ok || (c.MaxThumbnailMB > 0 && thumbBytes <= 0) {
		return fmt.Errorf("max-thumbnail-mb must be between 0 and %.0f, got %v", maxMiBValue, c.MaxThumbnailMB)
	}
	if noteBytes, ok := safeFloatToBytes(c.MaxNoteMB, bytesPerMiB, maxMiBValue); !ok || c.MaxNoteMB <= 0 || noteBytes <= 0 {
		return fmt.Errorf("max-note-mb must be greater than 0 and <= %.0f, got %v", maxMiBValue, c.MaxNoteMB)
	}
	if !IsSupportedLocale(c.DefaultLocale) {
		return fmt.Errorf("default-locale %q is not a supported locale", c.DefaultLocale)
	}
	if c.TrashRetentionDays <= 0 {
		return fmt.Errorf("trash-retention-days must be greater than 0, got %d", c.TrashRetentionDays)
	}
	switch c.CookieSecure {
	case "auto", "true", "false":
	default:
		return fmt.Errorf("cookie-secure must be one of auto, true, false; got %q", c.CookieSecure)
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("log-level must be one of debug, info, warn, error; got %q", c.LogLevel)
	}
	if len(c.TrustedProxies) > 0 && !c.TrustProxy {
		return errors.New("trusted-proxies requires trust-proxy=true")
	}
	for _, entry := range c.TrustedProxies {
		if _, err := parseTrustedProxyEntry(entry); err != nil {
			return fmt.Errorf("trusted-proxies contains invalid IP or CIDR %q: %w", entry, err)
		}
	}
	return nil
}

// Addr returns the host:port bind address.
func (c Config) Addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// DBPath returns the path to the local SQLite database file.
func (c Config) DBPath() string {
	return filepath.Join(c.DataDir, "nexxa.db")
}

// BlobsDir returns the directory where content-addressable file blobs are stored.
func (c Config) BlobsDir() string {
	return filepath.Join(c.DataDir, "blobs")
}

// ThumbnailsDir returns the directory where generated file thumbnails are stored.
func (c Config) ThumbnailsDir() string {
	return filepath.Join(c.DataDir, "thumbnails")
}

// MaxUploadBytes returns MaxUploadMB in bytes, clamped safely to [0, maxSafeQuotaBytes].
func (c Config) MaxUploadBytes() int64 {
	if c.MaxUploadMB <= 0 {
		return 0
	}
	if c.MaxUploadMB >= maxInt64MiB {
		return maxSafeQuotaBytes
	}
	return c.MaxUploadMB * bytesPerMiB
}

// MaxTextEditBytes returns MaxTextEditMB in bytes, clamped safely to [0, maxSafeQuotaBytes].
func (c Config) MaxTextEditBytes() int64 {
	if c.MaxTextEditMB <= 0 {
		return 0
	}
	if c.MaxTextEditMB >= maxInt64MiB {
		return maxSafeQuotaBytes
	}
	return c.MaxTextEditMB * bytesPerMiB
}

// MaxStorageBytes returns MaxStorageGB converted to bytes (GiB), never negative or overflowing int64.
func (c Config) MaxStorageBytes() int64 {
	return clampFloatToBytes(c.MaxStorageGB, bytesPerGiB, maxGiBValue)
}

// MaxThumbnailBytes returns MaxThumbnailMB converted to bytes (MiB), never negative or overflowing int64.
func (c Config) MaxThumbnailBytes() int64 {
	return clampFloatToBytes(c.MaxThumbnailMB, bytesPerMiB, maxMiBValue)
}

// MaxNoteBytes returns MaxNoteMB converted to bytes (MiB), never negative or overflowing int64.
func (c Config) MaxNoteBytes() int64 {
	return clampFloatToBytes(c.MaxNoteMB, bytesPerMiB, maxMiBValue)
}

func safeFloatToBytes(val float64, unit int64, maxVal float64) (int64, bool) {
	if math.IsNaN(val) || math.IsInf(val, 0) || val < 0 || val > maxVal {
		return 0, false
	}
	if val == 0 {
		return 0, true
	}
	scaled := math.Round(val * float64(unit))
	if math.IsNaN(scaled) || math.IsInf(scaled, 0) || scaled < 0 || scaled > float64(maxSafeQuotaBytes) {
		return 0, false
	}
	return int64(scaled), true
}

func clampFloatToBytes(val float64, unit int64, maxVal float64) int64 {
	if math.IsNaN(val) || val <= 0 {
		return 0
	}
	if math.IsInf(val, 1) || val >= maxVal {
		return maxSafeQuotaBytes
	}
	scaled := math.Round(val * float64(unit))
	if math.IsNaN(scaled) || scaled <= 0 {
		return 0
	}
	if math.IsInf(scaled, 1) || scaled >= float64(maxSafeQuotaBytes) {
		return maxSafeQuotaBytes
	}
	return int64(scaled)
}

// SlogLevel converts LogLevel into a slog.Level.
func (c Config) SlogLevel() slog.Level {
	switch c.LogLevel {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// EnsureDataDirs creates the data, blobs, and thumbnails directories with 0700 permissions.
func (c Config) EnsureDataDirs() error {
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir %q: %w", c.DataDir, err)
	}
	if err := os.MkdirAll(c.BlobsDir(), 0o700); err != nil {
		return fmt.Errorf("create blobs dir %q: %w", c.BlobsDir(), err)
	}
	if err := os.MkdirAll(c.ThumbnailsDir(), 0o700); err != nil {
		return fmt.Errorf("create thumbnails dir %q: %w", c.ThumbnailsDir(), err)
	}
	return nil
}

func parseTrustedProxyEntry(raw string) (netip.Prefix, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return netip.Prefix{}, errors.New("entry must not be empty")
	}
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, err
		}
		if p.Addr().Is4In6() && p.Bits() >= 96 {
			return netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96).Masked(), nil
		}
		return p.Masked(), nil
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	if addr.Zone() != "" {
		return netip.Prefix{}, errors.New("zone identifiers are not allowed")
	}
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

func parseCSV(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
