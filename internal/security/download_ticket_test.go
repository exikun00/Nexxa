package security

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDownloadTicketStoreIssueConsumeAndSingleUse(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	store := NewDownloadTicketStore(60*time.Second, 100)
	store.nowFn = func() time.Time { return now }

	raw, exp, err := store.Issue("user-1", "sess-1", "file-1")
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

	// Wrong file ID must be rejected.
	if _, ok := store.Consume(raw, "file-other"); ok {
		t.Fatalf("expected Consume with wrong fileID to fail")
	}

	// First valid consumption succeeds.
	claim, ok := store.Consume(raw, "file-1")
	if !ok {
		t.Fatalf("expected first Consume to succeed")
	}
	if claim.UserID != "user-1" || claim.SessionID != "sess-1" || claim.FileID != "file-1" {
		t.Fatalf("unexpected claim: %+v", claim)
	}
	if store.Len() != 0 {
		t.Fatalf("store.Len() = %d, want 0 after consume", store.Len())
	}

	// Replay / second consumption must fail.
	if _, ok := store.Consume(raw, "file-1"); ok {
		t.Fatalf("expected second Consume of same ticket to fail")
	}
}

func TestDownloadTicketStoreExpiration(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	store := NewDownloadTicketStore(60*time.Second, 100)
	store.nowFn = func() time.Time { return now }

	raw, _, err := store.Issue("user-1", "sess-1", "file-1")
	if err != nil {
		t.Fatalf("Issue error: %v", err)
	}

	// Advance clock to exact expiration boundary -> must be rejected and evicted.
	now = now.Add(60 * time.Second)
	if _, ok := store.Consume(raw, "file-1"); ok {
		t.Fatalf("expected expired ticket to be rejected")
	}
	if store.Len() != 0 {
		t.Fatalf("expected expired ticket to be evicted on Consume, got len=%d", store.Len())
	}
}

func TestDownloadTicketStoreConcurrentConsumeStrictlySingleUse(t *testing.T) {
	store := NewDownloadTicketStore(60*time.Second, 100)
	raw, _, err := store.Issue("user-1", "sess-1", "file-race")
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
			if claim, ok := store.Consume(raw, "file-race"); ok {
				if claim.FileID == "file-race" {
					successes.Add(1)
				}
			}
		}()
	}

	close(start)
	wg.Wait()

	if got := successes.Load(); got != 1 {
		t.Fatalf("concurrent Consume successes = %d, want exactly 1", got)
	}
}

func TestDownloadTicketStoreMemoryBoundAndEviction(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	store := NewDownloadTicketStore(60*time.Second, 3)
	store.nowFn = func() time.Time { return now }

	t1, _, err := store.Issue("u", "s", "f1")
	if err != nil {
		t.Fatalf("Issue t1: %v", err)
	}
	now = now.Add(5 * time.Second)
	t2, _, err := store.Issue("u", "s", "f2")
	if err != nil {
		t.Fatalf("Issue t2: %v", err)
	}
	now = now.Add(5 * time.Second)
	t3, _, err := store.Issue("u", "s", "f3")
	if err != nil {
		t.Fatalf("Issue t3: %v", err)
	}

	// Fourth issue exceeds maxEntries=3; earliest expiring (t1) must be evicted.
	now = now.Add(5 * time.Second)
	t4, _, err := store.Issue("u", "s", "f4")
	if err != nil {
		t.Fatalf("Issue t4: %v", err)
	}

	if store.Len() != 3 {
		t.Fatalf("store.Len() = %d, want 3", store.Len())
	}
	if _, ok := store.Consume(t1, "f1"); ok {
		t.Fatalf("expected earliest ticket t1 to be evicted")
	}
	if _, ok := store.Consume(t2, "f2"); !ok {
		t.Fatalf("expected t2 to remain valid")
	}
	if _, ok := store.Consume(t3, "f3"); !ok {
		t.Fatalf("expected t3 to remain valid")
	}
	if _, ok := store.Consume(t4, "f4"); !ok {
		t.Fatalf("expected t4 to remain valid")
	}
}

func TestDownloadTicketStoreRejectsEmptyArguments(t *testing.T) {
	store := NewDownloadTicketStore(0, 0)
	if store.TTL() != DefaultDownloadTicketTTL {
		t.Fatalf("default TTL = %v, want %v", store.TTL(), DefaultDownloadTicketTTL)
	}
	if _, _, err := store.Issue("", "s", "f"); err == nil {
		t.Fatalf("expected error for empty userID")
	}
	if _, _, err := store.Issue("u", "", "f"); err == nil {
		t.Fatalf("expected error for empty sessionID")
	}
	if _, _, err := store.Issue("u", "s", ""); err == nil {
		t.Fatalf("expected error for empty fileID")
	}
	if _, ok := store.Consume("", "f"); ok {
		t.Fatalf("expected false for empty rawTicket")
	}
	if _, ok := store.Consume("abc", ""); ok {
		t.Fatalf("expected false for empty fileID")
	}
}
