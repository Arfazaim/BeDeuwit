package entity

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Supported account types and default currency.
const (
	AccountTypeBank    = "bank"
	AccountTypeEWallet = "ewallet"
	AccountTypeCash    = "cash"

	DefaultCurrency = "IDR"
)

// Account represents a user-owned financial account (bank, e-wallet, or cash).
type Account struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	Name           string
	Type           string
	Currency       string
	OpeningBalance decimal.Decimal
	Balance        decimal.Decimal
	IsArchived     bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
}
