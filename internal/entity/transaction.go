package entity

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Transaction direction types.
const (
	TransactionTypeIncome      = "income"
	TransactionTypeExpense     = "expense"
	TransactionTypeTransferIn  = "transfer_in"
	TransactionTypeTransferOut = "transfer_out"
)

// Transaction origin sources.
const (
	TransactionSourceManual = "manual"
	TransactionSourceShare  = "share"
	TransactionSourceCamera = "camera"
)

// Transaction represents a single financial ledger entry on an account.
// Amount is always strictly positive; SignedEffect returns the signed balance delta.
type Transaction struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	AccountID      uuid.UUID
	CategoryID     *uuid.UUID
	Type           string
	Amount         decimal.Decimal
	OccurredAt     time.Time
	Merchant       *string
	Note           *string
	Source         string
	ReceiptID      *uuid.UUID
	TransferID     *uuid.UUID
	IdempotencyKey *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	DeletedAt      *time.Time
}

// IsTransfer reports whether the transaction is one leg of an inter-account transfer.
func (t Transaction) IsTransfer() bool {
	return t.TransferID != nil || t.Type == TransactionTypeTransferIn || t.Type == TransactionTypeTransferOut
}

// SignedEffect returns the signed impact of this transaction on its account's balance.
func (t Transaction) SignedEffect() decimal.Decimal {
	switch t.Type {
	case TransactionTypeIncome, TransactionTypeTransferIn:
		return t.Amount
	default:
		return t.Amount.Neg()
	}
}

// Transfer groups the linked legs created by an inter-account money transfer (plus optional fee expense leg).
type Transfer struct {
	TransferID uuid.UUID
	OutLeg     Transaction
	InLeg      Transaction
	FeeLeg     *Transaction
}

// BalanceReconciliation compares an account's stored balance with opening_balance + sum(transactions).
type BalanceReconciliation struct {
	StoredBalance   decimal.Decimal
	ExpectedBalance decimal.Decimal
}

// IsBalanced reports whether StoredBalance equals ExpectedBalance.
func (r BalanceReconciliation) IsBalanced() bool {
	return r.StoredBalance.Equal(r.ExpectedBalance)
}

// TransactionFilter specifies query filters and keyset cursor parameters for listing transactions.
type TransactionFilter struct {
	AccountID        *uuid.UUID
	CategoryID       *uuid.UUID
	Type             *string
	From             *time.Time
	To               *time.Time
	SearchPattern    *string
	CursorOccurredAt *time.Time
	CursorID         *uuid.UUID
	Limit            int32
}
