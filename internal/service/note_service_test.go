package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/textnorm"
)

func TestNoteServiceCRUDPinTagsConcurrencyAndTrash(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	noteRepo := repository.NewNoteRepository(env.db)
	noteSvc := NewNoteService(noteRepo)

	// Create normal note with long body & messy tags.
	longBody := strings.Repeat("Hola Nexxa Markdown ", 30)
	n1, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
		Title:    "Apuntes generales",
		Content:  longBody,
		IsPinned: false,
		Tags:     []string{" Trabajo ", "trabajo", "IDEAS", ""},
	})
	if err != nil {
		t.Fatalf("Create n1: %v", err)
	}
	if len(n1.Tags) != 2 || n1.Tags[0] != "trabajo" || n1.Tags[1] != "ideas" {
		t.Fatalf("normalized tags = %v, want [trabajo ideas]", n1.Tags)
	}

	// Create pinned note slightly earlier/later -> pinned must appear first in List.
	n2, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
		Title:    "Importante fijada",
		Content:  "- [x] Revisar diseño",
		IsPinned: true,
		Tags:     []string{"trabajo"},
	})
	if err != nil {
		t.Fatalf("Create n2: %v", err)
	}

	summaries, total, err := noteSvc.List(ctx, env.ownerID, repository.NoteListFilter{Limit: 10})
	if err != nil {
		t.Fatalf("List notes: %v", err)
	}
	if total != 2 || len(summaries) != 2 {
		t.Fatalf("total=%d len=%d, want 2", total, len(summaries))
	}
	if summaries[0].ID != n2.ID {
		t.Errorf("expected pinned note n2 first, got %s", summaries[0].ID)
	}
	if len([]rune(summaries[1].Excerpt)) > noteExcerptRunes {
		t.Errorf("excerpt exceeded %d runes: len=%d", noteExcerptRunes, len([]rune(summaries[1].Excerpt)))
	}

	// Tags count check: trabajo=2, ideas=1.
	tags, err := noteSvc.ListTags(ctx, env.ownerID)
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if len(tags) != 2 || tags[0].Tag != "trabajo" || tags[0].Count != 2 {
		t.Fatalf("unexpected tags count: %+v", tags)
	}

	// Optimistic concurrency conflict check.
	stale := n1.UpdatedAt.Add(-time.Minute)
	newTitle := "Apuntes actualizados"
	var appErr *domain.AppError
	if _, err := noteSvc.Update(ctx, env.ownerID, n1.ID, UpdateNoteInput{
		Title:             &newTitle,
		ExpectedUpdatedAt: &stale,
	}); !errors.As(err, &appErr) || appErr.Code != domain.ErrCodeConflictModified {
		t.Fatalf("expected 409 CONFLICT_MODIFIED, got: %v", err)
	}

	// Valid update succeeds.
	updated, err := noteSvc.Update(ctx, env.ownerID, n1.ID, UpdateNoteInput{
		Title:             &newTitle,
		ExpectedUpdatedAt: &n1.UpdatedAt,
	})
	if err != nil || updated.Title != newTitle {
		t.Fatalf("Update note failed: updated=%+v err=%v", updated, err)
	}

	// Soft-delete -> appears in Trash -> restore -> active again -> soft-delete -> purge permanently.
	if err := noteSvc.Delete(ctx, env.ownerID, n1.ID); err != nil {
		t.Fatalf("Delete n1: %v", err)
	}
	trashItems, err := env.trash.List(ctx, env.ownerID)
	if err != nil || len(trashItems) != 1 || trashItems[0].ItemType != "note" || trashItems[0].ItemID != n1.ID {
		t.Fatalf("expected n1 in trash, got: %+v (err=%v)", trashItems, err)
	}

	if err := env.trash.Restore(ctx, env.ownerID, "note", n1.ID); err != nil {
		t.Fatalf("Restore n1: %v", err)
	}
	if _, err := noteSvc.Get(ctx, env.ownerID, n1.ID); err != nil {
		t.Fatalf("Get restored n1 failed: %v", err)
	}

	// Delete again and purge permanently.
	if err := noteSvc.Delete(ctx, env.ownerID, n1.ID); err != nil {
		t.Fatalf("Delete n1 again: %v", err)
	}
	if err := env.trash.PurgeItem(ctx, env.ownerID, "note", n1.ID); err != nil {
		t.Fatalf("PurgeItem note: %v", err)
	}
	trashItems, _ = env.trash.List(ctx, env.ownerID)
	if len(trashItems) != 0 {
		t.Errorf("expected empty trash after note purge, got: %+v", trashItems)
	}
}

