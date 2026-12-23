package handler

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/dto"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/service"
)

// HeaderIdempotencyKey is the HTTP header carrying client-supplied idempotency keys on money-creating POST endpoints.
const HeaderIdempotencyKey = "Idempotency-Key"

// TransactionUseCase defines transaction and transfer operations consumed by TransactionHandler.
type TransactionUseCase interface {
	Create(ctx context.Context, userID uuid.UUID, in service.CreateTransactionInput) (entity.Transaction, bool, error)
	CreateTransfer(ctx context.Context, userID uuid.UUID, in service.CreateTransferInput) (entity.Transfer, bool, error)
	AdjustBalance(ctx context.Context, userID, accountID uuid.UUID, in service.AdjustBalanceInput) (entity.Transaction, bool, error)
	GetByID(ctx context.Context, userID, txID uuid.UUID) (entity.Transaction, error)
	List(ctx context.Context, userID uuid.UUID, in service.ListTransactionsInput) (service.TransactionPage, error)
	Update(ctx context.Context, userID, txID uuid.UUID, in service.UpdateTransactionInput) (entity.Transaction, error)
	Delete(ctx context.Context, userID, txID uuid.UUID) error
}

// TransactionHandler handles /api/v1/transactions and /api/v1/transfers endpoints.
type TransactionHandler struct {
	txs TransactionUseCase
}

// NewTransactionHandler constructs a TransactionHandler.
func NewTransactionHandler(txs TransactionUseCase) *TransactionHandler {
	return &TransactionHandler{txs: txs}
}

// List handles GET /api/v1/transactions.
func (h *TransactionHandler) List(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	var (
		in     service.ListTransactionsInput
		issues []apperror.FieldIssue
	)

	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n < 1 {
			issues = append(issues, apperror.FieldIssue{Field: "limit", Issue: "must be a positive integer"})
		} else {
			in.Limit = n
		}
	}

	if rawAcc := strings.TrimSpace(c.Query("account_id")); rawAcc != "" {
		id, err := uuid.Parse(rawAcc)
		if err != nil || id == uuid.Nil {
			issues = append(issues, apperror.FieldIssue{Field: "account_id", Issue: "must be a valid UUID"})
		} else {
			in.AccountID = &id
		}
	}

	if rawCat := strings.TrimSpace(c.Query("category_id")); rawCat != "" {
		id, err := uuid.Parse(rawCat)
		if err != nil || id == uuid.Nil {
			issues = append(issues, apperror.FieldIssue{Field: "category_id", Issue: "must be a valid UUID"})
		} else {
			in.CategoryID = &id
		}
	}

	if rawType := strings.TrimSpace(c.Query("type")); rawType != "" {
		in.Type = &rawType
	}

	if rawFrom := strings.TrimSpace(c.Query("from")); rawFrom != "" {
		ts, err := time.Parse(time.RFC3339, rawFrom)
		if err != nil {
			issues = append(issues, apperror.FieldIssue{Field: "from", Issue: "must be a valid RFC 3339 timestamp"})
		} else {
			utc := ts.UTC()
			in.From = &utc
		}
	}

	if rawTo := strings.TrimSpace(c.Query("to")); rawTo != "" {
		ts, err := time.Parse(time.RFC3339, rawTo)
		if err != nil {
			issues = append(issues, apperror.FieldIssue{Field: "to", Issue: "must be a valid RFC 3339 timestamp"})
		} else {
			utc := ts.UTC()
			in.To = &utc
		}
	}

	in.Query = c.Query("q")
	in.Cursor = c.Query("cursor")

	if len(issues) > 0 {
		RespondError(c, apperror.Validation("Invalid query parameters", issues...))
		return
	}

	page, err := h.txs.List(c.Request.Context(), userID, in)
	if err != nil {
		RespondError(c, err)
		return
	}

	OKWithMeta(c, dto.NewTransactionListResponse(page.Items), dto.CursorMeta{NextCursor: page.NextCursor})
}

