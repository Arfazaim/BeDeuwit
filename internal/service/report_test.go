package service_test

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/service"
)

type fakeReportRepo struct {
	store *ledgerStore
	err   error
}

func (f *fakeReportRepo) matches(userID uuid.UUID, filter entity.ReportFilter, tx entity.Transaction, acc entity.Account) bool {
	if tx.UserID != userID || tx.DeletedAt != nil || acc.Currency != filter.Currency {
		return false
	}
	if tx.Type != entity.TransactionTypeIncome && tx.Type != entity.TransactionTypeExpense {
		return false
	}
	if filter.From != nil && tx.OccurredAt.Before(*filter.From) {
		return false
	}
	if filter.To != nil && tx.OccurredAt.After(*filter.To) {
		return false
	}
	return true
}

func (f *fakeReportRepo) GetPeriodTotals(_ context.Context, userID uuid.UUID, filter entity.ReportFilter) (entity.ReportPeriodTotals, error) {
	if f.err != nil {
		return entity.ReportPeriodTotals{}, f.err
	}
	var out entity.ReportPeriodTotals
	for _, tx := range f.store.txs {
		acc, ok := f.store.accounts[tx.AccountID]
		if !ok || !f.matches(userID, filter, tx, acc) {
			continue
		}
		if tx.Type == entity.TransactionTypeIncome {
			out.TotalIncome = out.TotalIncome.Add(tx.Amount)
		} else {
			out.TotalExpense = out.TotalExpense.Add(tx.Amount)
		}
		out.TransactionCount++
	}
	return out, nil
}

func (f *fakeReportRepo) GetByCategory(_ context.Context, userID uuid.UUID, filter entity.ReportFilter) ([]entity.CategorySummary, error) {
	if f.err != nil {
		return nil, f.err
	}
	type key struct {
		catID uuid.UUID
		hasID bool
		typ   string
	}
	groups := make(map[key]*entity.CategorySummary)
	for _, tx := range f.store.txs {
		acc, ok := f.store.accounts[tx.AccountID]
		if !ok || !f.matches(userID, filter, tx, acc) {
			continue
		}
		var k key
		k.typ = tx.Type
		if tx.CategoryID != nil {
			k.catID = *tx.CategoryID
			k.hasID = true
		}
		g, exists := groups[k]
		if !exists {
			item := &entity.CategorySummary{Type: tx.Type}
			if tx.CategoryID != nil {
				cid := *tx.CategoryID
				item.CategoryID = &cid
				if cat, found := f.store.categories[cid]; found {
					name := cat.Name
					item.CategoryName = &name
					item.Icon = cat.Icon
					item.Color = cat.Color
				}
			}
			groups[k] = item
			g = item
		}
		g.Total = g.Total.Add(tx.Amount)
		g.TransactionCount++
	}

	out := make([]entity.CategorySummary, 0, len(groups))
	for _, g := range groups {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Total.GreaterThan(out[j].Total)
	})
	return out, nil
}

func (f *fakeReportRepo) GetByAccount(_ context.Context, userID uuid.UUID, filter entity.ReportFilter) ([]entity.AccountSummary, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := make([]entity.AccountSummary, 0)
	for _, acc := range f.store.accounts {
		if acc.UserID != userID || acc.Currency != filter.Currency {
			continue
		}
		sum := entity.AccountSummary{
			AccountID:   acc.ID,
			AccountName: acc.Name,
			AccountType: acc.Type,
			Currency:    acc.Currency,
			Balance:     acc.Balance,
			IsArchived:  acc.IsArchived,
		}
		for _, tx := range f.store.txs {
			if tx.AccountID != acc.ID || !f.matches(userID, filter, tx, acc) {
				continue
			}
			if tx.Type == entity.TransactionTypeIncome {
				sum.TotalIncome = sum.TotalIncome.Add(tx.Amount)
			} else {
				sum.TotalExpense = sum.TotalExpense.Add(tx.Amount)
			}
			sum.TransactionCount++
		}
		if acc.IsArchived && sum.TransactionCount == 0 {
			continue
		}
		sum.Net = sum.TotalIncome.Sub(sum.TotalExpense)
		out = append(out, sum)
	}
	return out, nil
}

