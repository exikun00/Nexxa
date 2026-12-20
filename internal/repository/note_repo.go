package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/textnorm"
)

// NoteListFilter configures filtering, sorting, and pagination for GET /api/v1/notes.
type NoteListFilter struct {
	Tag       string
	Pinned    *bool
	DateField string // "updated_at" | "created_at"
	DateFrom  *time.Time
	DateTo    *time.Time
	Sort      string // default pinned+updated_desc | "updated_desc" | "created_desc"
	Limit     int
	Offset    int
}

// NoteUpdateParams configures an atomic partial note patch with optional optimistic locking.
type NoteUpdateParams struct {
	ID                string
	OwnerID           string
	Title             *string
	Content           *string
	Excerpt           *string
	IsPinned          *bool
	Tags              *[]string
	UpdatedAt         time.Time
	ExpectedVersion   *int
	ExpectedUpdatedAt *time.Time
}

// TagCount represents a note tag and how many active notes use it.
type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// NoteRepository manages Markdown notes and transactional FTS5 updates in SQLite.
type NoteRepository struct {
	db *database.DB
}

// NewNoteRepository creates a NoteRepository.
func NewNoteRepository(db *database.DB) *NoteRepository {
	return &NoteRepository{db: db}
}

// CreateWithIndex inserts a note with its precomputed excerpt and version=1,
// and indexes its title, body, and tags in search_index atomically.
func (r *NoteRepository) CreateWithIndex(ctx context.Context, n domain.Note) error {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin create note tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	pinned := 0
	if n.IsPinned {
		pinned = 1
	}
	tagsJSON, err := encodeTagsJSON(n.Tags)
	if err != nil {
		return err
	}
	ver := n.Version
	if ver < 1 {
		ver = 1
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO notes (id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.ID, n.OwnerID, n.Title, n.TitleNormalized, n.Content, n.Excerpt, pinned, tagsJSON, ver,
		domain.FormatTime(n.CreatedAt), domain.FormatTime(n.UpdatedAt),
	); err != nil {
		return fmt.Errorf("insert note: %w", err)
	}

	if err := UpsertSearchIndexTx(ctx, tx, n.ID, "note", n.Title, n.Content, strings.Join(n.Tags, " ")); err != nil {
		return err
	}

	return tx.Commit()
}

// GetByID returns an active (non-trashed) note owned by ownerID.
func (r *NoteRepository) GetByID(ctx context.Context, ownerID, id string) (domain.Note, error) {
	row := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at, deleted_at
		 FROM notes WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		id, ownerID,
	)
	return scanNoteFrom(row)
}