// Create handles POST /api/v1/transactions.
func (h *TransactionHandler) Create(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	var req dto.CreateTransactionRequest
	if !bindJSON(c, &req) {
		return
	}

	tx, replayed, err := h.txs.Create(c.Request.Context(), userID, service.CreateTransactionInput{
		AccountID:      req.AccountID,
		CategoryID:     req.CategoryID,
		ReceiptID:      req.ReceiptID,
		Type:           req.Type,
		Amount:         req.Amount,
		OccurredAt:     req.OccurredAt,
		Merchant:       req.Merchant,
		Note:           req.Note,
		Source:         req.Source,
		IdempotencyKey: c.GetHeader(HeaderIdempotencyKey),
	})
	if err != nil {
		RespondError(c, err)
		return
	}

	resp := dto.NewTransactionResponse(tx)
	if replayed {
		OK(c, resp)
		return
	}
	Created(c, resp)
}

// GetByID handles GET /api/v1/transactions/:id.
func (h *TransactionHandler) GetByID(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	txID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	tx, err := h.txs.GetByID(c.Request.Context(), userID, txID)
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewTransactionResponse(tx))
}

// Update handles PATCH /api/v1/transactions/:id.
func (h *TransactionHandler) Update(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	txID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	var req dto.UpdateTransactionRequest
	if !bindJSON(c, &req) {
		return
	}

	upd := service.UpdateTransactionInput{
		AccountID:  req.AccountID,
		Type:       req.Type,
		Amount:     req.Amount,
		OccurredAt: req.OccurredAt,
		Merchant:   req.Merchant,
		Note:       req.Note,
	}
	if req.CategoryID.Set {
		if req.CategoryID.Value == nil {
			upd.ClearCategory = true
		} else {
			upd.CategoryID = req.CategoryID.Value
		}
	}

	tx, err := h.txs.Update(c.Request.Context(), userID, txID, upd)
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewTransactionResponse(tx))
}

// Delete handles DELETE /api/v1/transactions/:id.
func (h *TransactionHandler) Delete(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	txID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	if err := h.txs.Delete(c.Request.Context(), userID, txID); err != nil {
		RespondError(c, err)
		return
	}

	OK(c, statusPayload{Status: "deleted"})
}

// CreateTransfer handles POST /api/v1/transfers.
func (h *TransactionHandler) CreateTransfer(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	var req dto.CreateTransferRequest
	if !bindJSON(c, &req) {
		return
	}

	tr, replayed, err := h.txs.CreateTransfer(c.Request.Context(), userID, service.CreateTransferInput{
		FromAccountID:  req.FromAccountID,
		ToAccountID:    req.ToAccountID,
		Amount:         req.Amount,
		Fee:            req.Fee,
		FeeCategoryID:  req.FeeCategoryID,
		OccurredAt:     req.OccurredAt,
		Note:           req.Note,
		IdempotencyKey: c.GetHeader(HeaderIdempotencyKey),
	})
	if err != nil {
		RespondError(c, err)
		return
	}

	resp := dto.NewTransferResponse(tr)
	if replayed {
		OK(c, resp)
		return
	}
	Created(c, resp)
}

// AdjustBalance handles POST /api/v1/accounts/:id/adjust-balance.
func (h *TransactionHandler) AdjustBalance(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	accountID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	var req dto.AdjustBalanceRequest
	if !bindJSON(c, &req) {
		return
	}

	tx, replayed, err := h.txs.AdjustBalance(c.Request.Context(), userID, accountID, service.AdjustBalanceInput{
		ActualBalance:  req.ActualBalance,
		CategoryID:     req.CategoryID,
		OccurredAt:     req.OccurredAt,
		Note:           req.Note,
		IdempotencyKey: c.GetHeader(HeaderIdempotencyKey),
	})
	if err != nil {
		RespondError(c, err)
		return
	}

	resp := dto.NewTransactionResponse(tx)
	if replayed {
		OK(c, resp)
		return
	}
	Created(c, resp)
}
