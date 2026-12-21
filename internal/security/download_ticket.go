package security

import (
	"errors"
	"sync"
	"time"
)

const (
	// DefaultDownloadTicketTTL is the short lifetime for reusable download streaming tickets.
	DefaultDownloadTicketTTL = 60 * time.Second
	// DefaultPreviewTicketTTL is the lifetime for reusable preview streaming tickets
	// (long enough for PDF range requests and audio/video seeking while still immediately
	// revocable on session logout).
	DefaultPreviewTicketTTL = 15 * time.Minute
	// DefaultDownloadTicketMaxEntries bounds in-memory ticket storage against unbounded growth.
	DefaultDownloadTicketMaxEntries = 10000
	downloadTicketEntropyBytes      = 32

	// TicketScopeDownload authorizes GET/HEAD on /api/v1/files/{id}/download.
	TicketScopeDownload = "download"
	// TicketScopePreview authorizes GET/HEAD on /api/v1/files/{id}/preview.
	TicketScopePreview = "preview"
	// TicketScopeTrashPreview authorizes GET/HEAD on /api/v1/trash/files/{id}/preview.
	TicketScopeTrashPreview = "trash_preview"
)

// IsValidTicketScope reports whether scope is one of the supported streaming ticket scopes.
func IsValidTicketScope(scope string) bool {
	switch scope {
	case TicketScopeDownload, TicketScopePreview, TicketScopeTrashPreview:
		return true
	default:
		return false
	}
}

// DownloadTicketClaim holds the identity, file, and scope bound to a short-lived streaming ticket.
type DownloadTicketClaim struct {
	UserID    string
	SessionID string
	FileID    string
	Scope     string
	ExpiresAt time.Time
}

// DownloadTicketStore is a thread-safe, memory-bounded in-memory store for short-lived (60s)
// cryptographic streaming tickets. Tickets may be validated multiple times within their TTL
// (supporting HEAD + multiple HTTP Range requests) and are bound to (userID, sessionID, fileID, scope).
// Only SHA-256 hashes of raw tickets are stored.
type DownloadTicketStore struct {
	mu         sync.Mutex
	ttl        time.Duration
	maxEntries int
	nowFn      func() time.Time
	entries    map[string]DownloadTicketClaim
	ops        int
}

// NewDownloadTicketStore constructs a bounded short-lived streaming ticket store.
func NewDownloadTicketStore(ttl time.Duration, maxEntries int) *DownloadTicketStore {
	if ttl <= 0 {
		ttl = DefaultDownloadTicketTTL
	}
	if maxEntries <= 0 {
		maxEntries = DefaultDownloadTicketMaxEntries
	}
	return &DownloadTicketStore{
		ttl:        ttl,
		maxEntries: maxEntries,
		nowFn:      time.Now,
		entries:    make(map[string]DownloadTicketClaim),
	}
}

// TTL returns the configured lifetime for newly issued tickets.
func (s *DownloadTicketStore) TTL() time.Duration {
	return s.ttl
}

// Len returns the number of ticket hashes currently held in memory.
func (s *DownloadTicketStore) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

// Issue generates a 32-byte cryptographically random streaming ticket bound to
// (userID, sessionID, fileID, scope), stores only its SHA-256 hash, and returns the raw ticket.
func (s *DownloadTicketStore) Issue(userID, sessionID, fileID, scope string) (ticket string, expiresAt time.Time, err error) {
	if userID == "" || sessionID == "" || fileID == "" {
		return "", time.Time{}, errors.New("userID, sessionID, and fileID are required")
	}
	if !IsValidTicketScope(scope) {
		return "", time.Time{}, errors.New("invalid ticket scope")
	}

	rawTicket, err := GenerateOpaqueToken(downloadTicketEntropyBytes)
	if err != nil {
		return "", time.Time{}, err
	}
	hash := HashToken(rawTicket)

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn().UTC()
	effectiveTTL := s.ttl
	if (scope == TicketScopePreview || scope == TicketScopeTrashPreview) && s.ttl == DefaultDownloadTicketTTL {
		effectiveTTL = DefaultPreviewTicketTTL
	}
	expiresAt = now.Add(effectiveTTL)

	s.ops++
	if s.ops%256 == 0 {
		s.evictExpiredLocked(now)
	}

	if len(s.entries) >= s.maxEntries {
		s.evictExpiredLocked(now)
		if len(s.entries) >= s.maxEntries {
			s.evictEarliestExpiringLocked()
		}
	}

	s.entries[hash] = DownloadTicketClaim{
		UserID:    userID,
		SessionID: sessionID,
		FileID:    fileID,
		Scope:     scope,
		ExpiresAt: expiresAt,
	}

	return rawTicket, expiresAt, nil
}

// Validate checks rawTicket against fileID, scope, and expiration without deleting the ticket
// on a valid hit, enabling HEAD + multiple HTTP Range requests within the ticket's short TTL.
// Expired tickets are evicted immediately on lookup.
func (s *DownloadTicketStore) Validate(rawTicket, fileID, scope string) (DownloadTicketClaim, bool) {
	if rawTicket == "" || fileID == "" || scope == "" {
		return DownloadTicketClaim{}, false
	}

	hash := HashToken(rawTicket)

	s.mu.Lock()
	defer s.mu.Unlock()

	claim, ok := s.entries[hash]
	if !ok {
		return DownloadTicketClaim{}, false
	}

	now := s.nowFn().UTC()
	if !claim.ExpiresAt.After(now) {
		delete(s.entries, hash)
		return DownloadTicketClaim{}, false
	}

	if claim.FileID != fileID || claim.Scope != scope {
		return DownloadTicketClaim{}, false
	}

	return claim, true
}

// RevokeBySession immediately removes all active tickets associated with sessionID
// and returns the number of tickets evicted.
func (s *DownloadTicketStore) RevokeBySession(sessionID string) int {
	if sessionID == "" {
		return 0
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	removed := 0
	for hash, claim := range s.entries {
		if claim.SessionID == sessionID {
			delete(s.entries, hash)
			removed++
		}
	}
	return removed
}

func (s *DownloadTicketStore) evictExpiredLocked(now time.Time) {
	for hash, claim := range s.entries {
		if !claim.ExpiresAt.After(now) {
			delete(s.entries, hash)
		}
	}
}

func (s *DownloadTicketStore) evictEarliestExpiringLocked() {
	var (
		earliestHash string
		earliestExp  time.Time
		found        bool
	)
	for hash, claim := range s.entries {
		if !found || claim.ExpiresAt.Before(earliestExp) {
			earliestHash = hash
			earliestExp = claim.ExpiresAt
			found = true
		}
	}
	if found {
		delete(s.entries, earliestHash)
	}
}
