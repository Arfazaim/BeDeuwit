//go:build integration

package integration_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/platform/database"
	pgrepo "github.com/ilota/beduwit-api/internal/repository/postgres"
)

func TestAuthRepositories_MigrationsCITEXTAndUserIsolation(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(
		ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("beduwit_auth_test"),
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

	upSQL, err := os.ReadFile(filepath.Join("..", "..", "db", "migrations", "000001_create_users_and_refresh_tokens.up.sql"))
	require.NoError(t, err)
	downSQL, err := os.ReadFile(filepath.Join("..", "..", "db", "migrations", "000001_create_users_and_refresh_tokens.down.sql"))
	require.NoError(t, err)

	// Verify up -> down -> up migration reversibility.
	_, err = pool.Exec(ctx, string(upSQL))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(downSQL))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(upSQL))
	require.NoError(t, err)

	userRepo := pgrepo.NewUserRepository(pool)
	tokRepo := pgrepo.NewRefreshTokenRepository(pool)
	txMgr := database.NewTxManager(pool)

	now := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)
	userAID, err := uuid.NewV7()
	require.NoError(t, err)
	userBID, err := uuid.NewV7()
	require.NoError(t, err)

	userA, err := userRepo.Create(ctx, entity.User{
		ID:           userAID,
		Email:        "budi@example.com",
		PasswordHash: "hash-a",
		Name:         "Budi",
		CreatedAt:    now,
		UpdatedAt:    now,
	})
	require.NoError(t, err)

	t.Run("CITEXT enforces case-insensitive email uniqueness and lookup", func(t *testing.T) {
		dupID, err := uuid.NewV7()
		require.NoError(t, err)

		_, err = userRepo.Create(ctx, entity.User{
			ID:           dupID,
			Email:        "BUDI@EXAMPLE.COM",
			PasswordHash: "hash-dup",
			Name:         "Budi Duplicate",
			CreatedAt:    now,
			UpdatedAt:    now,
		})
		require.ErrorIs(t, err, entity.ErrConflict)

		got, err := userRepo.GetByEmail(ctx, "Budi@Example.com")
		require.NoError(t, err)
		require.Equal(t, userA.ID, got.ID)
	})

	_, err = userRepo.Create(ctx, entity.User{
		ID:           userBID,
		Email:        "siti@example.com",
		PasswordHash: "hash-b",
		Name:         "Siti",
		CreatedAt:    now,
		UpdatedAt:    now,
	})
	require.NoError(t, err)

	t.Run("user A cannot revoke user B refresh token family", func(t *testing.T) {
		tokBID, _ := uuid.NewV7()
		famBID, _ := uuid.NewV7()

		_, err := tokRepo.Create(ctx, entity.RefreshToken{
			ID:        tokBID,
			UserID:    userBID,
			TokenHash: "sha256-user-b-tok",
			FamilyID:  famBID,
			ExpiresAt: now.Add(24 * time.Hour),
			CreatedAt: now,
		})
		require.NoError(t, err)

		// User A attempts to revoke User B's token hash.
		err = tokRepo.RevokeFamilyByHashForUser(ctx, userAID, "sha256-user-b-tok", now.Add(time.Minute))
		require.NoError(t, err)

		// User B's token must remain unrevoked.
		err = txMgr.WithinTx(ctx, func(txCtx context.Context) error {
			gotB, err := tokRepo.GetByHashForUpdate(txCtx, "sha256-user-b-tok")
			require.NoError(t, err)
			require.Nil(t, gotB.RevokedAt)
			return nil
		})
		require.NoError(t, err)
	})
}
