//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/ilota/beduwit-api/internal/platform/database"
	"github.com/ilota/beduwit-api/internal/service"
)

func TestTxManager_CommitAndRollback(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(
		ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("beduwit_test"),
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

	_, err = pool.Exec(ctx, `CREATE TABLE tx_test_items (id TEXT PRIMARY KEY, note TEXT NOT NULL)`)
	require.NoError(t, err)

	var txMgr service.TxManager = database.NewTxManager(pool)

	countRows := func(qCtx context.Context) int {
		t.Helper()
		var n int
		err := database.FromContext(qCtx, pool).
			QueryRow(qCtx, `SELECT COUNT(*) FROM tx_test_items`).
			Scan(&n)
		require.NoError(t, err)
		return n
	}

	t.Run("commit persists all statements executed via FromContext", func(t *testing.T) {
		err := txMgr.WithinTx(ctx, func(txCtx context.Context) error {
			db := database.FromContext(txCtx, pool)
			if _, err := db.Exec(txCtx, `INSERT INTO tx_test_items (id, note) VALUES ($1, $2)`, "item-1", "first"); err != nil {
				return err
			}
			_, err := db.Exec(txCtx, `INSERT INTO tx_test_items (id, note) VALUES ($1, $2)`, "item-2", "second")
			return err
		})
		require.NoError(t, err)
		require.Equal(t, 2, countRows(ctx))
	})

	t.Run("rollback discards writes when callback returns an error", func(t *testing.T) {
		sentinel := errors.New("simulated failure")

		err := txMgr.WithinTx(ctx, func(txCtx context.Context) error {
			db := database.FromContext(txCtx, pool)
			if _, err := db.Exec(txCtx, `INSERT INTO tx_test_items (id, note) VALUES ($1, $2)`, "item-3", "rolled-back"); err != nil {
				return err
			}
			require.Equal(t, 3, countRows(txCtx))
			return sentinel
		})
		require.ErrorIs(t, err, sentinel)
		require.Equal(t, 2, countRows(ctx))
	})

	t.Run("nested WithinTx shares outer transaction and rolls back atomically", func(t *testing.T) {
		sentinel := errors.New("outer failure")

		err := txMgr.WithinTx(ctx, func(outerCtx context.Context) error {
			if _, err := database.FromContext(outerCtx, pool).Exec(outerCtx, `INSERT INTO tx_test_items (id, note) VALUES ($1, $2)`, "item-4", "outer"); err != nil {
				return err
			}
			if err := txMgr.WithinTx(outerCtx, func(innerCtx context.Context) error {
				_, err := database.FromContext(innerCtx, pool).Exec(innerCtx, `INSERT INTO tx_test_items (id, note) VALUES ($1, $2)`, "item-5", "inner")
				return err
			}); err != nil {
				return err
			}
			return sentinel
		})
		require.ErrorIs(t, err, sentinel)
		require.Equal(t, 2, countRows(ctx))
	})
}
