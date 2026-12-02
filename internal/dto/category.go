package dto

import (
	"time"

	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/entity"
)

// CreateCategoryRequest is the JSON body for POST /api/v1/categories.
type CreateCategoryRequest struct {
	Name  string  `json:"name" binding:"required,max=60"`
	Type  string  `json:"type" binding:"required,oneof=income expense"`
	Icon  *string `json:"icon" binding:"omitempty,max=50"`
	Color *string `json:"color" binding:"omitempty,len=7"`
}

// UpdateCategoryRequest is the JSON body for PATCH /api/v1/categories/:id.
type UpdateCategoryRequest struct {
	Name  *string `json:"name" binding:"omitempty,max=60"`
	Icon  *string `json:"icon" binding:"omitempty,max=50"`
	Color *string `json:"color" binding:"omitempty,len=7"`
}

// CategoryResponse represents a system default or user-owned category in API responses.
type CategoryResponse struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Icon      *string   `json:"icon"`
	Color     *string   `json:"color"`
	IsSystem  bool      `json:"is_system"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// NewCategoryResponse maps an entity.Category to CategoryResponse.
func NewCategoryResponse(cat entity.Category) CategoryResponse {
	return CategoryResponse{
		ID:        cat.ID,
		Name:      cat.Name,
		Type:      cat.Type,
		Icon:      cat.Icon,
		Color:     cat.Color,
		IsSystem:  cat.IsSystem(),
		CreatedAt: cat.CreatedAt.UTC(),
		UpdatedAt: cat.UpdatedAt.UTC(),
	}
}

// NewCategoryListResponse maps a slice of entity.Category to a non-nil slice of CategoryResponse.
func NewCategoryListResponse(categories []entity.Category) []CategoryResponse {
	out := make([]CategoryResponse, len(categories))
	for i, cat := range categories {
		out[i] = NewCategoryResponse(cat)
	}
	return out
}
