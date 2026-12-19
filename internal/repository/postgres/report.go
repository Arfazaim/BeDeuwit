package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/platform/database"
	"github.com/ilota/beduwit-api/internal/repository/postgres/sqlcgen"
)

// ReportRepository executes read-only aggregation queries against PostgreSQL.
type ReportRepository struct {
	pool *pgxpool.Pool
}

// NewReportRepository constructs a ReportRepository backed by pool.
func NewReportRepository(pool *pgxpool.Pool) *ReportRepository {
	return &ReportRepository{pool: pool}
}

func (r *ReportRepository) queries(ctx context.Context) *sqlcgen.Queries {
	return sqlcgen.New(database.FromContext(ctx, r.pool))
}

// GetPeriodTotals returns aggregate income, expense, and count for userID within filter.
func (r *ReportRepository) GetPeriodTotals(ctx context.Context, userID uuid.UUID, filter entity.ReportFilter) (entity.ReportPeriodTotals, error) {
	row, err := r.queries(ctx).GetReportPeriodTotals(ctx, sqlcgen.GetReportPeriodTotalsParams{
		UserID:       userID,
		Currency:     filter.Currency,
		OccurredFrom: filter.From,
		OccurredTo:   filter.To,
	})
	if err != nil {
		return entity.ReportPeriodTotals{}, fmt.Errorf("get report period totals: %w", err)
	}
	return entity.ReportPeriodTotals{
		TotalIncome:      row.TotalIncome,
		TotalExpense:     row.TotalExpense,
		TransactionCount: row.TransactionCount,
	}, nil
}

// GetByCategory returns income/expense totals grouped by category for userID within filter.
func (r *ReportRepository) GetByCategory(ctx context.Context, userID uuid.UUID, filter entity.ReportFilter) ([]entity.CategorySummary, error) {
	rows, err := r.queries(ctx).GetReportByCategory(ctx, sqlcgen.GetReportByCategoryParams{
		UserID:       userID,
		Currency:     filter.Currency,
		OccurredFrom: filter.From,
		OccurredTo:   filter.To,
	})
	if err != nil {
		return nil, fmt.Errorf("get report by category: %w", err)
	}
	out := make([]entity.CategorySummary, len(rows))
	for i, row := range rows {
		out[i] = entity.CategorySummary{
			CategoryID:       row.CategoryID,
			CategoryName:     row.CategoryName,
			Icon:             row.CategoryIcon,
			Color:            row.CategoryColor,
			Type:             row.Type,
			Total:            row.Total,
			TransactionCount: row.TransactionCount,
		}
	}
	return out, nil
}

// GetByAccount returns per-account income/expense totals and current balances for userID within filter.
func (r *ReportRepository) GetByAccount(ctx context.Context, userID uuid.UUID, filter entity.ReportFilter) ([]entity.AccountSummary, error) {
	rows, err := r.queries(ctx).GetReportByAccount(ctx, sqlcgen.GetReportByAccountParams{
		OccurredFrom: filter.From,
		OccurredTo:   filter.To,
		UserID:       userID,
		Currency:     filter.Currency,
	})
	if err != nil {
		return nil, fmt.Errorf("get report by account: %w", err)
	}
	out := make([]entity.AccountSummary, len(rows))
	for i, row := range rows {
		out[i] = entity.AccountSummary{
			AccountID:        row.AccountID,
			AccountName:      row.AccountName,
			AccountType:      row.AccountType,
			Currency:         row.Currency,
			Balance:          row.Balance,
			IsArchived:       row.IsArchived,
			TotalIncome:      row.TotalIncome,
			TotalExpense:     row.TotalExpense,
			Net:              row.TotalIncome.Sub(row.TotalExpense),
			TransactionCount: row.TransactionCount,
		}
	}
	return out, nil
}
