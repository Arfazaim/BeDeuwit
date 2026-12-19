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
	"github.com/ilota/beduwit-api/internal/platform/clock"
	"github.com/ilota/beduwit-api/internal/platform/database"
	pgrepo "github.com/ilota/beduwit-api/internal/repository/postgres"
	"github.com/ilota/beduwit-api/internal/service"
)

func TestReportRepository_SummaryExcludesTransfersSoftDeletesAndOtherUsers(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(
		ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("beduwit_report_test"),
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

	userRepo := pgrepo.NewUserRepository(pool)
	accRepo := pgrepo.NewAccountRepository(pool)
	catRepo := pgrepo.NewCategoryRepository(pool)
	txRepo := pgrepo.NewTransactionRepository(pool)
	reportRepo := pgrepo.NewReportRepository(pool)
	txMgr := database.NewTxManager(pool)
	clk := clock.NewSystemClock()

	txSvc := service.NewTransactionService(service.TransactionServiceDeps{
		TxMgr:        txMgr,
		Accounts:     accRepo,
		Categories:   catRepo,
		Transactions: txRepo,
		Clock:        clk,
	})
	reportSvc := service.NewReportService(reportRepo, clk)

	now := time.Date(2026, 12, 10, 5, 0, 0, 0, time.UTC)
	userA, _ := uuid.NewV7()
	userB, _ := uuid.NewV7()
	_, err = userRepo.Create(ctx, entity.User{ID: userA, Email: "ra@example.com", PasswordHash: "h", Name: "RA", CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	_, err = userRepo.Create(ctx, entity.User{ID: userB, Email: "rb@example.com", PasswordHash: "h", Name: "RB", CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)

	accBCA, _ := uuid.NewV7()
	accGoPay, _ := uuid.NewV7()
	accUSD, _ := uuid.NewV7()
	accB, _ := uuid.NewV7()
	for _, a := range []entity.Account{
		{ID: accBCA, UserID: userA, Name: "BCA", Type: entity.AccountTypeBank, Currency: "IDR", OpeningBalance: decimal.Zero, Balance: decimal.Zero, CreatedAt: now, UpdatedAt: now},
		{ID: accGoPay, UserID: userA, Name: "GoPay", Type: entity.AccountTypeEWallet, Currency: "IDR", OpeningBalance: decimal.Zero, Balance: decimal.Zero, CreatedAt: now, UpdatedAt: now},
		{ID: accUSD, UserID: userA, Name: "USD", Type: entity.AccountTypeBank, Currency: "USD", OpeningBalance: decimal.Zero, Balance: decimal.Zero, CreatedAt: now, UpdatedAt: now},
		{ID: accB, UserID: userB, Name: "Cash", Type: entity.AccountTypeCash, Currency: "IDR", OpeningBalance: decimal.Zero, Balance: decimal.Zero, CreatedAt: now, UpdatedAt: now},
	} {
		_, err = accRepo.Create(ctx, a)
		require.NoError(t, err)
	}

	foodCatID := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	salaryCatID := uuid.MustParse("01900000-0000-7000-8000-000000000101")

	// Income + categorized expense + uncategorized expense + deleted expense + transfer + USD + other user
	_, _, err = txSvc.Create(ctx, userA, service.CreateTransactionInput{AccountID: accBCA, CategoryID: &salaryCatID, Type: "income", Amount: "8000000.00", OccurredAt: now})
	require.NoError(t, err)
	_, _, err = txSvc.Create(ctx, userA, service.CreateTransactionInput{AccountID: accBCA, CategoryID: &foodCatID, Type: "expense", Amount: "125500.25", OccurredAt: now})
	require.NoError(t, err)
	_, _, err = txSvc.Create(ctx, userA, service.CreateTransactionInput{AccountID: accGoPay, CategoryID: nil, Type: "expense", Amount: "15000.00", OccurredAt: now})
	require.NoError(t, err)
	delTx, _, err := txSvc.Create(ctx, userA, service.CreateTransactionInput{AccountID: accBCA, CategoryID: &foodCatID, Type: "expense", Amount: "99999.00", OccurredAt: now})
	require.NoError(t, err)
	require.NoError(t, txSvc.Delete(ctx, userA, delTx.ID))
	_, _, err = txSvc.CreateTransfer(ctx, userA, service.CreateTransferInput{FromAccountID: accBCA, ToAccountID: accGoPay, Amount: "500000.00", OccurredAt: now})
	require.NoError(t, err)
	_, _, err = txSvc.Create(ctx, userA, service.CreateTransactionInput{AccountID: accUSD, Type: "income", Amount: "200.00", OccurredAt: now})
	require.NoError(t, err)
	_, _, err = txSvc.Create(ctx, userB, service.CreateTransactionInput{AccountID: accB, Type: "income", Amount: "999999.00", OccurredAt: now})
	require.NoError(t, err)

	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)

	summary, err := reportSvc.GetSummary(ctx, userA, service.ReportSummaryInput{From: &from, To: &to})
	require.NoError(t, err)
	require.Equal(t, "IDR", summary.Currency)
	require.Equal(t, "8000000.00", summary.TotalIncome.StringFixed(2))
	require.Equal(t, "140500.25", summary.TotalExpense.StringFixed(2))
	require.Equal(t, "7859499.75", summary.Net.StringFixed(2))
	require.Equal(t, int64(3), summary.TransactionCount)
	require.Len(t, summary.ByCategory, 3) // salary, food, uncategorized
	require.Len(t, summary.ByAccount, 2)  // BCA, GoPay
}
