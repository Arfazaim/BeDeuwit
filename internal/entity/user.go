// Package entity defines pure domain types free of transport or persistence concerns.
package entity

import (
	"time"

	"github.com/google/uuid"
)

// User represents a registered BeDuwit user.
type User struct {
	ID           uuid.UUID
	Email        string
	PasswordHash string
	Name         string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	DeletedAt    *time.Time
}
