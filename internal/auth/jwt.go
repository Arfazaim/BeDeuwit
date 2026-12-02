package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// JWTManager issues and verifies HS256-signed JWT access tokens.
type JWTManager struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

// NewJWTManager constructs a JWTManager with a pinned HS256 secret, token TTL, and clock function.
func NewJWTManager(secret string, ttl time.Duration, now func() time.Time) (*JWTManager, error) {
	if secret == "" {
		return nil, errors.New("jwt secret must not be empty")
	}
	if ttl <= 0 {
		return nil, errors.New("jwt ttl must be positive")
	}
	if now == nil {
		now = time.Now
	}
	return &JWTManager{
		secret: []byte(secret),
		ttl:    ttl,
		now:    now,
	}, nil
}

// IssueAccessToken creates a signed HS256 JWT carrying sub, iat, exp, and jti claims.
func (m *JWTManager) IssueAccessToken(userID uuid.UUID) (string, int64, error) {
	if userID == uuid.Nil {
		return "", 0, errors.New("user id must not be nil")
	}

	jti, err := uuid.NewV7()
	if err != nil {
		jti = uuid.New()
	}

	issuedAt := m.now().UTC()
	expiresAt := issuedAt.Add(m.ttl)

	claims := jwt.RegisteredClaims{
		Subject:   userID.String(),
		IssuedAt:  jwt.NewNumericDate(issuedAt),
		ExpiresAt: jwt.NewNumericDate(expiresAt),
		ID:        jti.String(),
	}

	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(m.secret)
	if err != nil {
		return "", 0, fmt.Errorf("sign access token: %w", err)
	}

	return signed, int64(m.ttl.Seconds()), nil
}

// VerifyAccessToken validates signature, pinned HS256 algorithm, expiry, and claims, returning the authenticated user ID.
func (m *JWTManager) VerifyAccessToken(tokenStr string) (uuid.UUID, error) {
	if tokenStr == "" {
		return uuid.Nil, errors.New("empty access token")
	}

	var claims jwt.RegisteredClaims
	parsed, err := jwt.ParseWithClaims(
		tokenStr,
		&claims,
		func(_ *jwt.Token) (any, error) {
			return m.secret, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithTimeFunc(m.now),
	)
	if err != nil || !parsed.Valid {
		return uuid.Nil, fmt.Errorf("verify access token: %w", err)
	}

	if claims.ID == "" {
		return uuid.Nil, errors.New("missing jti claim")
	}

	userID, err := uuid.Parse(claims.Subject)
	if err != nil || userID == uuid.Nil {
		return uuid.Nil, errors.New("invalid sub claim")
	}

	return userID, nil
}
