package security

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestArgon2idHashAndVerify(t *testing.T) {
	hasher := DefaultPasswordHasher()

	h1, err := hasher.Hash("SuperSecretPass123!")
	if err != nil {
		t.Fatalf("Hash 1 error: %v", err)
	}
	h2, err := hasher.Hash("SuperSecretPass123!")
	if err != nil {
		t.Fatalf("Hash 2 error: %v", err)
	}
	if h1 == h2 {
		t.Fatalf("expected distinct salts/hashes for identical passwords")
	}
	if !strings.HasPrefix(h1, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Errorf("unexpected PHC format: %s", h1)
	}

	ok, err := hasher.Verify("SuperSecretPass123!", h1)
	if err != nil || !ok {
		t.Fatalf("Verify valid password = (%v, %v), want (true, nil)", ok, err)
	}

	ok, err = hasher.Verify("WrongPassword!", h1)
	if err != nil || ok {
		t.Fatalf("Verify wrong password = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestGenerateTempPassword(t *testing.T) {
	p1, err := GenerateTempPassword(16)
	if err != nil {
		t.Fatalf("GenerateTempPassword 1 error: %v", err)
	}
	p2, err := GenerateTempPassword(16)
	if err != nil {
		t.Fatalf("GenerateTempPassword 2 error: %v", err)
	}
	if len(p1) != 16 {
		t.Errorf("len(p1) = %d, want 16", len(p1))
	}
	if p1 == p2 {
		t.Errorf("expected two generated passwords to differ")
	}
	for _, forbidden := range []string{"0", "O", "l", "1", "I"} {
		if strings.Contains(p1, forbidden) {
			t.Errorf("generated temp password %q contains ambiguous char %q", p1, forbidden)
		}
	}
}

func TestTokenManagerIssueParseAndExpiration(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"
	tm, err := NewTokenManager(secret, 15*time.Minute)
	if err != nil {
		t.Fatalf("NewTokenManager error: %v", err)
	}

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	tm.nowFn = func() time.Time { return now }

	tok, err := tm.IssueAccessToken("user-1", "sess-1", true)
	if err != nil {
		t.Fatalf("IssueAccessToken error: %v", err)
	}

	claims, err := tm.ParseAccessToken(tok)
	if err != nil {
		t.Fatalf("ParseAccessToken error: %v", err)
	}
	if claims.Subject != "user-1" || claims.SessionID != "sess-1" || !claims.MustChangePassword {
		t.Errorf("unexpected claims: %+v", claims)
	}

	// Tampered token must fail.
	if _, err := tm.ParseAccessToken(tok + "x"); err == nil {
		t.Fatalf("expected error for tampered token")
	}

	// Token signed with another secret must fail.
	otherTM, _ := NewTokenManager("fedcba9876543210fedcba9876543210", 15*time.Minute)
	otherTM.nowFn = tm.nowFn
	if _, err := otherTM.ParseAccessToken(tok); err == nil {
		t.Fatalf("expected error for token signed with wrong secret")
	}

	// Expired token must fail.
	tm.nowFn = func() time.Time { return now.Add(16 * time.Minute) }
	if _, err := tm.ParseAccessToken(tok); err == nil {
		t.Fatalf("expected error for expired token")
	}
}

func TestShareUnlockTokenPasswordFingerprintBinding(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"
	tm, err := NewTokenManager(secret, 15*time.Minute)
	if err != nil {
		t.Fatalf("NewTokenManager error: %v", err)
	}

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	tm.nowFn = func() time.Time { return now }

	hashA := "$argon2id$v=19$m=65536,t=3,p=2$saltA$hashA"
	hashB := "$argon2id$v=19$m=65536,t=3,p=2$saltB$hashB"

	fpA := PasswordHashFingerprint(hashA)
	fpB := PasswordHashFingerprint(hashB)
	if len(fpA) != 32 || len(fpB) != 32 || fpA == fpB {
		t.Fatalf("unexpected password hash fingerprints: fpA=%q fpB=%q", fpA, fpB)
	}
	if PasswordHashFingerprint("") != "" {
		t.Fatalf("expected empty fingerprint for empty hash")
	}

	tok, err := tm.IssueShareUnlockToken("share-1", "link-tok-1", hashA, ShareUnlockTokenTTL)
	if err != nil {
		t.Fatalf("IssueShareUnlockToken: %v", err)
	}

	// Valid against matching shareID, linkToken, and password hash.
	if err := tm.VerifyShareUnlockToken(tok, "share-1", "link-tok-1", hashA); err != nil {
		t.Fatalf("expected valid share unlock token, got: %v", err)
	}

	// Changing password hash immediately invalidates prior unlock token.
	if err := tm.VerifyShareUnlockToken(tok, "share-1", "link-tok-1", hashB); err == nil {
		t.Fatalf("expected error when password hash changed")
	}

	// Wrong shareID or linkToken fails.
	if err := tm.VerifyShareUnlockToken(tok, "share-2", "link-tok-1", hashA); err == nil {
		t.Fatalf("expected error for wrong shareID")
	}
	if err := tm.VerifyShareUnlockToken(tok, "share-1", "link-tok-2", hashA); err == nil {
		t.Fatalf("expected error for wrong linkToken")
	}

	// Empty expected hash or token issued without password hash must be rejected.
	if err := tm.VerifyShareUnlockToken(tok, "share-1", "link-tok-1", ""); err == nil {
		t.Fatalf("expected error for empty expected password hash")
	}
	emptyHashTok, err := tm.IssueShareUnlockToken("share-1", "link-tok-1", "", ShareUnlockTokenTTL)
	if err != nil {
		t.Fatalf("IssueShareUnlockToken empty hash: %v", err)
	}
	if err := tm.VerifyShareUnlockToken(emptyHashTok, "share-1", "link-tok-1", hashA); err == nil {
		t.Fatalf("expected token without password fingerprint to be rejected")
	}
	if err := tm.VerifyShareUnlockToken(emptyHashTok, "share-1", "link-tok-1", ""); err == nil {
		t.Fatalf("expected empty-hash token to be rejected even with empty expected hash")
	}

	// Expired unlock token must fail.
	tm.nowFn = func() time.Time { return now.Add(ShareUnlockTokenTTL + time.Second) }
	if err := tm.VerifyShareUnlockToken(tok, "share-1", "link-tok-1", hashA); err == nil {
		t.Fatalf("expected error for expired unlock token")
	}
}

func TestOpaqueTokenAndHash(t *testing.T) {
	t1, err := GenerateOpaqueToken(32)
	if err != nil {
		t.Fatalf("GenerateOpaqueToken error: %v", err)
	}
	t2, err := GenerateOpaqueToken(32)
	if err != nil {
		t.Fatalf("GenerateOpaqueToken error: %v", err)
	}
	if t1 == t2 {
		t.Fatalf("expected distinct opaque tokens")
	}
	if h1, h2 := HashToken(t1), HashToken(t1); h1 != h2 || len(h1) != 64 {
		t.Fatalf("unexpected SHA-256 token hash: %q", h1)
	}
}

func TestRateLimiterAllowBlockAndRecover(t *testing.T) {
	rl := NewRateLimiter(3, time.Minute)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	rl.nowFn = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if ok, _ := rl.Allow("127.0.0.1"); !ok {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
	}

	ok, retryAfter := rl.Allow("127.0.0.1")
	if ok {
		t.Fatalf("4th attempt should be blocked")
	}
	if retryAfter <= 0 {
		t.Errorf("retryAfter = %v, want > 0", retryAfter)
	}

	// Another IP is unaffected.
	if ok, _ := rl.Allow("10.0.0.5"); !ok {
		t.Fatalf("different key should be allowed")
	}

	// After window expires, original key recovers.
	now = now.Add(61 * time.Second)
	if ok, _ := rl.Allow("127.0.0.1"); !ok {
		t.Fatalf("key should recover after window elapses")
	}
}

func TestRateLimiterBoundedMaxEntries(t *testing.T) {
	rl := NewRateLimiterWithMaxEntries(5, time.Minute, 10)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	rl.nowFn = func() time.Time { return now }

	for i := 0; i < 50; i++ {
		now = now.Add(time.Millisecond)
		if ok, _ := rl.Allow(fmt.Sprintf("ip-%d", i)); !ok {
			t.Fatalf("expected key %d to be allowed", i)
		}
	}
	if rl.Len() > 10 {
		t.Fatalf("RateLimiter map grew to %d entries, want <= 10", rl.Len())
	}
}

func TestPasswordHasherConcurrencyCap(t *testing.T) {
	hasher := NewPasswordHasher(Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
	hash, err := hasher.Hash("ConcurrentSecret123!")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := hasher.Verify("ConcurrentSecret123!", hash)
			if err != nil || !ok {
				t.Errorf("concurrent Verify = (%v, %v), want (true, nil)", ok, err)
			}
		}()
	}
	wg.Wait()
}

func TestRateLimiterZeroOrNegativeLimitNoPanic(t *testing.T) {
	for _, lim := range []int{0, -1, -100} {
		rl := NewRateLimiter(lim, time.Minute)
		now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
		rl.nowFn = func() time.Time { return now }

		ok, retryAfter := rl.Allow("ip-1")
		if !ok || retryAfter != 0 {
			t.Fatalf("limit=%d first Allow = (%v, %v), want (true, 0)", lim, ok, retryAfter)
		}
		ok, retryAfter = rl.Allow("ip-1")
		if ok || retryAfter < time.Second {
			t.Fatalf("limit=%d second Allow = (%v, %v), want (false, >=1s)", lim, ok, retryAfter)
		}
	}

	// Even a directly constructed struct with limit <= 0 must not panic.
	raw := &RateLimiter{
		limit:      0,
		window:     time.Minute,
		maxEntries: 10,
		nowFn:      time.Now,
		entries:    make(map[string][]time.Time),
	}
	if ok, _ := raw.Allow("ip-raw"); !ok {
		t.Fatalf("expected first Allow on raw limiter with limit=0 to normalize to 1")
	}
	if ok, retryAfter := raw.Allow("ip-raw"); ok || retryAfter < time.Second {
		t.Fatalf("expected second Allow on raw limiter to be denied without panic, got (%v, %v)", ok, retryAfter)
	}
}

func TestRateLimiterBlockedKeyNotEvictedByKeyFlood(t *testing.T) {
	rl := NewRateLimiterWithMaxEntries(5, time.Minute, defaultRateLimiterMaxEntries)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	rl.nowFn = func() time.Time { return now }

	targetKey := "share_unlock:198.51.100.10:real-token"
	for i := 0; i < 5; i++ {
		if ok, _ := rl.Allow(targetKey); !ok {
			t.Fatalf("attempt %d on targetKey should be allowed", i+1)
		}
	}
	if ok, _ := rl.Allow(targetKey); ok {
		t.Fatalf("targetKey should now be blocked")
	}

	// Flood 10,000+ distinct random tokens from the same IP.
	for i := 0; i < defaultRateLimiterMaxEntries+500; i++ {
		now = now.Add(time.Microsecond)
		_, _ = rl.Allow(fmt.Sprintf("share_unlock:198.51.100.10:junk-%d", i))
	}

	if rl.Len() > defaultRateLimiterMaxEntries {
		t.Fatalf("RateLimiter grew beyond maxEntries: %d > %d", rl.Len(), defaultRateLimiterMaxEntries)
	}

	// Real targetKey MUST STILL BE BLOCKED — key rotation flood must not evict blocked entries.
	if ok, retryAfter := rl.Allow(targetKey); ok || retryAfter < time.Second {
		t.Fatalf("blocked targetKey was evicted by 10,000-token flood: Allow = (%v, %v)", ok, retryAfter)
	}
}

func TestPasswordHasherContextCancellation(t *testing.T) {
	hasher := NewPasswordHasher(Argon2Params{Time: 1, Memory: 8 * 1024, Threads: 1, SaltLen: 16, KeyLen: 32})
	validHash, err := hasher.Hash("CancelTest#123")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}

	// Pre-cancelled context must fail immediately for both HashContext and VerifyContext.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := hasher.HashContext(canceledCtx, "CancelTest#123"); !errors.Is(err, context.Canceled) {
		t.Fatalf("HashContext with cancelled ctx err = %v, want context.Canceled", err)
	}
	if _, err := hasher.VerifyContext(canceledCtx, "CancelTest#123", validHash); !errors.Is(err, context.Canceled) {
		t.Fatalf("VerifyContext with cancelled ctx err = %v, want context.Canceled", err)
	}

	// Saturate all semaphore slots and verify a waiting caller returns promptly when ctx expires.
	for i := 0; i < cap(hasher.sem); i++ {
		hasher.sem <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(hasher.sem); i++ {
			<-hasher.sem
		}
	}()

	waitCtx, waitCancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer waitCancel()
	if _, err := hasher.VerifyContext(waitCtx, "CancelTest#123", validHash); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("VerifyContext while saturated err = %v, want context.DeadlineExceeded", err)
	}
	waitCtx2, waitCancel2 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer waitCancel2()
	if _, err := hasher.HashContext(waitCtx2, "CancelTest#123"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("HashContext while saturated err = %v, want context.DeadlineExceeded", err)
	}
}
