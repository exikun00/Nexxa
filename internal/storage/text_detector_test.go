package storage

import (
	"errors"
	"net/http"
	"testing"

	"github.com/exikun00/Nexxa/internal/domain"
)

var validPNGSample = []byte{
	0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
	0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89,
}

func TestDetectMIMEAndPlainText(t *testing.T) {
	tests := []struct {
		name      string
		filename  string
		sample    []byte
		wantPlain bool
	}{
		{"plain txt utf8", "notas.txt", []byte("Hola Ángel, esto es texto plano."), true},
		{"markdown", "README.md", []byte("# Nexxa\n- item 1"), true},
		{"json", "config.json", []byte(`{"theme":"rose"}`), true},
		{"go source", "main.go", []byte("package main\nfunc main() {}\n"), true},
		{"empty txt", "vacio.txt", nil, true},
		{"no extension makefile", "Makefile", []byte("build:\n\tgo build ./...\n"), true},
		{"real png", "foto.png", validPNGSample, false},
		{"png disguised as txt", "falso.txt", validPNGSample, false},
		{"pdf magic", "doc.pdf", []byte("%PDF-1.7\n1 0 obj\n"), false},
		{"zip magic", "arch.zip", []byte{'P', 'K', 0x03, 0x04, 0x14, 0x00}, false},
		{"font woff2", "Inter.woff2", []byte{'w', 'O', 'F', '2', 0x00, 0x01}, false},
		{"nul byte in txt", "corrupt.txt", []byte("hola\x00mundo"), false},
		{"invalid utf8 in txt", "latin.txt", []byte{0xff, 0xfe, 0xfd}, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mime, isPlain := DetectMIMEAndPlainText(tc.filename, tc.sample, true)
			if isPlain != tc.wantPlain {
				t.Errorf("DetectMIMEAndPlainText(%q) = (mime=%q, isPlain=%v), want isPlain=%v", tc.filename, mime, isPlain, tc.wantPlain)
			}
		})
	}
}

func TestValidatePlainTextPayloadAndItemName(t *testing.T) {
	for _, badName := range []string{"", "   ", ".", "..", "../etc/passwd", "a/b.txt", `a\b.txt`, "bad\x00name.txt"} {
		if _, err := ValidateItemName(badName); err == nil {
			t.Errorf("ValidateItemName(%q) expected error, got nil", badName)
		}
	}

	if _, err := ValidateItemName("Carta de Ángel (2026).txt"); err != nil {
		t.Errorf("ValidateItemName valid name failed: %v", err)
	}

	err := ValidatePlainTextPayload("malware.exe", []byte("echo hi"))
	var appErr *domain.AppError
	if !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 for .exe text creation, got: %v", err)
	}

	if err := ValidatePlainTextPayload("notes.txt", []byte("a\x00b")); err == nil {
		t.Errorf("expected error for NUL byte payload")
	}
}

func TestIsPreviewableMIME(t *testing.T) {
	for _, safe := range []string{
		"image/png", "image/jpeg", "image/svg+xml",
		"image/bmp", "image/x-icon", "image/vnd.microsoft.icon",
		"application/pdf", "audio/mpeg", "audio/opus", "audio/aac",
		"video/mp4", "video/ogg",
		"font/woff", "font/woff2", "font/ttf", "font/otf",
	} {
		if !IsPreviewableMIME(safe) {
			t.Errorf("expected %q to be previewable", safe)
		}
	}
	for _, unsafeOrUnsupported := range []string{"text/html", "text/html; charset=utf-8", "application/zip", "application/octet-stream", "video/quicktime", "video/x-m4v"} {
		if IsPreviewableMIME(unsafeOrUnsupported) {
			t.Errorf("expected %q NOT to be previewable", unsafeOrUnsupported)
		}
	}
}

func TestPreviewableExtensionCatalogAlignment(t *testing.T) {
	opaqueSample := []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05}
	for _, tc := range []struct {
		filename string
		wantMIME string
	}{
		{"bitmap.bmp", "image/bmp"},
		{"favicon.ico", "image/x-icon"},
		{"voice.opus", "audio/opus"},
		{"track.aac", "audio/aac"},
		{"clip.ogv", "video/ogg"},
	} {
		mime, isPlain := DetectMIMEAndPlainText(tc.filename, opaqueSample, true)
		if isPlain {
			t.Errorf("%s: expected isPlain=false", tc.filename)
		}
		if mime != tc.wantMIME {
			t.Errorf("%s: mime = %q, want %q", tc.filename, mime, tc.wantMIME)
		}
		if !IsPreviewableMIME(mime) {
			t.Errorf("%s (%q): expected IsPreviewableMIME=true", tc.filename, mime)
		}
	}

	for _, nonPreviewable := range []string{"video.mov", "movie.m4v"} {
		mime, isPlain := DetectMIMEAndPlainText(nonPreviewable, opaqueSample, true)
		if isPlain {
			t.Errorf("%s: expected isPlain=false", nonPreviewable)
		}
		if IsPreviewableMIME(mime) {
			t.Errorf("%s (%q): expected IsPreviewableMIME=false", nonPreviewable, mime)
		}
	}
}
