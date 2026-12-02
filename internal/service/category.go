package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/entity"
)

const (
	maxCategoryNameRunes = 60
	maxIconLen           = 50
)

// CategoryRepository defines persistence operations for categories.
type CategoryRepository interface {
	ListForUser(ctx context.Context, userID uuid.UUID, categoryType *string) ([]entity.Category, error)
	GetByID(ctx context.Context, id uuid.UUID) (entity.Category, error)
	Create(ctx context.Context, cat entity.Category) (entity.Category, error)
	Update(ctx context.Context, cat entity.Category, userID uuid.UUID) (entity.Category, error)
	Delete(ctx context.Context, id, userID uuid.UUID) error
}

// CategoryService implements business rules for system default and user-owned categories.
type CategoryService struct {
	categories CategoryRepository
	clock      Clock
}

// NewCategoryService constructs a CategoryService.
func NewCategoryService(categories CategoryRepository, clock Clock) *CategoryService {
	return &CategoryService{
		categories: categories,
		clock:      clock,
	}
}

// CreateCategoryInput holds input fields for creating a user-owned category.
type CreateCategoryInput struct {
	Name  string
	Type  string
	Icon  *string
	Color *string
}

// UpdateCategoryInput holds optional fields for patching a user-owned category.
type UpdateCategoryInput struct {
	Name  *string
	Icon  *string
	Color *string
}

// List returns system default categories plus userID's own categories, optionally filtered by categoryType.
func (s *CategoryService) List(ctx context.Context, userID uuid.UUID, categoryType *string) ([]entity.Category, error) {
	if userID == uuid.Nil {
		return nil, apperror.Unauthenticated("Authentication required")
	}

	var typeFilter *string
	if categoryType != nil {
		trimmed := strings.ToLower(strings.TrimSpace(*categoryType))
		if trimmed != "" {
			if !isValidCategoryType(trimmed) {
				return nil, apperror.Validation(
					"Invalid category filter",
					apperror.FieldIssue{Field: "type", Issue: "must be income or expense"},
				)
			}
			typeFilter = &trimmed
		}
	}

	cats, err := s.categories.ListForUser(ctx, userID, typeFilter)
	if err != nil {
		return nil, apperror.Internal(err)
	}
	return cats, nil
}

// Create validates and creates a new category owned by userID.
func (s *CategoryService) Create(ctx context.Context, userID uuid.UUID, in CreateCategoryInput) (entity.Category, error) {
	if userID == uuid.Nil {
		return entity.Category{}, apperror.Unauthenticated("Authentication required")
	}

	name := strings.TrimSpace(in.Name)
	catType := strings.ToLower(strings.TrimSpace(in.Type))

	var issues []apperror.FieldIssue
	if name == "" {
		issues = append(issues, apperror.FieldIssue{Field: "name", Issue: "is required"})
	} else if utf8.RuneCountInString(name) > maxCategoryNameRunes {
		issues = append(issues, apperror.FieldIssue{Field: "name", Issue: fmt.Sprintf("must not exceed %d characters", maxCategoryNameRunes)})
	}
	if !isValidCategoryType(catType) {
		issues = append(issues, apperror.FieldIssue{Field: "type", Issue: "must be income or expense"})
	}

	icon, iconIssue := normalizeIcon(in.Icon)
	if iconIssue != "" {
		issues = append(issues, apperror.FieldIssue{Field: "icon", Issue: iconIssue})
	}
	color, colorIssue := normalizeHexColor(in.Color)
	if colorIssue != "" {
		issues = append(issues, apperror.FieldIssue{Field: "color", Issue: colorIssue})
	}

	if len(issues) > 0 {
		return entity.Category{}, apperror.Validation("Invalid category request", issues...)
	}

	now := s.clock.Now().UTC()
	uid := userID
	created, err := s.categories.Create(ctx, entity.Category{
		ID:        newID(),
		UserID:    &uid,
		Name:      name,
		Type:      catType,
		Icon:      icon,
		Color:     color,
		CreatedAt: now,
		UpdatedAt: now,
	})
	if err != nil {
		return entity.Category{}, mapRepoErr(err, "Category not found", "Category name already exists for this type")
	}
	return created, nil
}

