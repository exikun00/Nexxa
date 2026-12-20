package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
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
// and normalized substring matching on file names / note titles, with exact SQL counting,
// full-set sorting, and pagination (no hidden candidate caps or silent truncation).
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
	trimmedTag := strings.TrimSpace(filter.Tag)
	normTag := textnorm.Normalize(trimmedTag)
	if trimmedTag != "" {
		includeFiles = false
		if normTag == "" {
			return []SearchResultItem{}, 0, nil
		}
	}
	if filter.OnlyPlainText != nil && *filter.OnlyPlainText {
		includeNotes = false
	}
	if !includeFiles && !includeNotes {
		return []SearchResultItem{}, 0, nil
	}

	if filter.Offset < 0 {
		filter.Offset = 0
	}

	trimmedQ := strings.TrimSpace(filter.Query)
	if trimmedQ == "" {
		return r.browseFiltered(ctx, ownerID, includeFiles, includeNotes, dateCol, normTag, filter)
	}

	ftsQuery := textnorm.BuildFTSQuery(trimmedQ)
	normQ := textnorm.Normalize(trimmedQ)
	if ftsQuery == "" && normQ == "" {
		return []SearchResultItem{}, 0, nil
	}

	return r.searchWithQuery(ctx, ownerID, ftsQuery, normQ, includeFiles, includeNotes, dateCol, normTag, filter)
}