// GetByteSize returns the UTF-8 byte lengths of title and content for an active note without
// transferring the full content body out of SQLite.
func (r *NoteRepository) GetByteSize(ctx context.Context, ownerID, id string) (titleBytes, contentBytes int64, err error) {
	err = r.db.Reader().QueryRowContext(
		ctx,
		`SELECT LENGTH(CAST(title AS BLOB)), LENGTH(CAST(content AS BLOB))
		 FROM notes WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		id, ownerID,
	).Scan(&titleBytes, &contentBytes)
	if err != nil {
		return 0, 0, err
	}
	return titleBytes, contentBytes, nil
}

// TotalBytes returns the total UTF-8 byte size of all notes (active and in Trash) stored in SQLite.
func (r *NoteRepository) TotalBytes(ctx context.Context) (int64, error) {
	var total int64
	if err := r.db.Reader().QueryRowContext(
		ctx,
		`SELECT COALESCE(SUM(LENGTH(CAST(title AS BLOB)) + LENGTH(CAST(content AS BLOB))), 0) FROM notes`,
	).Scan(&total); err != nil {
		return 0, fmt.Errorf("sum note bytes: %w", err)
	}
	return total, nil
}

// List returns active note summaries matching filter WITHOUT selecting the full content column.
func (r *NoteRepository) List(ctx context.Context, ownerID string, filter NoteListFilter) ([]domain.Note, int, error) {
	tx, err := r.db.Reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, fmt.Errorf("begin list notes tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		where []string
		args  []any
	)
	where = append(where, "n.owner_id = ?", "n.deleted_at IS NULL")
	args = append(args, ownerID)

	trimmedTag := strings.TrimSpace(filter.Tag)
	if trimmedTag != "" {
		normTag := textnorm.Normalize(trimmedTag)
		if normTag == "" {
			return []domain.Note{}, 0, nil
		}
		tagPred, tagArg, ok, err := buildNormalizedTagPredicate(ctx, tx, ownerID, "n", normTag)
		if err != nil {
			return nil, 0, err
		}
		if !ok {
			return []domain.Note{}, 0, nil
		}
		where = append(where, tagPred)
		args = append(args, tagArg)
	}

	if filter.Pinned != nil {
		if *filter.Pinned {
			where = append(where, "n.is_pinned = 1")
		} else {
			where = append(where, "n.is_pinned = 0")
		}
	}

	dateCol := "n.updated_at"
	if filter.DateField == "created_at" {
		dateCol = "n.created_at"
	}
	if filter.DateFrom != nil {
		where = append(where, dateCol+" >= ?")
		args = append(args, domain.FormatTime(*filter.DateFrom))
	}
	if filter.DateTo != nil {
		where = append(where, dateCol+" <= ?")
		args = append(args, domain.FormatTime(*filter.DateTo))
	}

	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes n WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count notes: %w", err)
	}

	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	if total == 0 || offset >= total {
		return []domain.Note{}, total, nil
	}

	orderBy := "n.is_pinned DESC, n.updated_at DESC, n.id ASC"
	switch filter.Sort {
	case "created_desc":
		orderBy = "n.is_pinned DESC, n.created_at DESC, n.id ASC"
	case "updated_desc":
		orderBy = "n.is_pinned DESC, n.updated_at DESC, n.id ASC"
	}

	// Never select full content in List to stay O(1) RAM even for 10 MB notes.
	query := `SELECT n.id, n.owner_id, n.title, n.title_normalized, n.excerpt, n.is_pinned, n.tags_json, n.version, n.created_at, n.updated_at, n.deleted_at
	          FROM notes n WHERE ` + whereSQL + ` ORDER BY ` + orderBy

	queryArgs := append([]any(nil), args...)
	if filter.Limit > 0 {
		query += ` LIMIT ? OFFSET ?`
		queryArgs = append(queryArgs, filter.Limit, offset)
	} else if offset > 0 {
		query += ` LIMIT -1 OFFSET ?`
		queryArgs = append(queryArgs, offset)
	}

	rows, err := tx.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list notes: %w", err)
	}
	defer rows.Close()

	items := make([]domain.Note, 0)
	for rows.Next() {
		n, err := scanNoteSummaryFrom(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, n)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

type noteQueryRunner interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// buildNormalizedTagPredicate resolves all distinct active tags for ownerID whose
// accent/case-folded form equals normTag and returns an exact SQL EXISTS predicate
// over json_each(<alias>.tags_json) with zero candidate-row truncation.
func buildNormalizedTagPredicate(
	ctx context.Context,
	q noteQueryRunner,
	ownerID string,
	tableAlias string,
	normTag string,
) (predicate string, arg any, matched bool, err error) {
	rows, err := q.QueryContext(
		ctx,
		`SELECT DISTINCT je.value
		 FROM notes n, json_each(n.tags_json) je
		 WHERE n.owner_id = ? AND n.deleted_at IS NULL`,
		ownerID,
	)
	if err != nil {
		return "", nil, false, fmt.Errorf("resolve normalized tags: %w", err)
	}
	defer rows.Close()

	var exactTags []string
	for rows.Next() {
		var rawTag string
		if err := rows.Scan(&rawTag); err != nil {
			return "", nil, false, fmt.Errorf("scan distinct note tag: %w", err)
		}
		if textnorm.Normalize(rawTag) == normTag {
			exactTags = append(exactTags, rawTag)
		}
	}
	if err := rows.Err(); err != nil {
		return "", nil, false, fmt.Errorf("iterate distinct note tags: %w", err)
	}

	if len(exactTags) == 0 {
		return "", nil, false, nil
	}

	col := "tags_json"
	if tableAlias != "" {
		col = tableAlias + ".tags_json"
	}
	if len(exactTags) == 1 {
		return fmt.Sprintf("EXISTS (SELECT 1 FROM json_each(%s) je WHERE je.value = ?)", col), exactTags[0], true, nil
	}

	rawJSON, err := json.Marshal(exactTags)
	if err != nil {
		return "", nil, false, fmt.Errorf("marshal matched tags: %w", err)
	}
	return fmt.Sprintf(
		"EXISTS (SELECT 1 FROM json_each(%s) je WHERE je.value IN (SELECT value FROM json_each(?)))",
		col,
	), string(rawJSON), true, nil
}

// ListTags returns every distinct tag across active notes with usage counts.
func (r *NoteRepository) ListTags(ctx context.Context, ownerID string) ([]TagCount, error) {
	rows, err := r.db.Reader().QueryContext(
		ctx,
		`SELECT je.value, COUNT(*) AS cnt
		 FROM notes n, json_each(n.tags_json) je
		 WHERE n.owner_id = ? AND n.deleted_at IS NULL
		 GROUP BY je.value
		 ORDER BY cnt DESC, je.value ASC`,
		ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("list note tags: %w", err)
	}
	defer rows.Close()

	items := make([]TagCount, 0)
	for rows.Next() {
		var tc TagCount
		if err := rows.Scan(&tc.Tag, &tc.Count); err != nil {
			return nil, err
		}
		items = append(items, tc)
	}
	return items, rows.Err()
}

// UpdateWithIndex reads the fresh note row inside the Writer transaction, validates optional
// optimistic concurrency tokens, merges only the provided fields onto the current row, computes
// whether FTS5 re-indexing is required against that live row, and persists both atomically.
func (r *NoteRepository) UpdateWithIndex(ctx context.Context, params NoteUpdateParams) (domain.Note, error) {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return domain.Note{}, fmt.Errorf("begin update note tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	cur, err := scanNoteFrom(tx.QueryRowContext(
		ctx,
		`SELECT id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at, deleted_at
		 FROM notes WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		params.ID, params.OwnerID,
	))
	if err != nil {
		return domain.Note{}, err
	}

	conflictErr := func() error {
		return domain.NewError(
			http.StatusConflict,
			domain.ErrCodeConflictModified,
			"Esta nota fue modificada desde otro dispositivo.",
			map[string]any{
				"current_version":    cur.Version,
				"current_updated_at": domain.FormatTime(cur.UpdatedAt),
				"current_note":       cur,
			},
		)
	}

	if params.ExpectedVersion != nil && cur.Version != *params.ExpectedVersion {
		return domain.Note{}, conflictErr()
	}
	if params.ExpectedUpdatedAt != nil && !cur.UpdatedAt.Equal(params.ExpectedUpdatedAt.UTC().Truncate(time.Millisecond)) {
		return domain.Note{}, conflictErr()
	}

	n := cur
	reindexFTS := false

	if params.Title != nil {
		if *params.Title != cur.Title {
			reindexFTS = true
		}
		n.Title = *params.Title
		n.TitleNormalized = textnorm.Normalize(*params.Title)
	}
	if params.Content != nil {
		if *params.Content != cur.Content {
			reindexFTS = true
		}
		n.Content = *params.Content
		if params.Excerpt != nil {
			n.Excerpt = *params.Excerpt
		}
	} else if params.Excerpt != nil {
		n.Excerpt = *params.Excerpt
	}
	if params.IsPinned != nil {
		n.IsPinned = *params.IsPinned
	}
	if params.Tags != nil {
		tags := *params.Tags
		if tags == nil {
			tags = []string{}
		}
		if !slices.Equal(tags, cur.Tags) {
			reindexFTS = true
		}
		n.Tags = tags
	}
	updatedAt := params.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	n.UpdatedAt = updatedAt

	pinned := 0
	if n.IsPinned {
		pinned = 1
	}
	tagsJSON, err := encodeTagsJSON(n.Tags)
	if err != nil {
		return domain.Note{}, err
	}

	res, err := tx.ExecContext(
		ctx,
		`UPDATE notes
		 SET title = ?, title_normalized = ?, content = ?, excerpt = ?, is_pinned = ?, tags_json = ?,
		     version = version + 1, updated_at = ?
		 WHERE id = ? AND owner_id = ? AND deleted_at IS NULL AND version = ?`,
		n.Title, n.TitleNormalized, n.Content, n.Excerpt, pinned, tagsJSON,
		domain.FormatTime(n.UpdatedAt),
		n.ID, n.OwnerID, cur.Version,
	)
	if err != nil {
		return domain.Note{}, fmt.Errorf("update note row: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return domain.Note{}, err
	}
	if affected == 0 {
		return domain.Note{}, conflictErr()
	}

	if reindexFTS {
		if err := UpsertSearchIndexTx(ctx, tx, n.ID, "note", n.Title, n.Content, strings.Join(n.Tags, " ")); err != nil {
			return domain.Note{}, err
		}
	}

	updated, err := scanNoteFrom(tx.QueryRowContext(
		ctx,
		`SELECT id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at, deleted_at
		 FROM notes WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		n.ID, n.OwnerID,
	))
	if err != nil {
		return domain.Note{}, err
	}

	if err := tx.Commit(); err != nil {
		return domain.Note{}, err
	}
	return updated, nil
}

// BackfillEmptyExcerpts computes and persists excerpts for any existing notes missing one.
func (r *NoteRepository) BackfillEmptyExcerpts(ctx context.Context, buildExcerpt func(content string) string) (int, error) {
	if buildExcerpt == nil {
		return 0, nil
	}
	rows, err := r.db.Reader().QueryContext(
		ctx,
		`SELECT id, SUBSTR(content, 1, 2048) FROM notes WHERE excerpt = '' AND content != ''`,
	)
	if err != nil {
		return 0, fmt.Errorf("query notes for excerpt backfill: %w", err)
	}
	type pair struct {
		id     string
		sample string
	}
	var pending []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.id, &p.sample); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(pending) == 0 {
		return 0, nil
	}

	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	updated := 0
	for _, p := range pending {
		ex := buildExcerpt(p.sample)
		if _, err := tx.ExecContext(ctx, `UPDATE notes SET excerpt = ? WHERE id = ?`, ex, p.id); err != nil {
			return 0, err
		}
		updated++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return updated, nil
}

// SoftDelete moves a note into Trash and deletes its entry from search_index atomically.
func (r *NoteRepository) SoftDelete(ctx context.Context, ownerID, id string, deletedAt time.Time) error {
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin soft delete note tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	ts := domain.FormatTime(deletedAt)
	res, err := tx.ExecContext(
		ctx,
		`UPDATE notes SET deleted_at = ?, updated_at = ? WHERE id = ? AND owner_id = ? AND deleted_at IS NULL`,
		ts, ts, id, ownerID,
	)
	if err != nil {
		return fmt.Errorf("soft delete note: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return sql.ErrNoRows
	}

	if err := DeleteSearchIndexTx(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

func encodeTagsJSON(tags []string) (string, error) {
	if tags == nil {
		tags = []string{}
	}
	raw, err := json.Marshal(tags)
	if err != nil {
		return "", fmt.Errorf("marshal note tags: %w", err)
	}
	return string(raw), nil
}

func scanNoteFrom(sc rowScanner) (domain.Note, error) {
	var (
		n         domain.Note
		pinned    int
		tagsJSON  string
		createdAt string
		updatedAt string
		deletedAt sql.NullString
	)
	if err := sc.Scan(
		&n.ID, &n.OwnerID, &n.Title, &n.TitleNormalized, &n.Content, &n.Excerpt,
		&pinned, &tagsJSON, &n.Version, &createdAt, &updatedAt, &deletedAt,
	); err != nil {
		return domain.Note{}, err
	}
	return finishNoteScan(n, pinned, tagsJSON, createdAt, updatedAt, deletedAt)
}

func scanNoteSummaryFrom(sc rowScanner) (domain.Note, error) {
	var (
		n         domain.Note
		pinned    int
		tagsJSON  string
		createdAt string
		updatedAt string
		deletedAt sql.NullString
	)
	if err := sc.Scan(
		&n.ID, &n.OwnerID, &n.Title, &n.TitleNormalized, &n.Excerpt,
		&pinned, &tagsJSON, &n.Version, &createdAt, &updatedAt, &deletedAt,
	); err != nil {
		return domain.Note{}, err
	}
	return finishNoteScan(n, pinned, tagsJSON, createdAt, updatedAt, deletedAt)
}

func finishNoteScan(n domain.Note, pinned int, tagsJSON, createdAt, updatedAt string, deletedAt sql.NullString) (domain.Note, error) {
	n.IsPinned = pinned == 1
	if n.Version < 1 {
		n.Version = 1
	}
	if tagsJSON != "" {
		if err := json.Unmarshal([]byte(tagsJSON), &n.Tags); err != nil {
			return domain.Note{}, fmt.Errorf("unmarshal note tags_json: %w", err)
		}
	}
	if n.Tags == nil {
		n.Tags = []string{}
	}

	var err error
	if n.CreatedAt, err = parseDBTime(createdAt); err != nil {
		return domain.Note{}, err
	}
	if n.UpdatedAt, err = parseDBTime(updatedAt); err != nil {
		return domain.Note{}, err
	}
	if deletedAt.Valid {
		t, err := parseDBTime(deletedAt.String)
		if err != nil {
			return domain.Note{}, err
		}
		n.DeletedAt = &t
	}
	return n, nil
}
