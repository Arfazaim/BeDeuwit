package service_test

import (
	"bytes"
	"context"
	"errors"
	"math/rand/v2"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/service"
)

type ledgerStore struct {
	mu          sync.Mutex
	accounts    map[uuid.UUID]entity.Account
	categories  map[uuid.UUID]entity.Category
	txs         map[uuid.UUID]entity.Transaction
	failNextBal bool
}

func newLedgerStore() *ledgerStore {
	return &ledgerStore{
		accounts:   make(map[uuid.UUID]entity.Account),
		categories: make(map[uuid.UUID]entity.Category),
		txs:        make(map[uuid.UUID]entity.Transaction),
	}
}

func (s *ledgerStore) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	accSnap := make(map[uuid.UUID]entity.Account, len(s.accounts))
	for k, v := range s.accounts {
		accSnap[k] = v
	}
	txSnap := make(map[uuid.UUID]entity.Transaction, len(s.txs))
	for k, v := range s.txs {
		txSnap[k] = v
	}

	if err := fn(ctx); err != nil {
		s.accounts = accSnap
		s.txs = txSnap
		return err
	}
	return nil
}

func (s *ledgerStore) GetByIDForUpdate(_ context.Context, id, userID uuid.UUID) (entity.Account, error) {
	acc, ok := s.accounts[id]
	if !ok || acc.UserID != userID {
		return entity.Account{}, entity.ErrNotFound
	}
	return acc, nil
}

func (s *ledgerStore) UpdateBalance(_ context.Context, id, userID uuid.UUID, balance decimal.Decimal, updatedAt time.Time) (entity.Account, error) {
	if s.failNextBal {
		s.failNextBal = false
		return entity.Account{}, errors.New("simulated balance write failure")
	}
	acc, ok := s.accounts[id]
	if !ok || acc.UserID != userID {
		return entity.Account{}, entity.ErrNotFound
	}
	acc.Balance = balance
	acc.UpdatedAt = updatedAt
	s.accounts[id] = acc
	return acc, nil
}

func (s *ledgerStore) GetByID(_ context.Context, id uuid.UUID) (entity.Category, error) {
	cat, ok := s.categories[id]
	if !ok {
		return entity.Category{}, entity.ErrNotFound
	}
	return cat, nil
}

type ledgerTxRepo struct {
	store *ledgerStore
}

func (r *ledgerTxRepo) Create(_ context.Context, tx entity.Transaction) (entity.Transaction, error) {
	if tx.IdempotencyKey != nil {
		for _, ex := range r.store.txs {
			if ex.UserID == tx.UserID && ex.IdempotencyKey != nil && *ex.IdempotencyKey == *tx.IdempotencyKey {
				return entity.Transaction{}, entity.ErrConflict
			}
		}
	}
	r.store.txs[tx.ID] = tx
	return tx, nil
}

func (r *ledgerTxRepo) GetByID(_ context.Context, id, userID uuid.UUID) (entity.Transaction, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	return r.getUnlocked(id, userID)
}

func (r *ledgerTxRepo) GetByIDForUpdate(_ context.Context, id, userID uuid.UUID) (entity.Transaction, error) {
	return r.getUnlocked(id, userID)
}

func (r *ledgerTxRepo) getUnlocked(id, userID uuid.UUID) (entity.Transaction, error) {
	tx, ok := r.store.txs[id]
	if !ok || tx.UserID != userID || tx.DeletedAt != nil {
		return entity.Transaction{}, entity.ErrNotFound
	}
	return tx, nil
}

func (r *ledgerTxRepo) GetByIdempotencyKey(_ context.Context, userID uuid.UUID, key string) (entity.Transaction, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	for _, tx := range r.store.txs {
		if tx.UserID == userID && tx.IdempotencyKey != nil && *tx.IdempotencyKey == key {
			return tx, nil
		}
	}
	return entity.Transaction{}, entity.ErrNotFound
}