func TestNoteExcerptStripsMarkdownSyntax(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	noteSvc := NewNoteService(repository.NewNoteRepository(env.db))

	raw := "# Título Principal\n\nHola **mundo** con *cursiva*, ~~tachado~~, `código`, [enlace](https://nexxa.local) y <b>etiqueta</b>.\n\n- [x] Tarea lista\n> Una cita importante"
	_, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
		Title:   "Nota Markdown",
		Content: raw,
	})
	if err != nil {
		t.Fatalf("Create note: %v", err)
	}

	summaries, _, err := noteSvc.List(ctx, env.ownerID, repository.NoteListFilter{Limit: 10})
	if err != nil || len(summaries) != 1 {
		t.Fatalf("List notes: len=%d err=%v", len(summaries), err)
	}

	excerpt := summaries[0].Excerpt
	for _, forbidden := range []string{"**", "~~", "`", "](", "<b>", "</b>", "# ", "- [x]", "> "} {
		if strings.Contains(excerpt, forbidden) {
			t.Errorf("excerpt still contains markdown/html marker %q: %q", forbidden, excerpt)
		}
	}
	for _, expected := range []string{"Título Principal", "Hola mundo", "cursiva", "tachado", "código", "enlace", "etiqueta", "Tarea lista", "Una cita importante"} {
		if !strings.Contains(excerpt, expected) {
			t.Errorf("excerpt missing expected plain text %q: %q", expected, excerpt)
		}
	}
}

func TestConcurrentNotePartialPatchPreservesBothFieldsAndFTS(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	noteSvc := NewNoteService(repository.NewNoteRepository(env.db))

	const rounds = 25
	for round := 0; round < rounds; round++ {
		note, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
			Title:    fmt.Sprintf("Nota concurrente %d", round),
			Content:  "Contenido inicial borrador",
			IsPinned: false,
			Tags:     []string{"inicial"},
		})
		if err != nil {
			t.Fatalf("round %d Create: %v", round, err)
		}

		wantContent := fmt.Sprintf("Contenido actualizado ronda %d tokenUnicoNota%d", round, round)
		wantPinned := true

		start := make(chan struct{})
		var (
			wg         sync.WaitGroup
			errPin     error
			errContent error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, errPin = noteSvc.Update(ctx, env.ownerID, note.ID, UpdateNoteInput{
				IsPinned: &wantPinned,
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errContent = noteSvc.Update(ctx, env.ownerID, note.ID, UpdateNoteInput{
				Content: &wantContent,
			})
		}()

		close(start)
		wg.Wait()

		if errPin != nil || errContent != nil {
			t.Fatalf("round %d expected both partial PATCHes to succeed, got errPin=%v errContent=%v", round, errPin, errContent)
		}

		finalNote, err := noteSvc.Get(ctx, env.ownerID, note.ID)
		if err != nil {
			t.Fatalf("round %d Get: %v", round, err)
		}
		if !finalNote.IsPinned {
			t.Fatalf("round %d lost is_pinned update: finalNote=%+v", round, finalNote)
		}
		if finalNote.Content != wantContent {
			t.Fatalf("round %d lost content update: got %q, want %q", round, finalNote.Content, wantContent)
		}
		if !strings.Contains(finalNote.Excerpt, fmt.Sprintf("tokenUnicoNota%d", round)) {
			t.Fatalf("round %d excerpt out of sync with content: %q", round, finalNote.Excerpt)
		}
		if finalNote.Version != 3 {
			t.Fatalf("round %d version = %d, want 3", round, finalNote.Version)
		}

		// Verify FTS5 search_index stayed synchronized with the updated content.
		var ftsBody string
		if err := env.db.Reader().QueryRowContext(
			ctx,
			`SELECT s.body FROM search_index_map m JOIN search_index s ON s.rowid = m.fts_rowid WHERE m.entity_id = ?`,
			note.ID,
		).Scan(&ftsBody); err != nil {
			t.Fatalf("round %d query search_index body: %v", round, err)
		}
		if ftsBody != wantContent {
			t.Fatalf("round %d FTS5 body desynced: got %q, want %q", round, ftsBody, wantContent)
		}
	}
}