func (r *SearchRepository) searchWithQuery(
	ctx context.Context,
	ownerID, ftsQuery, normQ string,
	includeFiles, includeNotes bool,
	dateCol, normTag string,
	filter SearchFilter,
) ([]SearchResultItem, int, error) {
	tx, err := r.db.Reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, fmt.Errorf("begin search tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		tagPred string
		tagArg  any
	)
	if normTag != "" && includeNotes {
		var ok bool
		tagPred, tagArg, ok, err = buildNormalizedTagPredicate(ctx, tx, ownerID, "n", normTag)
		if err != nil {
			return nil, 0, err
		}
		if !ok {
			return []SearchResultItem{}, 0, nil
		}
	}

	likePattern := ""
	if normQ != "" {
		likePattern = "%" + escapeLike(normQ) + "%"
	}

	ftsTypeCond := ""
	if includeFiles && !includeNotes {
		ftsTypeCond = " AND entity_type = 'file'"
	} else if !includeFiles && includeNotes {
		ftsTypeCond = " AND entity_type = 'note'"
	}

	// 1. Exact count query over deduplicated (entity_type, entity_id) matches without computing snippets or bm25.
	var (
		countCTEs     []string
		countArgs     []any
		countBranches []string
	)
	if ftsQuery != "" {
		countCTEs = append(countCTEs, `
			fts_keys AS MATERIALIZED (
				SELECT entity_id, entity_type
				FROM search_index
				WHERE search_index MATCH ?`+ftsTypeCond+`
			)`)
		countArgs = append(countArgs, ftsQuery)

		if includeFiles {
			fileWhere, fileArgs := buildSearchFileWhere(ownerID, dateCol, filter, nil, nil)
			countBranches = append(countBranches, `
				SELECT 'file' AS entity_type, f.id AS entity_id
				FROM fts_keys m
				JOIN files f ON m.entity_type = 'file' AND f.id = m.entity_id
				WHERE `+fileWhere)
			countArgs = append(countArgs, fileArgs...)
		}
		if includeNotes {
			noteWhere, noteArgs := buildSearchNoteWhere(ownerID, dateCol, tagPred, tagArg, filter, nil, nil)
			countBranches = append(countBranches, `
				SELECT 'note' AS entity_type, n.id AS entity_id
				FROM fts_keys m
				JOIN notes n ON m.entity_type = 'note' AND n.id = m.entity_id
				WHERE `+noteWhere)
			countArgs = append(countArgs, noteArgs...)
		}
	}
	if normQ != "" {
		if includeFiles {
			fileWhere, fileArgs := buildSearchFileWhere(ownerID, dateCol, filter, []string{`f.name_normalized LIKE ? ESCAPE '\'`}, []any{likePattern})
			countBranches = append(countBranches, `
				SELECT 'file' AS entity_type, f.id AS entity_id
				FROM files f
				WHERE `+fileWhere)
			countArgs = append(countArgs, fileArgs...)
		}
		if includeNotes {
			noteWhere, noteArgs := buildSearchNoteWhere(ownerID, dateCol, tagPred, tagArg, filter, []string{`n.title_normalized LIKE ? ESCAPE '\'`}, []any{likePattern})
			countBranches = append(countBranches, `
				SELECT 'note' AS entity_type, n.id AS entity_id
				FROM notes n
				WHERE `+noteWhere)
			countArgs = append(countArgs, noteArgs...)
		}
	}

	var countSQL strings.Builder
	if len(countCTEs) > 0 {
		countSQL.WriteString("WITH ")
		countSQL.WriteString(strings.Join(countCTEs, ",\n"))
		countSQL.WriteString("\n")
	}
	countSQL.WriteString("SELECT COUNT(*) FROM (\n")
	countSQL.WriteString(strings.Join(countBranches, "\nUNION\n"))
	countSQL.WriteString("\n) AS matched_keys")

	var total int
	if err := tx.QueryRowContext(ctx, countSQL.String(), countArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count search results: %w", err)
	}
	if total == 0 || filter.Offset >= total {
		return []SearchResultItem{}, total, nil
	}

	// 2. Unified CTE combining FTS5 hits (priority 1, bm25 + snippets) and normalized substring
	//    hits (priority 2), deduplicated per (entity_type, entity_id), sorted across the full
	//    result set before applying LIMIT/OFFSET.
	var (
		dataCTEs     []string
		dataArgs     []any
		dataBranches []string
	)
	if ftsQuery != "" {
		dataCTEs = append(dataCTEs, `
			fts_raw AS MATERIALIZED (
				SELECT
					entity_id,
					entity_type,
					bm25(search_index, 0.0, 0.0, 10.0, 1.0, 3.0) AS rank,
					snippet(search_index, 2, '[[MATCH]]', '[[/MATCH]]', '…', 12) AS title_snippet,
					snippet(search_index, 3, '[[MATCH]]', '[[/MATCH]]', '…', 18) AS body_snippet
				FROM search_index
				WHERE search_index MATCH ?`+ftsTypeCond+`
			)`)
		dataArgs = append(dataArgs, ftsQuery)

		if includeFiles {
			fileWhere, fileArgs := buildSearchFileWhere(ownerID, dateCol, filter, nil, nil)
			dataBranches = append(dataBranches, `
				SELECT
					f.id            AS entity_id,
					'file'          AS entity_type,
					m.rank          AS rank,
					m.title_snippet AS title_snippet,
					m.body_snippet  AS body_snippet,
					f.name          AS title,
					f.created_at    AS created_at,
					f.updated_at    AS updated_at,
					f.folder_id     AS folder_id,
					f.mime_type     AS mime_type,
					f.size_bytes    AS size_bytes,
					f.is_plain_text AS is_plain_text,
					NULL            AS is_pinned,
					NULL            AS tags_json,
					1               AS source_priority
				FROM fts_raw m
				JOIN files f ON m.entity_type = 'file' AND f.id = m.entity_id
				WHERE `+fileWhere)
			dataArgs = append(dataArgs, fileArgs...)
		}
		if includeNotes {
			noteWhere, noteArgs := buildSearchNoteWhere(ownerID, dateCol, tagPred, tagArg, filter, nil, nil)
			// Never select notes.content in search queries.
			dataBranches = append(dataBranches, `
				SELECT
					n.id            AS entity_id,
					'note'          AS entity_type,
					m.rank          AS rank,
					m.title_snippet AS title_snippet,
					m.body_snippet  AS body_snippet,
					n.title         AS title,
					n.created_at    AS created_at,
					n.updated_at    AS updated_at,
					NULL            AS folder_id,
					NULL            AS mime_type,
					NULL            AS size_bytes,
					NULL            AS is_plain_text,
					n.is_pinned     AS is_pinned,
					n.tags_json     AS tags_json,
					1               AS source_priority
				FROM fts_raw m
				JOIN notes n ON m.entity_type = 'note' AND n.id = m.entity_id
				WHERE `+noteWhere)
			dataArgs = append(dataArgs, noteArgs...)
		}
	}
	if normQ != "" {
		if includeFiles {
			fileWhere, fileArgs := buildSearchFileWhere(ownerID, dateCol, filter, []string{`f.name_normalized LIKE ? ESCAPE '\'`}, []any{likePattern})
			dataBranches = append(dataBranches, `
				SELECT
					f.id            AS entity_id,
					'file'          AS entity_type,
					-0.5            AS rank,
					NULL            AS title_snippet,
					NULL            AS body_snippet,
					f.name          AS title,
					f.created_at    AS created_at,
					f.updated_at    AS updated_at,
					f.folder_id     AS folder_id,
					f.mime_type     AS mime_type,
					f.size_bytes    AS size_bytes,
					f.is_plain_text AS is_plain_text,
					NULL            AS is_pinned,
					NULL            AS tags_json,
					2               AS source_priority
				FROM files f
				WHERE `+fileWhere)
			dataArgs = append(dataArgs, fileArgs...)
		}
		if includeNotes {
			noteWhere, noteArgs := buildSearchNoteWhere(ownerID, dateCol, tagPred, tagArg, filter, []string{`n.title_normalized LIKE ? ESCAPE '\'`}, []any{likePattern})
			// Never select notes.content in search queries.
			dataBranches = append(dataBranches, `
				SELECT
					n.id            AS entity_id,
					'note'          AS entity_type,
					-0.5            AS rank,
					NULL            AS title_snippet,
					NULL            AS body_snippet,
					n.title         AS title,
					n.created_at    AS created_at,
					n.updated_at    AS updated_at,
					NULL            AS folder_id,
					NULL            AS mime_type,
					NULL            AS size_bytes,
					NULL            AS is_plain_text,
					n.is_pinned     AS is_pinned,
					n.tags_json     AS tags_json,
					2               AS source_priority
				FROM notes n
				WHERE `+noteWhere)
			dataArgs = append(dataArgs, noteArgs...)
		}
	}

	dataCTEs = append(dataCTEs,
		`candidates AS (`+strings.Join(dataBranches, "\nUNION ALL\n")+`)`,
		`deduped AS (
			SELECT
				*,
				ROW_NUMBER() OVER (
					PARTITION BY entity_type, entity_id
					ORDER BY source_priority ASC, rank ASC
				) AS rn
			FROM candidates
		)`,
	)

	dataSQL := "WITH " + strings.Join(dataCTEs, ",\n") + `
		SELECT
			entity_id, entity_type, rank, title_snippet, body_snippet,
			title, created_at, updated_at, folder_id, mime_type,
			size_bytes, is_plain_text, is_pinned, tags_json, source_priority
		FROM deduped
		WHERE rn = 1
		ORDER BY ` + searchQueryOrderBySQL(filter.Sort)

	dataSQL, dataArgs = appendLimitOffset(dataSQL, dataArgs, filter.Limit, filter.Offset)

	rows, err := tx.QueryContext(ctx, dataSQL, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("execute unified search: %w", err)
	}
	defer rows.Close()

	items := make([]SearchResultItem, 0)
	for rows.Next() {
		item, sourcePriority, err := scanSearchRow(rows)
		if err != nil {
			return nil, 0, err
		}
		if sourcePriority == 2 && normQ != "" {
			snippet := highlightAccentInsensitive(item.Title, normQ)
			item.TitleSnippet = &snippet
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *SearchRepository) browseFiltered(
	ctx context.Context,
	ownerID string,
	includeFiles, includeNotes bool,
	dateCol, normTag string,
	filter SearchFilter,
) ([]SearchResultItem, int, error) {
	tx, err := r.db.Reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, fmt.Errorf("begin browse search tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		tagPred string
		tagArg  any
	)
	if normTag != "" && includeNotes {
		var ok bool
		tagPred, tagArg, ok, err = buildNormalizedTagPredicate(ctx, tx, ownerID, "n", normTag)
		if err != nil {
			return nil, 0, err
		}
		if !ok {
			return []SearchResultItem{}, 0, nil
		}
	}

	var (
		countBranches []string
		countArgs     []any
		dataBranches  []string
		dataArgs      []any
	)

	if includeFiles {
		fileWhere, fileArgs := buildSearchFileWhere(ownerID, dateCol, filter, nil, nil)
		countBranches = append(countBranches, `SELECT f.id FROM files f WHERE `+fileWhere)
		countArgs = append(countArgs, fileArgs...)

		dataBranches = append(dataBranches, `
			SELECT
				f.id            AS entity_id,
				'file'          AS entity_type,
				0.0             AS rank,
				NULL            AS title_snippet,
				NULL            AS body_snippet,
				f.name          AS title,
				f.created_at    AS created_at,
				f.updated_at    AS updated_at,
				f.folder_id     AS folder_id,
				f.mime_type     AS mime_type,
				f.size_bytes    AS size_bytes,
				f.is_plain_text AS is_plain_text,
				NULL            AS is_pinned,
				NULL            AS tags_json,
				0               AS source_priority
			FROM files f
			WHERE `+fileWhere)
		dataArgs = append(dataArgs, fileArgs...)
	}

	if includeNotes {
		noteWhere, noteArgs := buildSearchNoteWhere(ownerID, dateCol, tagPred, tagArg, filter, nil, nil)
		countBranches = append(countBranches, `SELECT n.id FROM notes n WHERE `+noteWhere)
		countArgs = append(countArgs, noteArgs...)

		// Never select notes.content in browse/search queries.
		dataBranches = append(dataBranches, `
			SELECT
				n.id            AS entity_id,
				'note'          AS entity_type,
				0.0             AS rank,
				NULL            AS title_snippet,
				NULL            AS body_snippet,
				n.title         AS title,
				n.created_at    AS created_at,
				n.updated_at    AS updated_at,
				NULL            AS folder_id,
				NULL            AS mime_type,
				NULL            AS size_bytes,
				NULL            AS is_plain_text,
				n.is_pinned     AS is_pinned,
				n.tags_json     AS tags_json,
				0               AS source_priority
			FROM notes n
			WHERE `+noteWhere)
		dataArgs = append(dataArgs, noteArgs...)
	}

	var total int
	countSQL := `SELECT COUNT(*) FROM (` + strings.Join(countBranches, "\nUNION ALL\n") + `) AS browse_rows`
	if err := tx.QueryRowContext(ctx, countSQL, countArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count browse results: %w", err)
	}
	if total == 0 || filter.Offset >= total {
		return []SearchResultItem{}, total, nil
	}

	dataSQL := `SELECT
		entity_id, entity_type, rank, title_snippet, body_snippet,
		title, created_at, updated_at, folder_id, mime_type,
		size_bytes, is_plain_text, is_pinned, tags_json, source_priority
	FROM (` + strings.Join(dataBranches, "\nUNION ALL\n") + `) AS browse_rows
	ORDER BY ` + browseOrderBySQL(filter.Sort)

	dataSQL, dataArgs = appendLimitOffset(dataSQL, dataArgs, filter.Limit, filter.Offset)

	rows, err := tx.QueryContext(ctx, dataSQL, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("query browse results: %w", err)
	}
	defer rows.Close()

	items := make([]SearchResultItem, 0)
	for rows.Next() {
		item, _, err := scanSearchRow(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func buildSearchFileWhere(ownerID, dateCol string, filter SearchFilter, extraConds []string, extraArgs []any) (string, []any) {
	where := []string{"f.owner_id = ?", "f.deleted_at IS NULL"}
	args := []any{ownerID}
	where = append(where, extraConds...)
	args = append(args, extraArgs...)

	if filter.OnlyPlainText != nil {
		if *filter.OnlyPlainText {
			where = append(where, "f.is_plain_text = 1")
		} else {
			where = append(where, "f.is_plain_text = 0")
		}
	}
	if filter.DateFrom != nil {
		where = append(where, "f."+dateCol+" >= ?")
		args = append(args, domain.FormatTime(*filter.DateFrom))
	}
	if filter.DateTo != nil {
		where = append(where, "f."+dateCol+" <= ?")
		args = append(args, domain.FormatTime(*filter.DateTo))
	}
	return strings.Join(where, " AND "), args
}

func buildSearchNoteWhere(ownerID, dateCol, tagPred string, tagArg any, filter SearchFilter, extraConds []string, extraArgs []any) (string, []any) {
	where := []string{"n.owner_id = ?", "n.deleted_at IS NULL"}
	args := []any{ownerID}
	where = append(where, extraConds...)
	args = append(args, extraArgs...)

	if tagPred != "" {
		where = append(where, tagPred)
		args = append(args, tagArg)
	}
	if filter.DateFrom != nil {
		where = append(where, "n."+dateCol+" >= ?")
		args = append(args, domain.FormatTime(*filter.DateFrom))
	}
	if filter.DateTo != nil {
		where = append(where, "n."+dateCol+" <= ?")
		args = append(args, domain.FormatTime(*filter.DateTo))
	}
	return strings.Join(where, " AND "), args
}

func searchQueryOrderBySQL(sortBy string) string {
	switch sortBy {
	case "created_desc":
		return "created_at DESC, entity_id ASC, entity_type ASC"
	case "updated_desc":
		return "updated_at DESC, entity_id ASC, entity_type ASC"
	default: // relevance (BM25: more negative = higher relevance in SQLite FTS5)
		return "rank ASC, updated_at DESC, entity_id ASC, entity_type ASC"
	}
}

func browseOrderBySQL(sortBy string) string {
	if sortBy == "created_desc" {
		return "created_at DESC, entity_id ASC, entity_type ASC"
	}
	return "updated_at DESC, entity_id ASC, entity_type ASC"
}

func appendLimitOffset(query string, args []any, limit, offset int) (string, []any) {
	if limit > 0 {
		return query + ` LIMIT ? OFFSET ?`, append(args, limit, offset)
	}
	if offset > 0 {
		return query + ` LIMIT -1 OFFSET ?`, append(args, offset)
	}
	return query, args
}

func scanSearchRow(rows *sql.Rows) (SearchResultItem, int, error) {
	var (
		item           SearchResultItem
		titleSnippet   sql.NullString
		bodySnippet    sql.NullString
		createdStr     string
		updatedStr     string
		folderID       sql.NullString
		mimeType       sql.NullString
		sizeBytes      sql.NullInt64
		isPlain        sql.NullInt64
		isPinned       sql.NullInt64
		tagsJSON       sql.NullString
		sourcePriority int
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
		&sourcePriority,
	); err != nil {
		return SearchResultItem{}, 0, err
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
		if err := json.Unmarshal([]byte(tagsJSON.String), &item.Tags); err != nil {
			return SearchResultItem{}, 0, fmt.Errorf("unmarshal search result tags_json: %w", err)
		}
	}
	if item.Tags == nil {
		item.Tags = []string{}
	}

	var err error
	if item.CreatedAt, err = parseDBTime(createdStr); err != nil {
		return SearchResultItem{}, 0, err
	}
	if item.UpdatedAt, err = parseDBTime(updatedStr); err != nil {
		return SearchResultItem{}, 0, err
	}
	return item, sourcePriority, nil
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// highlightAccentInsensitive wraps the first accent/case-insensitive match of normNeedle inside original
// with [[MATCH]]...[[/MATCH]], collapsing consecutive whitespace consistently with textnorm.Normalize.
func highlightAccentInsensitive(original, normNeedle string) string {
	if normNeedle == "" {
		return original
	}
	origRunes := []rune(original)
	// Map each normalized rune back to its [start, end) span in origRunes.
	var (
		normRunes  []rune
		runeStart  []int
		runeEnd    []int
		inSpace    bool
		spaceStart int
		spaceEnd   int
	)
	for idx, r := range origRunes {
		if unicode.IsSpace(r) {
			if len(normRunes) > 0 {
				if !inSpace {
					inSpace = true
					spaceStart = idx
				}
				spaceEnd = idx + 1
			}
			continue
		}
		decomp := norm.NFD.String(string(r))
		emitted := false
		for _, dr := range decomp {
			if unicode.Is(unicode.Mn, dr) {
				continue
			}
			if inSpace {
				normRunes = append(normRunes, ' ')
				runeStart = append(runeStart, spaceStart)
				runeEnd = append(runeEnd, spaceEnd)
				inSpace = false
			}
			normRunes = append(normRunes, unicode.ToLower(dr))
			runeStart = append(runeStart, idx)
			runeEnd = append(runeEnd, idx+1)
			emitted = true
		}
		if !emitted && !inSpace && len(runeEnd) > 0 && runeEnd[len(runeEnd)-1] == idx {
			// Attach standalone combining mark (NFD input) to the preceding base character.
			runeEnd[len(runeEnd)-1] = idx + 1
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
			startOrig := runeStart[i]
			endOrig := runeEnd[i+len(needleRunes)-1]
			return string(origRunes[:startOrig]) + "[[MATCH]]" + string(origRunes[startOrig:endOrig]) + "[[/MATCH]]" + string(origRunes[endOrig:])
		}
	}
	return original
}
