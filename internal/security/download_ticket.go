package security

import (
	"errors"
	"sync"
	"time"
)

const (
	// DefaultDownloadTicketTTL is the short lifetime for single-use streaming download tickets.
	DefaultDownloadTicketTTL = 60 * time.Second
	// DefaultDownloadTicketMaxEntries bounds in-memory ticket storage against unbounded growth.
	DefaultDownloadTicketMaxEntries = 10000
	downloadTicketEntropyBytes      = 32
)

// DownloadTicketClaim holds the identity and file scope bound to a single-use download ticket.
type DownloadTicketClaim struct {
	UserID    string
	SessionID string
	FileID    string
	ExpiresAt time.Time
}

// DownloadTicketStore is a thread-safe, memory-bounded, single-use in-memory store for
// short-lived cryptographic file download tickets. Only SHA-256 hashes of raw tickets are stored.
type DownloadTicketStore struct {
	mu         sync.Mutex
	ttl        time.Duration
	maxEntries int
	nowFn      func() time.Time
	entries    map[string]DownloadTicketClaim
	ops        int
}

// NewDownloadTicketStore constructs a bounded single-use download ticket store.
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

// Issue generates a 32-byte cryptographically random single-use download ticket bound to
// (userID, sessionID, fileID), stores only its SHA-256 hash, and returns the raw ticket.
func (s *DownloadTicketStore) Issue(userID, sessionID, fileID string) (ticket string, expiresAt time.Time, err error) {
	if userID == "" || sessionID == "" || fileID == "" {
		return "", time.Time{}, errors.New("userID, sessionID, and fileID are required")
	}

	rawTicket, err := GenerateOpaqueToken(downloadTicketEntropyBytes)
	if err != nil {
		return "", time.Time{}, err
	}
	hash := HashToken(rawTicket)

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn().UTC()
	expiresAt = now.Add(s.ttl)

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
		ExpiresAt: expiresAt,
	}

	return rawTicket, expiresAt, nil
}

// Consume atomically validates rawTicket against fileID and expiration, deleting the ticket
// immediately upon first valid use (or upon expiration) so tickets are strictly single-use.
func (s *DownloadTicketStore) Consume(rawTicket, fileID string) (DownloadTicketClaim, bool) {
	if rawTicket == "" || fileID == "" {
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

	if claim.FileID != fileID {
		return DownloadTicketClaim{}, false
	}

	delete(s.entries, hash)
	return claim, true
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
