package entity

import (
	"time"

	"github.com/google/uuid"
)

// Supported category direction types.
const (
	CategoryTypeIncome  = "income"
	CategoryTypeExpense = "expense"
)

// Category represents either a system default category (UserID == nil) or a user-owned category.
type Category struct {
	ID        uuid.UUID
	UserID    *uuid.UUID
	Name      string
	Type      string
	Icon      *string
	Color     *string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// IsSystem reports whether the category is a read-only system default.
func (c Category) IsSystem() bool {
	return c.UserID == nil
}
