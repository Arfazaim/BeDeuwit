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

// TransactionRepository persists and queries user-owned financial transactions in PostgreSQL.
type TransactionRepository struct {
	pool *pgxpool.Pool
}

// NewTransactionRepository constructs a TransactionRepository backed by pool.
func NewTransactionRepository(pool *pgxpool.Pool) *TransactionRepository {
	return &TransactionRepository{pool: pool}
}

func (r *TransactionRepository) queries(ctx context.Context) *sqlcgen.Queries {
	return sqlcgen.New(database.FromContext(ctx, r.pool))
}

// Create inserts a transaction row and maps unique idempotency conflicts to entity.ErrConflict.
func (r *TransactionRepository) Create(ctx context.Context, tx entity.Transaction) (entity.Transaction, error) {
	row, err := r.queries(ctx).CreateTransaction(ctx, sqlcgen.CreateTransactionParams{
		ID:             tx.ID,
		UserID:         tx.UserID,
		AccountID:      tx.AccountID,
		CategoryID:     tx.CategoryID,
		Type:           tx.Type,
		Amount:         tx.Amount,
		OccurredAt:     tx.OccurredAt,
		Merchant:       tx.Merchant,
		Note:           tx.Note,
		Source:         tx.Source,
		ReceiptID:      tx.ReceiptID,
		TransferID:     tx.TransferID,
		IdempotencyKey: tx.IdempotencyKey,
		CreatedAt:      tx.CreatedAt,
		UpdatedAt:      tx.UpdatedAt,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			switch pgErr.Code {
			case pgUniqueViolationCode:
				return entity.Transaction{}, fmt.Errorf("create transaction: %w", entity.ErrConflict)
			case pgForeignKeyViolationCode:
				return entity.Transaction{}, fmt.Errorf("create transaction: %w", entity.ErrNotFound)
			}
		}
		return entity.Transaction{}, fmt.Errorf("create transaction: %w", err)
	}
	return toEntityTransaction(row), nil
}

// GetByID fetches an active transaction scoped strictly to userID.
func (r *TransactionRepository) GetByID(ctx context.Context, id, userID uuid.UUID) (entity.Transaction, error) {
	row, err := r.queries(ctx).GetTransactionByID(ctx, sqlcgen.GetTransactionByIDParams{
		ID:     id,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Transaction{}, fmt.Errorf("get transaction by id: %w", entity.ErrNotFound)
		}
		return entity.Transaction{}, fmt.Errorf("get transaction by id: %w", err)
	}
	return toEntityTransaction(row), nil
}

// GetByIDForUpdate locks and returns an active transaction scoped strictly to userID.
func (r *TransactionRepository) GetByIDForUpdate(ctx context.Context, id, userID uuid.UUID) (entity.Transaction, error) {
	row, err := r.queries(ctx).GetTransactionByIDForUpdate(ctx, sqlcgen.GetTransactionByIDForUpdateParams{
		ID:     id,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Transaction{}, fmt.Errorf("lock transaction by id: %w", entity.ErrNotFound)
		}
		return entity.Transaction{}, fmt.Errorf("lock transaction by id: %w", err)
	}
	return toEntityTransaction(row), nil
}

// GetByIdempotencyKey fetches a transaction (including soft-deleted) matching (userID, key).
func (r *TransactionRepository) GetByIdempotencyKey(ctx context.Context, userID uuid.UUID, key string) (entity.Transaction, error) {
	k := key
	row, err := r.queries(ctx).GetTransactionByIdempotencyKey(ctx, sqlcgen.GetTransactionByIdempotencyKeyParams{
		UserID:         userID,
		IdempotencyKey: &k,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Transaction{}, fmt.Errorf("get transaction by idempotency key: %w", entity.ErrNotFound)
		}
		return entity.Transaction{}, fmt.Errorf("get transaction by idempotency key: %w", err)
	}
	return toEntityTransaction(row), nil
}

