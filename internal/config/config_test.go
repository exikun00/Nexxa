package config

import (
	"bytes"
	"errors"
	"flag"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(nil, func(string) string { return "" })
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Host != DefaultHost {
		t.Errorf("Host = %q, want %q", cfg.Host, DefaultHost)
	}
	if cfg.Port != DefaultPort {
		t.Errorf("Port = %d, want %d", cfg.Port, DefaultPort)
	}
	if cfg.DataDir != DefaultDataDir {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, DefaultDataDir)
	}
	if cfg.MaxUploadMB != DefaultMaxUploadMB {
		t.Errorf("MaxUploadMB = %d, want %d", cfg.MaxUploadMB, DefaultMaxUploadMB)
	}
	if cfg.MaxTextEditMB != DefaultMaxTextEditMB {
		t.Errorf("MaxTextEditMB = %d, want %d", cfg.MaxTextEditMB, DefaultMaxTextEditMB)
	}
	if cfg.MaxStorageGB != DefaultMaxStorageGB {
		t.Errorf("MaxStorageGB = %v, want %v", cfg.MaxStorageGB, DefaultMaxStorageGB)
	}
	if cfg.MaxStorageBytes() != 15*1024*1024*1024 {
		t.Errorf("MaxStorageBytes() = %d, want %d", cfg.MaxStorageBytes(), int64(15*1024*1024*1024))
	}
	if cfg.MaxThumbnailMB != DefaultMaxThumbnailMB {
		t.Errorf("MaxThumbnailMB = %v, want %v", cfg.MaxThumbnailMB, DefaultMaxThumbnailMB)
	}
	if cfg.MaxThumbnailBytes() != 256*1024*1024 {
		t.Errorf("MaxThumbnailBytes() = %d, want %d", cfg.MaxThumbnailBytes(), int64(256*1024*1024))
	}
	if cfg.MaxNoteMB != DefaultMaxNoteMB {
		t.Errorf("MaxNoteMB = %v, want %v", cfg.MaxNoteMB, DefaultMaxNoteMB)
	}
	if cfg.MaxNoteBytes() != 2*1024*1024 {
		t.Errorf("MaxNoteBytes() = %d, want %d", cfg.MaxNoteBytes(), int64(2*1024*1024))
	}
	if cfg.DefaultLocale != DefaultLocale {
		t.Errorf("DefaultLocale = %q, want %q", cfg.DefaultLocale, DefaultLocale)
	}
	if cfg.TrashRetentionDays != DefaultTrashRetentionDays {
		t.Errorf("TrashRetentionDays = %d, want %d", cfg.TrashRetentionDays, DefaultTrashRetentionDays)
	}
	if cfg.CookieSecure != DefaultCookieSecure {
		t.Errorf("CookieSecure = %q, want %q", cfg.CookieSecure, DefaultCookieSecure)
	}
	if cfg.TrustProxy != DefaultTrustProxy {
		t.Errorf("TrustProxy = %v, want %v", cfg.TrustProxy, DefaultTrustProxy)
	}
	if cfg.ExposeOpenAPI != DefaultExposeOpenAPI {
		t.Errorf("ExposeOpenAPI = %v, want %v", cfg.ExposeOpenAPI, DefaultExposeOpenAPI)
	}
	if len(cfg.TrustedProxies) != 0 {
		t.Errorf("TrustedProxies = %v, want empty", cfg.TrustedProxies)
	}
	if cfg.LogLevel != DefaultLogLevel {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, DefaultLogLevel)
	}
	if cfg.Addr() != "0.0.0.0:8080" {
		t.Errorf("Addr() = %q, want 0.0.0.0:8080", cfg.Addr())
	}
}

