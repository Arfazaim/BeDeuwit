// Package auth implements password hashing, JWT issuing/verification, and opaque refresh token helpers.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemoryKiB uint32 = 64 * 1024 // 64 MiB
	argonTime      uint32 = 1
	argonThreads   uint8  = 2
	argonKeyLen    uint32 = 32
	argonSaltLen          = 16
	maxArgonMemory uint32 = 256 * 1024
	maxArgonTime   uint32 = 10
)

var errInvalidHashFormat = errors.New("invalid argon2id hash format")

// PasswordHasher hashes and verifies passwords using Argon2id with per-user random salts.
type PasswordHasher struct {
	dummyHash string
}

// NewPasswordHasher creates a PasswordHasher and precomputes a dummy hash for constant-time user-miss checks.
func NewPasswordHasher() (*PasswordHasher, error) {
	h := &PasswordHasher{}
	dummy, err := h.Hash("beduwit-dummy-password-placeholder")
	if err != nil {
		return nil, fmt.Errorf("precompute dummy hash: %w", err)
	}
	h.dummyHash = dummy
	return h, nil
}

// Hash derives a PHC-formatted Argon2id hash with a fresh 16-byte random salt.
func (h *PasswordHasher) Hash(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}

	sum := argon2.IDKey([]byte(password), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)

	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemoryKiB,
		argonTime,
		argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(sum),
	), nil
}

// Verify checks password against a PHC-formatted Argon2id hash in constant time.
func (h *PasswordHasher) Verify(password, encodedHash string) (bool, error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errInvalidHashFormat
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errInvalidHashFormat
	}

	var memory, iterations uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &threads); err != nil {
		return false, errInvalidHashFormat
	}
	if memory == 0 || memory > maxArgonMemory || iterations == 0 || iterations > maxArgonTime || threads == 0 {
		return false, errInvalidHashFormat
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return false, errInvalidHashFormat
	}

	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expected) == 0 {
		return false, errInvalidHashFormat
	}

	computed := argon2.IDKey([]byte(password), salt, iterations, memory, threads, uint32(len(expected)))
	return subtle.ConstantTimeCompare(computed, expected) == 1, nil
}

// DummyVerify performs an Argon2id computation against a dummy hash to equalize timing when a user does not exist.
func (h *PasswordHasher) DummyVerify(password string) {
	_, _ = h.Verify(password, h.dummyHash)
}
