package service

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/textnorm"
)

const (
	maxNoteTitleRunes   = 200
	maxNoteContentBytes = 2 * 1024 * 1024 // 2 MiB default
	maxNoteTags         = 20
	maxTagRunes         = 40
	noteExcerptRunes    = 200
	excerptPrefixBytes  = 2048
)

// NoteSummary matches the NoteSummary schema for paginated list responses.
type NoteSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Excerpt   string    `json:"excerpt"`
	IsPinned  bool      `json:"is_pinned"`
	Tags      []string  `json:"tags"`
	Version   int       `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CreateNoteInput holds fields for creating a Markdown note.
type CreateNoteInput struct {
	Title    string
	Content  string
	IsPinned bool
	Tags     []string
}

// UpdateNoteInput holds optional fields for patching a Markdown note.
type UpdateNoteInput struct {
	Title             *string
	Content           *string
	IsPinned          *bool
	Tags              *[]string
	ExpectedVersion   *int
	ExpectedUpdatedAt *time.Time
}

// NoteService implements business logic for standalone Markdown notes.
type NoteService struct {
	notes           *repository.NoteRepository
	storage         *StorageService
	hub             *EventHub
	maxContentBytes int64
	nowFn           func() time.Time
}

// NewNoteService creates a NoteService.
func NewNoteService(notes *repository.NoteRepository) *NoteService {
	return &NoteService{
		notes:           notes,
		maxContentBytes: maxNoteContentBytes,
		nowFn:           time.Now,
	}
}

// SetStorageService attaches an optional StorageService to enforce global storage quota on notes.
func (s *NoteService) SetStorageService(storage *StorageService) {
	if s != nil {
		s.storage = storage
	}
}

// SetEventHub attaches an EventHub for real-time note change notifications.
func (s *NoteService) SetEventHub(hub *EventHub) {
	if s != nil {
		s.hub = hub
	}
}

// SetMaxContentBytes configures the maximum allowed note content size in bytes.
func (s *NoteService) SetMaxContentBytes(maxBytes int64) {
	if s != nil && maxBytes > 0 {
		s.maxContentBytes = maxBytes
	}
}

// MaxContentBytes returns the configured maximum note content size in bytes.
func (s *NoteService) MaxContentBytes() int64 {
	if s == nil || s.maxContentBytes <= 0 {
		return maxNoteContentBytes
	}
	return s.maxContentBytes
}

// BackfillExcerpts populates stored excerpts for pre-existing notes that have empty excerpts.
func (s *NoteService) BackfillExcerpts(ctx context.Context) (int, error) {
	if s == nil || s.notes == nil {
		return 0, nil
	}
	return s.notes.BackfillEmptyExcerpts(ctx, func(sample string) string {
		return makeExcerpt(sample, noteExcerptRunes)
	})
}

// Create validates and creates a new Markdown note and indexes it in FTS5.
func (s *NoteService) Create(ctx context.Context, ownerID string, in CreateNoteInput) (domain.Note, error) {
	title, err := validateNoteTitle(in.Title)
	if err != nil {
		return domain.Note{}, err
	}
	if err := s.validateNoteContent(in.Content); err != nil {
		return domain.Note{}, err
	}
	tags, err := normalizeTags(in.Tags)
	if err != nil {
		return domain.Note{}, err
	}

	if s.storage != nil {
		noteBytes := int64(len(title)) + int64(len(in.Content))
		release, qerr := s.storage.ReserveInFlight(ctx, noteBytes)
		if qerr != nil {
			return domain.Note{}, qerr
		}
		defer release()
	}

	now := s.nowFn().UTC()
	note := domain.Note{
		ID:              uuid.NewString(),
		OwnerID:         ownerID,
		Title:           title,
		TitleNormalized: textnorm.Normalize(title),
		Content:         in.Content,
		Excerpt:         makeExcerpt(in.Content, noteExcerptRunes),
		IsPinned:        in.IsPinned,
		Tags:            tags,
		Version:         1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if err := s.notes.CreateWithIndex(ctx, note); err != nil {
		return domain.Note{}, err
	}
	if s.hub != nil {
		s.hub.PublishUser(ownerID, "note.created", attachOriginClientID(ctx, map[string]any{
			"note_id":           note.ID,
			"version":           note.Version,
			"updated_at":        note.UpdatedAt,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
	}
	return note, nil
}

// Get returns full detail of an active note.
func (s *NoteService) Get(ctx context.Context, ownerID, noteID string) (domain.Note, error) {
	n, err := s.notes.GetByID(ctx, ownerID, noteID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Note{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Nota no encontrada.")
		}
		return domain.Note{}, err
	}
	return n, nil
}

// List returns paginated note summaries using precomputed excerpts without loading note bodies.
func (s *NoteService) List(ctx context.Context, ownerID string, filter repository.NoteListFilter) ([]NoteSummary, int, error) {
	if filter.Tag != "" {
		filter.Tag = strings.ToLower(strings.TrimSpace(filter.Tag))
	}
	notes, total, err := s.notes.List(ctx, ownerID, filter)
	if err != nil {
		return nil, 0, err
	}

	out := make([]NoteSummary, 0, len(notes))
	for _, n := range notes {
		out = append(out, NoteSummary{
			ID:        n.ID,
			Title:     n.Title,
			Excerpt:   n.Excerpt,
			IsPinned:  n.IsPinned,
			Tags:      n.Tags,
			Version:   n.Version,
			CreatedAt: n.CreatedAt,
			UpdatedAt: n.UpdatedAt,
		})
	}
	return out, total, nil
}

// ListTags returns all tags used in active notes along with note counts.
func (s *NoteService) ListTags(ctx context.Context, ownerID string) ([]repository.TagCount, error) {
	return s.notes.ListTags(ctx, ownerID)
}

// Update modifies a note atomically inside the Writer transaction with optional optimistic concurrency
// and conditional FTS5 re-indexing computed against the live row.
func (s *NoteService) Update(ctx context.Context, ownerID, noteID string, in UpdateNoteInput) (domain.Note, error) {
	params := repository.NoteUpdateParams{
		ID:                noteID,
		OwnerID:           ownerID,
		IsPinned:          in.IsPinned,
		UpdatedAt:         s.nowFn().UTC(),
		ExpectedVersion:   in.ExpectedVersion,
		ExpectedUpdatedAt: in.ExpectedUpdatedAt,
	}

	if in.Title != nil {
		title, err := validateNoteTitle(*in.Title)
		if err != nil {
			return domain.Note{}, err
		}
		params.Title = &title
	}
	if in.Content != nil {
		if err := s.validateNoteContent(*in.Content); err != nil {
			return domain.Note{}, err
		}
		content := *in.Content
		excerpt := makeExcerpt(content, noteExcerptRunes)
		params.Content = &content
		params.Excerpt = &excerpt
	}
	if in.Tags != nil {
		tags, err := normalizeTags(*in.Tags)
		if err != nil {
			return domain.Note{}, err
		}
		params.Tags = &tags
	}

	if s.storage != nil && (params.Title != nil || params.Content != nil) {
		oldTitleBytes, oldContentBytes, berr := s.notes.GetByteSize(ctx, ownerID, noteID)
		if berr != nil {
			if errors.Is(berr, sql.ErrNoRows) {
				return domain.Note{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Nota no encontrada.")
			}
			return domain.Note{}, berr
		}
		newTitleBytes := oldTitleBytes
		if params.Title != nil {
			newTitleBytes = int64(len(*params.Title))
		}
		newContentBytes := oldContentBytes
		if params.Content != nil {
			newContentBytes = int64(len(*params.Content))
		}
		delta := (newTitleBytes + newContentBytes) - (oldTitleBytes + oldContentBytes)
		if delta > 0 {
			release, qerr := s.storage.ReserveInFlight(ctx, delta)
			if qerr != nil {
				return domain.Note{}, qerr
			}
			defer release()
		}
	}

	updated, err := s.notes.UpdateWithIndex(ctx, params)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Note{}, domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Nota no encontrada.")
		}
		return domain.Note{}, err
	}
	if s.hub != nil {
		s.hub.PublishUser(ownerID, "note.updated", attachOriginClientID(ctx, map[string]any{
			"note_id":           updated.ID,
			"version":           updated.Version,
			"updated_at":        updated.UpdatedAt,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
	}
	return updated, nil
}

// Delete soft-deletes a note into the Trash and removes it from FTS5.
func (s *NoteService) Delete(ctx context.Context, ownerID, noteID string) error {
	err := s.notes.SoftDelete(ctx, ownerID, noteID, s.nowFn().UTC())
	if errors.Is(err, sql.ErrNoRows) {
		return domain.NewError(http.StatusNotFound, domain.ErrCodeNotFound, "Nota no encontrada.")
	}
	if err == nil && s.hub != nil {
		s.hub.PublishUser(ownerID, "note.deleted", attachOriginClientID(ctx, map[string]any{
			"note_id":           noteID,
			"origin_session_id": OriginSessionIDFromContext(ctx),
		}))
	}
	return err
}

func validateNoteTitle(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "El título de la nota no puede estar vacío.")
	}
	if utf8.RuneCountInString(t) > maxNoteTitleRunes {
		return "", domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "El título de la nota no puede superar 200 caracteres.")
	}
	if strings.ContainsRune(t, 0) {
		return "", domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "El título contiene caracteres inválidos.")
	}
	return t, nil
}

// validateNoteContent validates size, NUL bytes, and UTF-8 without copying content to a []byte.
func (s *NoteService) validateNoteContent(content string) error {
	limit := s.MaxContentBytes()
	if int64(len(content)) > limit {
		return domain.NewError(http.StatusRequestEntityTooLarge, domain.ErrCodePayloadTooLarge, "El contenido de la nota supera el límite máximo permitido.")
	}
	if strings.IndexByte(content, 0) != -1 {
		return domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "El contenido de la nota contiene bytes nulos inválidos.")
	}
	if !utf8.ValidString(content) {
		return domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "El contenido de la nota debe ser UTF-8 válido.")
	}
	return nil
}

func normalizeTags(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return []string{}, nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		clean := strings.ToLower(strings.TrimSpace(t))
		if clean == "" {
			continue
		}
		if utf8.RuneCountInString(clean) > maxTagRunes {
			return nil, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Cada etiqueta puede tener máximo 40 caracteres.")
		}
		if seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
		if len(out) > maxNoteTags {
			return nil, domain.NewError(http.StatusBadRequest, domain.ErrCodeValidation, "Una nota puede tener máximo 20 etiquetas.")
		}
	}
	return out, nil
}

var (
	mdFencedCodeRe   = regexp.MustCompile("(?m)^[ \t]*```[a-zA-Z0-9_+-]*[ \t]*$")
	mdImageRe        = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	mdLinkRe         = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	mdRefLinkRe      = regexp.MustCompile(`\[([^\]]+)\]\[[^\]]*\]`)
	mdInlineCodeRe   = regexp.MustCompile("`+([^`]+)`+")
	mdHeadingRe      = regexp.MustCompile(`(?m)^[ \t]*#{1,6}[ \t]+`)
	mdBlockquoteRe   = regexp.MustCompile(`(?m)^[ \t]*(?:>[ \t]?)+`)
	mdHRRe           = regexp.MustCompile(`(?m)^[ \t]*(?:[-*_][ \t]*){3,}$`)
	mdTaskListRe     = regexp.MustCompile(`(?m)^[ \t]*[-*+][ \t]+\[[ xX]\][ \t]+`)
	mdListMarkerRe   = regexp.MustCompile(`(?m)^[ \t]*(?:[-*+]|\d+[.)])[ \t]+`)
	mdTableDividerRe = regexp.MustCompile(`(?m)^[ \t]*\|?(?:[ \t]*:?-{3,}:?[ \t]*\|)+[ \t]*:?-{3,}:?[ \t]*\|?[ \t]*$`)
	mdHTMLTagRe      = regexp.MustCompile(`<[^>]+>`)
	mdBoldItalicRe   = regexp.MustCompile(`\*\*\*([^*]+)\*\*\*|___([^_]+)___`)
	mdBoldRe         = regexp.MustCompile(`\*\*([^*]+)\*\*|__([^_]+)__`)
	mdStrikeRe       = regexp.MustCompile(`~~([^~]+)~~`)
	mdItalicStarRe   = regexp.MustCompile(`\*([^*\n]+)\*`)
	mdItalicUnderRe  = regexp.MustCompile(`(^|[^\pL\pN])_([^_\n]+)_([^\pL\pN]|$)`)
	mdEscapeRe       = regexp.MustCompile("\\\\([\\\\`*_{}\\[\\]()#+\\-.!~>|])")
)

