package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/service"
)

type fakeRetentionReceipts struct {
	mu      sync.Mutex
	rows    []entity.Receipt
	listErr error
}

func (f *fakeRetentionReceipts) ListExpired(_ context.Context, nowUTC time.Time, limit int32) ([]entity.Receipt, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []entity.Receipt
	for _, r := range f.rows {
		if r.Status == entity.ReceiptStatusConfirmed || r.Status == entity.ReceiptStatusExpired {
			continue
		}
		if r.ExpiresAt != nil && !r.ExpiresAt.After(nowUTC) {
			out = append(out, r)
			if int32(len(out)) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (f *fakeRetentionReceipts) Expire(_ context.Context, id, userID uuid.UUID, _ time.Time) (entity.Receipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, r := range f.rows {
		if r.ID == id && r.UserID == userID && r.Status != entity.ReceiptStatusConfirmed && r.Status != entity.ReceiptStatusExpired {
			f.rows[i].Status = entity.ReceiptStatusExpired
			return f.rows[i], nil
		}
	}
	return entity.Receipt{}, entity.ErrNotFound
}

type fakeRetentionTokens struct {
	nowUTC        time.Time
	revokedBefore time.Time
	deleted       int64
	err           error
}

func (f *fakeRetentionTokens) DeleteExpired(_ context.Context, nowUTC, revokedBefore time.Time) (int64, error) {
	f.nowUTC = nowUTC
	f.revokedBefore = revokedBefore
	if f.err != nil {
		return 0, f.err
	}
	return f.deleted, nil
}

type fakeObjectDeleter struct {
	mu      sync.Mutex
	deleted []string
	failKey string
}

func (f *fakeObjectDeleter) Delete(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failKey != "" && key == f.failKey {
		return errors.New("storage unavailable")
	}
	f.deleted = append(f.deleted, key)
	return nil
}

type fakeUserPurger struct {
	existing map[uuid.UUID][]string
	err      error
}

func (f *fakeUserPurger) PurgeByUserID(_ context.Context, userID uuid.UUID) ([]string, bool, error) {
	if f.err != nil {
		return nil, false, f.err
	}
	keys, ok := f.existing[userID]
	if !ok {
		return nil, false, nil
	}
	delete(f.existing, userID)
	return keys, true, nil
}

func TestRetentionService_RunOnce(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	now := time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)

	uid, _ := uuid.NewV7()
	idExpiredOK, _ := uuid.NewV7()
	idExpiredFail, _ := uuid.NewV7()
	idConfirmed, _ := uuid.NewV7()
	idActive, _ := uuid.NewV7()

	recStore := &fakeRetentionReceipts{
		rows: []entity.Receipt{
			{ID: idExpiredOK, UserID: uid, StorageKey: "receipts/ok.png", Status: entity.ReceiptStatusProcessed, ExpiresAt: &past},
			{ID: idExpiredFail, UserID: uid, StorageKey: "receipts/fail.png", Status: entity.ReceiptStatusProcessed, ExpiresAt: &past},
			{ID: idConfirmed, UserID: uid, StorageKey: "receipts/conf.png", Status: entity.ReceiptStatusConfirmed, ExpiresAt: &past},
			{ID: idActive, UserID: uid, StorageKey: "receipts/active.png", Status: entity.ReceiptStatusProcessed, ExpiresAt: &future},
		},
	}
	tokStore := &fakeRetentionTokens{deleted: 7}
	objDel := &fakeObjectDeleter{failKey: "receipts/fail.png"}

	svc := service.NewRetentionService(service.RetentionServiceDeps{
		Receipts:      recStore,
		RefreshTokens: tokStore,
		Storage:       objDel,
		Clock:         &fakeClock{now: now},
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	report, err := svc.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, report.ExpiredReceipts)
	require.Equal(t, 1, report.FailedReceipts)
	require.Equal(t, int64(7), report.DeletedTokens)
	require.Equal(t, []string{"receipts/ok.png"}, objDel.deleted)

	// Failed storage delete must NOT mark the receipt expired so the next sweep retries it.
	require.Equal(t, entity.ReceiptStatusExpired, recStore.rows[0].Status)
	require.Equal(t, entity.ReceiptStatusProcessed, recStore.rows[1].Status)
	require.Equal(t, entity.ReceiptStatusConfirmed, recStore.rows[2].Status)
	require.Equal(t, entity.ReceiptStatusProcessed, recStore.rows[3].Status)

	// Revoked token grace window preserved (7 days).
	require.True(t, tokStore.nowUTC.Equal(now))
	require.True(t, tokStore.revokedBefore.Equal(now.Add(-7*24*time.Hour)))
}

func TestUserService_DeleteAccount(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	userA, _ := uuid.NewV7()
	userB, _ := uuid.NewV7()

	purger := &fakeUserPurger{
		existing: map[uuid.UUID][]string{
			userA: {"receipts/a1.png", "receipts/fail.png"},
			userB: {"receipts/b1.png"},
		},
	}
	objDel := &fakeObjectDeleter{failKey: "receipts/fail.png"}
	svc := service.NewUserService(noopTxMgr{}, purger, objDel, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Unauthenticated
	requireAppErrorCode(t, svc.DeleteAccount(ctx, uuid.Nil), apperror.CodeUnauthenticated)

	// Deletes User A even if one storage object fails to delete, leaves User B intact.
	require.NoError(t, svc.DeleteAccount(ctx, userA))
	require.Equal(t, []string{"receipts/a1.png"}, objDel.deleted)
	_, hasA := purger.existing[userA]
	_, hasB := purger.existing[userB]
	require.False(t, hasA)
	require.True(t, hasB)

	// Deleting again returns 404 NOT_FOUND.
	requireAppErrorCode(t, svc.DeleteAccount(ctx, userA), apperror.CodeNotFound)

	// DB failure returns INTERNAL.
	failPurger := &fakeUserPurger{err: errors.New("db error")}
	failSvc := service.NewUserService(noopTxMgr{}, failPurger, objDel, nil)
	requireAppErrorCode(t, failSvc.DeleteAccount(ctx, userB), apperror.CodeInternal)
}