// Update modifies a category owned by userID, rejecting system defaults with 403 and other users' categories with 404.
func (s *CategoryService) Update(ctx context.Context, userID, categoryID uuid.UUID, in UpdateCategoryInput) (entity.Category, error) {
	if userID == uuid.Nil {
		return entity.Category{}, apperror.Unauthenticated("Authentication required")
	}
	if in.Name == nil && in.Icon == nil && in.Color == nil {
		return entity.Category{}, apperror.Validation("At least one field must be provided for update")
	}

	existing, err := s.loadOwnedCategory(ctx, userID, categoryID)
	if err != nil {
		return entity.Category{}, err
	}

	var issues []apperror.FieldIssue
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			issues = append(issues, apperror.FieldIssue{Field: "name", Issue: "must not be empty"})
		} else if utf8.RuneCountInString(name) > maxCategoryNameRunes {
			issues = append(issues, apperror.FieldIssue{Field: "name", Issue: fmt.Sprintf("must not exceed %d characters", maxCategoryNameRunes)})
		} else {
			existing.Name = name
		}
	}
	if in.Icon != nil {
		icon, issue := normalizeIcon(in.Icon)
		if issue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "icon", Issue: issue})
		} else {
			existing.Icon = icon
		}
	}
	if in.Color != nil {
		color, issue := normalizeHexColor(in.Color)
		if issue != "" {
			issues = append(issues, apperror.FieldIssue{Field: "color", Issue: issue})
		} else {
			existing.Color = color
		}
	}

	if len(issues) > 0 {
		return entity.Category{}, apperror.Validation("Invalid category update request", issues...)
	}

	existing.UpdatedAt = s.clock.Now().UTC()
	updated, err := s.categories.Update(ctx, existing, userID)
	if err != nil {
		return entity.Category{}, mapRepoErr(err, "Category not found", "Category name already exists for this type")
	}
	return updated, nil
}

// Delete deletes a category owned by userID, rejecting system defaults (403), other users' categories (404), and in-use categories (409).
func (s *CategoryService) Delete(ctx context.Context, userID, categoryID uuid.UUID) error {
	if userID == uuid.Nil {
		return apperror.Unauthenticated("Authentication required")
	}

	if _, err := s.loadOwnedCategory(ctx, userID, categoryID); err != nil {
		return err
	}

	if err := s.categories.Delete(ctx, categoryID, userID); err != nil {
		if errors.Is(err, entity.ErrInUse) {
			return apperror.Conflict("Category is in use and cannot be deleted")
		}
		return mapRepoErr(err, "Category not found", "")
	}
	return nil
}

func (s *CategoryService) loadOwnedCategory(ctx context.Context, userID, categoryID uuid.UUID) (entity.Category, error) {
	cat, err := s.categories.GetByID(ctx, categoryID)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return entity.Category{}, apperror.NotFound("Category not found")
		}
		return entity.Category{}, apperror.Internal(err)
	}
	if cat.IsSystem() {
		return entity.Category{}, apperror.Forbidden("System default categories are read-only")
	}
	if *cat.UserID != userID {
		return entity.Category{}, apperror.NotFound("Category not found")
	}
	return cat, nil
}

func isValidCategoryType(t string) bool {
	return t == entity.CategoryTypeIncome || t == entity.CategoryTypeExpense
}

func normalizeIcon(icon *string) (*string, string) {
	if icon == nil {
		return nil, ""
	}
	trimmed := strings.TrimSpace(*icon)
	if trimmed == "" {
		return nil, ""
	}
	if len(trimmed) > maxIconLen {
		return nil, fmt.Sprintf("must not exceed %d characters", maxIconLen)
	}
	return &trimmed, ""
}

func normalizeHexColor(color *string) (*string, string) {
	if color == nil {
		return nil, ""
	}
	trimmed := strings.ToUpper(strings.TrimSpace(*color))
	if trimmed == "" {
		return nil, ""
	}
	if len(trimmed) != 7 || trimmed[0] != '#' {
		return nil, "must be a 7-character hex color such as #EF4444"
	}
	for i := 1; i < 7; i++ {
		ch := trimmed[i]
		if (ch < '0' || ch > '9') && (ch < 'A' || ch > 'F') {
			return nil, "must be a valid hex color such as #EF4444"
		}
	}
	return &trimmed, ""
}
