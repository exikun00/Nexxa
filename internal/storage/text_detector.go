package storage

import (
	"bytes"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/exikun00/Nexxa/internal/domain"
)

// forbiddenBinaryExtensions lists file extensions that are strictly binary and can never be
// created or edited as plain text.
var forbiddenBinaryExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".avif": true,
	".bmp": true, ".ico": true, ".tif": true, ".tiff": true, ".heic": true, ".psd": true,
	".pdf": true,
	".zip": true, ".gz": true, ".tar": true, ".tgz": true, ".7z": true, ".rar": true, ".bz2": true, ".xz": true, ".zst": true,
	".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true,
	".odt": true, ".ods": true, ".odp": true, ".epub": true,
	".mp3": true, ".wav": true, ".ogg": true, ".flac": true, ".aac": true, ".m4a": true, ".opus": true,
	".mp4": true, ".mkv": true, ".avi": true, ".mov": true, ".webm": true, ".wmv": true, ".m4v": true, ".ogv": true,
	".exe": true, ".dll": true, ".so": true, ".dylib": true, ".bin": true, ".elf": true, ".wasm": true,
	".apk": true, ".aab": true, ".jar": true, ".class": true, ".pyc": true, ".o": true, ".a": true,
	".sqlite": true, ".sqlite3": true, ".db": true,
	".iso": true, ".img": true, ".dmg": true, ".deb": true, ".rpm": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true,
}

var textExtensionMIME = map[string]string{
	".txt":        "text/plain; charset=utf-8",
	".md":         "text/markdown; charset=utf-8",
	".markdown":   "text/markdown; charset=utf-8",
	".json":       "application/json; charset=utf-8",
	".yaml":       "application/yaml; charset=utf-8",
	".yml":        "application/yaml; charset=utf-8",
	".toml":       "application/toml; charset=utf-8",
	".xml":        "application/xml; charset=utf-8",
	".html":       "text/html; charset=utf-8",
	".htm":        "text/html; charset=utf-8",
	".css":        "text/css; charset=utf-8",
	".csv":        "text/csv; charset=utf-8",
	".tsv":        "text/tab-separated-values; charset=utf-8",
	".sql":        "application/sql; charset=utf-8",
	".js":         "application/javascript; charset=utf-8",
	".mjs":        "application/javascript; charset=utf-8",
	".cjs":        "application/javascript; charset=utf-8",
	".jsx":        "text/javascript; charset=utf-8",
	".ts":         "text/typescript; charset=utf-8",
	".tsx":        "text/typescript; charset=utf-8",
	".go":         "text/plain; charset=utf-8",
	".py":         "text/plain; charset=utf-8",
	".rs":         "text/plain; charset=utf-8",
	".java":       "text/plain; charset=utf-8",
	".kt":         "text/plain; charset=utf-8",
	".kts":        "text/plain; charset=utf-8",
	".c":          "text/plain; charset=utf-8",
	".h":          "text/plain; charset=utf-8",
	".cpp":        "text/plain; charset=utf-8",
	".hpp":        "text/plain; charset=utf-8",
	".sh":         "application/x-sh; charset=utf-8",
	".bash":       "application/x-sh; charset=utf-8",
	".zsh":        "application/x-sh; charset=utf-8",
	".ini":        "text/plain; charset=utf-8",
	".cfg":        "text/plain; charset=utf-8",
	".conf":       "text/plain; charset=utf-8",
	".env":        "text/plain; charset=utf-8",
	".log":        "text/plain; charset=utf-8",
	".dockerfile": "text/plain; charset=utf-8",
	".gitignore":  "text/plain; charset=utf-8",
	".svg":        "image/svg+xml",
}

var knownTextFilenames = map[string]bool{
	"readme": true, "license": true, "makefile": true, "dockerfile": true,
	"changelog": true, "authors": true, "notice": true, ".gitignore": true,
	".env": true, ".editorconfig": true, ".dockerignore": true,
}

var knownBinaryExtensionMIME = map[string]string{
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".avif":  "image/avif",
	".bmp":   "image/bmp",
	".ico":   "image/x-icon",
	".pdf":   "application/pdf",
	".zip":   "application/zip",
	".mp3":   "audio/mpeg",
	".ogg":   "audio/ogg",
	".opus":  "audio/opus",
	".aac":   "audio/aac",
	".wav":   "audio/wav",
	".flac":  "audio/flac",
	".m4a":   "audio/mp4",
	".mp4":   "video/mp4",
	".webm":  "video/webm",
	".ogv":   "video/ogg",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
}

var previewableMIMEs = map[string]bool{
	"image/png":                true,
	"image/jpeg":               true,
	"image/webp":               true,
	"image/gif":                true,
	"image/avif":               true,
	"image/bmp":                true,
	"image/x-icon":             true,
	"image/vnd.microsoft.icon": true,
	"image/svg+xml":            true,
	"application/pdf":          true,
	"audio/mpeg":               true,
	"audio/ogg":                true,
	"audio/opus":               true,
	"audio/wav":                true,
	"audio/x-wav":              true,
	"audio/webm":               true,
	"audio/mp4":                true,
	"audio/flac":               true,
	"audio/aac":                true,
	"video/mp4":                true,
	"video/webm":               true,
	"video/ogg":                true,
	"font/woff":                true,
	"font/woff2":               true,
	"font/ttf":                 true,
	"font/otf":                 true,
}

// ValidateItemName validates a file or folder name according to Nexxa rules.
func ValidateItemName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "El nombre no puede estar vacío.")
	}
	if utf8.RuneCountInString(trimmed) > 255 {
		return "", domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "El nombre no puede superar 255 caracteres.")
	}
	if trimmed == "." || trimmed == ".." {
		return "", domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "El nombre no es válido.")
	}
	if strings.ContainsAny(trimmed, "/\\\x00") {
		return "", domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "El nombre no puede contener '/', '\\' ni caracteres nulos.")
	}
	return trimmed, nil
}

