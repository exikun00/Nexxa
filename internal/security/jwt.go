package security

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	DefaultAccessTokenTTL = 15 * time.Minute
	ShareUnlockTokenTTL   = 10 * time.Minute
)

// AccessClaims holds the signed JWT claims for an authenticated Nexxa access token.
type AccessClaims struct {
	SessionID          string `json:"sid"`
	MustChangePassword bool   `json:"mcp"`
	jwt.RegisteredClaims
}

// ShareUnlockClaims holds signed ephemeral JWT claims authorizing download of a password-protected share.
type ShareUnlockClaims struct {
	Purpose   string `json:"pur"`
	ShareID   string `json:"shid"`
	LinkToken string `json:"ltok"`
	jwt.RegisteredClaims
}

// TokenManager issues and validates HS256 JWT access tokens and ephemeral share unlock tokens.
type TokenManager struct {
	secret []byte
	ttl    time.Duration
	nowFn  func() time.Time
}

// NewTokenManager creates a TokenManager using an HS256 signing secret.
func NewTokenManager(secret string, ttl time.Duration) (*TokenManager, error) {
	if len(secret) < 32 {
		return nil, errors.New("jwt signing secret must be at least 32 bytes")
	}
	if ttl <= 0 {
		ttl = DefaultAccessTokenTTL
	}
	return &TokenManager{
		secret: []byte(secret),
		ttl:    ttl,
		nowFn:  time.Now,
	}, nil
}

// TTL returns the configured access token lifetime.
func (m *TokenManager) TTL() time.Duration {
	return m.ttl
}

// IssueAccessToken signs a new HS256 access token for the given user and session.
func (m *TokenManager) IssueAccessToken(userID, sessionID string, mustChangePassword bool) (string, error) {
	now := m.nowFn().UTC()
	claims := AccessClaims{
		SessionID:          sessionID,
		MustChangePassword: mustChangePassword,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(m.ttl)),
		},
	}

	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(m.secret)
	if err != nil {
		return "", fmt.Errorf("sign access token: %w", err)
	}
	return signed, nil
}

// ParseAccessToken validates an HS256 JWT access token and extracts its claims.
func (m *TokenManager) ParseAccessToken(tokenStr string) (AccessClaims, error) {
	var claims AccessClaims
	parsed, err := jwt.ParseWithClaims(
		tokenStr,
		&claims,
		func(t *jwt.Token) (any, error) {
			if t.Method != jwt.SigningMethodHS256 {
				return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
			}
			return m.secret, nil
		},
		jwt.WithTimeFunc(m.nowFn),
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
	)
	if err != nil {
		return AccessClaims{}, err
	}
	if !parsed.Valid || claims.Subject == "" || claims.SessionID == "" {
		return AccessClaims{}, errors.New("invalid access token claims")
	}
	return claims, nil
}

// IssueShareUnlockToken signs an ephemeral HS256 token bound strictly to a specific shareID and linkToken.
func (m *TokenManager) IssueShareUnlockToken(shareID, linkToken string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		ttl = ShareUnlockTokenTTL
	}
	now := m.nowFn().UTC()
	claims := ShareUnlockClaims{
		Purpose:   "share_unlock",
		ShareID:   shareID,
		LinkToken: linkToken,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(m.secret)
	if err != nil {
		return "", fmt.Errorf("sign share unlock token: %w", err)
	}
	return signed, nil
}

// VerifyShareUnlockToken validates an ephemeral unlock token against expectedShareID and expectedLinkToken.
func (m *TokenManager) VerifyShareUnlockToken(rawToken, expectedShareID, expectedLinkToken string) error {
	if rawToken == "" {
		return errors.New("missing share unlock token")
	}
	var claims ShareUnlockClaims
	parsed, err := jwt.ParseWithClaims(
		rawToken,
		&claims,
		func(t *jwt.Token) (any, error) {
			if t.Method != jwt.SigningMethodHS256 {
				return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
			}
			return m.secret, nil
		},
		jwt.WithTimeFunc(m.nowFn),
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
	)
	if err != nil {
		return err
	}
	if !parsed.Valid || claims.Purpose != "share_unlock" || claims.ShareID != expectedShareID || claims.LinkToken != expectedLinkToken {
		return errors.New("invalid share unlock token")
	}
	return nil
}
