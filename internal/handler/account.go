package handler

import (
	"context"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/dto"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/service"
)

// AccountUseCase defines account operations consumed by AccountHandler.
type AccountUseCase interface {
	Create(ctx context.Context, userID uuid.UUID, in service.CreateAccountInput) (entity.Account, error)
	List(ctx context.Context, userID uuid.UUID, includeArchived bool) ([]entity.Account, error)
	GetByID(ctx context.Context, userID, accountID uuid.UUID) (entity.Account, error)
	Update(ctx context.Context, userID, accountID uuid.UUID, in service.UpdateAccountInput) (entity.Account, error)
	Archive(ctx context.Context, userID, accountID uuid.UUID) (entity.Account, error)
}

// AccountHandler handles /api/v1/accounts endpoints.
type AccountHandler struct {
	accounts AccountUseCase
}

// NewAccountHandler constructs an AccountHandler.
func NewAccountHandler(accounts AccountUseCase) *AccountHandler {
	return &AccountHandler{accounts: accounts}
}

// List handles GET /api/v1/accounts.
func (h *AccountHandler) List(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	includeArchived := false
	if raw := strings.TrimSpace(c.Query("include_archived")); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			RespondError(c, apperror.Validation(
				"Invalid query parameter",
				apperror.FieldIssue{Field: "include_archived", Issue: "must be a boolean"},
			))
			return
		}
		includeArchived = parsed
	}

	accounts, err := h.accounts.List(c.Request.Context(), userID, includeArchived)
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewAccountListResponse(accounts))
}

// Create handles POST /api/v1/accounts.
func (h *AccountHandler) Create(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	var req dto.CreateAccountRequest
	if !bindJSON(c, &req) {
		return
	}

	acc, err := h.accounts.Create(c.Request.Context(), userID, service.CreateAccountInput{
		Name:           req.Name,
		Type:           req.Type,
		Currency:       req.Currency,
		OpeningBalance: req.OpeningBalance,
	})
	if err != nil {
		RespondError(c, err)
		return
	}

	Created(c, dto.NewAccountResponse(acc))
}

// GetByID handles GET /api/v1/accounts/:id.
func (h *AccountHandler) GetByID(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	accountID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	acc, err := h.accounts.GetByID(c.Request.Context(), userID, accountID)
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewAccountResponse(acc))
}

// Update handles PATCH /api/v1/accounts/:id.
func (h *AccountHandler) Update(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	accountID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	var req dto.UpdateAccountRequest
	if !bindJSON(c, &req) {
		return
	}

	acc, err := h.accounts.Update(c.Request.Context(), userID, accountID, service.UpdateAccountInput{
		Name:       req.Name,
		Type:       req.Type,
		IsArchived: req.IsArchived,
	})
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewAccountResponse(acc))
}

// Archive handles DELETE /api/v1/accounts/:id by archiving the account.
func (h *AccountHandler) Archive(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	accountID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	acc, err := h.accounts.Archive(c.Request.Context(), userID, accountID)
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewAccountResponse(acc))
}
