package service

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/textnorm"
)

func TestSearchAccentInsensitiveReindexTrashAndFilters(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	noteSvc := NewNoteService(repository.NewNoteRepository(env.db))
	searchSvc := NewSearchService(repository.NewSearchRepository(env.db))

	// 1. Binary image with accented name "Foto_Ángel.png"
	pngBytes := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	}
	binImg, err := env.files.UploadFile(ctx, env.ownerID, nil, "Foto_Ángel.png", bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("UploadFile binImg: %v", err)
	}

	// 2. Binary PDF with compound name "reporte_Ángel_2026.pdf" (substring test)
	binPDF, err := env.files.UploadFile(ctx, env.ownerID, nil, "reporte_Ángel_2026.pdf", bytes.NewReader([]byte("%PDF-1.7\nbody")))
	if err != nil {
		t.Fatalf("UploadFile binPDF: %v", err)
	}

	// 3. Plain-text file with uppercase accented body "ÁNGEL" and "canción"
	txtFile, err := env.files.CreateTextFile(ctx, env.ownerID, nil, "acta.txt", "Reunión con ÁNGEL sobre la canción del pingüino")
	if err != nil {
		t.Fatalf("CreateTextFile: %v", err)
	}

	// 4. Note with lowercase accented body "ángel" and plain "Jose"
	noteAccented, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
		Title:   "Notas de José",
		Content: "Hablar con ángel sobre arquitectura local",
		Tags:    []string{"personal", "proyectos"},
	})
	if err != nil {
		t.Fatalf("Create noteAccented: %v", err)
	}

	// 5. Note written WITHOUT accent ("angel") to test reverse accented query "ÁNGEL" -> "angel"
	notePlain, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
		Title:   "Lista de angel",
		Content: "Comprar café y organizar archivos",
		Tags:    []string{"diario"},
	})
	if err != nil {
		t.Fatalf("Create notePlain: %v", err)
	}

	hasID := func(items []repository.SearchResultItem, id string) bool {
		for _, it := range items {
			if it.EntityID == id {
				return true
			}
		}
		return false
	}

	// Searching "Angel" (no accent) MUST find all 5 items (binary filename, compound PDF, txt body, accented note, plain note).
	resAngel, total, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{Query: "Angel"})
	if err != nil {
		t.Fatalf("Search 'Angel': %v", err)
	}
	if total != 5 {
		t.Errorf("Search 'Angel' total = %d, want 5; items=%+v", total, resAngel)
	}
	for _, wantID := range []string{binImg.ID, binPDF.ID, txtFile.ID, noteAccented.ID, notePlain.ID} {
		if !hasID(resAngel, wantID) {
			t.Errorf("Search 'Angel' missing entity %s", wantID)
		}
	}

	// Reverse direction: searching "ÁNGEL" (accented uppercase) MUST also find plain "angel" note and all others.
	resUpperAccented, totalUpper, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{Query: "ÁNGEL"})
	if err != nil {
		t.Fatalf("Search 'ÁNGEL': %v", err)
	}
	if totalUpper != 5 || !hasID(resUpperAccented, notePlain.ID) {
		t.Errorf("Search 'ÁNGEL' total=%d, expected 5 including plain note %s", totalUpper, notePlain.ID)
	}

	// Verify [[MATCH]] snippet delimiters on text match.
	foundSnippet := false
	for _, it := range resAngel {
		if it.EntityID == txtFile.ID && it.BodySnippet != nil && strings.Contains(*it.BodySnippet, "[[MATCH]]") {
			foundSnippet = true
		}
	}
	if !foundSnippet {
		t.Errorf("expected [[MATCH]] delimiter in body_snippet for txtFile")
	}

	// Diacritics in both directions: cancion <-> canción, pinguino <-> pingüino, Jose <-> José.
	for _, tc := range []struct {
		q      string
		wantID string
	}{
		{"cancion", txtFile.ID},
		{"CANCIÓN", txtFile.ID},
		{"pinguino", txtFile.ID},
		{"Jose", noteAccented.ID},
		{"JOSÉ", noteAccented.ID},
		{"proyectos", noteAccented.ID}, // tag match
	} {
		items, _, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{Query: tc.q})
		if err != nil {
			t.Fatalf("Search %q error: %v", tc.q, err)
		}
		if !hasID(items, tc.wantID) {
			t.Errorf("Search %q did not match expected entity %s", tc.q, tc.wantID)
		}
	}

	// Scope & filter checks: only_plain_text=true returns ONLY txtFile; tag=personal returns ONLY noteAccented.
	onlyPlain := true
	plainRes, plainTotal, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
		Query:         "angel",
		OnlyPlainText: &onlyPlain,
	})
	if err != nil || plainTotal != 1 || plainRes[0].EntityID != txtFile.ID {
		t.Errorf("only_plain_text=true returned total=%d items=%+v, want only txtFile", plainTotal, plainRes)
	}

	tagRes, tagTotal, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
		Query: "angel",
		Tag:   "personal",
	})
	if err != nil || tagTotal != 1 || tagRes[0].EntityID != noteAccented.ID {
		t.Errorf("tag=personal returned total=%d items=%+v, want only noteAccented", tagTotal, tagRes)
	}

	// Re-indexing on plain-text edit: replace "pingüino" with "elefante".
	if _, err := env.files.UpdateTextContent(ctx, env.ownerID, txtFile.ID, "Texto nuevo sobre elefante", nil); err != nil {
		t.Fatalf("UpdateTextContent: %v", err)
	}
	oldWordRes, _, _ := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{Query: "pinguino"})
	if hasID(oldWordRes, txtFile.ID) {
		t.Errorf("old word 'pinguino' should no longer match edited txtFile")
	}
	newWordRes, _, _ := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{Query: "elefante"})
	if !hasID(newWordRes, txtFile.ID) {
		t.Errorf("new word 'elefante' should match edited txtFile")
	}

	// Soft-deleted note disappears from search and reappears on restore.
	if err := noteSvc.Delete(ctx, env.ownerID, notePlain.ID); err != nil {
		t.Fatalf("Delete notePlain: %v", err)
	}
	afterTrash, _, _ := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{Query: "angel"})
	if hasID(afterTrash, notePlain.ID) {
		t.Errorf("trashed note should not appear in search")
	}
	if err := env.trash.Restore(ctx, env.ownerID, "note", notePlain.ID); err != nil {
		t.Fatalf("Restore notePlain: %v", err)
	}
	afterRestore, _, _ := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{Query: "angel"})
	if !hasID(afterRestore, notePlain.ID) {
		t.Errorf("restored note should reappear in search")
	}

	// Date filtering: future date_from yields 0; past-to-future yields results.
	future := time.Now().UTC().Add(24 * time.Hour)
	_, futTotal, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
		Query:    "angel",
		DateFrom: &future,
	})
	if err != nil || futTotal != 0 {
		t.Errorf("future date_from total = %d (err=%v), want 0", futTotal, err)
	}

	// Malicious FTS5 syntax must never return 500 or error.
	for _, nasty := range []string{`a" OR 1=1 --`, `***`, `()`, `AND OR NOT ^:`} {
		if _, _, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{Query: nasty}); err != nil {
			t.Errorf("malicious query %q caused error: %v", nasty, err)
		}
	}

	// Accent-insensitive ?tag= filtering: "educacion" matches note tagged "educación" in both search and browse modes.
	eduNote, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
		Title:   "Plan de estudio",
		Content: "Resumen de álgebra lineal",
		Tags:    []string{"educación"},
	})
	if err != nil {
		t.Fatalf("Create eduNote: %v", err)
	}

	browseTagRes, browseTagTotal, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
		Tag: "educacion",
	})
	if err != nil || browseTagTotal != 1 || !hasID(browseTagRes, eduNote.ID) {
		t.Errorf("browse tag='educacion' = (total=%d, items=%+v, err=%v), want eduNote", browseTagTotal, browseTagRes, err)
	}

	ftsTagRes, ftsTagTotal, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
		Query: "algebra",
		Tag:   "EDUCACION",
	})
	if err != nil || ftsTagTotal != 1 || !hasID(ftsTagRes, eduNote.ID) {
		t.Errorf("FTS tag='EDUCACION' = (total=%d, items=%+v, err=%v), want eduNote", ftsTagTotal, ftsTagRes, err)
	}

	notesByTag, notesTagTotal, err := noteSvc.List(ctx, env.ownerID, repository.NoteListFilter{
		Tag: "educacion",
	})
	if err != nil || notesTagTotal != 1 || len(notesByTag) != 1 || notesByTag[0].ID != eduNote.ID {
		t.Errorf("NoteService.List tag='educacion' = (total=%d, items=%+v, err=%v), want eduNote", notesTagTotal, notesByTag, err)
	}
}