func TestLoadCLIFlagsOverrideEnv(t *testing.T) {
	env := map[string]string{
		"NEXXA_HOST":                 "127.0.0.1",
		"NEXXA_PORT":                 "9000",
		"NEXXA_DATA_DIR":             "/tmp/env-data",
		"NEXXA_MAX_UPLOAD_MB":        "256",
		"NEXXA_MAX_TEXT_EDIT_MB":     "10",
		"NEXXA_MAX_STORAGE_GB":       "50",
		"NEXXA_MAX_THUMBNAIL_MB":     "512",
		"NEXXA_MAX_NOTE_MB":          "4",
		"NEXXA_DEFAULT_LOCALE":       "es_ES",
		"NEXXA_TRASH_RETENTION_DAYS": "15",
		"NEXXA_COOKIE_SECURE":        "true",
		"NEXXA_TRUST_PROXY":          "true",
		"NEXXA_TRUSTED_PROXIES":      "127.0.0.1/32, ::1/128",
		"NEXXA_LOG_LEVEL":            "warn",
		"NEXXA_CORS_ORIGINS":         "http://localhost:5173, https://nexxa.local",
	}
	getenv := func(k string) string { return env[k] }

	args := []string{
		"--port", "8081",
		"--data-dir", "/tmp/cli-data",
		"--max-storage-gb", "25.5",
		"--max-thumbnail-mb", "128",
		"--max-note-mb", "6",
		"--default-locale", "en_US",
		"--trash-retention-days", "45",
		"--log-level", "debug",
		"--cookie-secure", "false",
		"--trusted-proxies", "10.0.0.0/8, 192.168.1.10, fc00::/7",
	}

	cfg, err := Load(args, getenv)
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Host != "127.0.0.1" {
		t.Errorf("Host = %q, want 127.0.0.1", cfg.Host)
	}
	if cfg.Port != 8081 {
		t.Errorf("Port = %d, want 8081 (CLI should override env)", cfg.Port)
	}
	if cfg.DataDir != "/tmp/cli-data" {
		t.Errorf("DataDir = %q, want /tmp/cli-data", cfg.DataDir)
	}
	if cfg.MaxStorageGB != 25.5 {
		t.Errorf("MaxStorageGB = %v, want 25.5", cfg.MaxStorageGB)
	}
	if cfg.MaxThumbnailMB != 128 {
		t.Errorf("MaxThumbnailMB = %v, want 128", cfg.MaxThumbnailMB)
	}
	if cfg.MaxNoteMB != 6 {
		t.Errorf("MaxNoteMB = %v, want 6", cfg.MaxNoteMB)
	}
	if cfg.DefaultLocale != "en_US" {
		t.Errorf("DefaultLocale = %q, want en_US", cfg.DefaultLocale)
	}
	if cfg.TrashRetentionDays != 45 {
		t.Errorf("TrashRetentionDays = %d, want 45", cfg.TrashRetentionDays)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want debug", cfg.LogLevel)
	}
	if cfg.CookieSecure != "false" {
		t.Errorf("CookieSecure = %q, want false", cfg.CookieSecure)
	}
	if !cfg.TrustProxy {
		t.Errorf("TrustProxy = false, want true")
	}
	wantProxies := []string{"10.0.0.0/8", "192.168.1.10", "fc00::/7"}
	if !slices.Equal(cfg.TrustedProxies, wantProxies) {
		t.Errorf("TrustedProxies = %v, want %v", cfg.TrustedProxies, wantProxies)
	}
	if cfg.MaxUploadMB != 256 || cfg.MaxTextEditMB != 10 {
		t.Errorf("unexpected env numeric values: upload=%d text=%d", cfg.MaxUploadMB, cfg.MaxTextEditMB)
	}
	wantOrigins := []string{"http://localhost:5173", "https://nexxa.local"}
	if !slices.Equal(cfg.CORSOrigins, wantOrigins) {
		t.Errorf("CORSOrigins = %v, want %v", cfg.CORSOrigins, wantOrigins)
	}
}

func TestLoadZeroAndPositiveQuotas(t *testing.T) {
	// 0 is valid for MaxStorageGB (disables uploads) and MaxThumbnailMB (disables thumbnails).
	cfg, err := Load([]string{"--max-storage-gb", "0", "--max-thumbnail-mb", "0", "--max-note-mb", "12"}, func(string) string { return "" })
	if err != nil {
		t.Fatalf("Load() unexpected error for zero quotas: %v", err)
	}
	if cfg.MaxStorageGB != 0 || cfg.MaxStorageBytes() != 0 {
		t.Errorf("MaxStorage = (%v, %d), want (0, 0)", cfg.MaxStorageGB, cfg.MaxStorageBytes())
	}
	if cfg.MaxThumbnailMB != 0 || cfg.MaxThumbnailBytes() != 0 {
		t.Errorf("MaxThumbnail = (%v, %d), want (0, 0)", cfg.MaxThumbnailMB, cfg.MaxThumbnailBytes())
	}
	if cfg.MaxNoteMB != 12 {
		t.Errorf("MaxNoteMB = %v, want 12", cfg.MaxNoteMB)
	}

	// Env values also accept 0 for storage/thumbnails.
	env := map[string]string{
		"NEXXA_MAX_STORAGE_GB":   "0",
		"NEXXA_MAX_THUMBNAIL_MB": "0",
		"NEXXA_DEFAULT_LOCALE":   "es_ES",
	}
	cfgEnv, err := Load(nil, func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("Load() env zero quotas error: %v", err)
	}
	if cfgEnv.MaxStorageBytes() != 0 || cfgEnv.MaxThumbnailBytes() != 0 || cfgEnv.DefaultLocale != "es_ES" {
		t.Errorf("unexpected env cfg: %+v", cfgEnv)
	}
}