func TestNoteListTagFilterExactCountOver2500AccentsAndNoContentColumn(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)
	noteRepo := repository.NewNoteRepository(env.db)
	noteSvc := NewNoteService(noteRepo)

	baseTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	const (
		matchedCount    = 260
		pinnedMatched   = 5
		distractorCount = 2300 // > 2000 newer notes push all 260 matched notes beyond any old 2000 cap
		totalActive     = matchedCount + distractorCount
	)

	matchedIDs := make(map[string]bool, matchedCount)
	pinnedIDs := make(map[string]bool, pinnedMatched)

	tx, err := env.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin seed notes tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	// 260 older notes matching tag "educacion" / "educación" (including dual-tag notes and pinned notes)
	for i := 0; i < matchedCount; i++ {
		id := uuid.NewString()
		createdAt := baseTime.Add(time.Duration(i) * time.Second)
		updatedAt := baseTime.Add(time.Duration(matchedCount-i) * time.Second)
		isPinned := 0
		if i < pinnedMatched {
			isPinned = 1
			pinnedIDs[id] = true
		}
		tagsJSON := `["educación"]`
		if i%3 == 1 {
			tagsJSON = `["educacion"]`
		} else if i%3 == 2 {
			tagsJSON = `["educación","educacion"]`
		}
		title := fmt.Sprintf("Apunte educación %03d", i)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO notes (id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at)
			 VALUES (?, ?, ?, ?, 'CONTENIDO_PESADO_NO_SELECCIONAR', 'extracto-ok', ?, ?, 1, ?, ?)`,
			id, env.ownerID, title, textnorm.Normalize(title), isPinned, tagsJSON,
			domain.FormatTime(createdAt), domain.FormatTime(updatedAt),
		); err != nil {
			t.Fatalf("insert matched note %d: %v", i, err)
		}
		matchedIDs[id] = true
	}

	// 2300 newer distractor notes with another tag (so an old LIMIT 2000 before Go tag filter would find 0!)
	for i := 0; i < distractorCount; i++ {
		id := uuid.NewString()
		ts := baseTime.Add(time.Duration(10000+i) * time.Second)
		title := fmt.Sprintf("Nota distractora %04d", i)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO notes (id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at)
			 VALUES (?, ?, ?, ?, 'CONTENIDO_PESADO_NO_SELECCIONAR', 'extracto-ok', 0, '["otros"]', 1, ?, ?)`,
			id, env.ownerID, title, textnorm.Normalize(title),
			domain.FormatTime(ts), domain.FormatTime(ts),
		); err != nil {
			t.Fatalf("insert distractor note %d: %v", i, err)
		}
	}

	// 5 soft-deleted notes with tag "educación" that must NOT be counted
	delStr := domain.FormatTime(baseTime.Add(50000 * time.Second))
	for i := 0; i < 5; i++ {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO notes (id, owner_id, title, title_normalized, content, excerpt, is_pinned, tags_json, version, created_at, updated_at, deleted_at)
			 VALUES (?, ?, 'Borrada', 'borrada', 'c', 'e', 0, '["educación"]', 1, ?, ?, ?)`,
			uuid.NewString(), env.ownerID, domain.FormatTime(baseTime), domain.FormatTime(baseTime), delStr,
		); err != nil {
			t.Fatalf("insert deleted note %d: %v", i, err)
		}
	}

	if err := tx.Commit(); err != nil {
		t.Fatalf("commit seed notes tx: %v", err)
	}

	// 1. Direct NoteRepository.List with accent-insensitive tag "educacion" and limit=20:
	//    verify exact total=260, complete pagination, pinned-first order, and NEVER selecting notes.content!
	seen := make(map[string]bool, matchedCount)
	for offset := 0; offset < matchedCount; offset += 20 {
		page, total, err := noteRepo.List(ctx, env.ownerID, repository.NoteListFilter{
			Tag:    "educacion",
			Sort:   "updated_desc",
			Limit:  20,
			Offset: offset,
		})
		if err != nil {
			t.Fatalf("noteRepo.List tag=educacion offset=%d: %v", offset, err)
		}
		if total != matchedCount {
			t.Fatalf("noteRepo.List tag=educacion offset=%d total=%d, want %d", offset, total, matchedCount)
		}
		if len(page) != 20 {
			t.Fatalf("noteRepo.List tag=educacion offset=%d len=%d, want 20", offset, len(page))
		}
		for idx, n := range page {
			if n.Content != "" {
				t.Fatalf("noteRepo.List leaked notes.content (%q) for note %s", n.Content, n.ID)
			}
			if n.Excerpt != "extracto-ok" {
				t.Fatalf("noteRepo.List unexpected excerpt %q for note %s", n.Excerpt, n.ID)
			}
			if seen[n.ID] {
				t.Fatalf("duplicate note %s across pages at offset=%d", n.ID, offset)
			}
			seen[n.ID] = true
			if offset == 0 && idx < pinnedMatched && !pinnedIDs[n.ID] {
				t.Errorf("expected pinned note at index %d, got unpinned %s", idx, n.ID)
			}
		}
	}
	if len(seen) != matchedCount {
		t.Fatalf("paginated unique matched notes = %d, want %d", len(seen), matchedCount)
	}
	for id := range matchedIDs {
		if !seen[id] {
			t.Fatalf("missing matched note %s", id)
		}
	}

	// 2. Accented uppercase query via NoteService.List with created_desc sort
	svcPage, svcTotal, err := noteSvc.List(ctx, env.ownerID, repository.NoteListFilter{
		Tag:    "EDUCACIÓN",
		Sort:   "created_desc",
		Limit:  20,
		Offset: 0,
	})
	if err != nil || svcTotal != matchedCount || len(svcPage) != 20 {
		t.Fatalf("noteSvc.List tag=EDUCACIÓN got (total=%d, len=%d, err=%v), want %d / 20",
			svcTotal, len(svcPage), err, matchedCount)
	}
	// After the 5 pinned notes, remaining unpinned notes must be ordered by created_at DESC
	for i := pinnedMatched + 1; i < len(svcPage); i++ {
		if svcPage[i].CreatedAt.After(svcPage[i-1].CreatedAt) {
			t.Errorf("created_desc out of order at %d: %v > %v", i, svcPage[i].CreatedAt, svcPage[i-1].CreatedAt)
		}
	}

	// 3. Non-existent tag returns empty non-nil slice and total=0
	noneItems, noneTotal, err := noteRepo.List(ctx, env.ownerID, repository.NoteListFilter{
		Tag:   "no-existe-esta-etiqueta",
		Limit: 20,
	})
	if err != nil || noneTotal != 0 || len(noneItems) != 0 || noneItems == nil {
		t.Fatalf("non-existent tag got (len=%d, nil=%v, total=%d, err=%v), want empty non-nil slice and 0",
			len(noneItems), noneItems == nil, noneTotal, err)
	}

	// 4. Unfiltered List with offset > 2000 returns exact total and never selects content
	highPage, highTotal, err := noteRepo.List(ctx, env.ownerID, repository.NoteListFilter{
		Limit:  20,
		Offset: 2500,
	})
	if err != nil || highTotal != totalActive || len(highPage) != 20 {
		t.Fatalf("unfiltered List offset=2500 got (total=%d, len=%d, err=%v), want %d / 20",
			highTotal, len(highPage), err, totalActive)
	}
	for _, n := range highPage {
		if n.Content != "" {
			t.Fatalf("unfiltered List leaked notes.content for note %s", n.ID)
		}
	}
}

func TestNoteServiceEnforcesStorageQuotaCreateUpdateAndPurge(t *testing.T) {
	ctx := context.Background()
	env := newFilesTestEnv(t)

	fileRepo := repository.NewFileRepository(env.db)
	noteRepo := repository.NewNoteRepository(env.db)
	storageSvc := NewStorageService(fileRepo, env.blobs, 500, 1024)
	storageSvc.SetNoteRepository(noteRepo)

	noteSvc := NewNoteService(noteRepo)
	noteSvc.SetStorageService(storageSvc)

	// 1. Create a 200-byte note -> succeeds and counts toward UsedBytes, NotesBytes, and TextBytes.
	n1, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
		Title:   "Nota1",                      // 5 bytes
		Content: strings.Repeat("a", 195),     // 195 bytes -> total 200 bytes
	})
	if err != nil {
		t.Fatalf("Create n1 (200B): %v", err)
	}

	stats, err := storageSvc.GetStats(ctx)
	if err != nil {
		t.Fatalf("GetStats after n1: %v", err)
	}
	if stats.Files.UsedBytes != 200 || stats.Files.NotesBytes != 200 || stats.Categories.TextBytes != 200 {
		t.Fatalf("unexpected stats after n1: files=%+v cats=%+v", stats.Files, stats.Categories)
	}

	// 2. Creating a 350-byte note (200 + 350 = 550 > 500) fails with 507 STORAGE_QUOTA_EXCEEDED.
	var appErr *domain.AppError
	if _, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
		Title:   "Grande",
		Content: strings.Repeat("b", 350),
	}); !errors.As(err, &appErr) || appErr.HTTPStatus != 507 || appErr.Code != domain.ErrCodeStorageQuotaExceeded {
		t.Fatalf("expected 507 STORAGE_QUOTA_EXCEEDED creating over-quota note, got: %v", err)
	}

	// 3. Updating n1 so it grows by +350 bytes (total 550 > 500) fails with 507 STORAGE_QUOTA_EXCEEDED.
	tooBig := strings.Repeat("x", 545)
	if _, err := noteSvc.Update(ctx, env.ownerID, n1.ID, UpdateNoteInput{Content: &tooBig}); !errors.As(err, &appErr) || appErr.HTTPStatus != 507 || appErr.Code != domain.ErrCodeStorageQuotaExceeded {
		t.Fatalf("expected 507 STORAGE_QUOTA_EXCEEDED growing note past quota, got: %v", err)
	}

	// 4. Updating n1 within quota (growing to 450 bytes total) succeeds.
	fits := strings.Repeat("y", 445)
	if _, err := noteSvc.Update(ctx, env.ownerID, n1.ID, UpdateNoteInput{Content: &fits}); err != nil {
		t.Fatalf("Update n1 within quota failed: %v", err)
	}

	// 5. Soft-deleting n1 keeps its 450 bytes counted until permanently purged.
	if err := noteSvc.Delete(ctx, env.ownerID, n1.ID); err != nil {
		t.Fatalf("Delete n1: %v", err)
	}
	if _, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
		Title:   "Otra",
		Content: strings.Repeat("z", 100),
	}); !errors.As(err, &appErr) || appErr.HTTPStatus != 507 {
		t.Fatalf("expected 507 while soft-deleted note still occupies quota, got: %v", err)
	}

	// 6. Permanently purging n1 frees the 450 bytes so creating a 400-byte note now succeeds.
	if err := env.trash.PurgeItem(ctx, env.ownerID, "note", n1.ID); err != nil {
		t.Fatalf("PurgeItem n1: %v", err)
	}
	if _, err := noteSvc.Create(ctx, env.ownerID, CreateNoteInput{
		Title:   "Libre",
		Content: strings.Repeat("z", 395),
	}); err != nil {
		t.Fatalf("Create note after purge failed: %v", err)
	}
}
