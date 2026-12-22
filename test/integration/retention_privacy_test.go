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
	"github.com/ilota/beduwit-api/internal/service"
)

type staticClock struct{ now time.Time }

func (c staticClock) Now() time.Time { return c.now }

func TestRetentionAndUserErasure_PostgresIntegration(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(
		ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("beduwit_phase7_test"),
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
	tokRepo := pgrepo.NewRefreshTokenRepository(pool)
	accRepo := pgrepo.NewAccountRepository(pool)
	catRepo := pgrepo.NewCategoryRepository(pool)
	txRepo := pgrepo.NewTransactionRepository(pool)
	recRepo := pgrepo.NewReceiptRepository(pool)
	ruleRepo := pgrepo.NewMerchantRuleRepository(pool)
	txMgr := database.NewTxManager(pool)

	now := time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)
	oldRevoked := now.Add(-10 * 24 * time.Hour)

	userA, _ := uuid.NewV7()
	userB, _ := uuid.NewV7()
	_, err = userRepo.Create(ctx, entity.User{ID: userA, Email: "erase-a@example.com", PasswordHash: "h", Name: "A", CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	_, err = userRepo.Create(ctx, entity.User{ID: userB, Email: "keep-b@example.com", PasswordHash: "h", Name: "B", CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)

	// Seed expired + active refresh tokens
	tokExpID, _ := uuid.NewV7()
	famID, _ := uuid.NewV7()
	_, err = tokRepo.Create(ctx, entity.RefreshToken{ID: tokExpID, UserID: userA, TokenHash: "h-exp", FamilyID: famID, ExpiresAt: past, CreatedAt: oldRevoked})
	require.NoError(t, err)
	tokKeepID, _ := uuid.NewV7()
	_, err = tokRepo.Create(ctx, entity.RefreshToken{ID: tokKeepID, UserID: userB, TokenHash: "h-keep", FamilyID: famID, ExpiresAt: now.Add(24 * time.Hour), CreatedAt: now})
	require.NoError(t, err)

	// Seed expired unconfirmed receipt for User A
	recExpID, _ := uuid.NewV7()
	_, err = recRepo.Create(ctx, entity.Receipt{
		ID: recExpID, UserID: userA, StorageKey: "receipts/expired.png", ImageSHA256: "sha-exp",
		MIMEType: "image/png", SizeBytes: 100, Status: entity.ReceiptStatusProcessed, CreatedAt: oldRevoked, ExpiresAt: &past,
	})
	require.NoError(t, err)

	// Seed full graph for User A (account, custom category, merchant rule, confirmed receipt, transaction)
	accAID, _ := uuid.NewV7()
	_, err = accRepo.Create(ctx, entity.Account{
		ID: accAID, UserID: userA, Name: "BCA", Type: entity.AccountTypeBank, Currency: "IDR",
		OpeningBalance: decimal.Zero, Balance: decimal.Zero, CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	catAID, _ := uuid.NewV7()
	_, err = catRepo.Create(ctx, entity.Category{ID: catAID, UserID: &userA, Name: "Custom A", Type: entity.CategoryTypeExpense, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	ruleID, _ := uuid.NewV7()
	_, err = ruleRepo.Upsert(ctx, ruleID, userA, "warung a", catAID, now)
	require.NoError(t, err)
	recConfID, _ := uuid.NewV7()
	_, err = recRepo.Create(ctx, entity.Receipt{
		ID: recConfID, UserID: userA, StorageKey: "receipts/confirmed.png", ImageSHA256: "sha-conf",
		MIMEType: "image/png", SizeBytes: 120, Status: entity.ReceiptStatusConfirmed, CreatedAt: now,
	})
	require.NoError(t, err)
	txAID, _ := uuid.NewV7()
	_, err = txRepo.Create(ctx, entity.Transaction{
		ID: txAID, UserID: userA, AccountID: accAID, CategoryID: &catAID, ReceiptID: &recConfID,
		Type: entity.TransactionTypeExpense, Amount: decimal.RequireFromString("50000.00"),
		OccurredAt: now, Source: entity.TransactionSourceManual, CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)

	// 1. Retention cleanup removes expired token and expires unconfirmed receipt
	retSvc := service.NewRetentionService(service.RetentionServiceDeps{
		Receipts:      recRepo,
		RefreshTokens: tokRepo,
		Storage:       noopStorageDeleter{},
		Clock:         staticClock{now: now},
	})
	report, err := retSvc.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, report.ExpiredReceipts)
	require.Equal(t, int64(1), report.DeletedTokens)

	// 2. UU PDP erasure removes all User A data cleanly and leaves User B + system categories intact
	var storageKeys []string
	var deleted bool
	err = txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		var purgeErr error
		storageKeys, deleted, purgeErr = userRepo.PurgeByUserID(txCtx, userA)
		return purgeErr
	})
	require.NoError(t, err)
	require.True(t, deleted)
	require.ElementsMatch(t, []string{"receipts/expired.png", "receipts/confirmed.png"}, storageKeys)

	_, err = userRepo.GetByID(ctx, userA)
	require.ErrorIs(t, err, entity.ErrNotFound)
	_, err = userRepo.GetByID(ctx, userB)
	require.NoError(t, err)

	sysCats, err := catRepo.ListForUser(ctx, userB, nil)
	require.NoError(t, err)
	require.Len(t, sysCats, 14)
}

type noopStorageDeleter struct{}

func (noopStorageDeleter) Delete(_ context.Context, _ string) error { return nil }