func TestSearchExactTotalsFullSetSortingAndPaginationOver250(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	searchSvc := NewSearchService(repository.NewSearchRepository(env.db))

	baseTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	// Build 260 active matching entities for query "aurora" with intentionally inverted BM25 vs recency:
	// - 200 notes: high BM25 ("aurora" repeated in title+body), OLD updated_at & created_at
	// - 20 files (dual FTS + substring): "Aurora informe NN.txt", mid timestamps
	// - 20 files (substring-only compound names): "reporte_Áurora_NN.pdf", mid-high timestamps
	// - 10 notes: LOW BM25 ("aurora" appears once in a long body, NOT in title), NEWEST updated_at
	// - 10 notes: LOW BM25 ("aurora" appears once in a long body, NOT in title), NEWEST created_at
	// Plus 5 trashed notes that MUST be excluded from totals and results.
	const (
		highBM25Count     = 200
		dualFileCount     = 20
		subOnlyFileCount  = 20
		newestUpdatedCnt  = 10
		newestCreatedCnt  = 10
		expectedTotal     = highBM25Count + dualFileCount + subOnlyFileCount + newestUpdatedCnt + newestCreatedCnt
	)

	expectedIDs := make(map[string]bool, expectedTotal)
	newestUpdatedIDs := make(map[string]bool, newestUpdatedCnt)
	newestCreatedIDs := make(map[string]bool, newestCreatedCnt)
	subOnlyFileIDs := make(map[string]bool, subOnlyFileCount)

	tx, err := env.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin bulk seed tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	insertNote := func(id, title, content string, createdAt, updatedAt time.Time, deletedAt *time.Time) {
		var delVal any
		if deletedAt != nil {
			delVal = domain.FormatTime(*deletedAt)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO notes (id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at, deleted_at)
			 VALUES (?, ?, ?, ?, ?, ?, 0, '["general"]', 1, ?, ?, ?)`,
			id, env.ownerID, title, textnorm.Normalize(title), content, "resumen",
			domain.FormatTime(createdAt), domain.FormatTime(updatedAt), delVal,
		); err != nil {
			t.Fatalf("insert note %s: %v", id, err)
		}
		if deletedAt == nil {
			if err := repository.UpsertSearchIndexTx(ctx, tx, id, "note", title, content, "general"); err != nil {
				t.Fatalf("index note %s: %v", id, err)
			}
		}
	}

	insertFile := func(id, name, body string, isPlain int, createdAt, updatedAt time.Time) {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO files (id, owner_id, folder_id, name, name_normalized, blob_id, mime_type, size_bytes, sha256, is_plain_text, version, created_at, updated_at)
			 VALUES (?, ?, NULL, ?, ?, ?, 'text/plain', 64, 'deadbeef', ?, 1, ?, ?)`,
			id, env.ownerID, name, textnorm.Normalize(name), "blob-"+id, isPlain,
			domain.FormatTime(createdAt), domain.FormatTime(updatedAt),
		); err != nil {
			t.Fatalf("insert file %s: %v", id, err)
		}
		if err := repository.UpsertSearchIndexTx(ctx, tx, id, "file", name, body, ""); err != nil {
			t.Fatalf("index file %s: %v", id, err)
		}
	}

	// 1. 200 high-BM25 old notes
	for i := 0; i < highBM25Count; i++ {
		id := uuid.NewString()
		ts := baseTime.Add(time.Duration(i) * time.Minute)
		insertNote(id, fmt.Sprintf("Aurora aurora titulo %03d", i), "aurora aurora relevante", ts, ts, nil)
		expectedIDs[id] = true
	}

	// 2. 20 dual FTS + substring files
	for i := 0; i < dualFileCount; i++ {
		id := uuid.NewString()
		ts := baseTime.Add(time.Duration(1000+i) * time.Minute)
		name := fmt.Sprintf("Aurora informe %02d.txt", i)
		insertFile(id, name, "Contenido sobre aurora en archivo de texto", 1, ts, ts)
		expectedIDs[id] = true
	}

	// 3. 20 substring-only compound binary filenames (tokenchars '_' prevents FTS prefix match on "aurora")
	for i := 0; i < subOnlyFileCount; i++ {
		id := uuid.NewString()
		ts := baseTime.Add(time.Duration(2000+i) * time.Minute)
		name := fmt.Sprintf("reporte_Áurora_%02d.pdf", i)
		insertFile(id, name, "", 0, ts, ts)
		expectedIDs[id] = true
		subOnlyFileIDs[id] = true
	}

	filler := strings.Repeat("palabra neutra de relleno sin coincidencia ", 80)

	// 4. 10 low-BM25 notes with NEWEST updated_at (well outside top-200 BM25)
	for i := 0; i < newestUpdatedCnt; i++ {
		id := uuid.NewString()
		createdAt := baseTime.Add(time.Duration(3000+i) * time.Minute)
		updatedAt := baseTime.Add(time.Duration(10000+i) * time.Minute)
		insertNote(id, fmt.Sprintf("Bitacora diaria %02d", i), filler+"aurora "+filler, createdAt, updatedAt, nil)
		expectedIDs[id] = true
		newestUpdatedIDs[id] = true
	}

	// 5. 10 low-BM25 notes with NEWEST created_at (older updated_at than group 4)
	for i := 0; i < newestCreatedCnt; i++ {
		id := uuid.NewString()
		createdAt := baseTime.Add(time.Duration(20000+i) * time.Minute)
		updatedAt := baseTime.Add(time.Duration(4000+i) * time.Minute)
		insertNote(id, fmt.Sprintf("Registro historico %02d", i), filler+"aurora "+filler, createdAt, updatedAt, nil)
		expectedIDs[id] = true
		newestCreatedIDs[id] = true
	}

	// 6. 5 trashed matching notes that must NOT be counted
	delTime := baseTime.Add(30000 * time.Minute)
	for i := 0; i < 5; i++ {
		insertNote(uuid.NewString(), fmt.Sprintf("Aurora borrada %d", i), "aurora", baseTime, baseTime, &delTime)
	}

	if err := tx.Commit(); err != nil {
		t.Fatalf("commit bulk seed tx: %v", err)
	}

	// Verify exact total (260, NOT 200) and complete pagination with limit=20
	seen := make(map[string]bool, expectedTotal)
	subSnippetChecked := 0
	for offset := 0; offset < expectedTotal; offset += 20 {
		items, total, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
			Query:  "aurora",
			Sort:   "relevance",
			Limit:  20,
			Offset: offset,
		})
		if err != nil {
			t.Fatalf("Search relevance offset=%d: %v", offset, err)
		}
		if total != expectedTotal {
			t.Fatalf("Search relevance offset=%d total = %d, want %d", offset, total, expectedTotal)
		}
		if len(items) != 20 {
			t.Fatalf("Search relevance offset=%d len = %d, want 20", offset, len(items))
		}
		for _, it := range items {
			if seen[it.EntityID] {
				t.Fatalf("duplicate entity %s across pages at offset=%d", it.EntityID, offset)
			}
			seen[it.EntityID] = true
			if subOnlyFileIDs[it.EntityID] {
				if it.TitleSnippet == nil || !strings.Contains(*it.TitleSnippet, "[[MATCH]]Áurora[[/MATCH]]") {
					t.Errorf("substring-only file %s missing accent-insensitive [[MATCH]] snippet: %v", it.EntityID, it.TitleSnippet)
				}
				subSnippetChecked++
			}
		}
	}
	if len(seen) != expectedTotal {
		t.Fatalf("paginated unique items = %d, want %d", len(seen), expectedTotal)
	}
	for id := range expectedIDs {
		if !seen[id] {
			t.Fatalf("expected entity %s missing from paginated results", id)
		}
	}
	if subSnippetChecked != subOnlyFileCount {
		t.Errorf("checked %d substring-only snippets, want %d", subSnippetChecked, subOnlyFileCount)
	}

	// Offset past end returns empty slice and exact total
	beyondItems, beyondTotal, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
		Query:  "aurora",
		Limit:  20,
		Offset: expectedTotal + 10,
	})
	if err != nil || beyondTotal != expectedTotal || len(beyondItems) != 0 || beyondItems == nil {
		t.Fatalf("beyond-end search got (len=%d, nil=%v, total=%d, err=%v), want empty non-nil slice and total=%d",
			len(beyondItems), beyondItems == nil, beyondTotal, err, expectedTotal)
	}

	// Verify sort=updated_desc orders the FULL set before LIMIT/OFFSET:
	// the 10 low-BM25 newest-updated notes MUST occupy positions 0..9!
	updPage, updTotal, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
		Query:  "aurora",
		Sort:   "updated_desc",
		Limit:  20,
		Offset: 0,
	})
	if err != nil {
		t.Fatalf("Search updated_desc: %v", err)
	}
	if updTotal != expectedTotal || len(updPage) != 20 {
		t.Fatalf("Search updated_desc got total=%d len=%d, want %d / 20", updTotal, len(updPage), expectedTotal)
	}
	for i := 0; i < newestUpdatedCnt; i++ {
		if !newestUpdatedIDs[updPage[i].EntityID] {
			t.Errorf("updated_desc rank %d = %s (%s), expected one of the 10 newest-updated low-BM25 notes",
				i, updPage[i].EntityID, updPage[i].UpdatedAt)
		}
	}
	for i := 1; i < len(updPage); i++ {
		if updPage[i].UpdatedAt.After(updPage[i-1].UpdatedAt) {
			t.Errorf("updated_desc out of order at %d: %v > %v", i, updPage[i].UpdatedAt, updPage[i-1].UpdatedAt)
		}
	}

	// Verify sort=created_desc orders the FULL set before LIMIT/OFFSET:
	// the 10 low-BM25 newest-created notes MUST occupy positions 0..9!
	crePage, creTotal, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
		Query:  "aurora",
		Sort:   "created_desc",
		Limit:  20,
		Offset: 0,
	})
	if err != nil {
		t.Fatalf("Search created_desc: %v", err)
	}
	if creTotal != expectedTotal || len(crePage) != 20 {
		t.Fatalf("Search created_desc got total=%d len=%d, want %d / 20", creTotal, len(crePage), expectedTotal)
	}
	for i := 0; i < newestCreatedCnt; i++ {
		if !newestCreatedIDs[crePage[i].EntityID] {
			t.Errorf("created_desc rank %d = %s (%s), expected one of the 10 newest-created low-BM25 notes",
				i, crePage[i].EntityID, crePage[i].CreatedAt)
		}
	}
	for i := 1; i < len(crePage); i++ {
		if crePage[i].CreatedAt.After(crePage[i-1].CreatedAt) {
			t.Errorf("created_desc out of order at %d: %v > %v", i, crePage[i].CreatedAt, crePage[i-1].CreatedAt)
		}
	}
}