func (r *ledgerTxRepo) ListByTransferID(_ context.Context, userID, transferID uuid.UUID) ([]entity.Transaction, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	return r.listTransferUnlocked(userID, transferID), nil
}

func (r *ledgerTxRepo) ListByTransferIDForUpdate(_ context.Context, userID, transferID uuid.UUID) ([]entity.Transaction, error) {
	return r.listTransferUnlocked(userID, transferID), nil
}

func (r *ledgerTxRepo) listTransferUnlocked(userID, transferID uuid.UUID) []entity.Transaction {
	var out []entity.Transaction
	for _, tx := range r.store.txs {
		if tx.UserID == userID && tx.DeletedAt == nil && tx.TransferID != nil && *tx.TransferID == transferID {
			out = append(out, tx)
		}
	}
	return out
}

func (r *ledgerTxRepo) List(_ context.Context, userID uuid.UUID, f entity.TransactionFilter) ([]entity.Transaction, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()

	var items []entity.Transaction
	for _, tx := range r.store.txs {
		if tx.UserID != userID || tx.DeletedAt != nil {
			continue
		}
		if f.AccountID != nil && tx.AccountID != *f.AccountID {
			continue
		}
		if f.CategoryID != nil && (tx.CategoryID == nil || *tx.CategoryID != *f.CategoryID) {
			continue
		}
		if f.Type != nil && tx.Type != *f.Type {
			continue
		}
		if f.From != nil && tx.OccurredAt.Before(*f.From) {
			continue
		}
		if f.To != nil && tx.OccurredAt.After(*f.To) {
			continue
		}
		if f.SearchPattern != nil {
			needle := strings.ToLower(strings.Trim(*f.SearchPattern, "%"))
			m := ""
			if tx.Merchant != nil {
				m = strings.ToLower(*tx.Merchant)
			}
			n := ""
			if tx.Note != nil {
				n = strings.ToLower(*tx.Note)
			}
			if !strings.Contains(m, needle) && !strings.Contains(n, needle) {
				continue
			}
		}
		if f.CursorOccurredAt != nil && f.CursorID != nil {
			if tx.OccurredAt.After(*f.CursorOccurredAt) {
				continue
			}
			if tx.OccurredAt.Equal(*f.CursorOccurredAt) && bytes.Compare(tx.ID[:], (*f.CursorID)[:]) >= 0 {
				continue
			}
		}
		items = append(items, tx)
	}

	sort.Slice(items, func(i, j int) bool {
		if !items[i].OccurredAt.Equal(items[j].OccurredAt) {
			return items[i].OccurredAt.After(items[j].OccurredAt)
		}
		return bytes.Compare(items[i].ID[:], items[j].ID[:]) > 0
	})

	if int32(len(items)) > f.Limit {
		items = items[:f.Limit]
	}
	return items, nil
}

func (r *ledgerTxRepo) Update(_ context.Context, tx entity.Transaction) (entity.Transaction, error) {
	cur, ok := r.store.txs[tx.ID]
	if !ok || cur.UserID != tx.UserID || cur.DeletedAt != nil {
		return entity.Transaction{}, entity.ErrNotFound
	}
	r.store.txs[tx.ID] = tx
	return tx, nil
}

func (r *ledgerTxRepo) SoftDelete(_ context.Context, id, userID uuid.UUID, deletedAt time.Time) error {
	cur, ok := r.store.txs[id]
	if !ok || cur.UserID != userID || cur.DeletedAt != nil {
		return entity.ErrNotFound
	}
	ts := deletedAt
	cur.DeletedAt = &ts
	r.store.txs[id] = cur
	return nil
}

func assertReconciled(t *testing.T, store *ledgerStore, userID uuid.UUID) {
	t.Helper()
	store.mu.Lock()
	defer store.mu.Unlock()

	for _, acc := range store.accounts {
		if acc.UserID != userID {
			continue
		}
		expected := acc.OpeningBalance
		for _, tx := range store.txs {
			if tx.UserID == userID && tx.AccountID == acc.ID && tx.DeletedAt == nil {
				expected = expected.Add(tx.SignedEffect())
			}
		}
		require.True(t, acc.Balance.Equal(expected),
			"account %s balance mismatch: stored=%s expected=%s",
			acc.Name, acc.Balance.StringFixed(2), expected.StringFixed(2),
		)
	}
}

