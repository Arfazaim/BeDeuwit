package handler

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/dto"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/service"
)

// CategoryUseCase defines category operations consumed by CategoryHandler.
type CategoryUseCase interface {
	List(ctx context.Context, userID uuid.UUID, categoryType *string) ([]entity.Category, error)
	Create(ctx context.Context, userID uuid.UUID, in service.CreateCategoryInput) (entity.Category, error)
	Update(ctx context.Context, userID, categoryID uuid.UUID, in service.UpdateCategoryInput) (entity.Category, error)
	Delete(ctx context.Context, userID, categoryID uuid.UUID) error
}

// CategoryHandler handles /api/v1/categories endpoints.
type CategoryHandler struct {
	categories CategoryUseCase
}

// NewCategoryHandler constructs a CategoryHandler.
func NewCategoryHandler(categories CategoryUseCase) *CategoryHandler {
	return &CategoryHandler{categories: categories}
}

// List handles GET /api/v1/categories.
func (h *CategoryHandler) List(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	var typeFilter *string
	if raw := strings.TrimSpace(c.Query("type")); raw != "" {
		typeFilter = &raw
	}

	cats, err := h.categories.List(c.Request.Context(), userID, typeFilter)
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewCategoryListResponse(cats))
}

// Create handles POST /api/v1/categories.
func (h *CategoryHandler) Create(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	var req dto.CreateCategoryRequest
	if !bindJSON(c, &req) {
		return
	}

	cat, err := h.categories.Create(c.Request.Context(), userID, service.CreateCategoryInput{
		Name:  req.Name,
		Type:  req.Type,
		Icon:  req.Icon,
		Color: req.Color,
	})
	if err != nil {
		RespondError(c, err)
		return
	}

	Created(c, dto.NewCategoryResponse(cat))
}

// Update handles PATCH /api/v1/categories/:id.
func (h *CategoryHandler) Update(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	categoryID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	var req dto.UpdateCategoryRequest
	if !bindJSON(c, &req) {
		return
	}

	cat, err := h.categories.Update(c.Request.Context(), userID, categoryID, service.UpdateCategoryInput{
		Name:  req.Name,
		Icon:  req.Icon,
		Color: req.Color,
	})
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewCategoryResponse(cat))
}

// Delete handles DELETE /api/v1/categories/:id.
func (h *CategoryHandler) Delete(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	categoryID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	if err := h.categories.Delete(c.Request.Context(), userID, categoryID); err != nil {
		RespondError(c, err)
		return
	}

	OK(c, statusPayload{Status: "deleted"})
}
