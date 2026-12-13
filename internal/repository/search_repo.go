package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/textnorm"
)

// SearchFilter specifies query parameters for GET /api/v1/search.
type SearchFilter struct {
	Query         string
	Scope         string // "all" | "files" | "notes"
	OnlyPlainText *bool
	Tag           string
	DateField     string // "updated_at" | "created_at"
	DateFrom      *time.Time
	DateTo        *time.Time
	Sort          string // "relevance" | "updated_desc" | "created_desc"
	Limit         int
	Offset        int
}

// SearchResultItem matches the SearchResultItem schema in docs/openapi.yaml.
type SearchResultItem struct {
	EntityID     string    `json:"entity_id"`
	EntityType   string    `json:"entity_type"` // "file" | "note"
	Title        string    `json:"title"`
	TitleSnippet *string   `json:"title_snippet"`
	BodySnippet  *string   `json:"body_snippet"`
	FolderID     *string   `json:"folder_id"`
	MimeType     *string   `json:"mime_type"`
	SizeBytes    *int64    `json:"size_bytes"`
	IsPlainText  *bool     `json:"is_plain_text"`
	IsPinned     *bool     `json:"is_pinned"`
	Tags         []string  `json:"tags"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`

	rank float64 // internal BM25 score (lower = more relevant)
}

// SearchRepository executes unified accent-insensitive FTS5 + normalized substring search
// across active files (names + plain-text bodies) and Markdown notes.
type SearchRepository struct {
	db *database.DB
}

// NewSearchRepository creates a SearchRepository.
func NewSearchRepository(db *database.DB) *SearchRepository {
	return &SearchRepository{db: db}
}

// Search executes a global search combining FTS5 full-text matching (unicode61 remove_diacritics 2)
// and normalized substring matching on file names / note titles, with date & scope filtering.
func (r *SearchRepository) Search(ctx context.Context, ownerID string, filter SearchFilter) ([]SearchResultItem, int, error) {
	scope := filter.Scope
	if scope == "" {
		scope = "all"
	}
	dateCol := "updated_at"
	if filter.DateField == "created_at" {
		dateCol = "created_at"
	}

	includeFiles := scope == "all" || scope == "files"
	includeNotes := scope == "all" || scope == "notes"

	// Tag filter only applies to notes; only_plain_text=true narrows to plain-text files.
	if filter.Tag != "" {
		includeFiles = false
	}
	if filter.OnlyPlainText != nil && *filter.OnlyPlainText {
		includeNotes = false
	}

	trimmedQ := strings.TrimSpace(filter.Query)
	if trimmedQ == "" {
		return r.browseFiltered(ctx, ownerID, includeFiles, includeNotes, dateCol, filter)
	}

	ftsQuery := textnorm.BuildFTSQuery(trimmedQ)
	normQ := textnorm.Normalize(trimmedQ)
	if ftsQuery == "" && normQ == "" {
		return []SearchResultItem{}, 0, nil
	}

	merged := make(map[string]SearchResultItem)

	// 1. Primary FTS5 search (title, body, tags) with BM25 relevance and safe [[MATCH]] snippets.
	if ftsQuery != "" {
		ftsItems, err := r.queryFTS(ctx, ownerID, ftsQuery, includeFiles, includeNotes, dateCol, filter)
		if err != nil {
			return nil, 0, err
		}
		for _, item := range ftsItems {
			merged[item.EntityType+":"+item.EntityID] = item
		}
	}

	// 2. Complement with normalized substring matching on compound filenames/titles
	//    (e.g. "reporte_Ángel_2026.pdf" matched by "angel").
	if normQ != "" {
		subItems, err := r.queryNormalizedSubstrings(ctx, ownerID, normQ, includeFiles, includeNotes, dateCol, filter)
		if err != nil {
			return nil, 0, err
		}
		for _, item := range subItems {
			key := item.EntityType + ":" + item.EntityID
			if _, exists := merged[key]; !exists {
				merged[key] = item
			}
		}
	}

	all := make([]SearchResultItem, 0, len(merged))
	for _, item := range merged {
		all = append(all, item)
	}

	sortSearchResults(all, filter.Sort)

	total := len(all)
	if filter.Offset >= total {
		return []SearchResultItem{}, total, nil
	}
	end := total
	if filter.Limit > 0 && filter.Offset+filter.Limit < end {
		end = filter.Offset + filter.Limit
	}
	return all[filter.Offset:end], total, nil
}