func TestLoadHelpOutputsCleanUsage(t *testing.T) {
	var buf bytes.Buffer
	_, err := LoadWithOutput([]string{"--help"}, func(string) string { return "" }, &buf)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("LoadWithOutput(--help) err = %v, want flag.ErrHelp", err)
	}
	out := buf.String()
	for _, want := range []string{"Usage: nexxa", "exikun00", "-version", "-max-storage-gb", "-max-thumbnail-mb", "-max-note-mb", "-default-locale", "-trash-retention-days", "-trusted-proxies"} {
		if !strings.Contains(out, want) {
			t.Errorf("help output missing %q:\n%s", want, out)
		}
	}
}

func TestLoadVersionFlag(t *testing.T) {
	cfg, err := Load([]string{"--version"}, func(string) string { return "" })
	if err != nil {
		t.Fatalf("Load(--version) unexpected error: %v", err)
	}
	if !cfg.ShowVersion {
		t.Fatalf("ShowVersion = false, want true")
	}
}

func TestLoadValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		env  map[string]string
	}{
		{name: "negative port", args: []string{"--port", "-1"}},
		{name: "port overflow", args: []string{"--port", "70000"}},
		{name: "non-numeric env port", env: map[string]string{"NEXXA_PORT": "abc"}},
		{name: "zero max upload", args: []string{"--max-upload-mb", "0"}},
		{name: "overflow max upload flag", args: []string{"--max-upload-mb", "8796093022208"}},
		{name: "overflow max upload env", env: map[string]string{"NEXXA_MAX_UPLOAD_MB": "9000000000000"}},
		{name: "negative max text edit", args: []string{"--max-text-edit-mb", "-5"}},
		{name: "overflow max text edit flag", args: []string{"--max-text-edit-mb", "8796093022208"}},
		{name: "overflow max text edit env", env: map[string]string{"NEXXA_MAX_TEXT_EDIT_MB": "9000000000000"}},
		{name: "negative max storage flag", args: []string{"--max-storage-gb", "-1"}},
		{name: "negative max storage env", env: map[string]string{"NEXXA_MAX_STORAGE_GB": "-0.5"}},
		{name: "non-numeric max storage env", env: map[string]string{"NEXXA_MAX_STORAGE_GB": "big"}},
		{name: "negative max thumbnail flag", args: []string{"--max-thumbnail-mb", "-10"}},
		{name: "negative max thumbnail env", env: map[string]string{"NEXXA_MAX_THUMBNAIL_MB": "-1"}},
		{name: "zero max note flag", args: []string{"--max-note-mb", "0"}},
		{name: "negative max note flag", args: []string{"--max-note-mb", "-2"}},
		{name: "zero max note env", env: map[string]string{"NEXXA_MAX_NOTE_MB": "0"}},
		{name: "invalid default locale flag", args: []string{"--default-locale", "xx_ZZ"}},
		{name: "invalid default locale env", env: map[string]string{"NEXXA_DEFAULT_LOCALE": "invalid"}},
		{name: "removed legacy locale es_MX flag", args: []string{"--default-locale", "es_MX"}},
		{name: "removed legacy locale en_GB env", env: map[string]string{"NEXXA_DEFAULT_LOCALE": "en_GB"}},
		{name: "removed legacy locale fr_FR flag", args: []string{"--default-locale", "fr_FR"}},
		{name: "zero trash retention", args: []string{"--trash-retention-days", "0"}},
		{name: "negative trash retention", args: []string{"--trash-retention-days", "-3"}},
		{name: "invalid cookie secure", args: []string{"--cookie-secure", "always"}},
		{name: "invalid log level", args: []string{"--log-level", "trace"}},
		{name: "empty data dir", args: []string{"--data-dir", "   "}},
		{name: "short jwt secret", args: []string{"--jwt-secret", "too-short"}},
		{name: "invalid trust proxy env", env: map[string]string{"NEXXA_TRUST_PROXY": "notabool"}},
		{name: "invalid expose openapi env", env: map[string]string{"NEXXA_EXPOSE_OPENAPI": "notabool"}},
		{name: "overflow max storage gb float64->int64", args: []string{"--max-storage-gb", "8589934592"}},
		{name: "above safe max storage gb", args: []string{"--max-storage-gb", "1048577"}},
		{name: "overflow max thumbnail mb float64->int64", args: []string{"--max-thumbnail-mb", "8796093022208"}},
		{name: "overflow max note mb float64->int64", args: []string{"--max-note-mb", "8796093022208"}},
		{name: "nan max storage env", env: map[string]string{"NEXXA_MAX_STORAGE_GB": "NaN"}},
		{name: "inf max thumbnail env", env: map[string]string{"NEXXA_MAX_THUMBNAIL_MB": "+Inf"}},
		{name: "inf max note env", env: map[string]string{"NEXXA_MAX_NOTE_MB": "Inf"}},
		{name: "trusted proxies without trust proxy flag", args: []string{"--trusted-proxies", "127.0.0.1/32"}},
		{name: "trusted proxies without trust proxy env", env: map[string]string{"NEXXA_TRUSTED_PROXIES": "10.0.0.0/8"}},
		{name: "trusted proxies invalid entry flag", args: []string{"--trust-proxy", "--trusted-proxies", "127.0.0.1/32,not-an-ip"}},
		{name: "trusted proxies invalid entry env", env: map[string]string{"NEXXA_TRUST_PROXY": "true", "NEXXA_TRUSTED_PROXIES": "bad-cidr/24"}},
		{name: "trusted proxies invalid ipv4 mask", args: []string{"--trust-proxy", "--trusted-proxies", "10.0.0.1/33"}},
		{name: "trusted proxies invalid ipv6 mask", args: []string{"--trust-proxy", "--trusted-proxies", "2001:db8::/129"}},
		{name: "trusted proxies host with port", args: []string{"--trust-proxy", "--trusted-proxies", "10.0.0.1:8080"}},
		{name: "trusted proxies ipv6 zone", args: []string{"--trust-proxy", "--trusted-proxies", "fe80::1%eth0"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(k string) string {
				if tc.env == nil {
					return ""
				}
				return tc.env[k]
			}
			var sink bytes.Buffer
			if _, err := LoadWithOutput(tc.args, getenv, &sink); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestEnsureDataDirs(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "nexxa-data")
	cfg, err := Load([]string{"--data-dir", tmp}, func(string) string { return "" })
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if err := cfg.EnsureDataDirs(); err != nil {
		t.Fatalf("EnsureDataDirs() error: %v", err)
	}

	for _, dir := range []string{cfg.DataDir, cfg.BlobsDir(), cfg.ThumbnailsDir()} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("stat %q: %v", dir, err)
		}
		if !info.IsDir() {
			t.Fatalf("%q is not a directory", dir)
		}
	}
	if cfg.ThumbnailsDir() != filepath.Join(tmp, "thumbnails") {
		t.Errorf("ThumbnailsDir() = %q", cfg.ThumbnailsDir())
	}
}

