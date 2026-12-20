package security

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	tempPasswordAlphabet      = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghjkmnpqrstuvwxyz23456789"
	defaultArgon2Concurrency  = 4
)

// Argon2Params configures Argon2id key derivation cost.
type Argon2Params struct {
	Time    uint32
	Memory  uint32 // KiB
	Threads uint8
	SaltLen uint32
	KeyLen  uint32
}

// DefaultArgon2Params returns production-safe Argon2id parameters (time=3, 64 MiB, 2 threads).
func DefaultArgon2Params() Argon2Params {
	return Argon2Params{
		Time:    3,
		Memory:  64 * 1024,
		Threads: 2,
		SaltLen: 16,
		KeyLen:  32,
	}
}

// PasswordHasher hashes and verifies passwords with Argon2id under a bounded concurrency cap.
type PasswordHasher struct {
	params Argon2Params
	sem    chan struct{}
}

// NewPasswordHasher creates a PasswordHasher with custom Argon2id parameters.
func NewPasswordHasher(params Argon2Params) *PasswordHasher {
	return &PasswordHasher{
		params: params,
		sem:    make(chan struct{}, defaultArgon2Concurrency),
	}
}

func (h *PasswordHasher) acquireContext(ctx context.Context) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if h.sem == nil {
		return func() {}, nil
	}
	select {
	case h.sem <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-h.sem
			return nil, err
		}
		return func() { <-h.sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// DefaultPasswordHasher creates a PasswordHasher with production-safe defaults.
func DefaultPasswordHasher() *PasswordHasher {
	return NewPasswordHasher(DefaultArgon2Params())
}

// Hash derives a PHC-formatted Argon2id hash with a fresh cryptographically random salt.
func (h *PasswordHasher) Hash(plain string) (string, error) {
	return h.HashContext(context.Background(), plain)
}

// HashContext derives a PHC-formatted Argon2id hash, respecting ctx cancellation while waiting for a concurrency slot.
func (h *PasswordHasher) HashContext(ctx context.Context, plain string) (string, error) {
	if plain == "" {
		return "", errors.New("password must not be empty")
	}
	salt := make([]byte, h.params.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate argon2 salt: %w", err)
	}

	release, err := h.acquireContext(ctx)
	if err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(plain), salt, h.params.Time, h.params.Memory, h.params.Threads, h.params.KeyLen)
	release()

	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Key := base64.RawStdEncoding.EncodeToString(key)

	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		h.params.Memory,
		h.params.Time,
		h.params.Threads,
		b64Salt,
		b64Key,
	), nil
}

// Verify checks a plaintext password against a PHC-formatted Argon2id hash in constant time.
func (h *PasswordHasher) Verify(plain, encoded string) (bool, error) {
	return h.VerifyContext(context.Background(), plain, encoded)
}

// VerifyContext checks a plaintext password against a PHC-formatted Argon2id hash in constant time,
// respecting ctx cancellation while waiting for a concurrency slot.
func (h *PasswordHasher) VerifyContext(ctx context.Context, plain, encoded string) (bool, error) {
	params, salt, expectedKey, err := decodeArgon2Hash(encoded)
	if err != nil {
		return false, err
	}

	release, err := h.acquireContext(ctx)
	if err != nil {
		return false, err
	}
	derived := argon2.IDKey([]byte(plain), salt, params.Time, params.Memory, params.Threads, params.KeyLen)
	release()
	if len(derived) != len(expectedKey) {
		return false, nil
	}
	return subtle.ConstantTimeCompare(derived, expectedKey) == 1, nil
}

func decodeArgon2Hash(encoded string) (Argon2Params, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return Argon2Params{}, nil, nil, errors.New("invalid argon2id hash format")
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return Argon2Params{}, nil, nil, errors.New("unsupported argon2id version")
	}

	var params Argon2Params
	for _, kv := range strings.Split(parts[3], ",") {
		pair := strings.SplitN(kv, "=", 2)
		if len(pair) != 2 {
			return Argon2Params{}, nil, nil, errors.New("invalid argon2id parameter segment")
		}
		v, err := strconv.ParseUint(pair[1], 10, 32)
		if err != nil {
			return Argon2Params{}, nil, nil, fmt.Errorf("invalid argon2id parameter %q: %w", pair[0], err)
		}
		switch pair[0] {
		case "m":
			params.Memory = uint32(v)
		case "t":
			params.Time = uint32(v)
		case "p":
			params.Threads = uint8(v)
		default:
			return Argon2Params{}, nil, nil, fmt.Errorf("unknown argon2id parameter %q", pair[0])
		}
	}
	if params.Memory == 0 || params.Time == 0 || params.Threads == 0 {
		return Argon2Params{}, nil, nil, errors.New("incomplete argon2id parameters")
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return Argon2Params{}, nil, nil, fmt.Errorf("decode argon2 salt: %w", err)
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return Argon2Params{}, nil, nil, fmt.Errorf("decode argon2 key: %w", err)
	}
	params.SaltLen = uint32(len(salt))
	params.KeyLen = uint32(len(key))

	return params, salt, key, nil
}

// GenerateTempPassword generates a cryptographically random temporary password
// without visually ambiguous characters (0, O, l, 1, I).
func GenerateTempPassword(length int) (string, error) {
	if length <= 0 {
		return "", errors.New("password length must be positive")
	}
	maxIdx := big.NewInt(int64(len(tempPasswordAlphabet)))
	out := make([]byte, length)
	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", fmt.Errorf("generate random password char: %w", err)
		}
		out[i] = tempPasswordAlphabet[n.Int64()]
	}
	return string(out), nil
}
