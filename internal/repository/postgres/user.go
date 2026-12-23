// Package postgres implements service-layer repository interfaces using pgx/v5 and sqlc.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/platform/database"
	"github.com/ilota/beduwit-api/internal/repository/postgres/sqlcgen"
)

const pgUniqueViolationCode = "23505"

// UserRepository persists and queries users in PostgreSQL.
type UserRepository struct {
	pool *pgxpool.Pool
}

// NewUserRepository constructs a UserRepository backed by pool.
func NewUserRepository(pool *pgxpool.Pool) *UserRepository {
	return &UserRepository{pool: pool}
}

func (r *UserRepository) queries(ctx context.Context) *sqlcgen.Queries {
	return sqlcgen.New(database.FromContext(ctx, r.pool))
}

// Create inserts a new user row and maps unique email conflicts to entity.ErrConflict.
func (r *UserRepository) Create(ctx context.Context, user entity.User) (entity.User, error) {
	row, err := r.queries(ctx).CreateUser(ctx, sqlcgen.CreateUserParams{
		ID:           user.ID,
		Email:        user.Email,
		PasswordHash: user.PasswordHash,
		Name:         user.Name,
		CreatedAt:    user.CreatedAt,
		UpdatedAt:    user.UpdatedAt,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return entity.User{}, fmt.Errorf("create user: %w", entity.ErrConflict)
		}
		return entity.User{}, fmt.Errorf("create user: %w", err)
	}
	return toEntityUser(row), nil
}

// GetByEmail fetches an active (non-deleted) user by case-insensitive email.
func (r *UserRepository) GetByEmail(ctx context.Context, email string) (entity.User, error) {
	row, err := r.queries(ctx).GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.User{}, fmt.Errorf("get user by email: %w", entity.ErrNotFound)
		}
		return entity.User{}, fmt.Errorf("get user by email: %w", err)
	}
	return toEntityUser(row), nil
}

// GetByID fetches an active (non-deleted) user by ID.
func (r *UserRepository) GetByID(ctx context.Context, id uuid.UUID) (entity.User, error) {
	row, err := r.queries(ctx).GetUserByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.User{}, fmt.Errorf("get user by id: %w", entity.ErrNotFound)
		}
		return entity.User{}, fmt.Errorf("get user by id: %w", err)
	}
	return toEntityUser(row), nil
}

// UpdateName updates the display name of an active user by ID.
func (r *UserRepository) UpdateName(ctx context.Context, id uuid.UUID, name string, updatedAt time.Time) (entity.User, error) {
	row, err := r.queries(ctx).UpdateUserName(ctx, sqlcgen.UpdateUserNameParams{
		Name:      name,
		UpdatedAt: updatedAt,
		ID:        id,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.User{}, fmt.Errorf("update user name: %w", entity.ErrNotFound)
		}
		return entity.User{}, fmt.Errorf("update user name: %w", err)
	}
	return toEntityUser(row), nil
}

// UpdatePasswordHash replaces the password hash of an active user by ID.
func (r *UserRepository) UpdatePasswordHash(ctx context.Context, id uuid.UUID, passwordHash string, updatedAt time.Time) error {
	affected, err := r.queries(ctx).UpdateUserPasswordHash(ctx, sqlcgen.UpdateUserPasswordHashParams{
		PasswordHash: passwordHash,
		UpdatedAt:    updatedAt,
		ID:           id,
	})
	if err != nil {
		return fmt.Errorf("update user password hash: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("update user password hash: %w", entity.ErrNotFound)
	}
	return nil
}

// PurgeByUserID permanently removes all rows owned by userID in foreign-key-safe order
// and returns the receipt storage keys to delete from object storage after commit (UU PDP erasure).
func (r *UserRepository) PurgeByUserID(ctx context.Context, userID uuid.UUID) ([]string, bool, error) {
	q := r.queries(ctx)
	uid := userID

	if _, err := q.DeleteTransactionsByUser(ctx, userID); err != nil {
		return nil, false, fmt.Errorf("purge user transactions: %w", err)
	}
	if _, err := q.DeleteMerchantRulesByUser(ctx, userID); err != nil {
		return nil, false, fmt.Errorf("purge user merchant rules: %w", err)
	}
	storageKeys, err := q.DeleteReceiptsByUser(ctx, userID)
	if err != nil {
		return nil, false, fmt.Errorf("purge user receipts: %w", err)
	}
	if _, err := q.DeleteAccountsByUser(ctx, userID); err != nil {
		return nil, false, fmt.Errorf("purge user accounts: %w", err)
	}
	if _, err := q.DeleteCategoriesByUser(ctx, &uid); err != nil {
		return nil, false, fmt.Errorf("purge user categories: %w", err)
	}
	affected, err := q.DeleteUserByID(ctx, userID)
	if err != nil {
		return nil, false, fmt.Errorf("purge user: %w", err)
	}
	return storageKeys, affected > 0, nil
}

func toEntityUser(row sqlcgen.User) entity.User {
	return entity.User{
		ID:           row.ID,
		Email:        row.Email,
		PasswordHash: row.PasswordHash,
		Name:         row.Name,
		CreatedAt:    row.CreatedAt,
		UpdatedAt:    row.UpdatedAt,
		DeletedAt:    row.DeletedAt,
	}
}