func TestSearchBrowseFilteredHighOffsetOver2000AndAccentedTag(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	searchSvc := NewSearchService(repository.NewSearchRepository(env.db))

	baseTime := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	const (
		fileCount         = 1000
		taggedNoteCount   = 260
		distractorNoteCnt = 890
		totalItems        = fileCount + taggedNoteCount + distractorNoteCnt // 2150 > 2000
	)

	tx, err := env.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin seed tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	// 260 older notes with accented / plain / dual-variant tag "educación" / "educacion"
	taggedIDs := make(map[string]bool, taggedNoteCount)
	for i := 0; i < taggedNoteCount; i++ {
		id := uuid.NewString()
		ts := baseTime.Add(time.Duration(i) * time.Second)
		tagsJSON := `["educación"]`
		if i%3 == 1 {
			tagsJSON = `["educacion"]`
		} else if i%3 == 2 {
			// Dual variant on same note must still be counted and returned exactly ONCE.
			tagsJSON = `["educación","educacion"]`
		}
		title := fmt.Sprintf("Cuaderno escolar %03d", i)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO notes (id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at)
			 VALUES (?, ?, ?, ?, 'contenido secreto no seleccionable', 'extracto', 0, ?, 1, ?, ?)`,
			id, env.ownerID, title, textnorm.Normalize(title), tagsJSON,
			domain.FormatTime(ts), domain.FormatTime(ts),
		); err != nil {
			t.Fatalf("insert tagged note %d: %v", i, err)
		}
		if err := repository.UpsertSearchIndexTx(ctx, tx, id, "note", title, "cuaderno estudio", "educación"); err != nil {
			t.Fatalf("index tagged note %d: %v", i, err)
		}
		taggedIDs[id] = true
	}

	// 890 newer distractor notes with different tag
	for i := 0; i < distractorNoteCnt; i++ {
		id := uuid.NewString()
		ts := baseTime.Add(time.Duration(5000+i) * time.Second)
		title := fmt.Sprintf("Nota general %04d", i)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO notes (id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at)
			 VALUES (?, ?, ?, ?, 'otro contenido', 'extracto', 0, '["otros"]', 1, ?, ?)`,
			id, env.ownerID, title, textnorm.Normalize(title),
			domain.FormatTime(ts), domain.FormatTime(ts),
		); err != nil {
			t.Fatalf("insert distractor note %d: %v", i, err)
		}
	}

	// 1000 newest files (pushing total items to 2150 > 2000)
	for i := 0; i < fileCount; i++ {
		id := uuid.NewString()
		ts := baseTime.Add(time.Duration(10000+i) * time.Second)
		name := fmt.Sprintf("archivo_%04d.bin", i)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO files (id, owner_id, folder_id, name, name_normalized, blob_id, mime_type, size_bytes, sha256, is_plain_text, version, created_at, updated_at)
			 VALUES (?, ?, NULL, ?, ?, ?, 'application/octet-stream', 10, 'abcd', 0, 1, ?, ?)`,
			id, env.ownerID, name, textnorm.Normalize(name), "blob-"+id,
			domain.FormatTime(ts), domain.FormatTime(ts),
		); err != nil {
			t.Fatalf("insert file %d: %v", i, err)
		}
	}

	if err := tx.Commit(); err != nil {
		t.Fatalf("commit seed tx: %v", err)
	}

	// 1. browseFiltered (q="") with offset > 2000 MUST still return real rows and exact total (2150)!
	pageHigh, totalHigh, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
		Query:  "",
		Sort:   "updated_desc",
		Limit:  20,
		Offset: 2100,
	})
	if err != nil {
		t.Fatalf("browseFiltered offset=2100: %v", err)
	}
	if totalHigh != totalItems || len(pageHigh) != 20 {
		t.Fatalf("browseFiltered offset=2100 got total=%d len=%d, want %d / 20", totalHigh, len(pageHigh), totalItems)
	}
	for i := 1; i < len(pageHigh); i++ {
		if pageHigh[i].UpdatedAt.After(pageHigh[i-1].UpdatedAt) {
			t.Errorf("browseFiltered offset=2100 out of order at %d", i)
		}
	}

	// Tail page at offset=2140 returns final 10 items
	pageTail, totalTail, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
		Query:  "",
		Sort:   "created_desc",
		Limit:  20,
		Offset: 2140,
	})
	if err != nil {
		t.Fatalf("browseFiltered offset=2140: %v", err)
	}
	if totalTail != totalItems || len(pageTail) != 10 {
		t.Fatalf("browseFiltered offset=2140 got total=%d len=%d, want %d / 10", totalTail, len(pageTail), totalItems)
	}

	// 2. browseFiltered with accent-insensitive tag filter finds all 260 older tagged notes
	//    even though >1890 newer items exist ahead of them!
	seenTagged := make(map[string]bool, taggedNoteCount)
	for offset := 0; offset < taggedNoteCount; offset += 20 {
		items, total, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
			Tag:    "educacion",
			Limit:  20,
			Offset: offset,
		})
		if err != nil {
			t.Fatalf("browseFiltered tag=educacion offset=%d: %v", offset, err)
		}
		if total != taggedNoteCount {
			t.Fatalf("browseFiltered tag=educacion total=%d, want %d", total, taggedNoteCount)
		}
		if len(items) != 20 {
			t.Fatalf("browseFiltered tag=educacion offset=%d len=%d, want 20", offset, len(items))
		}
		for _, it := range items {
			if seenTagged[it.EntityID] {
				t.Fatalf("duplicate tagged note %s", it.EntityID)
			}
			seenTagged[it.EntityID] = true
		}
	}
	if len(seenTagged) != taggedNoteCount {
		t.Fatalf("unique tagged notes = %d, want %d", len(seenTagged), taggedNoteCount)
	}
	for id := range taggedIDs {
		if !seenTagged[id] {
			t.Fatalf("missing tagged note %s", id)
		}
	}

	// 3. Query + accented tag combination ("cuaderno" + "EDUCACIÓN") returns exact 260
	qTagItems, qTagTotal, err := searchSvc.Search(ctx, env.ownerID, repository.SearchFilter{
		Query:  "cuaderno",
		Tag:    "EDUCACIÓN",
		Limit:  20,
		Offset: 0,
	})
	if err != nil || qTagTotal != taggedNoteCount || len(qTagItems) != 20 {
		t.Fatalf("search q=cuaderno tag=EDUCACIÓN got (total=%d, len=%d, err=%v), want %d / 20",
			qTagTotal, len(qTagItems), err, taggedNoteCount)
	}
}
