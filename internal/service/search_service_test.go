package service

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/exikun00/Nexxa/internal/repository"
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
