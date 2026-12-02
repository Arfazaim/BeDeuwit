package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

const refreshTokenBytes = 32

// RefreshTokenManager implements refresh token generation and SHA-256 hashing.
type RefreshTokenManager struct{}

// NewRefreshTokenManager returns a stateless RefreshTokenManager.
func NewRefreshTokenManager() *RefreshTokenManager {
	return &RefreshTokenManager{}
}

// Generate produces a 32-byte random opaque token and its SHA-256 hex digest.
func (RefreshTokenManager) Generate() (raw string, hash string, err error) {
	return GenerateRefreshToken()
}

// Hash computes the hex-encoded SHA-256 digest of raw.
func (RefreshTokenManager) Hash(raw string) string {
	return HashRefreshToken(raw)
}

// GenerateRefreshToken produces a 32-byte cryptographically random URL-safe token and its SHA-256 hex hash.
func GenerateRefreshToken() (raw string, hash string, err error) {
	buf := make([]byte, refreshTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("generate refresh token bytes: %w", err)
	}
	raw = base64.RawURLEncoding.EncodeToString(buf)
	return raw, HashRefreshToken(raw), nil
}

// HashRefreshToken computes the hex-encoded SHA-256 digest of an opaque refresh token.
func HashRefreshToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