func TestIsSupportedLocaleStrictCatalog(t *testing.T) {
	for _, valid := range []string{"es_DO", "es_ES", "en_US", " es_DO "} {
		if !IsSupportedLocale(valid) {
			t.Errorf("IsSupportedLocale(%q) = false, want true", valid)
		}
	}
	for _, invalid := range []string{"", "es_MX", "es_CO", "es_AR", "en_GB", "pt_BR", "fr_FR", "de_DE", "it_IT", "xx_ZZ"} {
		if IsSupportedLocale(invalid) {
			t.Errorf("IsSupportedLocale(%q) = true, want false", invalid)
		}
	}
}

func TestConfigValidateTrustedProxiesDirect(t *testing.T) {
	cfg, err := Load([]string{"--trust-proxy"}, func(string) string { return "" })
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	cfg.TrustedProxies = []string{"127.0.0.1/32", "   "}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected Validate() error for empty TrustedProxies entry")
	}

	cfg.TrustedProxies = []string{"::ffff:10.0.0.0/104", "::ffff:192.168.1.5", "2001:db8::/32"}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected valid IPv4-mapped/IPv6 trusted proxies, got error: %v", err)
	}
}

func TestExposeOpenAPIFlagAndEnv(t *testing.T) {
	cfgEnv, err := Load(nil, func(k string) string {
		if k == "NEXXA_EXPOSE_OPENAPI" {
			return "true"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("Load env NEXXA_EXPOSE_OPENAPI=true error: %v", err)
	}
	if !cfgEnv.ExposeOpenAPI {
		t.Fatalf("ExposeOpenAPI = false, want true from env")
	}

	cfgCLI, err := Load([]string{"--expose-openapi=false"}, func(k string) string {
		if k == "NEXXA_EXPOSE_OPENAPI" {
			return "true"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("Load CLI override error: %v", err)
	}
	if cfgCLI.ExposeOpenAPI {
		t.Fatalf("ExposeOpenAPI = true, want false from CLI override")
	}
}

func TestQuotaInt64OverflowAndExtremeFloatValidation(t *testing.T) {
	base, err := Load(nil, func(string) string { return "" })
	if err != nil {
		t.Fatalf("Load defaults: %v", err)
	}

	// Exact upper safe boundary (1 PiB) must be accepted and produce positive int64 bytes.
	atLimit := base
	atLimit.MaxStorageGB = maxGiBValue
	atLimit.MaxThumbnailMB = maxMiBValue
	atLimit.MaxNoteMB = maxMiBValue
	atLimit.MaxUploadMB = maxInt64MiB
	atLimit.MaxTextEditMB = maxInt64MiB
	if err := atLimit.Validate(); err != nil {
		t.Fatalf("Validate at safe upper boundary failed: %v", err)
	}
	for name, val := range map[string]int64{
		"MaxStorageBytes":   atLimit.MaxStorageBytes(),
		"MaxThumbnailBytes": atLimit.MaxThumbnailBytes(),
		"MaxNoteBytes":      atLimit.MaxNoteBytes(),
		"MaxUploadBytes":    atLimit.MaxUploadBytes(),
		"MaxTextEditBytes":  atLimit.MaxTextEditBytes(),
	} {
		if val <= 0 || val > math.MaxInt64/2 {
			t.Fatalf("%s at upper boundary = %d, want (0, MaxInt64/2]", name, val)
		}
	}

	// Extreme / overflowing float64 values must be rejected by Validate() and NEVER wrap negative.
	commonExtremes := []float64{
		math.MaxFloat64,
		math.Inf(1),
		math.Inf(-1),
		math.NaN(),
		-1e-9,
	}
	storageExtremes := append(append([]float64{}, commonExtremes...),
		float64(math.MaxInt64)/float64(bytesPerGiB),
		maxGiBValue+1,
	)
	mibExtremes := append(append([]float64{}, commonExtremes...),
		float64(math.MaxInt64)/float64(bytesPerMiB),
		maxMiBValue+1,
	)

	for _, v := range storageExtremes {
		cStorage := base
		cStorage.MaxStorageGB = v
		if err := cStorage.Validate(); err == nil {
			t.Errorf("Validate() accepted extreme MaxStorageGB=%v", v)
		}
		if got := cStorage.MaxStorageBytes(); got < 0 {
			t.Errorf("MaxStorageBytes(%v) returned negative %d", v, got)
		}
	}

	for _, v := range mibExtremes {
		cThumb := base
		cThumb.MaxThumbnailMB = v
		if err := cThumb.Validate(); err == nil {
			t.Errorf("Validate() accepted extreme MaxThumbnailMB=%v", v)
		}
		if got := cThumb.MaxThumbnailBytes(); got < 0 {
			t.Errorf("MaxThumbnailBytes(%v) returned negative %d", v, got)
		}

		cNote := base
		cNote.MaxNoteMB = v
		if err := cNote.Validate(); err == nil {
			t.Errorf("Validate() accepted extreme MaxNoteMB=%v", v)
		}
		if got := cNote.MaxNoteBytes(); got < 0 {
			t.Errorf("MaxNoteBytes(%v) returned negative %d", v, got)
		}
	}

	// Tiny positive MaxNoteMB that rounds down to 0 bytes must be rejected.
	tinyNote := base
	tinyNote.MaxNoteMB = 1e-20
	if err := tinyNote.Validate(); err == nil {
		t.Errorf("Validate() accepted MaxNoteMB=1e-20 that rounds to 0 bytes")
	}
}
