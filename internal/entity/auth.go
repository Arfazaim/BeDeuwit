package entity

import (
	"time"

	"github.com/google/uuid"
)

// RefreshToken represents a persisted, hashed refresh token belonging to a rotation family.
type RefreshToken struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	TokenHash string
	FamilyID  uuid.UUID
	ExpiresAt time.Time
	RevokedAt *time.Time
	UserAgent *string
	CreatedAt time.Time
}

// TokenPair holds a newly issued JWT access token and opaque refresh token.
type TokenPair struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int64
}

// AuthResult combines an authenticated user profile with a freshly issued token pair.
type AuthResult struct {
	User   User
	Tokens TokenPair
}
