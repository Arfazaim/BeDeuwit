//go:build integration

package integration_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/platform/clock"
	"github.com/ilota/beduwit-api/internal/platform/database"
	pgrepo "github.com/ilota/beduwit-api/internal/repository/postgres"
	"github.com/ilota/beduwit-api/internal/service"
)

func TestTransactionsIntegration_ConcurrencyDeadlockFreedomAndReconciliation(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(
		ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("beduwit_tx_test"),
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

	pool, err := database.NewPool(ctx, connStr, 10)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	migDir := filepath.Join("..", "..", "db", "migrations")
	for _, f := range []string{
		"000001_create_users_and_refresh_tokens.up.sql",
		"000002_create_accounts_and_categories.up.sql",
		"000003_create_transactions.up.sql",
	} {
		sqlBytes, readErr := os.ReadFile(filepath.Join(migDir, f))
		require.NoError(t, readErr)
		_, execErr := pool.Exec(ctx, string(sqlBytes))
		require.NoError(t, execErr)
	}

	// Verify 000003 down + up reversibility.
	down3, err := os.ReadFile(filepath.Join(migDir, "000003_create_transactions.down.sql"))
	require.NoError(t, err)
	up3, err := os.ReadFile(filepath.Join(migDir, "000003_create_transactions.up.sql"))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(down3))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(up3))
	require.NoError(t, err)

	userRepo := pgrepo.NewUserRepository(pool)
	accRepo := pgrepo.NewAccountRepository(pool)
	catRepo := pgrepo.NewCategoryRepository(pool)
	txRepo := pgrepo.NewTransactionRepository(pool)
	txMgr := database.NewTxManager(pool)
	clk := clock.NewSystemClock()

	txSvc := service.NewTransactionService(service.TransactionServiceDeps{
		TxMgr:        txMgr,
		Accounts:     accRepo,
		Categories:   catRepo,
		Transactions: txRepo,
		Clock:        clk,
	})

	now := clk.Now()
	userID, _ := uuid.NewV7()
	_, err = userRepo.Create(ctx, entity.User{
		ID: userID, Email: "tx@example.com", PasswordHash: "h", Name: "Tx Tester", CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)

	accAID, _ := uuid.NewV7()
	accBID, _ := uuid.NewV7()
	opening := decimal.RequireFromString("1000000.00")

	_, err = accRepo.Create(ctx, entity.Account{
		ID: accAID, UserID: userID, Name: "BCA", Type: entity.AccountTypeBank,
		Currency: "IDR", OpeningBalance: opening, Balance: opening, CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	_, err = accRepo.Create(ctx, entity.Account{
		ID: accBID, UserID: userID, Name: "Mandiri", Type: entity.AccountTypeBank,
		Currency: "IDR", OpeningBalance: opening, Balance: opening, CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)

	// Parallel opposing transfers (A->B and B->A) + concurrent expenses on A without deadlock or lost updates.
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			switch n % 3 {
			case 0:
				_, _, err := txSvc.CreateTransfer(ctx, userID, service.CreateTransferInput{
					FromAccountID: accAID, ToAccountID: accBID, Amount: "10000.00", OccurredAt: now,
				})
				require.NoError(t, err)
			case 1:
				_, _, err := txSvc.CreateTransfer(ctx, userID, service.CreateTransferInput{
					FromAccountID: accBID, ToAccountID: accAID, Amount: "5000.00", OccurredAt: now,
				})
				require.NoError(t, err)
			default:
				_, _, err := txSvc.Create(ctx, userID, service.CreateTransactionInput{
					AccountID: accAID, Type: entity.TransactionTypeExpense, Amount: "2500.00", OccurredAt: now,
				})
				require.NoError(t, err)
			}
		}(i)
	}
	wg.Wait()

	recA, err := accRepo.ReconcileBalance(ctx, accAID, userID)
	require.NoError(t, err)
	require.True(t, recA.IsBalanced(), "account A out of balance: %+v", recA)

	recB, err := accRepo.ReconcileBalance(ctx, accBID, userID)
	require.NoError(t, err)
	require.True(t, recB.IsBalanced(), "account B out of balance: %+v", recB)
}
