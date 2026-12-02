package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/platform/database"
	"github.com/ilota/beduwit-api/internal/repository/postgres/sqlcgen"
)

const pgForeignKeyViolationCode = "23503"

// CategoryRepository persists and queries system default and user-owned categories in PostgreSQL.
type CategoryRepository struct {
	pool *pgxpool.Pool
}

// NewCategoryRepository constructs a CategoryRepository backed by pool.
func NewCategoryRepository(pool *pgxpool.Pool) *CategoryRepository {
	return &CategoryRepository{pool: pool}
}

func (r *CategoryRepository) queries(ctx context.Context) *sqlcgen.Queries {
	return sqlcgen.New(database.FromContext(ctx, r.pool))
}

// ListForUser returns system default categories plus categories owned by userID, optionally filtered by categoryType.
func (r *CategoryRepository) ListForUser(ctx context.Context, userID uuid.UUID, categoryType *string) ([]entity.Category, error) {
	uid := userID
	rows, err := r.queries(ctx).ListCategoriesForUser(ctx, sqlcgen.ListCategoriesForUserParams{
		UserID:       &uid,
		CategoryType: categoryType,
	})
	if err != nil {
		return nil, fmt.Errorf("list categories for user: %w", err)
	}
	out := make([]entity.Category, len(rows))
	for i, row := range rows {
		out[i] = toEntityCategory(row)
	}
	return out, nil
}

// GetByID fetches a category by ID so the service layer can distinguish system categories (403) from other users' categories (404).
func (r *CategoryRepository) GetByID(ctx context.Context, id uuid.UUID) (entity.Category, error) {
	row, err := r.queries(ctx).GetCategoryByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Category{}, fmt.Errorf("get category by id: %w", entity.ErrNotFound)
		}
		return entity.Category{}, fmt.Errorf("get category by id: %w", err)
	}
	return toEntityCategory(row), nil
}

// Create inserts a new user-owned category row.
func (r *CategoryRepository) Create(ctx context.Context, cat entity.Category) (entity.Category, error) {
	row, err := r.queries(ctx).CreateCategory(ctx, sqlcgen.CreateCategoryParams{
		ID:        cat.ID,
		UserID:    cat.UserID,
		Name:      cat.Name,
		Type:      cat.Type,
		Icon:      cat.Icon,
		Color:     cat.Color,
		CreatedAt: cat.CreatedAt,
		UpdatedAt: cat.UpdatedAt,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return entity.Category{}, fmt.Errorf("create category: %w", entity.ErrConflict)
		}
		return entity.Category{}, fmt.Errorf("create category: %w", err)
	}
	return toEntityCategory(row), nil
}

// Update updates a category owned by userID.
func (r *CategoryRepository) Update(ctx context.Context, cat entity.Category, userID uuid.UUID) (entity.Category, error) {
	uid := userID
	row, err := r.queries(ctx).UpdateUserCategory(ctx, sqlcgen.UpdateUserCategoryParams{
		Name:      cat.Name,
		Icon:      cat.Icon,
		Color:     cat.Color,
		UpdatedAt: cat.UpdatedAt,
		ID:        cat.ID,
		UserID:    &uid,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Category{}, fmt.Errorf("update category: %w", entity.ErrNotFound)
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return entity.Category{}, fmt.Errorf("update category: %w", entity.ErrConflict)
		}
		return entity.Category{}, fmt.Errorf("update category: %w", err)
	}
	return toEntityCategory(row), nil
}

// Delete deletes a category owned by userID and maps foreign-key references to entity.ErrInUse.
func (r *CategoryRepository) Delete(ctx context.Context, id, userID uuid.UUID) error {
	uid := userID
	affected, err := r.queries(ctx).DeleteUserCategory(ctx, sqlcgen.DeleteUserCategoryParams{
		ID:     id,
		UserID: &uid,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgForeignKeyViolationCode {
			return fmt.Errorf("delete category: %w", entity.ErrInUse)
		}
		return fmt.Errorf("delete category: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("delete category: %w", entity.ErrNotFound)
	}
	return nil
}

func toEntityCategory(row sqlcgen.Category) entity.Category {
	return entity.Category{
		ID:        row.ID,
		UserID:    row.UserID,
		Name:      row.Name,
		Type:      row.Type,
		Icon:      row.Icon,
		Color:     row.Color,
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
	}
}
