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
	"github.com/shopspring/decimal"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/platform/database"
	"github.com/ilota/beduwit-api/internal/repository/postgres/sqlcgen"
)

// AccountRepository persists and queries user-owned accounts in PostgreSQL.
type AccountRepository struct {
	pool *pgxpool.Pool
}

// NewAccountRepository constructs an AccountRepository backed by pool.
func NewAccountRepository(pool *pgxpool.Pool) *AccountRepository {
	return &AccountRepository{pool: pool}
}

func (r *AccountRepository) queries(ctx context.Context) *sqlcgen.Queries {
	return sqlcgen.New(database.FromContext(ctx, r.pool))
}

// Create inserts a new account row and maps (user_id, name) uniqueness conflicts to entity.ErrConflict.
func (r *AccountRepository) Create(ctx context.Context, acc entity.Account) (entity.Account, error) {
	row, err := r.queries(ctx).CreateAccount(ctx, sqlcgen.CreateAccountParams{
		ID:             acc.ID,
		UserID:         acc.UserID,
		Name:           acc.Name,
		Type:           acc.Type,
		Currency:       acc.Currency,
		OpeningBalance: acc.OpeningBalance,
		Balance:        acc.Balance,
		IsArchived:     acc.IsArchived,
		CreatedAt:      acc.CreatedAt,
		UpdatedAt:      acc.UpdatedAt,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return entity.Account{}, fmt.Errorf("create account: %w", entity.ErrConflict)
		}
		return entity.Account{}, fmt.Errorf("create account: %w", err)
	}
	return toEntityAccount(row), nil
}

// ListByUser returns accounts belonging to userID, optionally including archived accounts.
func (r *AccountRepository) ListByUser(ctx context.Context, userID uuid.UUID, includeArchived bool) ([]entity.Account, error) {
	rows, err := r.queries(ctx).ListAccountsByUser(ctx, sqlcgen.ListAccountsByUserParams{
		UserID:          userID,
		IncludeArchived: includeArchived,
	})
	if err != nil {
		return nil, fmt.Errorf("list accounts by user: %w", err)
	}
	out := make([]entity.Account, len(rows))
	for i, row := range rows {
		out[i] = toEntityAccount(row)
	}
	return out, nil
}

// GetByID fetches a single account scoped strictly to userID.
func (r *AccountRepository) GetByID(ctx context.Context, id, userID uuid.UUID) (entity.Account, error) {
	row, err := r.queries(ctx).GetAccountByID(ctx, sqlcgen.GetAccountByIDParams{
		ID:     id,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Account{}, fmt.Errorf("get account by id: %w", entity.ErrNotFound)
		}
		return entity.Account{}, fmt.Errorf("get account by id: %w", err)
	}
	return toEntityAccount(row), nil
}

// GetByIDForUpdate acquires a row-level FOR UPDATE lock on an account owned by userID inside an active transaction.
func (r *AccountRepository) GetByIDForUpdate(ctx context.Context, id, userID uuid.UUID) (entity.Account, error) {
	row, err := r.queries(ctx).GetAccountByIDForUpdate(ctx, sqlcgen.GetAccountByIDForUpdateParams{
		ID:     id,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Account{}, fmt.Errorf("lock account by id: %w", entity.ErrNotFound)
		}
		return entity.Account{}, fmt.Errorf("lock account by id: %w", err)
	}
	return toEntityAccount(row), nil
}

// Update updates mutable fields of an account scoped strictly to userID.
func (r *AccountRepository) Update(ctx context.Context, acc entity.Account) (entity.Account, error) {
	row, err := r.queries(ctx).UpdateAccount(ctx, sqlcgen.UpdateAccountParams{
		Name:        acc.Name,
		AccountType: acc.Type,
		IsArchived:  acc.IsArchived,
		UpdatedAt:   acc.UpdatedAt,
		ID:          acc.ID,
		UserID:      acc.UserID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Account{}, fmt.Errorf("update account: %w", entity.ErrNotFound)
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return entity.Account{}, fmt.Errorf("update account: %w", entity.ErrConflict)
		}
		return entity.Account{}, fmt.Errorf("update account: %w", err)
	}
	return toEntityAccount(row), nil
}

// UpdateBalance updates the balance of a locked account row scoped strictly to userID.
func (r *AccountRepository) UpdateBalance(ctx context.Context, id, userID uuid.UUID, balance decimal.Decimal, updatedAt time.Time) (entity.Account, error) {
	row, err := r.queries(ctx).UpdateAccountBalance(ctx, sqlcgen.UpdateAccountBalanceParams{
		Balance:   balance,
		UpdatedAt: updatedAt,
		ID:        id,
		UserID:    userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Account{}, fmt.Errorf("update account balance: %w", entity.ErrNotFound)
		}
		return entity.Account{}, fmt.Errorf("update account balance: %w", err)
	}
	return toEntityAccount(row), nil
}

// Archive marks an account belonging to userID as archived.
func (r *AccountRepository) Archive(ctx context.Context, id, userID uuid.UUID, updatedAt time.Time) (entity.Account, error) {
	row, err := r.queries(ctx).ArchiveAccount(ctx, sqlcgen.ArchiveAccountParams{
		ID:        id,
		UserID:    userID,
		UpdatedAt: updatedAt,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Account{}, fmt.Errorf("archive account: %w", entity.ErrNotFound)
		}
		return entity.Account{}, fmt.Errorf("archive account: %w", err)
	}
	return toEntityAccount(row), nil
}

// ReconcileBalance computes stored vs expected balance (opening_balance + sum(active transactions)) per AGENTS.md §5.9.
func (r *AccountRepository) ReconcileBalance(ctx context.Context, id, userID uuid.UUID) (entity.BalanceReconciliation, error) {
	row, err := r.queries(ctx).ReconcileAccountBalance(ctx, sqlcgen.ReconcileAccountBalanceParams{
		ID:     id,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.BalanceReconciliation{}, fmt.Errorf("reconcile account balance: %w", entity.ErrNotFound)
		}
		return entity.BalanceReconciliation{}, fmt.Errorf("reconcile account balance: %w", err)
	}
	return entity.BalanceReconciliation{
		StoredBalance:   row.StoredBalance,
		ExpectedBalance: row.ExpectedBalance,
	}, nil
}

func toEntityAccount(row sqlcgen.Account) entity.Account {
	return entity.Account{
		ID:             row.ID,
		UserID:         row.UserID,
		Name:           row.Name,
		Type:           row.Type,
		Currency:       row.Currency,
		OpeningBalance: row.OpeningBalance,
		Balance:        row.Balance,
		IsArchived:     row.IsArchived,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
	}
}
