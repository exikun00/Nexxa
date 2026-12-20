package thumbnails

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"image"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/storage"
)

const (
	maxThumbDimension   = 400
	maxSourceDimension  = 10000
	maxSourcePixels     = int64(25_000_000)
	maxSafeSVGBytes     = 256 * 1024
	textSampleReadBytes = 4 * 1024
	externalToolTimeout = 15 * time.Second
)

var (
	// ErrUnsupported signals that a file format cannot or should not produce a thumbnail.
	ErrUnsupported = errors.New("thumbnail format unsupported")
	// ErrFailed signals a runtime or corrupt-input generation error.
	ErrFailed = errors.New("thumbnail generation failed")
)

var (
	rasterExts = map[string]bool{
		".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true,
	}
	videoExts = map[string]bool{
		".mp4": true, ".webm": true, ".mov": true, ".mkv": true, ".avi": true, ".m4v": true, ".ogv": true,
	}
	svgEventAttrRe          = regexp.MustCompile(`(?i)\bon[a-z]+\s*=`)
	svgExternalHrefRe       = regexp.MustCompile(`(?i)(?:xlink:)?href\s*=\s*["']\s*(?:https?:|//)`)
	svgCSSExternalURLRe     = regexp.MustCompile(`(?i)url\s*\(\s*['"]?\s*(?:https?:|//|data:text/html)`)
	svgObfuscatedAttrRe     = regexp.MustCompile(`(?i)\b(?:(?:xlink:)?href|style)\s*=\s*(?:"[^"]*&#[^"]*"|'[^']*&#[^']*'|[^\s>]*&#[^\s>]*)`)
	svgObfuscatedStyleTagRe = regexp.MustCompile(`(?is)<style\b[^>]*>[^<]*&#`)
)

// GeneratedArtifact points to a freshly generated temporary thumbnail inside baseDir.
type GeneratedArtifact struct {
	TempPath  string
	Ext       string // ".jpg", ".png", ".svg"
	MimeType  string
	SizeBytes int64
	Width     int
	Height    int
}

// Discard removes the temporary artifact if it was not moved to its final path.
func (a *GeneratedArtifact) Discard() {
	if a == nil || a.TempPath == "" {
		return
	}
	_ = os.Remove(a.TempPath)
	a.TempPath = ""
}

// DetectCapabilities probes PATH once at startup for optional ffmpeg/pdftoppm/mutool binaries.
func DetectCapabilities() Capabilities {
	var caps Capabilities
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		caps.FFmpegPath = p
	}
	if p, err := exec.LookPath("pdftoppm"); err == nil {
		caps.PDFToPPMPath = p
	}
	if p, err := exec.LookPath("mutool"); err == nil {
		caps.MuToolPath = p
	}
	return caps
}

// Generator produces thumbnails using pure-Go encoders and optional external video/PDF tools.
type Generator struct {
	blobs   *storage.BlobStore
	baseDir string
	caps    Capabilities
}

// NewGenerator creates a Generator writing temporary outputs into baseDir.
func NewGenerator(blobs *storage.BlobStore, baseDir string, caps Capabilities) *Generator {
	return &Generator{
		blobs:   blobs,
		baseDir: baseDir,
		caps:    caps,
	}
}

// CanGenerate reports whether this host has a generator capable of producing a thumbnail for file.
func (g *Generator) CanGenerate(file domain.File) bool {
	ext := strings.ToLower(filepath.Ext(file.Name))
	mimeBase := baseMIME(file.MimeType)

	switch {
	case mimeBase == "image/svg+xml" || ext == ".svg":
		return true
	case (strings.HasPrefix(mimeBase, "image/") && mimeBase != "image/svg+xml") || rasterExts[ext]:
		return true
	case mimeBase == "application/pdf" || ext == ".pdf":
		return g.caps.PDFMode() != "fallback"
	case strings.HasPrefix(mimeBase, "video/") || videoExts[ext]:
		return g.caps.VideoMode() != "fallback"
	case file.IsPlainText || strings.HasPrefix(mimeBase, "text/"):
		return true
	default:
		return false
	}
}

// canRetryUnsupported reports whether a previously unsupported file should be retried
// during backfill because the host now provides an external PDF or video thumbnail tool.
func (g *Generator) canRetryUnsupported(file domain.File) bool {
	ext := strings.ToLower(filepath.Ext(file.Name))
	mimeBase := baseMIME(file.MimeType)

	switch {
	case mimeBase == "application/pdf" || ext == ".pdf":
		return g.caps.PDFMode() != "fallback"
	case strings.HasPrefix(mimeBase, "video/") || videoExts[ext]:
		return g.caps.VideoMode() != "fallback"
	default:
		return false
	}
}

