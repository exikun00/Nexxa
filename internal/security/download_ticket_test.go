package security

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDownloadTicketStoreIssueValidateReusableAndScoped(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	store := NewDownloadTicketStore(60*time.Second, 100)
	store.nowFn = func() time.Time { return now }

	raw, exp, err := store.Issue("user-1", "sess-1", "file-1", TicketScopePreview)
	if err != nil {
		t.Fatalf("Issue error: %v", err)
	}
	if raw == "" {
		t.Fatalf("expected non-empty ticket")
	}
	if !exp.Equal(now.Add(60 * time.Second)) {
		t.Fatalf("expiresAt = %v, want %v", exp, now.Add(60*time.Second))
	}

	// Verify only SHA-256 hash is stored, never the raw ticket.
	store.mu.Lock()
	if _, hasRaw := store.entries[raw]; hasRaw {
		store.mu.Unlock()
		t.Fatalf("raw ticket must never be stored directly in memory")
	}
	if _, hasHash := store.entries[HashToken(raw)]; !hasHash {
		store.mu.Unlock()
		t.Fatalf("expected SHA-256 hash of ticket to be stored")
	}
	store.mu.Unlock()

	// Wrong file ID must be rejected without invalidating the ticket.
	if _, ok := store.Validate(raw, "file-other", TicketScopePreview); ok {
		t.Fatalf("expected Validate with wrong fileID to fail")
	}

	// Wrong scope must be rejected without invalidating the ticket.
	if _, ok := store.Validate(raw, "file-1", TicketScopeDownload); ok {
		t.Fatalf("expected preview ticket to be rejected for download scope")
	}
	if _, ok := store.Validate(raw, "file-1", TicketScopeTrashPreview); ok {
		t.Fatalf("expected preview ticket to be rejected for trash_preview scope")
	}

	// Multiple valid validations within the 60s TTL must succeed (HEAD + multiple Range requests).
	for i := 0; i < 5; i++ {
		now = now.Add(10 * time.Second)
		claim, ok := store.Validate(raw, "file-1", TicketScopePreview)
		if !ok {
			t.Fatalf("Validate attempt %d within TTL failed", i+1)
		}
		if claim.UserID != "user-1" || claim.SessionID != "sess-1" || claim.FileID != "file-1" || claim.Scope != TicketScopePreview {
			t.Fatalf("unexpected claim on attempt %d: %+v", i+1, claim)
		}
	}
	if store.Len() != 1 {
		t.Fatalf("store.Len() = %d, want 1 while ticket is still within TTL", store.Len())
	}

	// Once TTL is reached, Validate must reject and evict the ticket.
	now = now.Add(10 * time.Second) // t + 60s
	if _, ok := store.Validate(raw, "file-1", TicketScopePreview); ok {
		t.Fatalf("expected ticket at exact expiration boundary to be rejected")
	}
	if store.Len() != 0 {
		t.Fatalf("store.Len() = %d, want 0 after expiration eviction", store.Len())
	}
}

func TestDownloadTicketStoreExpiration(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	store := NewDownloadTicketStore(60*time.Second, 100)
	store.nowFn = func() time.Time { return now }

	raw, _, err := store.Issue("user-1", "sess-1", "file-1", TicketScopeDownload)
	if err != nil {
		t.Fatalf("Issue error: %v", err)
	}

	// Advance clock to exact expiration boundary -> must be rejected and evicted.
	now = now.Add(60 * time.Second)
	if _, ok := store.Validate(raw, "file-1", TicketScopeDownload); ok {
		t.Fatalf("expected expired ticket to be rejected")
	}
	if store.Len() != 0 {
		t.Fatalf("expected expired ticket to be evicted on Validate, got len=%d", store.Len())
	}
}

func TestDownloadTicketStoreRevokeBySession(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	store := NewDownloadTicketStore(60*time.Second, 100)
	store.nowFn = func() time.Time { return now }

	dl1, _, err := store.Issue("user-1", "sess-A", "file-1", TicketScopeDownload)
	if err != nil {
		t.Fatalf("Issue dl1: %v", err)
	}
	pv1, _, err := store.Issue("user-1", "sess-A", "file-2", TicketScopePreview)
	if err != nil {
		t.Fatalf("Issue pv1: %v", err)
	}
	otherSess, _, err := store.Issue("user-1", "sess-B", "file-1", TicketScopeTrashPreview)
	if err != nil {
		t.Fatalf("Issue otherSess: %v", err)
	}

	if removed := store.RevokeBySession(""); removed != 0 {
		t.Fatalf("RevokeBySession('') = %d, want 0", removed)
	}

	removed := store.RevokeBySession("sess-A")
	if removed != 2 {
		t.Fatalf("RevokeBySession('sess-A') = %d, want 2", removed)
	}
	if store.Len() != 1 {
		t.Fatalf("store.Len() = %d, want 1", store.Len())
	}
	if _, ok := store.Validate(dl1, "file-1", TicketScopeDownload); ok {
		t.Fatalf("expected revoked session download ticket to be rejected")
	}
	if _, ok := store.Validate(pv1, "file-2", TicketScopePreview); ok {
		t.Fatalf("expected revoked session preview ticket to be rejected")
	}
	if _, ok := store.Validate(otherSess, "file-1", TicketScopeTrashPreview); !ok {
		t.Fatalf("expected unaffected session ticket to remain valid")
	}
}