// ListByTransferID returns active legs of a transfer owned by userID.
func (r *TransactionRepository) ListByTransferID(ctx context.Context, userID, transferID uuid.UUID) ([]entity.Transaction, error) {
	tid := transferID
	rows, err := r.queries(ctx).ListTransactionsByTransferID(ctx, sqlcgen.ListTransactionsByTransferIDParams{
		UserID:     userID,
		TransferID: &tid,
	})
	if err != nil {
		return nil, fmt.Errorf("list transactions by transfer id: %w", err)
	}
	return toEntityTransactions(rows), nil
}

// ListByTransferIDForUpdate locks and returns active legs of a transfer owned by userID.
func (r *TransactionRepository) ListByTransferIDForUpdate(ctx context.Context, userID, transferID uuid.UUID) ([]entity.Transaction, error) {
	tid := transferID
	rows, err := r.queries(ctx).ListTransactionsByTransferIDForUpdate(ctx, sqlcgen.ListTransactionsByTransferIDForUpdateParams{
		UserID:     userID,
		TransferID: &tid,
	})
	if err != nil {
		return nil, fmt.Errorf("lock transactions by transfer id: %w", err)
	}
	return toEntityTransactions(rows), nil
}

// List queries paginated active transactions owned by userID matching filter.
func (r *TransactionRepository) List(ctx context.Context, userID uuid.UUID, filter entity.TransactionFilter) ([]entity.Transaction, error) {
	rows, err := r.queries(ctx).ListTransactions(ctx, sqlcgen.ListTransactionsParams{
		UserID:           userID,
		AccountID:        filter.AccountID,
		CategoryID:       filter.CategoryID,
		TxType:           filter.Type,
		OccurredFrom:     filter.From,
		OccurredTo:       filter.To,
		SearchPattern:    filter.SearchPattern,
		CursorOccurredAt: filter.CursorOccurredAt,
		CursorID:         filter.CursorID,
		PageLimit:        filter.Limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list transactions: %w", err)
	}
	return toEntityTransactions(rows), nil
}

// Update updates mutable fields of an active transaction owned by userID.
func (r *TransactionRepository) Update(ctx context.Context, tx entity.Transaction) (entity.Transaction, error) {
	row, err := r.queries(ctx).UpdateTransaction(ctx, sqlcgen.UpdateTransactionParams{
		AccountID:  tx.AccountID,
		CategoryID: tx.CategoryID,
		TxType:     tx.Type,
		Amount:     tx.Amount,
		OccurredAt: tx.OccurredAt,
		Merchant:   tx.Merchant,
		Note:       tx.Note,
		UpdatedAt:  tx.UpdatedAt,
		ID:         tx.ID,
		UserID:     tx.UserID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Transaction{}, fmt.Errorf("update transaction: %w", entity.ErrNotFound)
		}
		return entity.Transaction{}, fmt.Errorf("update transaction: %w", err)
	}
	return toEntityTransaction(row), nil
}

// SoftDelete marks an active transaction owned by userID as deleted.
func (r *TransactionRepository) SoftDelete(ctx context.Context, id, userID uuid.UUID, deletedAt time.Time) error {
	ts := deletedAt.UTC()
	affected, err := r.queries(ctx).SoftDeleteTransaction(ctx, sqlcgen.SoftDeleteTransactionParams{
		DeletedAt: &ts,
		UpdatedAt: ts,
		ID:        id,
		UserID:    userID,
	})
	if err != nil {
		return fmt.Errorf("soft delete transaction: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("soft delete transaction: %w", entity.ErrNotFound)
	}
	return nil
}

func toEntityTransaction(row sqlcgen.Transaction) entity.Transaction {
	return entity.Transaction{
		ID:             row.ID,
		UserID:         row.UserID,
		AccountID:      row.AccountID,
		CategoryID:     row.CategoryID,
		Type:           row.Type,
		Amount:         row.Amount,
		OccurredAt:     row.OccurredAt,
		Merchant:       row.Merchant,
		Note:           row.Note,
		Source:         row.Source,
		ReceiptID:      row.ReceiptID,
		TransferID:     row.TransferID,
		IdempotencyKey: row.IdempotencyKey,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
		DeletedAt:      row.DeletedAt,
	}
}

func toEntityTransactions(rows []sqlcgen.Transaction) []entity.Transaction {
	out := make([]entity.Transaction, len(rows))
	for i, row := range rows {
		out[i] = toEntityTransaction(row)
	}
	return out
}