func TestTransactionService_CRUDTransfersIdempotencyRollbackAndIsolation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	now := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	clk := &fakeClock{now: now}

	store := newLedgerStore()
	txRepo := &ledgerTxRepo{store: store}
	svc := service.NewTransactionService(service.TransactionServiceDeps{
		TxMgr:        store,
		Accounts:     store,
		Categories:   store,
		Transactions: txRepo,
		Clock:        clk,
	})

	userA, _ := uuid.NewV7()
	userB, _ := uuid.NewV7()

	accBCA, _ := uuid.NewV7()
	accGoPay, _ := uuid.NewV7()
	accArchived, _ := uuid.NewV7()
	accUSD, _ := uuid.NewV7()
	accUserB, _ := uuid.NewV7()

	store.accounts[accBCA] = entity.Account{
		ID: accBCA, UserID: userA, Name: "BCA", Type: entity.AccountTypeBank, Currency: "IDR",
		OpeningBalance: decimal.RequireFromString("1000000.00"), Balance: decimal.RequireFromString("1000000.00"),
	}
	store.accounts[accGoPay] = entity.Account{
		ID: accGoPay, UserID: userA, Name: "GoPay", Type: entity.AccountTypeEWallet, Currency: "IDR",
		OpeningBalance: decimal.RequireFromString("50000.00"), Balance: decimal.RequireFromString("50000.00"),
	}
	store.accounts[accArchived] = entity.Account{
		ID: accArchived, UserID: userA, Name: "Old Cash", Type: entity.AccountTypeCash, Currency: "IDR",
		IsArchived: true,
	}
	store.accounts[accUSD] = entity.Account{
		ID: accUSD, UserID: userA, Name: "USD Vault", Type: entity.AccountTypeBank, Currency: "USD",
	}
	store.accounts[accUserB] = entity.Account{
		ID: accUserB, UserID: userB, Name: "B Account", Type: entity.AccountTypeCash, Currency: "IDR",
	}

	catExp, _ := uuid.NewV7()
	catInc, _ := uuid.NewV7()
	catUserB, _ := uuid.NewV7()
	store.categories[catExp] = entity.Category{ID: catExp, Name: "Makan", Type: entity.CategoryTypeExpense}
	store.categories[catInc] = entity.Category{ID: catInc, Name: "Gaji", Type: entity.CategoryTypeIncome}
	store.categories[catUserB] = entity.Category{ID: catUserB, UserID: &userB, Name: "Rahasia B", Type: entity.CategoryTypeExpense}

	t.Run("zero/negative amounts, archived account, and category mismatches fail cleanly", func(t *testing.T) {
		for _, badAmt := range []string{"0", "0.00", "-5000.00", "10.999", "1e4"} {
			_, _, err := svc.Create(ctx, userA, service.CreateTransactionInput{
				AccountID: accBCA, Type: "expense", Amount: badAmt, OccurredAt: now,
			})
			requireAppErrorCode(t, err, apperror.CodeValidation)
		}

		_, _, err := svc.Create(ctx, userA, service.CreateTransactionInput{
			AccountID: accArchived, Type: "expense", Amount: "10000.00", OccurredAt: now,
		})
		requireAppErrorCode(t, err, apperror.CodeConflict)

		// Income category on expense transaction -> 400
		_, _, err = svc.Create(ctx, userA, service.CreateTransactionInput{
			AccountID: accBCA, CategoryID: &catInc, Type: "expense", Amount: "10000.00", OccurredAt: now,
		})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		// User B's private category -> 404 (not 403)
		_, _, err = svc.Create(ctx, userA, service.CreateTransactionInput{
			AccountID: accBCA, CategoryID: &catUserB, Type: "expense", Amount: "10000.00", OccurredAt: now,
		})
		requireAppErrorCode(t, err, apperror.CodeNotFound)
	})

	t.Run("idempotent create, account move on PATCH, and rollback on mid-tx error", func(t *testing.T) {
		merch := "Kopi Kenangan"
		tx1, replayed, err := svc.Create(ctx, userA, service.CreateTransactionInput{
			AccountID:      accBCA,
			CategoryID:     &catExp,
			Type:           "expense",
			Amount:         "25000.00",
			OccurredAt:     now,
			Merchant:       &merch,
			IdempotencyKey: "idem-tx-1",
		})
		require.NoError(t, err)
		require.False(t, replayed)
		require.Equal(t, "975000.00", store.accounts[accBCA].Balance.StringFixed(2))

		// Replay with same Idempotency-Key returns same tx without charging twice
		txReplay, replayed, err := svc.Create(ctx, userA, service.CreateTransactionInput{
			AccountID:      accBCA,
			Type:           "expense",
			Amount:         "25000.00",
			OccurredAt:     now,
			IdempotencyKey: "idem-tx-1",
		})
		require.NoError(t, err)
		require.True(t, replayed)
		require.Equal(t, tx1.ID, txReplay.ID)
		require.Equal(t, "975000.00", store.accounts[accBCA].Balance.StringFixed(2))

		// Simulate mid-transaction failure -> full rollback
		store.mu.Lock()
		store.failNextBal = true
		store.mu.Unlock()
		_, _, err = svc.Create(ctx, userA, service.CreateTransactionInput{
			AccountID: accBCA, Type: "expense", Amount: "100000.00", OccurredAt: now,
		})
		requireAppErrorCode(t, err, apperror.CodeInternal)
		assertReconciled(t, store, userA)

		// Move tx1 from BCA to GoPay and change amount to 30000.00
		newAmt := "30000.00"
		moved, err := svc.Update(ctx, userA, tx1.ID, service.UpdateTransactionInput{
			AccountID: &accGoPay,
			Amount:    &newAmt,
		})
		require.NoError(t, err)
		require.Equal(t, accGoPay, moved.AccountID)
		require.Equal(t, "1000000.00", store.accounts[accBCA].Balance.StringFixed(2))
		require.Equal(t, "20000.00", store.accounts[accGoPay].Balance.StringFixed(2))
		assertReconciled(t, store, userA)

		// User B cannot read, update, or delete User A's transaction
		_, err = svc.GetByID(ctx, userB, tx1.ID)
		requireAppErrorCode(t, err, apperror.CodeNotFound)
		requireAppErrorCode(t, svc.Delete(ctx, userB, tx1.ID), apperror.CodeNotFound)

		// Delete tx1 -> GoPay restored to 50000.00; replaying idem-tx-1 after delete -> 409 CONFLICT
		require.NoError(t, svc.Delete(ctx, userA, tx1.ID))
		require.Equal(t, "50000.00", store.accounts[accGoPay].Balance.StringFixed(2))
		assertReconciled(t, store, userA)

		_, _, err = svc.Create(ctx, userA, service.CreateTransactionInput{
			AccountID: accBCA, Type: "expense", Amount: "25000.00", OccurredAt: now, IdempotencyKey: "idem-tx-1",
		})
		requireAppErrorCode(t, err, apperror.CodeConflict)
	})

	t.Run("transfers sync both legs on edit and soft-delete, and reject cross-currency", func(t *testing.T) {
		_, _, err := svc.CreateTransfer(ctx, userA, service.CreateTransferInput{
			FromAccountID: accBCA, ToAccountID: accUSD, Amount: "100.00", OccurredAt: now,
		})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		tr, replayed, err := svc.CreateTransfer(ctx, userA, service.CreateTransferInput{
			FromAccountID:  accBCA,
			ToAccountID:    accGoPay,
			Amount:         "200000.00",
			OccurredAt:     now,
			IdempotencyKey: "idem-tr-1",
		})
		require.NoError(t, err)
		require.False(t, replayed)
		require.Equal(t, "800000.00", store.accounts[accBCA].Balance.StringFixed(2))
		require.Equal(t, "250000.00", store.accounts[accGoPay].Balance.StringFixed(2))

		trReplay, replayed, err := svc.CreateTransfer(ctx, userA, service.CreateTransferInput{
			FromAccountID:  accBCA,
			ToAccountID:    accGoPay,
			Amount:         "200000.00",
			OccurredAt:     now,
			IdempotencyKey: "idem-tr-1",
		})
		require.NoError(t, err)
		require.True(t, replayed)
		require.Equal(t, tr.TransferID, trReplay.TransferID)

		// Patching inLeg updates BOTH legs and adjusts both accounts atomically
		patchedAmt := "150000.00"
		note := "Topup GoPay koreksi"
		_, err = svc.Update(ctx, userA, tr.InLeg.ID, service.UpdateTransactionInput{
			Amount: &patchedAmt,
			Note:   &note,
		})
		require.NoError(t, err)
		require.Equal(t, "850000.00", store.accounts[accBCA].Balance.StringFixed(2))
		require.Equal(t, "200000.00", store.accounts[accGoPay].Balance.StringFixed(2))
		assertReconciled(t, store, userA)

		// Deleting outLeg deletes BOTH legs and restores both accounts
		require.NoError(t, svc.Delete(ctx, userA, tr.OutLeg.ID))
		require.Equal(t, "1000000.00", store.accounts[accBCA].Balance.StringFixed(2))
		require.Equal(t, "50000.00", store.accounts[accGoPay].Balance.StringFixed(2))
		_, err = svc.GetByID(ctx, userA, tr.InLeg.ID)
		requireAppErrorCode(t, err, apperror.CodeNotFound)
		assertReconciled(t, store, userA)
	})

	t.Run("cursor pagination and filtering", func(t *testing.T) {
		for i := range 5 {
			m := "Toko " + string(rune('A'+i))
			_, _, err := svc.Create(ctx, userA, service.CreateTransactionInput{
				AccountID:  accBCA,
				Type:       "expense",
				Amount:     "1000.00",
				OccurredAt: now.Add(time.Duration(i) * time.Minute),
				Merchant:   &m,
			})
			require.NoError(t, err)
		}

		p1, err := svc.List(ctx, userA, service.ListTransactionsInput{Limit: 2})
		require.NoError(t, err)
		require.Len(t, p1.Items, 2)
		require.NotNil(t, p1.NextCursor)

		p2, err := svc.List(ctx, userA, service.ListTransactionsInput{Limit: 2, Cursor: *p1.NextCursor})
		require.NoError(t, err)
		require.Len(t, p2.Items, 2)
		require.NotNil(t, p2.NextCursor)

		p3, err := svc.List(ctx, userA, service.ListTransactionsInput{Limit: 2, Cursor: *p2.NextCursor})
		require.NoError(t, err)
		require.Len(t, p3.Items, 1)
		require.Nil(t, p3.NextCursor)

		searchRes, err := svc.List(ctx, userA, service.ListTransactionsInput{Query: "Toko C"})
		require.NoError(t, err)
		require.Len(t, searchRes.Items, 1)

		_, err = svc.List(ctx, userA, service.ListTransactionsInput{Cursor: "bad-cursor"})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		_, err = svc.List(ctx, userA, service.ListTransactionsInput{Limit: 101})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		badType := "invalid"
		_, err = svc.List(ctx, userA, service.ListTransactionsInput{Type: &badType})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		from := now.Add(time.Hour)
		to := now
		_, err = svc.List(ctx, userA, service.ListTransactionsInput{From: &from, To: &to})
		requireAppErrorCode(t, err, apperror.CodeValidation)
	})

	t.Run("validation and auth guards on Create, CreateTransfer, Update, Delete, GetByID", func(t *testing.T) {
		_, _, err := svc.Create(ctx, uuid.Nil, service.CreateTransactionInput{})
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
		_, _, err = svc.CreateTransfer(ctx, uuid.Nil, service.CreateTransferInput{})
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
		_, err = svc.GetByID(ctx, uuid.Nil, accBCA)
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
		_, err = svc.List(ctx, uuid.Nil, service.ListTransactionsInput{})
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
		_, err = svc.Update(ctx, uuid.Nil, accBCA, service.UpdateTransactionInput{})
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
		requireAppErrorCode(t, svc.Delete(ctx, uuid.Nil, accBCA), apperror.CodeUnauthenticated)

		// Empty Update
		_, err = svc.Update(ctx, userA, accBCA, service.UpdateTransactionInput{})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		// Same-account transfer and archived transfer
		_, _, err = svc.CreateTransfer(ctx, userA, service.CreateTransferInput{
			FromAccountID: accBCA, ToAccountID: accBCA, Amount: "100.00", OccurredAt: now,
		})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		_, _, err = svc.CreateTransfer(ctx, userA, service.CreateTransferInput{
			FromAccountID: accBCA, ToAccountID: accArchived, Amount: "100.00", OccurredAt: now,
		})
		requireAppErrorCode(t, err, apperror.CodeConflict)

		// Transfer leg rejects changing account_id, type, or category_id
		tr, _, err := svc.CreateTransfer(ctx, userA, service.CreateTransferInput{
			FromAccountID: accBCA, ToAccountID: accGoPay, Amount: "10000.00", OccurredAt: now,
		})
		require.NoError(t, err)

		badType := "income"
		_, err = svc.Update(ctx, userA, tr.OutLeg.ID, service.UpdateTransactionInput{
			AccountID:  &accBCA,
			Type:       &badType,
			CategoryID: &catExp,
		})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		// Clear category & update note/type on regular transaction
		tx, _, err := svc.Create(ctx, userA, service.CreateTransactionInput{
			AccountID: accBCA, CategoryID: &catExp, Type: "expense", Amount: "5000.00", OccurredAt: now,
		})
		require.NoError(t, err)

		incType := "income"
		updatedTx, err := svc.Update(ctx, userA, tx.ID, service.UpdateTransactionInput{
			ClearCategory: true,
			Type:          &incType,
		})
		require.NoError(t, err)
		require.Nil(t, updatedTx.CategoryID)
		require.Equal(t, "income", updatedTx.Type)
		assertReconciled(t, store, userA)
	})

	t.Run("transfers with optional admin fee and account balance adjustment preserve reconciliation", func(t *testing.T) {
		beforeBCA := store.accounts[accBCA].Balance
		beforeGoPay := store.accounts[accGoPay].Balance

		feeStr := "2500.00"
		trFee, replayed, err := svc.CreateTransfer(ctx, userA, service.CreateTransferInput{
			FromAccountID:  accBCA,
			ToAccountID:    accGoPay,
			Amount:         "100000.00",
			Fee:            &feeStr,
			FeeCategoryID:  &catExp,
			OccurredAt:     now,
			IdempotencyKey: "idem-tr-fee-1",
		})
		require.NoError(t, err)
		require.False(t, replayed)
		require.NotNil(t, trFee.FeeLeg)
		require.Equal(t, "2500.00", trFee.FeeLeg.Amount.StringFixed(2))
		require.Equal(t, entity.TransactionTypeExpense, trFee.FeeLeg.Type)
		require.Equal(t, beforeBCA.Sub(decimal.RequireFromString("102500.00")).StringFixed(2), store.accounts[accBCA].Balance.StringFixed(2))
		require.Equal(t, beforeGoPay.Add(decimal.RequireFromString("100000.00")).StringFixed(2), store.accounts[accGoPay].Balance.StringFixed(2))
		assertReconciled(t, store, userA)

		// Idempotent replay returns all 3 legs without double-charging
		trReplay, replayed, err := svc.CreateTransfer(ctx, userA, service.CreateTransferInput{
			FromAccountID:  accBCA,
			ToAccountID:    accGoPay,
			Amount:         "100000.00",
			Fee:            &feeStr,
			OccurredAt:     now,
			IdempotencyKey: "idem-tr-fee-1",
		})
		require.NoError(t, err)
		require.True(t, replayed)
		require.NotNil(t, trReplay.FeeLeg)
		require.Equal(t, trFee.FeeLeg.ID, trReplay.FeeLeg.ID)

		// Patching the fee leg adjusts source account balance only
		newFee := "1500.00"
		updFee, err := svc.Update(ctx, userA, trFee.FeeLeg.ID, service.UpdateTransactionInput{Amount: &newFee})
		require.NoError(t, err)
		require.Equal(t, "1500.00", updFee.Amount.StringFixed(2))
		require.Equal(t, beforeBCA.Sub(decimal.RequireFromString("101500.00")).StringFixed(2), store.accounts[accBCA].Balance.StringFixed(2))
		assertReconciled(t, store, userA)

		// Deleting any leg deletes out, in, and fee legs atomically and restores full balance
		require.NoError(t, svc.Delete(ctx, userA, trFee.InLeg.ID))
		require.Equal(t, beforeBCA.StringFixed(2), store.accounts[accBCA].Balance.StringFixed(2))
		require.Equal(t, beforeGoPay.StringFixed(2), store.accounts[accGoPay].Balance.StringFixed(2))
		_, err = svc.GetByID(ctx, userA, trFee.FeeLeg.ID)
		requireAppErrorCode(t, err, apperror.CodeNotFound)
		assertReconciled(t, store, userA)

		// Reject fee_category_id without positive fee
		zeroFee := "0.00"
		_, _, err = svc.CreateTransfer(ctx, userA, service.CreateTransferInput{
			FromAccountID: accBCA, ToAccountID: accGoPay, Amount: "10000.00",
			Fee: &zeroFee, FeeCategoryID: &catExp, OccurredAt: now,
		})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		// Balance adjustment: downward -> expense, upward -> income, unchanged -> validation error
		adjDown, adjReplayed, err := svc.AdjustBalance(ctx, userA, accGoPay, service.AdjustBalanceInput{
			ActualBalance:  "120000.00",
			IdempotencyKey: "idem-adj-1",
		})
		require.NoError(t, err)
		require.False(t, adjReplayed)
		if beforeGoPay.GreaterThan(decimal.RequireFromString("120000.00")) {
			require.Equal(t, entity.TransactionTypeExpense, adjDown.Type)
		} else {
			require.Equal(t, entity.TransactionTypeIncome, adjDown.Type)
		}
		require.Equal(t, "120000.00", store.accounts[accGoPay].Balance.StringFixed(2))
		assertReconciled(t, store, userA)

		adjReplay, adjReplayed, err := svc.AdjustBalance(ctx, userA, accGoPay, service.AdjustBalanceInput{
			ActualBalance:  "120000.00",
			IdempotencyKey: "idem-adj-1",
		})
		require.NoError(t, err)
		require.True(t, adjReplayed)
		require.Equal(t, adjDown.ID, adjReplay.ID)

		// Same balance -> VALIDATION_ERROR; archived account -> CONFLICT
		_, _, err = svc.AdjustBalance(ctx, userA, accGoPay, service.AdjustBalanceInput{ActualBalance: "120000.00"})
		requireAppErrorCode(t, err, apperror.CodeValidation)
		_, _, err = svc.AdjustBalance(ctx, userA, accArchived, service.AdjustBalanceInput{ActualBalance: "100.00"})
		requireAppErrorCode(t, err, apperror.CodeConflict)
	})
}

