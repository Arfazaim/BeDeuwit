package dto

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/entity"
)

// NullableUUID distinguishes an omitted JSON field (Set == false) from explicit null (Set == true, Value == nil).
type NullableUUID struct {
	Set   bool
	Value *uuid.UUID
}

// UnmarshalJSON implements json.Unmarshaler for tri-state UUID patch fields.
func (n *NullableUUID) UnmarshalJSON(data []byte) error {
	n.Set = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		n.Value = nil
		return nil
	}
	var id uuid.UUID
	if err := json.Unmarshal(trimmed, &id); err != nil {
		return err
	}
	n.Value = &id
	return nil
}

// CreateTransactionRequest is the JSON body for POST /api/v1/transactions.
// Amount is a string (never a JSON number) per AGENTS.md §5.
type CreateTransactionRequest struct {
	AccountID  uuid.UUID  `json:"account_id" binding:"required"`
	CategoryID *uuid.UUID `json:"category_id"`
	ReceiptID  *uuid.UUID `json:"receipt_id"`
	Type       string     `json:"type" binding:"required,oneof=income expense"`
	Amount     string     `json:"amount" binding:"required"`
	OccurredAt time.Time  `json:"occurred_at" binding:"required"`
	Merchant   *string    `json:"merchant" binding:"omitempty,max=200"`
	Note       *string    `json:"note" binding:"omitempty,max=1000"`
	Source     string     `json:"source" binding:"omitempty,oneof=manual share camera"`
}

// UpdateTransactionRequest is the JSON body for PATCH /api/v1/transactions/:id.
type UpdateTransactionRequest struct {
	AccountID  *uuid.UUID   `json:"account_id"`
	CategoryID NullableUUID `json:"category_id"`
	Type       *string      `json:"type" binding:"omitempty,oneof=income expense"`
	Amount     *string      `json:"amount"`
	OccurredAt *time.Time   `json:"occurred_at"`
	Merchant   *string      `json:"merchant" binding:"omitempty,max=200"`
	Note       *string      `json:"note" binding:"omitempty,max=1000"`
}

// CreateTransferRequest is the JSON body for POST /api/v1/transfers.
type CreateTransferRequest struct {
	FromAccountID uuid.UUID  `json:"from_account_id" binding:"required"`
	ToAccountID   uuid.UUID  `json:"to_account_id" binding:"required"`
	Amount        string     `json:"amount" binding:"required"`
	Fee           *string    `json:"fee"`
	FeeCategoryID *uuid.UUID `json:"fee_category_id"`
	OccurredAt    time.Time  `json:"occurred_at" binding:"required"`
	Note          *string    `json:"note" binding:"omitempty,max=1000"`
}

// AdjustBalanceRequest is the JSON body for POST /api/v1/accounts/:id/adjust-balance.
type AdjustBalanceRequest struct {
	ActualBalance string     `json:"actual_balance" binding:"required"`
	CategoryID    *uuid.UUID `json:"category_id"`
	OccurredAt    *time.Time `json:"occurred_at"`
	Note          *string    `json:"note" binding:"omitempty,max=1000"`
}

// TransactionResponse represents a transaction in API responses with string-formatted money.
type TransactionResponse struct {
	ID         uuid.UUID  `json:"id"`
	AccountID  uuid.UUID  `json:"account_id"`
	CategoryID *uuid.UUID `json:"category_id"`
	Type       string     `json:"type"`
	Amount     string     `json:"amount"`
	OccurredAt time.Time  `json:"occurred_at"`
	Merchant   *string    `json:"merchant"`
	Note       *string    `json:"note"`
	Source     string     `json:"source"`
	ReceiptID  *uuid.UUID `json:"receipt_id"`
	TransferID *uuid.UUID `json:"transfer_id"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// TransferResponse groups the legs created by POST /api/v1/transfers.
type TransferResponse struct {
	TransferID uuid.UUID            `json:"transfer_id"`
	OutLeg     TransactionResponse  `json:"out_leg"`
	InLeg      TransactionResponse  `json:"in_leg"`
	FeeLeg     *TransactionResponse `json:"fee_leg,omitempty"`
}

// CursorMeta carries cursor pagination metadata inside the standard response envelope.
type CursorMeta struct {
	NextCursor *string `json:"next_cursor"`
}

// NewTransactionResponse maps an entity.Transaction to TransactionResponse.
func NewTransactionResponse(tx entity.Transaction) TransactionResponse {
	return TransactionResponse{
		ID:         tx.ID,
		AccountID:  tx.AccountID,
		CategoryID: tx.CategoryID,
		Type:       tx.Type,
		Amount:     tx.Amount.StringFixed(2),
		OccurredAt: tx.OccurredAt.UTC(),
		Merchant:   tx.Merchant,
		Note:       tx.Note,
		Source:     tx.Source,
		ReceiptID:  tx.ReceiptID,
		TransferID: tx.TransferID,
		CreatedAt:  tx.CreatedAt.UTC(),
		UpdatedAt:  tx.UpdatedAt.UTC(),
	}
}

// NewTransactionListResponse maps a slice of entity.Transaction to a non-nil slice of TransactionResponse.
func NewTransactionListResponse(items []entity.Transaction) []TransactionResponse {
	out := make([]TransactionResponse, len(items))
	for i, tx := range items {
		out[i] = NewTransactionResponse(tx)
	}
	return out
}

// NewTransferResponse maps an entity.Transfer to TransferResponse.
func NewTransferResponse(tr entity.Transfer) TransferResponse {
	resp := TransferResponse{
		TransferID: tr.TransferID,
		OutLeg:     NewTransactionResponse(tr.OutLeg),
		InLeg:      NewTransactionResponse(tr.InLeg),
	}
	if tr.FeeLeg != nil {
		feeResp := NewTransactionResponse(*tr.FeeLeg)
		resp.FeeLeg = &feeResp
	}
	return resp
}