func TestDownloadTicketStoreConcurrentValidateAndRevoke(t *testing.T) {
	store := NewDownloadTicketStore(60*time.Second, 100)
	raw, _, err := store.Issue("user-1", "sess-1", "file-race", TicketScopePreview)
	if err != nil {
		t.Fatalf("Issue error: %v", err)
	}

	const workers = 50
	var successes atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(workers)

	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			if claim, ok := store.Validate(raw, "file-race", TicketScopePreview); ok {
				if claim.FileID == "file-race" && claim.Scope == TicketScopePreview {
					successes.Add(1)
				}
			}
		}()
	}

	close(start)
	wg.Wait()

	if got := successes.Load(); got != workers {
		t.Fatalf("concurrent Validate successes = %d, want %d", got, workers)
	}

	// Revoking session immediately invalidates subsequent concurrent validations.
	if removed := store.RevokeBySession("sess-1"); removed != 1 {
		t.Fatalf("RevokeBySession removed = %d, want 1", removed)
	}
	if _, ok := store.Validate(raw, "file-race", TicketScopePreview); ok {
		t.Fatalf("expected ticket to fail validation after RevokeBySession")
	}
}

func TestDownloadTicketStoreMemoryBoundAndEviction(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	store := NewDownloadTicketStore(60*time.Second, 3)
	store.nowFn = func() time.Time { return now }

	t1, _, err := store.Issue("u", "s", "f1", TicketScopeDownload)
	if err != nil {
		t.Fatalf("Issue t1: %v", err)
	}
	now = now.Add(5 * time.Second)
	t2, _, err := store.Issue("u", "s", "f2", TicketScopePreview)
	if err != nil {
		t.Fatalf("Issue t2: %v", err)
	}
	now = now.Add(5 * time.Second)
	t3, _, err := store.Issue("u", "s", "f3", TicketScopeTrashPreview)
	if err != nil {
		t.Fatalf("Issue t3: %v", err)
	}

	// Fourth issue exceeds maxEntries=3; earliest expiring (t1) must be evicted.
	now = now.Add(5 * time.Second)
	t4, _, err := store.Issue("u", "s", "f4", TicketScopeDownload)
	if err != nil {
		t.Fatalf("Issue t4: %v", err)
	}

	if store.Len() != 3 {
		t.Fatalf("store.Len() = %d, want 3", store.Len())
	}
	if _, ok := store.Validate(t1, "f1", TicketScopeDownload); ok {
		t.Fatalf("expected earliest ticket t1 to be evicted")
	}
	if _, ok := store.Validate(t2, "f2", TicketScopePreview); !ok {
		t.Fatalf("expected t2 to remain valid")
	}
	if _, ok := store.Validate(t3, "f3", TicketScopeTrashPreview); !ok {
		t.Fatalf("expected t3 to remain valid")
	}
	if _, ok := store.Validate(t4, "f4", TicketScopeDownload); !ok {
		t.Fatalf("expected t4 to remain valid")
	}
}

func TestDownloadTicketStoreRejectsInvalidArguments(t *testing.T) {
	store := NewDownloadTicketStore(0, 0)
	if store.TTL() != DefaultDownloadTicketTTL {
		t.Fatalf("default TTL = %v, want %v", store.TTL(), DefaultDownloadTicketTTL)
	}
	if _, _, err := store.Issue("", "s", "f", TicketScopeDownload); err == nil {
		t.Fatalf("expected error for empty userID")
	}
	if _, _, err := store.Issue("u", "", "f", TicketScopeDownload); err == nil {
		t.Fatalf("expected error for empty sessionID")
	}
	if _, _, err := store.Issue("u", "s", "", TicketScopeDownload); err == nil {
		t.Fatalf("expected error for empty fileID")
	}
	if _, _, err := store.Issue("u", "s", "f", ""); err == nil {
		t.Fatalf("expected error for empty scope")
	}
	if _, _, err := store.Issue("u", "s", "f", "admin"); err == nil {
		t.Fatalf("expected error for invalid scope")
	}
	if _, ok := store.Validate("", "f", TicketScopeDownload); ok {
		t.Fatalf("expected false for empty rawTicket")
	}
	if _, ok := store.Validate("abc", "", TicketScopeDownload); ok {
		t.Fatalf("expected false for empty fileID")
	}
	if _, ok := store.Validate("abc", "f", ""); ok {
		t.Fatalf("expected false for empty scope")
	}
}