func sliceUTF8Prefix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// stripMarkdown removes Markdown formatting and inline HTML tags from a bounded prefix
// so note excerpts display clean human-readable plain text in O(1) time even for 10 MB notes.
func stripMarkdown(content string) string {
	prefix := sliceUTF8Prefix(content, excerptPrefixBytes)
	s := strings.ReplaceAll(prefix, "\r\n", "\n")
	s = mdFencedCodeRe.ReplaceAllString(s, "")
	s = mdTableDividerRe.ReplaceAllString(s, "")
	s = mdHRRe.ReplaceAllString(s, "")
	s = mdImageRe.ReplaceAllString(s, "$1")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = mdRefLinkRe.ReplaceAllString(s, "$1")
	s = mdInlineCodeRe.ReplaceAllString(s, "$1")
	s = mdHeadingRe.ReplaceAllString(s, "")
	s = mdBlockquoteRe.ReplaceAllString(s, "")
	s = mdTaskListRe.ReplaceAllString(s, "")
	s = mdListMarkerRe.ReplaceAllString(s, "")
	s = mdHTMLTagRe.ReplaceAllString(s, " ")
	s = mdBoldItalicRe.ReplaceAllString(s, "$1$2")
	s = mdBoldRe.ReplaceAllString(s, "$1$2")
	s = mdStrikeRe.ReplaceAllString(s, "$1")
	s = mdItalicStarRe.ReplaceAllString(s, "$1")
	s = mdItalicUnderRe.ReplaceAllString(s, "$1$2$3")
	s = mdEscapeRe.ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "|", " ")
	return strings.Join(strings.Fields(s), " ")
}

func makeExcerpt(content string, maxRunes int) string {
	collapsed := stripMarkdown(content)
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	return string(runes[:maxRunes-1]) + "…"
}