// Generate builds a temporary thumbnail artifact for file according to its type.
func (g *Generator) Generate(ctx context.Context, file domain.File) (*GeneratedArtifact, error) {
	ext := strings.ToLower(filepath.Ext(file.Name))
	mimeBase := baseMIME(file.MimeType)

	switch {
	case mimeBase == "image/svg+xml" || ext == ".svg":
		return g.generateSafeSVG(file)
	case (strings.HasPrefix(mimeBase, "image/") && mimeBase != "image/svg+xml") || rasterExts[ext]:
		return g.generateRasterImage(file)
	case mimeBase == "application/pdf" || ext == ".pdf":
		return g.generatePDF(ctx, file)
	case strings.HasPrefix(mimeBase, "video/") || videoExts[ext]:
		return g.generateVideo(ctx, file)
	case file.IsPlainText || strings.HasPrefix(mimeBase, "text/"):
		return g.generateTextPreviewSVG(file)
	default:
		return nil, ErrUnsupported
	}
}

func (g *Generator) generateRasterImage(file domain.File) (*GeneratedArtifact, error) {
	f, err := g.blobs.Open(file.BlobID)
	if err != nil {
		return nil, fmt.Errorf("%w: open blob: %v", ErrFailed, err)
	}
	defer f.Close()

	// Guard against decompression bombs before decoding full pixel buffers.
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, ErrUnsupported
	}
	if cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > maxSourceDimension || cfg.Height > maxSourceDimension ||
		int64(cfg.Width)*int64(cfg.Height) > maxSourcePixels {
		return nil, ErrUnsupported
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("%w: seek blob: %v", ErrFailed, err)
	}
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("%w: decode image: %v", ErrFailed, err)
	}

	dst := resizeAspectFit(src, maxThumbDimension)
	bounds := dst.Bounds()

	tmpFile, err := os.CreateTemp(g.baseDir, ".tmp-thumb-*")
	if err != nil {
		return nil, fmt.Errorf("%w: create temp: %v", ErrFailed, err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	var (
		ext      string
		mimeType string
	)
	if hasTransparency(dst) {
		ext = ".png"
		mimeType = "image/png"
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(tmpFile, dst); err != nil {
			return nil, fmt.Errorf("%w: encode png: %v", ErrFailed, err)
		}
	} else {
		ext = ".jpg"
		mimeType = "image/jpeg"
		if err := jpeg.Encode(tmpFile, dst, &jpeg.Options{Quality: 82}); err != nil {
			return nil, fmt.Errorf("%w: encode jpeg: %v", ErrFailed, err)
		}
	}

	if err := tmpFile.Sync(); err != nil {
		return nil, fmt.Errorf("%w: sync temp: %v", ErrFailed, err)
	}
	info, err := tmpFile.Stat()
	if err != nil {
		return nil, fmt.Errorf("%w: stat temp: %v", ErrFailed, err)
	}
	if err := tmpFile.Close(); err != nil {
		return nil, fmt.Errorf("%w: close temp: %v", ErrFailed, err)
	}
	cleanup = false

	return &GeneratedArtifact{
		TempPath:  tmpPath,
		Ext:       ext,
		MimeType:  mimeType,
		SizeBytes: info.Size(),
		Width:     bounds.Dx(),
		Height:    bounds.Dy(),
	}, nil
}

func (g *Generator) generateSafeSVG(file domain.File) (*GeneratedArtifact, error) {
	if file.SizeBytes <= 0 || file.SizeBytes > maxSafeSVGBytes {
		return nil, ErrUnsupported
	}
	f, err := g.blobs.Open(file.BlobID)
	if err != nil {
		return nil, fmt.Errorf("%w: open svg blob: %v", ErrFailed, err)
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, maxSafeSVGBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read svg: %v", ErrFailed, err)
	}
	if len(raw) == 0 || len(raw) > maxSafeSVGBytes || !utf8.Valid(raw) {
		return nil, ErrUnsupported
	}
	if !isStaticSafeSVG(string(raw)) {
		return nil, ErrUnsupported
	}

	return g.writeTempBytes(raw, ".svg", "image/svg+xml", 320, 320)
}

func isStaticSafeSVG(s string) bool {
	lower := strings.ToLower(s)
	if !strings.Contains(lower, "<svg") {
		return false
	}
	forbidden := []string{
		"<script", "<foreignobject", "<iframe", "<object", "<embed",
		"<animate", "<set", "<handler", "@import",
		"javascript:", "vbscript:", "data:text/html",
	}
	for _, token := range forbidden {
		if strings.Contains(lower, token) {
			return false
		}
	}
	if svgEventAttrRe.MatchString(s) ||
		svgExternalHrefRe.MatchString(s) ||
		svgCSSExternalURLRe.MatchString(s) ||
		svgObfuscatedAttrRe.MatchString(s) ||
		svgObfuscatedStyleTagRe.MatchString(s) {
		return false
	}
	return true
}

func (g *Generator) generateTextPreviewSVG(file domain.File) (*GeneratedArtifact, error) {
	f, err := g.blobs.Open(file.BlobID)
	if err != nil {
		return nil, fmt.Errorf("%w: open text blob: %v", ErrFailed, err)
	}
	defer f.Close()

	// Stream strictly the first 4 KiB to avoid loading large documents into RAM.
	sample, err := io.ReadAll(io.LimitReader(f, textSampleReadBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: read text sample: %v", ErrFailed, err)
	}
	if bytes.IndexByte(sample, 0) != -1 {
		return nil, ErrUnsupported
	}

	sample = trimTrailingInvalidUTF8(sample)
	if !utf8.Valid(sample) {
		return nil, ErrUnsupported
	}

	svgBytes := renderTextPreviewSVG(file.Name, string(sample))
	return g.writeTempBytes(svgBytes, ".svg", "image/svg+xml", 320, 320)
}

func renderTextPreviewSVG(filename, text string) []byte {
	const (
		maxLines     = 14
		maxLineRunes = 42
		startY       = 46
		lineHeight   = 18
	)

	extLabel := strings.ToUpper(strings.TrimPrefix(filepath.Ext(filename), "."))
	if extLabel == "" {
		extLabel = "TXT"
	}
	if len([]rune(extLabel)) > 6 {
		extLabel = string([]rune(extLabel)[:6])
	}

	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	rawLines := strings.Split(normalized, "\n")

	lines := make([]string, 0, maxLines)
	for _, raw := range rawLines {
		if len(lines) >= maxLines {
			break
		}
		clean := sanitizeSVGTextLine(raw)
		runes := []rune(clean)
		if len(runes) > maxLineRunes {
			clean = string(runes[:maxLineRunes-1]) + "…"
		}
		lines = append(lines, clean)
	}
	if len(lines) == 0 {
		lines = []string{""}
	}

	var b strings.Builder
	b.Grow(2048)
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 320 320" width="320" height="320">`)
	b.WriteString(`<rect width="320" height="320" fill="#FFFFFF"/>`)
	b.WriteString(`<rect x="16" y="14" width="54" height="20" rx="6" fill="#EEF2FF"/>`)
	fmt.Fprintf(&b, `<text x="43" y="27.5" text-anchor="middle" font-family="ui-monospace,SFMono-Regular,Menlo,Consolas,monospace" font-size="10" font-weight="600" fill="#475569">%s</text>`, html.EscapeString(extLabel))
	b.WriteString(`<line x1="16" y1="42" x2="304" y2="42" stroke="#F1F5F9" stroke-width="1"/>`)

	for i, line := range lines {
		y := startY + (i+1)*lineHeight
		if line == "" {
			continue
		}
		fmt.Fprintf(&b, `<text x="16" y="%d" font-family="ui-monospace,SFMono-Regular,Menlo,Consolas,monospace" font-size="11" fill="#334155" xml:space="preserve">%s</text>`, y, html.EscapeString(line))
	}
	b.WriteString(`</svg>`)
	return []byte(b.String())
}

func sanitizeSVGTextLine(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\t':
			b.WriteString("  ")
		case r < 0x20 || r == 0x7f || !unicode.IsPrint(r):
			if unicode.IsSpace(r) {
				b.WriteByte(' ')
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (g *Generator) generateVideo(ctx context.Context, file domain.File) (*GeneratedArtifact, error) {
	if g.caps.FFmpegPath == "" {
		return nil, ErrUnsupported
	}
	blobPath, err := g.blobs.BlobPath(file.BlobID)
	if err != nil {
		return nil, fmt.Errorf("%w: blob path: %v", ErrFailed, err)
	}

	tmpFile, err := os.CreateTemp(g.baseDir, ".tmp-video-*.jpg")
	if err != nil {
		return nil, fmt.Errorf("%w: create video temp: %v", ErrFailed, err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	runAt := func(seek string) error {
		tctx, cancel := context.WithTimeout(ctx, externalToolTimeout)
		defer cancel()
		cmd := exec.CommandContext(
			tctx,
			g.caps.FFmpegPath,
			"-nostdin", "-hide_banner", "-loglevel", "error",
			"-protocol_whitelist", "file",
			"-ss", seek,
			"-i", blobPath,
			"-frames:v", "1",
			"-vf", fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease", maxThumbDimension, maxThumbDimension),
			"-f", "image2",
			"-y", tmpPath,
		)
		return cmd.Run()
	}

	if err := runAt("00:00:01"); err != nil || fileSizeZeroOrMissing(tmpPath) {
		if err2 := runAt("00:00:00"); err2 != nil || fileSizeZeroOrMissing(tmpPath) {
			return nil, fmt.Errorf("%w: ffmpeg frame extraction failed", ErrFailed)
		}
	}

	w, h, size, err := inspectImageFile(tmpPath)
	if err != nil {
		return nil, fmt.Errorf("%w: inspect ffmpeg output: %v", ErrFailed, err)
	}
	cleanup = false

	return &GeneratedArtifact{
		TempPath:  tmpPath,
		Ext:       ".jpg",
		MimeType:  "image/jpeg",
		SizeBytes: size,
		Width:     w,
		Height:    h,
	}, nil
}

func (g *Generator) generatePDF(ctx context.Context, file domain.File) (*GeneratedArtifact, error) {
	if g.caps.PDFToPPMPath == "" && g.caps.MuToolPath == "" {
		return nil, ErrUnsupported
	}
	blobPath, err := g.blobs.BlobPath(file.BlobID)
	if err != nil {
		return nil, fmt.Errorf("%w: blob path: %v", ErrFailed, err)
	}

	tctx, cancel := context.WithTimeout(ctx, externalToolTimeout)
	defer cancel()

	tmpDir, err := os.MkdirTemp(g.baseDir, ".tmp-pdf-*")
	if err != nil {
		return nil, fmt.Errorf("%w: create pdf temp dir: %v", ErrFailed, err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	prefix := filepath.Join(tmpDir, "page")
	outPath := prefix + ".png"

	usedMuTool := g.caps.PDFToPPMPath == ""
	var cmd *exec.Cmd
	if !usedMuTool {
		cmd = exec.CommandContext(
			tctx,
			g.caps.PDFToPPMPath,
			"-png", "-f", "1", "-l", "1", "-singlefile",
			"-scale-to", fmt.Sprintf("%d", maxThumbDimension),
			blobPath, prefix,
		)
	} else {
		cmd = exec.CommandContext(
			tctx,
			g.caps.MuToolPath,
			"draw", "-F", "png", "-r", "96", "-o", outPath, blobPath, "1",
		)
	}

	if err := cmd.Run(); err != nil || fileSizeZeroOrMissing(outPath) {
		return nil, fmt.Errorf("%w: pdf render failed", ErrFailed)
	}

	w, h, size, err := inspectImageFile(outPath)
	if err != nil {
		return nil, fmt.Errorf("%w: inspect pdf output: %v", ErrFailed, err)
	}

	if usedMuTool && (w > maxThumbDimension || h > maxThumbDimension) {
		if w <= 0 || h <= 0 ||
			w > maxSourceDimension || h > maxSourceDimension ||
			int64(w)*int64(h) > maxSourcePixels {
			return nil, ErrUnsupported
		}
		rf, err := os.Open(outPath)
		if err != nil {
			return nil, fmt.Errorf("%w: open mutool output: %v", ErrFailed, err)
		}
		src, _, decErr := image.Decode(rf)
		_ = rf.Close()
		if decErr != nil {
			return nil, fmt.Errorf("%w: decode mutool png: %v", ErrFailed, decErr)
		}

		dst := resizeAspectFit(src, maxThumbDimension)
		bounds := dst.Bounds()

		tmpFile, err := os.CreateTemp(g.baseDir, ".tmp-thumb-*")
		if err != nil {
			return nil, fmt.Errorf("%w: create resized pdf temp: %v", ErrFailed, err)
		}
		dstPath := tmpFile.Name()
		cleanupDst := true
		defer func() {
			if cleanupDst {
				_ = tmpFile.Close()
				_ = os.Remove(dstPath)
			}
		}()

		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(tmpFile, dst); err != nil {
			return nil, fmt.Errorf("%w: encode resized pdf png: %v", ErrFailed, err)
		}
		if err := tmpFile.Sync(); err != nil {
			return nil, fmt.Errorf("%w: sync resized pdf png: %v", ErrFailed, err)
		}
		info, err := tmpFile.Stat()
		if err != nil {
			return nil, fmt.Errorf("%w: stat resized pdf png: %v", ErrFailed, err)
		}
		if err := tmpFile.Close(); err != nil {
			return nil, fmt.Errorf("%w: close resized pdf png: %v", ErrFailed, err)
		}
		cleanupDst = false

		return &GeneratedArtifact{
			TempPath:  dstPath,
			Ext:       ".png",
			MimeType:  "image/png",
			SizeBytes: info.Size(),
			Width:     bounds.Dx(),
			Height:    bounds.Dy(),
		}, nil
	}

	tmpFile, err := os.CreateTemp(g.baseDir, ".tmp-thumb-*")
	if err != nil {
		return nil, fmt.Errorf("%w: create final pdf temp: %v", ErrFailed, err)
	}
	dstPath := tmpFile.Name()
	_ = tmpFile.Close()
	if err := os.Rename(outPath, dstPath); err != nil {
		_ = os.Remove(dstPath)
		return nil, fmt.Errorf("%w: move pdf temp: %v", ErrFailed, err)
	}

	return &GeneratedArtifact{
		TempPath:  dstPath,
		Ext:       ".png",
		MimeType:  "image/png",
		SizeBytes: size,
		Width:     w,
		Height:    h,
	}, nil
}

func (g *Generator) writeTempBytes(data []byte, ext, mimeType string, width, height int) (*GeneratedArtifact, error) {
	tmpFile, err := os.CreateTemp(g.baseDir, ".tmp-thumb-*")
	if err != nil {
		return nil, fmt.Errorf("%w: create temp: %v", ErrFailed, err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(data); err != nil {
		return nil, fmt.Errorf("%w: write temp: %v", ErrFailed, err)
	}
	if err := tmpFile.Sync(); err != nil {
		return nil, fmt.Errorf("%w: sync temp: %v", ErrFailed, err)
	}
	if err := tmpFile.Close(); err != nil {
		return nil, fmt.Errorf("%w: close temp: %v", ErrFailed, err)
	}
	cleanup = false

	return &GeneratedArtifact{
		TempPath:  tmpPath,
		Ext:       ext,
		MimeType:  mimeType,
		SizeBytes: int64(len(data)),
		Width:     width,
		Height:    height,
	}, nil
}

func resizeAspectFit(src image.Image, maxDim int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dw, dh := sw, sh
	if sw > maxDim || sh > maxDim {
		if sw >= sh {
			dw = maxDim
			dh = max(1, int(float64(sh)*float64(maxDim)/float64(sw)))
		} else {
			dh = maxDim
			dw = max(1, int(float64(sw)*float64(maxDim)/float64(sh)))
		}
	}

	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	if dw == sw && dh == sh {
		draw.Draw(dst, dst.Bounds(), src, sb.Min, draw.Src)
		return dst
	}
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, sb, xdraw.Over, nil)
	return dst
}

func hasTransparency(img *image.RGBA) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		rowOffset := (y - b.Min.Y) * img.Stride
		for x := 0; x < b.Dx(); x++ {
			if img.Pix[rowOffset+x*4+3] != 0xff {
				return true
			}
		}
	}
	return false
}

func inspectImageFile(path string) (width, height int, size int64, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, 0, err
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, 0, err
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0, 0, err
	}
	return cfg.Width, cfg.Height, info.Size(), nil
}

func fileSizeZeroOrMissing(path string) bool {
	info, err := os.Stat(path)
	return err != nil || info.IsDir() || info.Size() == 0
}

func baseMIME(m string) string {
	if idx := strings.IndexByte(m, ';'); idx != -1 {
		m = m[:idx]
	}
	return strings.ToLower(strings.TrimSpace(m))
}

func trimTrailingInvalidUTF8(b []byte) []byte {
	n := len(b)
	for i := 1; i <= 3 && i <= n; i++ {
		c := b[n-i]
		if c&0xC0 != 0x80 {
			_, size := utf8.DecodeRune(b[n-i:])
			if size == 1 && c >= 0x80 {
				return b[:n-i]
			}
			return b
		}
	}
	return b
}
