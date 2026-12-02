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

func TestAccountAndCategoryRepositories_DecimalPrecisionSeedAndIsolation(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(
		ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("beduwit_acc_cat_test"),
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
	mig1Up, err := os.ReadFile(filepath.Join(migDir, "000001_create_users_and_refresh_tokens.up.sql"))
	require.NoError(t, err)
	mig2Up, err := os.ReadFile(filepath.Join(migDir, "000002_create_accounts_and_categories.up.sql"))
	require.NoError(t, err)
	mig2Down, err := os.ReadFile(filepath.Join(migDir, "000002_create_accounts_and_categories.down.sql"))
	require.NoError(t, err)

	_, err = pool.Exec(ctx, string(mig1Up))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(mig2Up))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(mig2Down))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(mig2Up))
	require.NoError(t, err)

	userRepo := pgrepo.NewUserRepository(pool)
	accRepo := pgrepo.NewAccountRepository(pool)
	catRepo := pgrepo.NewCategoryRepository(pool)

	now := time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)
	userAID, _ := uuid.NewV7()
	userBID, _ := uuid.NewV7()

	_, err = userRepo.Create(ctx, entity.User{
		ID: userAID, Email: "a@example.com", PasswordHash: "h1", Name: "User A", CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	_, err = userRepo.Create(ctx, entity.User{
		ID: userBID, Email: "b@example.com", PasswordHash: "h2", Name: "User B", CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)

	t.Run("lossless NUMERIC(18,2) decimal round-trip and user isolation on accounts", func(t *testing.T) {
		opening, err := decimal.NewFromString("1250750.50")
		require.NoError(t, err)
		accID, _ := uuid.NewV7()

		created, err := accRepo.Create(ctx, entity.Account{
			ID:             accID,
			UserID:         userAID,
			Name:           "BCA Tahapan",
			Type:           entity.AccountTypeBank,
			Currency:       entity.DefaultCurrency,
			OpeningBalance: opening,
			Balance:        opening,
			CreatedAt:      now,
			UpdatedAt:      now,
		})
		require.NoError(t, err)
		require.Equal(t, "1250750.50", created.Balance.StringFixed(2))
		require.Equal(t, "1250750.50", created.OpeningBalance.StringFixed(2))

		// User B cannot read or archive User A's account.
		_, err = accRepo.GetByID(ctx, accID, userBID)
		require.ErrorIs(t, err, entity.ErrNotFound)

		_, err = accRepo.Archive(ctx, accID, userBID, now)
		require.ErrorIs(t, err, entity.ErrNotFound)

		// User B CAN create an account with the same name (unique per user_id).
		accBID, _ := uuid.NewV7()
		_, err = accRepo.Create(ctx, entity.Account{
			ID: accBID, UserID: userBID, Name: "BCA Tahapan", Type: entity.AccountTypeBank,
			Currency: entity.DefaultCurrency, OpeningBalance: decimal.Zero, Balance: decimal.Zero,
			CreatedAt: now, UpdatedAt: now,
		})
		require.NoError(t, err)
	})

	t.Run("system seed categories and user-owned category isolation", func(t *testing.T) {
		allCatsA, err := catRepo.ListForUser(ctx, userAID, nil)
		require.NoError(t, err)
		require.Len(t, allCatsA, 14)

		catAID, _ := uuid.NewV7()
		uidA := userAID
		customCat, err := catRepo.Create(ctx, entity.Category{
			ID: catAID, UserID: &uidA, Name: "Kopi Susu", Type: entity.CategoryTypeExpense, CreatedAt: now, UpdatedAt: now,
		})
		require.NoError(t, err)
		require.False(t, customCat.IsSystem())

		// User B does not see User A's custom category and cannot delete it.
		allCatsB, err := catRepo.ListForUser(ctx, userBID, nil)
		require.NoError(t, err)
		require.Len(t, allCatsB, 14)

		err = catRepo.Delete(ctx, catAID, userBID)
		require.ErrorIs(t, err, entity.ErrNotFound)

		// System category cannot be deleted through DeleteUserCategory (user_id IS NULL != userAID).
		sysCatID := allCatsA[0].ID
		err = catRepo.Delete(ctx, sysCatID, userAID)
		require.ErrorIs(t, err, entity.ErrNotFound)
	})
}
