package dto

import (
	"time"

	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/entity"
)

// CreateAccountRequest is the JSON body for POST /api/v1/accounts.
// OpeningBalance is a string (never a JSON number) per AGENTS.md §5.
type CreateAccountRequest struct {
	Name           string `json:"name" binding:"required,max=100"`
	Type           string `json:"type" binding:"required,oneof=bank ewallet cash"`
	Currency       string `json:"currency" binding:"omitempty,len=3"`
	OpeningBalance string `json:"opening_balance"`
}

// UpdateAccountRequest is the JSON body for PATCH /api/v1/accounts/:id.
type UpdateAccountRequest struct {
	Name       *string `json:"name" binding:"omitempty,max=100"`
	Type       *string `json:"type" binding:"omitempty,oneof=bank ewallet cash"`
	IsArchived *bool   `json:"is_archived"`
}

// AccountResponse represents an account in API responses with string-formatted money fields.
type AccountResponse struct {
	ID             uuid.UUID `json:"id"`
	Name           string    `json:"name"`
	Type           string    `json:"type"`
	Currency       string    `json:"currency"`
	OpeningBalance string    `json:"opening_balance"`
	Balance        string    `json:"balance"`
	IsArchived     bool      `json:"is_archived"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// NewAccountResponse maps an entity.Account to AccountResponse.
func NewAccountResponse(acc entity.Account) AccountResponse {
	return AccountResponse{
		ID:             acc.ID,
		Name:           acc.Name,
		Type:           acc.Type,
		Currency:       acc.Currency,
		OpeningBalance: acc.OpeningBalance.StringFixed(2),
		Balance:        acc.Balance.StringFixed(2),
		IsArchived:     acc.IsArchived,
		CreatedAt:      acc.CreatedAt.UTC(),
		UpdatedAt:      acc.UpdatedAt.UTC(),
	}
}

// NewAccountListResponse maps a slice of entity.Account to a non-nil slice of AccountResponse.
func NewAccountListResponse(accounts []entity.Account) []AccountResponse {
	out := make([]AccountResponse, len(accounts))
	for i, acc := range accounts {
		out[i] = NewAccountResponse(acc)
	}
	return out
}