func TestReportService_GetSummary(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// 2026-12-01 01:00 WIB == 2026-11-30 18:00 UTC (verifies WIB month boundary, not UTC!)
	now := time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC)
	clk := &fakeClock{now: now}

	store := newLedgerStore()
	userA, _ := uuid.NewV7()
	userB, _ := uuid.NewV7()

	accBCA, _ := uuid.NewV7()
	accGoPay, _ := uuid.NewV7()
	accUSD, _ := uuid.NewV7()
	accArchEmpty, _ := uuid.NewV7()
	accB, _ := uuid.NewV7()

	store.accounts[accBCA] = entity.Account{
		ID: accBCA, UserID: userA, Name: "BCA", Type: "bank", Currency: "IDR", Balance: decimal.RequireFromString("9000000.00"),
	}
	store.accounts[accGoPay] = entity.Account{
		ID: accGoPay, UserID: userA, Name: "GoPay", Type: "ewallet", Currency: "IDR", Balance: decimal.RequireFromString("250000.00"),
	}
	store.accounts[accUSD] = entity.Account{
		ID: accUSD, UserID: userA, Name: "USD", Type: "bank", Currency: "USD", Balance: decimal.RequireFromString("100.00"),
	}
	store.accounts[accArchEmpty] = entity.Account{
		ID: accArchEmpty, UserID: userA, Name: "Old", Type: "cash", Currency: "IDR", IsArchived: true,
	}
	store.accounts[accB] = entity.Account{
		ID: accB, UserID: userB, Name: "B Cash", Type: "cash", Currency: "IDR",
	}

	catSalary, _ := uuid.NewV7()
	catFood, _ := uuid.NewV7()
	store.categories[catSalary] = entity.Category{ID: catSalary, Name: "Gaji", Type: entity.CategoryTypeIncome}
	store.categories[catFood] = entity.Category{ID: catFood, Name: "Makanan & Minuman", Type: entity.CategoryTypeExpense}

	deletedAt := now
	addTx := func(uid, accID uuid.UUID, catID *uuid.UUID, typ, amt string, ts time.Time, deleted *time.Time) {
		id, _ := uuid.NewV7()
		store.txs[id] = entity.Transaction{
			ID: id, UserID: uid, AccountID: accID, CategoryID: catID,
			Type: typ, Amount: decimal.RequireFromString(amt), OccurredAt: ts, DeletedAt: deleted,
		}
	}

	// Included in Dec 2026 WIB:
	addTx(userA, accBCA, &catSalary, entity.TransactionTypeIncome, "10000000.00", time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC), nil) // 2026-12-01 00:00 WIB
	addTx(userA, accBCA, &catFood, entity.TransactionTypeExpense, "150000.50", time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC), nil)
	addTx(userA, accGoPay, nil, entity.TransactionTypeExpense, "25000.00", time.Date(2026, 12, 10, 5, 0, 0, 0, time.UTC), nil) // uncategorized

	// Excluded from Dec 2026 WIB IDR summary:
	addTx(userA, accBCA, &catFood, entity.TransactionTypeExpense, "99999.00", time.Date(2026, 11, 30, 16, 59, 59, 0, time.UTC), nil) // Nov 2026 WIB
	addTx(userA, accBCA, nil, entity.TransactionTypeTransferOut, "500000.00", time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC), nil)
	addTx(userA, accGoPay, nil, entity.TransactionTypeTransferIn, "500000.00", time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC), nil)
	addTx(userA, accBCA, &catFood, entity.TransactionTypeExpense, "50000.00", time.Date(2026, 12, 7, 5, 0, 0, 0, time.UTC), &deletedAt)
	addTx(userA, accUSD, nil, entity.TransactionTypeIncome, "50.00", time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC), nil)
	addTx(userB, accB, nil, entity.TransactionTypeIncome, "777777.00", time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC), nil)

	svc := service.NewReportService(&fakeReportRepo{store: store}, clk)

	t.Run("default WIB month excludes transfers, soft-deleted rows, other currencies, and other users", func(t *testing.T) {
		summary, err := svc.GetSummary(ctx, userA, service.ReportSummaryInput{})
		require.NoError(t, err)
		require.Equal(t, "IDR", summary.Currency)
		require.Equal(t, "10000000.00", summary.TotalIncome.StringFixed(2))
		require.Equal(t, "175000.50", summary.TotalExpense.StringFixed(2))
		require.Equal(t, "9824999.50", summary.Net.StringFixed(2))
		require.Equal(t, int64(3), summary.TransactionCount)
		require.Len(t, summary.ByCategory, 3)
		require.Len(t, summary.ByAccount, 2) // BCA + GoPay (excludes USD and empty archived account)

		wantFrom := time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)
		wantTo := time.Date(2026, 12, 31, 16, 59, 59, 999999000, time.UTC)
		require.True(t, summary.Period.From.Equal(wantFrom))
		require.True(t, summary.Period.To.Equal(wantTo))
	})

	t.Run("currency filter returns USD account only", func(t *testing.T) {
		summary, err := svc.GetSummary(ctx, userA, service.ReportSummaryInput{Currency: "usd"})
		require.NoError(t, err)
		require.Equal(t, "USD", summary.Currency)
		require.Equal(t, "50.00", summary.TotalIncome.StringFixed(2))
		require.Equal(t, "0.00", summary.TotalExpense.StringFixed(2))
		require.Equal(t, int64(1), summary.TransactionCount)
		require.Len(t, summary.ByAccount, 1)
	})

	t.Run("single-bound custom period leaves opposite bound open", func(t *testing.T) {
		from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
		summary, err := svc.GetSummary(ctx, userA, service.ReportSummaryInput{From: &from})
		require.NoError(t, err)
		require.NotNil(t, summary.Period.From)
		require.Nil(t, summary.Period.To)
		require.Equal(t, int64(4), summary.TransactionCount)
	})

	t.Run("validation, auth, and repo error mapping", func(t *testing.T) {
		_, err := svc.GetSummary(ctx, uuid.Nil, service.ReportSummaryInput{})
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)

		_, err = svc.GetSummary(ctx, userA, service.ReportSummaryInput{Currency: "IDRX"})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		from := now.Add(time.Hour)
		to := now
		_, err = svc.GetSummary(ctx, userA, service.ReportSummaryInput{From: &from, To: &to})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		errSvc := service.NewReportService(&fakeReportRepo{store: store, err: errors.New("db down")}, clk)
		_, err = errSvc.GetSummary(ctx, userA, service.ReportSummaryInput{})
		requireAppErrorCode(t, err, apperror.CodeInternal)
	})
}
