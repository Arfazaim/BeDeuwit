//go:build integration

package integration_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/platform/database"
	pgrepo "github.com/ilota/beduwit-api/internal/repository/postgres"
)

func TestReceiptAndMerchantRuleRepositories_JSONBAndUpsert(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(
		ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("beduwit_receipt_test"),
		postgres.WithUsername("beduwit"),
		postgres.WithPassword("beduwit"),
		postgres.BasicWaitStrategies(),
	)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = pgContainer.Terminate(context.Background())
	})

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	pool, err := database.NewPool(ctx, connStr, 5)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	migDir := filepath.Join("..", "..", "db", "migrations")
	for _, f := range []string{
		"000001_create_users_and_refresh_tokens.up.sql",
		"000002_create_accounts_and_categories.up.sql",
		"000003_create_transactions.up.sql",
		"000004_create_receipts_and_merchant_rules.up.sql",
	} {
		sqlBytes, readErr := os.ReadFile(filepath.Join(migDir, f))
		require.NoError(t, readErr)
		_, execErr := pool.Exec(ctx, string(sqlBytes))
		require.NoError(t, execErr)
	}

	// Verify 000004 down + up reversibility.
	down4, err := os.ReadFile(filepath.Join(migDir, "000004_create_receipts_and_merchant_rules.down.sql"))
	require.NoError(t, err)
	up4, err := os.ReadFile(filepath.Join(migDir, "000004_create_receipts_and_merchant_rules.up.sql"))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(down4))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(up4))
	require.NoError(t, err)

	userRepo := pgrepo.NewUserRepository(pool)
	recRepo := pgrepo.NewReceiptRepository(pool)
	ruleRepo := pgrepo.NewMerchantRuleRepository(pool)

	now := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)
	userID, _ := uuid.NewV7()
	_, err = userRepo.Create(ctx, entity.User{
		ID: userID, Email: "scan@example.com", PasswordHash: "h", Name: "Scanner", CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)

	sysFoodID := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	recID, _ := uuid.NewV7()
	ext := "parser:bca"
	rawTxt := "m-Transfer\nRp 125.000,00"
	exp := now.Add(72 * time.Hour)

	draft := &entity.ReceiptDraft{
		Provider:          entity.ProviderBCA,
		Amount:            entity.Field[decimal.Decimal]{Value: decimal.RequireFromString("125000.00"), Confidence: 0.95},
		OccurredAt:        entity.Field[time.Time]{Value: now, Confidence: 0.90},
		Merchant:          entity.Field[string]{Value: "WARUNG SATE", Confidence: 0.92},
		SuggestedCategory: entity.Field[uuid.UUID]{Value: sysFoodID, Confidence: 0.65},
		RawText:           rawTxt,
	}

	saved, err := recRepo.Create(ctx, entity.Receipt{
		ID:          recID,
		UserID:      userID,
		StorageKey:  "receipts/test.png",
		ImageSHA256: "deadbeef",
		MIMEType:    "image/png",
		SizeBytes:   128,
		Status:      entity.ReceiptStatusProcessed,
		Extractor:   &ext,
		RawText:     &rawTxt,
		Draft:       draft,
		CreatedAt:   now,
		ExpiresAt:   &exp,
	})
	require.NoError(t, err)
	require.Equal(t, "125000.00", saved.Draft.Amount.Value.StringFixed(2))
	require.Equal(t, sysFoodID, saved.Draft.SuggestedCategory.Value)

	// Upsert merchant_rules increments hit_count on repeat confirmation
	r1ID, _ := uuid.NewV7()
	r1, err := ruleRepo.Upsert(ctx, r1ID, userID, "warung sate", sysFoodID, now)
	require.NoError(t, err)
	require.Equal(t, int32(1), r1.HitCount)

	r2ID, _ := uuid.NewV7()
	r2, err := ruleRepo.Upsert(ctx, r2ID, userID, "warung sate", sysFoodID, now.Add(time.Minute))
	require.NoError(t, err)
	require.Equal(t, int32(2), r2.HitCount)
}