func TestTransactionService_ConcurrentUpdatesAndPropertyInvariants(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	clk := &fakeClock{now: now}

	store := newLedgerStore()
	svc := service.NewTransactionService(service.TransactionServiceDeps{
		TxMgr:        store,
		Accounts:     store,
		Categories:   store,
		Transactions: &ledgerTxRepo{store: store},
		Clock:        clk,
	})

	userID, _ := uuid.NewV7()
	var accIDs [4]uuid.UUID
	for i := range accIDs {
		id, _ := uuid.NewV7()
		accIDs[i] = id
		opening := decimal.NewFromInt(int64((i + 1) * 500_000))
		store.accounts[id] = entity.Account{
			ID:             id,
			UserID:         userID,
			Name:           "Acc",
			Type:           entity.AccountTypeBank,
			Currency:       "IDR",
			OpeningBalance: opening,
			Balance:        opening,
		}
	}

	// 1. Concurrent goroutines hitting same accounts and opposing transfers
	var wg sync.WaitGroup
	for g := range 20 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				_, _, err := svc.CreateTransfer(ctx, userID, service.CreateTransferInput{
					FromAccountID: accIDs[0],
					ToAccountID:   accIDs[1],
					Amount:        "10000.00",
					OccurredAt:    now,
				})
				require.NoError(t, err)
			} else {
				_, _, err := svc.CreateTransfer(ctx, userID, service.CreateTransferInput{
					FromAccountID: accIDs[1],
					ToAccountID:   accIDs[0],
					Amount:        "7500.00",
					OccurredAt:    now,
				})
				require.NoError(t, err)
			}
		}(g)
	}
	wg.Wait()
	assertReconciled(t, store, userID)

	// 2. Property-style invariant test: 200 random operations always preserve balance == opening + sum(transactions)
	rng := rand.New(rand.NewPCG(42, 20261203))
	var activeIDs []uuid.UUID

	for step := range 200 {
		op := rng.IntN(4)
		switch {
		case op == 0 || len(activeIDs) == 0:
			txType := entity.TransactionTypeExpense
			if rng.IntN(2) == 0 {
				txType = entity.TransactionTypeIncome
			}
			amt := decimal.NewFromInt(int64(rng.IntN(90000)+1000)).DivRound(decimal.NewFromInt(100), 2).StringFixed(2)
			created, _, err := svc.Create(ctx, userID, service.CreateTransactionInput{
				AccountID:  accIDs[rng.IntN(len(accIDs))],
				Type:       txType,
				Amount:     amt,
				OccurredAt: now.Add(time.Duration(step) * time.Second),
			})
			require.NoError(t, err)
			activeIDs = append(activeIDs, created.ID)

		case op == 1:
			fromIdx := rng.IntN(len(accIDs))
			toIdx := (fromIdx + 1 + rng.IntN(len(accIDs)-1)) % len(accIDs)
			amt := decimal.NewFromInt(int64(rng.IntN(50000) + 500)).StringFixed(2)
			tr, _, err := svc.CreateTransfer(ctx, userID, service.CreateTransferInput{
				FromAccountID: accIDs[fromIdx],
				ToAccountID:   accIDs[toIdx],
				Amount:        amt,
				OccurredAt:    now.Add(time.Duration(step) * time.Second),
			})
			require.NoError(t, err)
			activeIDs = append(activeIDs, tr.OutLeg.ID)

		case op == 2 && len(activeIDs) > 0:
			targetIdx := rng.IntN(len(activeIDs))
			targetID := activeIDs[targetIdx]
			tx, err := svc.GetByID(ctx, userID, targetID)
			if err != nil {
				continue
			}
			newAmt := decimal.NewFromInt(int64(rng.IntN(80000) + 100)).StringFixed(2)
			upd := service.UpdateTransactionInput{Amount: &newAmt}
			if !tx.IsTransfer() && rng.IntN(2) == 0 {
				newAcc := accIDs[rng.IntN(len(accIDs))]
				upd.AccountID = &newAcc
			}
			_, err = svc.Update(ctx, userID, targetID, upd)
			require.NoError(t, err)

		case op == 3 && len(activeIDs) > 0:
			targetIdx := rng.IntN(len(activeIDs))
			targetID := activeIDs[targetIdx]
			activeIDs = append(activeIDs[:targetIdx], activeIDs[targetIdx+1:]...)
			_ = svc.Delete(ctx, userID, targetID)
		}

		assertReconciled(t, store, userID)
	}
}
