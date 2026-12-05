package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/platform/database"
	"github.com/ilota/beduwit-api/internal/repository/postgres/sqlcgen"
)

// MerchantRuleRepository persists and queries user-learned merchant->category rules.
type MerchantRuleRepository struct {
	pool *pgxpool.Pool
}

// NewMerchantRuleRepository constructs a MerchantRuleRepository backed by pool.
func NewMerchantRuleRepository(pool *pgxpool.Pool) *MerchantRuleRepository {
	return &MerchantRuleRepository{pool: pool}
}

func (r *MerchantRuleRepository) queries(ctx context.Context) *sqlcgen.Queries {
	return sqlcgen.New(database.FromContext(ctx, r.pool))
}

// GetByPattern looks up an exact normalized merchant pattern for userID.
func (r *MerchantRuleRepository) GetByPattern(ctx context.Context, userID uuid.UUID, pattern string) (entity.MerchantRule, error) {
	row, err := r.queries(ctx).GetMerchantRuleByPattern(ctx, sqlcgen.GetMerchantRuleByPatternParams{
		UserID:          userID,
		MerchantPattern: pattern,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.MerchantRule{}, fmt.Errorf("get merchant rule by pattern: %w", entity.ErrNotFound)
		}
		return entity.MerchantRule{}, fmt.Errorf("get merchant rule by pattern: %w", err)
	}
	return toEntityMerchantRule(row), nil
}

// ListByUser returns top merchant rules for userID ordered by hit_count DESC.
func (r *MerchantRuleRepository) ListByUser(ctx context.Context, userID uuid.UUID) ([]entity.MerchantRule, error) {
	rows, err := r.queries(ctx).ListMerchantRulesByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list merchant rules: %w", err)
	}
	out := make([]entity.MerchantRule, len(rows))
	for i, row := range rows {
		out[i] = toEntityMerchantRule(row)
	}
	return out, nil
}

// Upsert creates or increments hit_count for (userID, pattern) -> categoryID.
func (r *MerchantRuleRepository) Upsert(ctx context.Context, id, userID uuid.UUID, pattern string, categoryID uuid.UUID, updatedAt time.Time) (entity.MerchantRule, error) {
	row, err := r.queries(ctx).UpsertMerchantRule(ctx, sqlcgen.UpsertMerchantRuleParams{
		ID:              id,
		UserID:          userID,
		MerchantPattern: pattern,
		CategoryID:      categoryID,
		UpdatedAt:       updatedAt.UTC(),
	})
	if err != nil {
		return entity.MerchantRule{}, fmt.Errorf("upsert merchant rule: %w", err)
	}
	return toEntityMerchantRule(row), nil
}

func toEntityMerchantRule(row sqlcgen.MerchantRule) entity.MerchantRule {
	return entity.MerchantRule{
		ID:              row.ID,
		UserID:          row.UserID,
		MerchantPattern: row.MerchantPattern,
		CategoryID:      row.CategoryID,
		HitCount:        row.HitCount,
		UpdatedAt:       row.UpdatedAt,
	}
}