func (r *SearchRepository) queryFTS(
	ctx context.Context,
	ownerID, ftsQuery string,
	includeFiles, includeNotes bool,
	dateCol string,
	filter SearchFilter,
) ([]SearchResultItem, error) {
	if !includeFiles && !includeNotes {
		return nil, nil
	}

	normTag := textnorm.Normalize(filter.Tag)
	var (
		where []string
		args  []any
	)
	args = append(args, ftsQuery, ownerID, ownerID)

	// At least one joined active entity must exist.
	var typeConds []string
	if includeFiles {
		fileCond := "f.id IS NOT NULL"
		if filter.OnlyPlainText != nil {
			if *filter.OnlyPlainText {
				fileCond += " AND f.is_plain_text = 1"
			} else {
				fileCond += " AND f.is_plain_text = 0"
			}
		}
		typeConds = append(typeConds, "("+fileCond+")")
	}
	if includeNotes {
		typeConds = append(typeConds, "(n.id IS NOT NULL)")
	}
	where = append(where, "("+strings.Join(typeConds, " OR ")+")")

	dateExpr := "COALESCE(f." + dateCol + ", n." + dateCol + ")"
	if filter.DateFrom != nil {
		where = append(where, dateExpr+" >= ?")
		args = append(args, domain.FormatTime(*filter.DateFrom))
	}
	if filter.DateTo != nil {
		where = append(where, dateExpr+" <= ?")
		args = append(args, domain.FormatTime(*filter.DateTo))
	}

	sqlLimit := searchCandidateLimit(filter, normTag != "")
	args = append(args, sqlLimit)

	query := `
		WITH fts_matches AS (
			SELECT
				entity_id,
				entity_type,
				bm25(search_index, 0.0, 0.0, 10.0, 1.0, 3.0) AS rank,
				snippet(search_index, 2, '[[MATCH]]', '[[/MATCH]]', '…', 12) AS title_snippet,
				snippet(search_index, 3, '[[MATCH]]', '[[/MATCH]]', '…', 18) AS body_snippet
			FROM search_index
			WHERE search_index MATCH ?
		)
		SELECT
			m.entity_id,
			m.entity_type,
			m.rank,
			m.title_snippet,
			m.body_snippet,
			COALESCE(f.name, n.title)             AS title,
			COALESCE(f.created_at, n.created_at)  AS created_at,
			COALESCE(f.updated_at, n.updated_at)  AS updated_at,
			f.folder_id,
			f.mime_type,
			f.size_bytes,
			f.is_plain_text,
			n.is_pinned,
			n.tags_json
		FROM fts_matches m
		LEFT JOIN files f ON m.entity_type = 'file' AND f.id = m.entity_id AND f.owner_id = ? AND f.deleted_at IS NULL
		LEFT JOIN notes n ON m.entity_type = 'note' AND n.id = m.entity_id AND n.owner_id = ? AND n.deleted_at IS NULL
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY m.rank ASC, updated_at DESC
		LIMIT ?`

	rows, err := r.db.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("execute fts5 search: %w", err)
	}
	defer rows.Close()

	var items []SearchResultItem
	for rows.Next() {
		item, err := scanSearchRow(rows)
		if err != nil {
			return nil, err
		}
		if normTag != "" && !matchesNormalizedTag(item.Tags, normTag) {
			continue
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *SearchRepository) queryNormalizedSubstrings(
	ctx context.Context,
	ownerID, normQ string,
	includeFiles, includeNotes bool,
	dateCol string,
	filter SearchFilter,
) ([]SearchResultItem, error) {
	likePattern := "%" + escapeLike(normQ) + "%"
	normTag := textnorm.Normalize(filter.Tag)
	orderCol := searchOrderColumn(filter.Sort)
	sqlLimit := searchCandidateLimit(filter, normTag != "")
	var items []SearchResultItem

	if includeFiles {
		where := []string{"owner_id = ?", "deleted_at IS NULL", `name_normalized LIKE ? ESCAPE '\'`}
		args := []any{ownerID, likePattern}

		if filter.OnlyPlainText != nil {
			if *filter.OnlyPlainText {
				where = append(where, "is_plain_text = 1")
			} else {
				where = append(where, "is_plain_text = 0")
			}
		}
		if filter.DateFrom != nil {
			where = append(where, dateCol+" >= ?")
			args = append(args, domain.FormatTime(*filter.DateFrom))
		}
		if filter.DateTo != nil {
			where = append(where, dateCol+" <= ?")
			args = append(args, domain.FormatTime(*filter.DateTo))
		}
		args = append(args, sqlLimit)

		rows, err := r.db.Reader().QueryContext(
			ctx,
			`SELECT id, folder_id, name, mime_type, size_bytes, is_plain_text, created_at, updated_at
			 FROM files WHERE `+strings.Join(where, " AND ")+` ORDER BY `+orderCol+` DESC, id ASC LIMIT ?`,
			args...,
		)
		if err != nil {
			return nil, fmt.Errorf("substring search files: %w", err)
		}
		for rows.Next() {
			var (
				id, name, mimeType, createdStr, updatedStr string
				folderID                                   sql.NullString
				sizeBytes                                  int64
				isPlain                                    int
			)
			if err := rows.Scan(&id, &folderID, &name, &mimeType, &sizeBytes, &isPlain, &createdStr, &updatedStr); err != nil {
				rows.Close()
				return nil, err
			}
			createdAt, err := parseDBTime(createdStr)
			if err != nil {
				rows.Close()
				return nil, err
			}
			updatedAt, err := parseDBTime(updatedStr)
			if err != nil {
				rows.Close()
				return nil, err
			}
			plainBool := isPlain == 1
			sz := sizeBytes
			mt := mimeType
			var fid *string
			if folderID.Valid {
				s := folderID.String
				fid = &s
			}
			snippet := highlightAccentInsensitive(name, normQ)
			items = append(items, SearchResultItem{
				EntityID:     id,
				EntityType:   "file",
				Title:        name,
				TitleSnippet: &snippet,
				FolderID:     fid,
				MimeType:     &mt,
				SizeBytes:    &sz,
				IsPlainText:  &plainBool,
				Tags:         []string{},
				CreatedAt:    createdAt,
				UpdatedAt:    updatedAt,
				rank:         -0.5, // slightly lower priority than direct FTS5 hits if both exist
			})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	if includeNotes {
		where := []string{"owner_id = ?", "deleted_at IS NULL", `title_normalized LIKE ? ESCAPE '\'`}
		args := []any{ownerID, likePattern}

		if filter.DateFrom != nil {
			where = append(where, dateCol+" >= ?")
			args = append(args, domain.FormatTime(*filter.DateFrom))
		}
		if filter.DateTo != nil {
			where = append(where, dateCol+" <= ?")
			args = append(args, domain.FormatTime(*filter.DateTo))
		}
		args = append(args, sqlLimit)

		rows, err := r.db.Reader().QueryContext(
			ctx,
			`SELECT id, title, is_pinned, tags_json, created_at, updated_at
			 FROM notes WHERE `+strings.Join(where, " AND ")+` ORDER BY `+orderCol+` DESC, id ASC LIMIT ?`,
			args...,
		)
		if err != nil {
			return nil, fmt.Errorf("substring search notes: %w", err)
		}
		for rows.Next() {
			var (
				id, title, tagsJSON, createdStr, updatedStr string
				isPinned                                    int
			)
			if err := rows.Scan(&id, &title, &isPinned, &tagsJSON, &createdStr, &updatedStr); err != nil {
				rows.Close()
				return nil, err
			}
			createdAt, err := parseDBTime(createdStr)
			if err != nil {
				rows.Close()
				return nil, err
			}
			updatedAt, err := parseDBTime(updatedStr)
			if err != nil {
				rows.Close()
				return nil, err
			}
			pinnedBool := isPinned == 1
			var tags []string
			_ = json.Unmarshal([]byte(tagsJSON), &tags)
			if tags == nil {
				tags = []string{}
			}
			if normTag != "" && !matchesNormalizedTag(tags, normTag) {
				continue
			}
			snippet := highlightAccentInsensitive(title, normQ)
			items = append(items, SearchResultItem{
				EntityID:     id,
				EntityType:   "note",
				Title:        title,
				TitleSnippet: &snippet,
				IsPinned:     &pinnedBool,
				Tags:         tags,
				CreatedAt:    createdAt,
				UpdatedAt:    updatedAt,
				rank:         -0.5,
			})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	return items, nil
}

func (r *SearchRepository) browseFiltered(
	ctx context.Context,
	ownerID string,
	includeFiles, includeNotes bool,
	dateCol string,
	filter SearchFilter,
) ([]SearchResultItem, int, error) {
	normTag := textnorm.Normalize(filter.Tag)
	sortMode := filter.Sort
	if sortMode == "" || sortMode == "relevance" {
		sortMode = "updated_desc"
	}
	orderCol := searchOrderColumn(sortMode)

	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	fetchLimit := filter.Offset + limit
	if normTag != "" {
		fetchLimit = maxSearchCandidateRows
	} else if fetchLimit > maxSearchCandidateRows {
		fetchLimit = maxSearchCandidateRows
	}

	all := make([]SearchResultItem, 0)
	exactTotal := 0

	if includeFiles {
		where := []string{"owner_id = ?", "deleted_at IS NULL"}
		args := []any{ownerID}
		if filter.OnlyPlainText != nil {
			if *filter.OnlyPlainText {
				where = append(where, "is_plain_text = 1")
			} else {
				where = append(where, "is_plain_text = 0")
			}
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

		var fileCount int
		if err := r.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM files WHERE `+whereSQL, args...).Scan(&fileCount); err != nil {
			return nil, 0, err
		}
		exactTotal += fileCount

		qArgs := append(append([]any(nil), args...), fetchLimit)
		rows, err := r.db.Reader().QueryContext(
			ctx,
			`SELECT id, folder_id, name, mime_type, size_bytes, is_plain_text, created_at, updated_at
			 FROM files WHERE `+whereSQL+` ORDER BY `+orderCol+` DESC, id ASC LIMIT ?`,
			qArgs...,
		)
		if err != nil {
			return nil, 0, err
		}
		for rows.Next() {
			var (
				id, name, mimeType, createdStr, updatedStr string
				folderID                                   sql.NullString
				sizeBytes                                  int64
				isPlain                                    int
			)
			if err := rows.Scan(&id, &folderID, &name, &mimeType, &sizeBytes, &isPlain, &createdStr, &updatedStr); err != nil {
				rows.Close()
				return nil, 0, err
			}
			createdAt, err := parseDBTime(createdStr)
			if err != nil {
				rows.Close()
				return nil, 0, err
			}
			updatedAt, err := parseDBTime(updatedStr)
			if err != nil {
				rows.Close()
				return nil, 0, err
			}
			plainBool := isPlain == 1
			sz := sizeBytes
			mt := mimeType
			var fid *string
			if folderID.Valid {
				s := folderID.String
				fid = &s
			}
			all = append(all, SearchResultItem{
				EntityID:    id,
				EntityType:  "file",
				Title:       name,
				FolderID:    fid,
				MimeType:    &mt,
				SizeBytes:   &sz,
				IsPlainText: &plainBool,
				Tags:        []string{},
				CreatedAt:   createdAt,
				UpdatedAt:   updatedAt,
			})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, 0, err
		}
	}

	if includeNotes {
		where := []string{"owner_id = ?", "deleted_at IS NULL"}
		args := []any{ownerID}
		if filter.DateFrom != nil {
			where = append(where, dateCol+" >= ?")
			args = append(args, domain.FormatTime(*filter.DateFrom))
		}
		if filter.DateTo != nil {
			where = append(where, dateCol+" <= ?")
			args = append(args, domain.FormatTime(*filter.DateTo))
		}
		whereSQL := strings.Join(where, " AND ")

		if normTag == "" {
			var noteCount int
			if err := r.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM notes WHERE `+whereSQL, args...).Scan(&noteCount); err != nil {
				return nil, 0, err
			}
			exactTotal += noteCount
		}

		qArgs := append(append([]any(nil), args...), fetchLimit)
		rows, err := r.db.Reader().QueryContext(
			ctx,
			`SELECT id, title, is_pinned, tags_json, created_at, updated_at
			 FROM notes WHERE `+whereSQL+` ORDER BY `+orderCol+` DESC, id ASC LIMIT ?`,
			qArgs...,
		)
		if err != nil {
			return nil, 0, err
		}
		for rows.Next() {
			var (
				id, title, tagsJSON, createdStr, updatedStr string
				isPinned                                    int
			)
			if err := rows.Scan(&id, &title, &isPinned, &tagsJSON, &createdStr, &updatedStr); err != nil {
				rows.Close()
				return nil, 0, err
			}
			createdAt, err := parseDBTime(createdStr)
			if err != nil {
				rows.Close()
				return nil, 0, err
			}
			updatedAt, err := parseDBTime(updatedStr)
			if err != nil {
				rows.Close()
				return nil, 0, err
			}
			pinnedBool := isPinned == 1
			var tags []string
			_ = json.Unmarshal([]byte(tagsJSON), &tags)
			if tags == nil {
				tags = []string{}
			}
			if normTag != "" && !matchesNormalizedTag(tags, normTag) {
				continue
			}
			all = append(all, SearchResultItem{
				EntityID:   id,
				EntityType: "note",
				Title:      title,
				IsPinned:   &pinnedBool,
				Tags:       tags,
				CreatedAt:  createdAt,
				UpdatedAt:  updatedAt,
			})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, 0, err
		}
	}

	sortSearchResults(all, sortMode)

	total := exactTotal
	if normTag != "" {
		total = len(all)
	}
	if filter.Offset >= len(all) {
		return []SearchResultItem{}, total, nil
	}
	end := len(all)
	if filter.Limit > 0 && filter.Offset+filter.Limit < end {
		end = filter.Offset + filter.Limit
	}
	return all[filter.Offset:end], total, nil
}

func scanSearchRow(rows *sql.Rows) (SearchResultItem, error) {
	var (
		item         SearchResultItem
		titleSnippet sql.NullString
		bodySnippet  sql.NullString
		createdStr   string
		updatedStr   string
		folderID     sql.NullString
		mimeType     sql.NullString
		sizeBytes    sql.NullInt64
		isPlain      sql.NullInt64
		isPinned     sql.NullInt64
		tagsJSON     sql.NullString
	)
	if err := rows.Scan(
		&item.EntityID,
		&item.EntityType,
		&item.rank,
		&titleSnippet,
		&bodySnippet,
		&item.Title,
		&createdStr,
		&updatedStr,
		&folderID,
		&mimeType,
		&sizeBytes,
		&isPlain,
		&isPinned,
		&tagsJSON,
	); err != nil {
		return SearchResultItem{}, err
	}

	if titleSnippet.Valid && titleSnippet.String != "" {
		s := titleSnippet.String
		item.TitleSnippet = &s
	}
	if bodySnippet.Valid && bodySnippet.String != "" {
		s := bodySnippet.String
		item.BodySnippet = &s
	}
	if folderID.Valid {
		s := folderID.String
		item.FolderID = &s
	}
	if mimeType.Valid {
		s := mimeType.String
		item.MimeType = &s
	}
	if sizeBytes.Valid {
		v := sizeBytes.Int64
		item.SizeBytes = &v
	}
	if isPlain.Valid {
		b := isPlain.Int64 == 1
		item.IsPlainText = &b
	}
	if isPinned.Valid {
		b := isPinned.Int64 == 1
		item.IsPinned = &b
	}
	if tagsJSON.Valid && tagsJSON.String != "" {
		_ = json.Unmarshal([]byte(tagsJSON.String), &item.Tags)
	}
	if item.Tags == nil {
		item.Tags = []string{}
	}

	var err error
	if item.CreatedAt, err = parseDBTime(createdStr); err != nil {
		return SearchResultItem{}, err
	}
	if item.UpdatedAt, err = parseDBTime(updatedStr); err != nil {
		return SearchResultItem{}, err
	}
	return item, nil
}

func sortSearchResults(items []SearchResultItem, sortBy string) {
	sort.Slice(items, func(i, j int) bool {
		switch sortBy {
		case "created_desc":
			if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
				return items[i].CreatedAt.After(items[j].CreatedAt)
			}
		case "updated_desc":
			if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
				return items[i].UpdatedAt.After(items[j].UpdatedAt)
			}
		default: // relevance (BM25: more negative = higher relevance in SQLite FTS5)
			if items[i].rank != items[j].rank {
				return items[i].rank < items[j].rank
			}
			if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
				return items[i].UpdatedAt.After(items[j].UpdatedAt)
			}
		}
		return items[i].EntityID < items[j].EntityID
	})
}

const maxSearchCandidateRows = 2000

func searchCandidateLimit(filter SearchFilter, hasPostFilter bool) int {
	if hasPostFilter {
		return maxSearchCandidateRows
	}
	need := filter.Offset + filter.Limit
	if filter.Limit <= 0 {
		need = filter.Offset + 50
	}
	if need < 200 {
		need = 200
	}
	if need > maxSearchCandidateRows {
		need = maxSearchCandidateRows
	}
	return need
}

func searchOrderColumn(sortBy string) string {
	if sortBy == "created_desc" {
		return "created_at"
	}
	return "updated_at"
}

func matchesNormalizedTag(tags []string, normTag string) bool {
	if normTag == "" {
		return true
	}
	for _, t := range tags {
		if textnorm.Normalize(t) == normTag {
			return true
		}
	}
	return false
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// highlightAccentInsensitive wraps the first accent/case-insensitive match of normNeedle inside original
// with [[MATCH]]...[[/MATCH]].
func highlightAccentInsensitive(original, normNeedle string) string {
	if normNeedle == "" {
		return original
	}
	origRunes := []rune(original)
	// Map each normalized rune back to its index in origRunes.
	var normRunes []rune
	var runeMap []int
	for idx, r := range origRunes {
		decomp := norm.NFD.String(string(r))
		for _, dr := range decomp {
			if unicode.Is(unicode.Mn, dr) {
				continue
			}
			normRunes = append(normRunes, unicode.ToLower(dr))
			runeMap = append(runeMap, idx)
		}
	}
	needleRunes := []rune(normNeedle)
	if len(needleRunes) == 0 || len(needleRunes) > len(normRunes) {
		return original
	}
	for i := 0; i <= len(normRunes)-len(needleRunes); i++ {
		match := true
		for j := 0; j < len(needleRunes); j++ {
			if normRunes[i+j] != needleRunes[j] {
				match = false
				break
			}
		}
		if match {
			startOrig := runeMap[i]
			endOrig := runeMap[i+len(needleRunes)-1] + 1
			return string(origRunes[:startOrig]) + "[[MATCH]]" + string(origRunes[startOrig:endOrig]) + "[[/MATCH]]" + string(origRunes[endOrig:])
		}
	}
	return original
}