// HasForbiddenBinaryExtension reports whether filename has a strictly binary extension.
func HasForbiddenBinaryExtension(filename string) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	return ext != "" && forbiddenBinaryExtensions[ext]
}

// ValidatePlainTextPayload validates raw bytes intended for creating or modifying a plain-text file.
func ValidatePlainTextPayload(filename string, content []byte) error {
	if HasForbiddenBinaryExtension(filename) {
		return domain.NewError(
			http.StatusUnprocessableEntity,
			domain.ErrCodeUnsupportedTextExtension,
			"No se puede crear ni editar como texto plano un archivo con extensión binaria.",
		)
	}
	if bytes.IndexByte(content, 0) != -1 {
		return domain.NewError(
			http.StatusUnprocessableEntity,
			domain.ErrCodeUnsupportedTextExtension,
			"El contenido contiene bytes nulos y no es texto plano válido.",
		)
	}
	if !utf8.Valid(content) {
		return domain.NewError(
			http.StatusUnprocessableEntity,
			domain.ErrCodeUnsupportedTextExtension,
			"El contenido debe ser UTF-8 válido.",
		)
	}
	return nil
}

// DetectMIMEAndPlainText determines the canonical MIME type and whether an uploaded file
// qualifies as an editable plain-text document.
// If isCompleteSample is false, trailing partial UTF-8 bytes at the sample boundary are trimmed
// before UTF-8 validation.
func DetectMIMEAndPlainText(filename string, sample []byte, isCompleteSample bool) (mimeType string, isPlainText bool) {
	ext := strings.ToLower(filepath.Ext(filename))
	baseLower := strings.ToLower(filepath.Base(filename))

	sniffed := ""
	if len(sample) > 0 {
		sniffed = http.DetectContentType(sample)
	}
	sniffedBase := baseMIME(sniffed)

	// Decide MIME type.
	switch {
	case isBinarySniffedMIME(sniffedBase):
		// Magic bytes indicate an actual binary file even if renamed to .txt.
		mimeType = sniffedBase
	case textExtensionMIME[ext] != "":
		mimeType = textExtensionMIME[ext]
	case knownBinaryExtensionMIME[ext] != "":
		mimeType = knownBinaryExtensionMIME[ext]
	case sniffed != "":
		mimeType = sniffed
	default:
		if HasForbiddenBinaryExtension(filename) {
			mimeType = "application/octet-stream"
		} else {
			mimeType = "text/plain; charset=utf-8"
		}
	}

	// Strictly reject known binary extensions or binary magic signatures.
	if HasForbiddenBinaryExtension(filename) || isBinarySniffedMIME(sniffedBase) {
		return mimeType, false
	}

	// Empty file with allowed/no extension is editable plain text.
	if len(sample) == 0 {
		return mimeType, true
	}

	// Must not contain NUL bytes.
	if bytes.IndexByte(sample, 0) != -1 {
		return mimeType, false
	}

	// Must be valid UTF-8.
	checkBytes := sample
	if !isCompleteSample {
		checkBytes = trimTrailingIncompleteUTF8(sample)
	}
	if !utf8.Valid(checkBytes) {
		return mimeType, false
	}

	// Must have a text-compatible MIME or known text/code extension/filename (or no extension).
	mimeBase := baseMIME(mimeType)
	if isTextMIME(mimeBase) || textExtensionMIME[ext] != "" || knownTextFilenames[baseLower] || ext == "" {
		return mimeType, true
	}

	return mimeType, false
}

// IsPreviewableMIME reports whether a file MIME type is permitted for read-only in-browser preview.
// Active documents such as text/html remain excluded; preview endpoints always enforce
// Content-Security-Policy: sandbox and X-Content-Type-Options: nosniff.
func IsPreviewableMIME(mimeType string) bool {
	return previewableMIMEs[baseMIME(mimeType)]
}

func baseMIME(m string) string {
	if idx := strings.IndexByte(m, ';'); idx != -1 {
		m = m[:idx]
	}
	return strings.ToLower(strings.TrimSpace(m))
}

func isBinarySniffedMIME(mimeBase string) bool {
	if mimeBase == "" || mimeBase == "application/octet-stream" {
		return false
	}
	if strings.HasPrefix(mimeBase, "image/") && mimeBase != "image/svg+xml" {
		return true
	}
	if strings.HasPrefix(mimeBase, "audio/") || strings.HasPrefix(mimeBase, "video/") || strings.HasPrefix(mimeBase, "font/") {
		return true
	}
	switch mimeBase {
	case "application/pdf", "application/zip", "application/x-gzip", "application/gzip",
		"application/x-rar-compressed", "application/vnd.ms-fontobject", "application/wasm":
		return true
	default:
		return false
	}
}

func isTextMIME(mimeBase string) bool {
	if strings.HasPrefix(mimeBase, "text/") {
		return true
	}
	switch mimeBase {
	case "application/json", "application/xml", "application/yaml", "application/toml",
		"application/javascript", "application/sql", "application/x-sh", "image/svg+xml":
		return true
	default:
		return false
	}
}

func trimTrailingIncompleteUTF8(b []byte) []byte {
	n := len(b)
	for i := 1; i <= 3 && i <= n; i++ {
		c := b[n-i]
		if c&0xC0 != 0x80 { // start byte of a rune
			_, size := utf8.DecodeRune(b[n-i:])
			if size == 1 && c >= 0x80 {
				return b[:n-i]
			}
			return b
		}
	}
	return b
}
