package thumbnails

import (
	"os"
	"time"
)

// Status represents the lifecycle state persisted in file_thumbnails.status.
type Status string

const (
	StatusPending     Status = "pending"
	StatusReady       Status = "ready"
	StatusFailed      Status = "failed"
	StatusUnsupported Status = "unsupported"
)

// Capabilities reports the thumbnail generators available on this host.
type Capabilities struct {
	FFmpegPath   string
	PDFToPPMPath string
	MuToolPath   string
}

// VideoMode returns "ffmpeg" when video frame extraction is available, otherwise "fallback".
func (c Capabilities) VideoMode() string {
	if c.FFmpegPath != "" {
		return "ffmpeg"
	}
	return "fallback"
}

// PDFMode returns "pdftoppm", "mutool", or "fallback".
func (c Capabilities) PDFMode() string {
	if c.PDFToPPMPath != "" {
		return "pdftoppm"
	}
	if c.MuToolPath != "" {
		return "mutool"
	}
	return "fallback"
}

// Callbacks provides optional hooks for real-time event broadcasting (e.g. SSE).
type Callbacks struct {
	OnThumbnailReady    func(userID, fileID string, version int, updatedAt time.Time)
	OnThumbnailRemoved  func(userID, fileID string)
	OnThumbnailsCleared func(userID string)
}

// Content represents an open, ready thumbnail ready to be streamed over HTTP.
type Content struct {
	File      *os.File
	FileID    string
	MimeType  string
	Version   int
	UpdatedAt time.Time
}
