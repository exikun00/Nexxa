package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/repository"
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
