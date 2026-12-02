package service_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/service"
)

type memAccountRepo struct {
	mu   sync.Mutex
	byID map[uuid.UUID]entity.Account
}

func newMemAccountRepo() *memAccountRepo {
	return &memAccountRepo{byID: make(map[uuid.UUID]entity.Account)}
}

func (r *memAccountRepo) Create(_ context.Context, acc entity.Account) (entity.Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ex := range r.byID {
		if ex.UserID == acc.UserID && ex.Name == acc.Name {
			return entity.Account{}, entity.ErrConflict
		}
	}
	r.byID[acc.ID] = acc
	return acc, nil
}

func (r *memAccountRepo) ListByUser(_ context.Context, userID uuid.UUID, includeArchived bool) ([]entity.Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []entity.Account
	for _, acc := range r.byID {
		if acc.UserID == userID && (includeArchived || !acc.IsArchived) {
			out = append(out, acc)
		}
	}
	return out, nil
}

func (r *memAccountRepo) GetByID(_ context.Context, id, userID uuid.UUID) (entity.Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	acc, ok := r.byID[id]
	if !ok || acc.UserID != userID {
		return entity.Account{}, entity.ErrNotFound
	}
	return acc, nil
}

func (r *memAccountRepo) Update(_ context.Context, acc entity.Account) (entity.Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.byID[acc.ID]
	if !ok || cur.UserID != acc.UserID {
		return entity.Account{}, entity.ErrNotFound
	}
	for _, ex := range r.byID {
		if ex.ID != acc.ID && ex.UserID == acc.UserID && ex.Name == acc.Name {
			return entity.Account{}, entity.ErrConflict
		}
	}
	r.byID[acc.ID] = acc
	return acc, nil
}

func (r *memAccountRepo) Archive(_ context.Context, id, userID uuid.UUID, updatedAt time.Time) (entity.Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	acc, ok := r.byID[id]
	if !ok || acc.UserID != userID {
		return entity.Account{}, entity.ErrNotFound
	}
	acc.IsArchived = true
	acc.UpdatedAt = updatedAt
	r.byID[id] = acc
	return acc, nil
}

type memCategoryRepo struct {
	mu    sync.Mutex
	byID  map[uuid.UUID]entity.Category
	inUse map[uuid.UUID]bool
}

func newMemCategoryRepo(sysSeed ...entity.Category) *memCategoryRepo {
	m := &memCategoryRepo{
		byID:  make(map[uuid.UUID]entity.Category),
		inUse: make(map[uuid.UUID]bool),
	}
	for _, c := range sysSeed {
		m.byID[c.ID] = c
	}
	return m
}

func (r *memCategoryRepo) ListForUser(_ context.Context, userID uuid.UUID, categoryType *string) ([]entity.Category, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []entity.Category
	for _, c := range r.byID {
		if c.UserID != nil && *c.UserID != userID {
			continue
		}
		if categoryType != nil && c.Type != *categoryType {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

func (r *memCategoryRepo) GetByID(_ context.Context, id uuid.UUID) (entity.Category, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.byID[id]
	if !ok {
		return entity.Category{}, entity.ErrNotFound
	}
	return c, nil
}

func (r *memCategoryRepo) Create(_ context.Context, cat entity.Category) (entity.Category, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ex := range r.byID {
		if ex.UserID != nil && cat.UserID != nil && *ex.UserID == *cat.UserID &&
			strings.EqualFold(ex.Name, cat.Name) && ex.Type == cat.Type {
			return entity.Category{}, entity.ErrConflict
		}
	}
	r.byID[cat.ID] = cat
	return cat, nil
}

func (r *memCategoryRepo) Update(_ context.Context, cat entity.Category, userID uuid.UUID) (entity.Category, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.byID[cat.ID]
	if !ok || cur.UserID == nil || *cur.UserID != userID {
		return entity.Category{}, entity.ErrNotFound
	}
	for _, ex := range r.byID {
		if ex.ID != cat.ID && ex.UserID != nil && *ex.UserID == userID &&
			strings.EqualFold(ex.Name, cat.Name) && ex.Type == cat.Type {
			return entity.Category{}, entity.ErrConflict
		}
	}
	r.byID[cat.ID] = cat
	return cat, nil
}

func (r *memCategoryRepo) Delete(_ context.Context, id, userID uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.byID[id]
	if !ok || cur.UserID == nil || *cur.UserID != userID {
		return entity.ErrNotFound
	}
	if r.inUse[id] {
		return entity.ErrInUse
	}
	delete(r.byID, id)
	return nil
}

func TestAccountService_CRUDMoneyValidationAndUserIsolation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	clk := &fakeClock{now: time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)}
	svc := service.NewAccountService(newMemAccountRepo(), clk)

	userA, _ := uuid.NewV7()
	userB, _ := uuid.NewV7()

	acc, err := svc.Create(ctx, userA, service.CreateAccountInput{
		Name:           "  BCA Utama ",
		Type:           "bank",
		OpeningBalance: "1500000.50",
	})
	require.NoError(t, err)
	require.Equal(t, "BCA Utama", acc.Name)
	require.Equal(t, "IDR", acc.Currency)
	require.Equal(t, "1500000.50", acc.OpeningBalance.StringFixed(2))
	require.Equal(t, "1500000.50", acc.Balance.StringFixed(2))

	t.Run("duplicate account name for same user returns CONFLICT, allowed for other user", func(t *testing.T) {
		_, err := svc.Create(ctx, userA, service.CreateAccountInput{
			Name: "BCA Utama",
			Type: "bank",
		})
		requireAppErrorCode(t, err, apperror.CodeConflict)

		_, err = svc.Create(ctx, userB, service.CreateAccountInput{
			Name: "BCA Utama",
			Type: "ewallet",
		})
		require.NoError(t, err)
	})

	t.Run("money validation rejects negative, >2 decimals, scientific notation, and overflow", func(t *testing.T) {
		badBalances := []string{"-100.00", "100.123", "1e5", "100,00", "10000000000000000.00", "abc"}
		for _, bal := range badBalances {
			_, err := svc.Create(ctx, userA, service.CreateAccountInput{
				Name:           "Bad " + bal,
				Type:           "cash",
				OpeningBalance: bal,
			})
			requireAppErrorCode(t, err, apperror.CodeValidation)
		}
	})

	t.Run("invalid type, currency, and empty patch rejected", func(t *testing.T) {
		_, err := svc.Create(ctx, userA, service.CreateAccountInput{
			Name:     "",
			Type:     "crypto",
			Currency: "IDRX",
		})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		_, err = svc.Update(ctx, userA, acc.ID, service.UpdateAccountInput{})
		requireAppErrorCode(t, err, apperror.CodeValidation)
	})

	t.Run("user isolation returns 404 NOT_FOUND (not 403) when User B accesses User A account", func(t *testing.T) {
		_, err := svc.GetByID(ctx, userB, acc.ID)
		requireAppErrorCode(t, err, apperror.CodeNotFound)

		newName := "Hijack"
		_, err = svc.Update(ctx, userB, acc.ID, service.UpdateAccountInput{Name: &newName})
		requireAppErrorCode(t, err, apperror.CodeNotFound)

		_, err = svc.Archive(ctx, userB, acc.ID)
		requireAppErrorCode(t, err, apperror.CodeNotFound)
	})

	t.Run("archive hides account by default and PATCH can unarchive", func(t *testing.T) {
		archived, err := svc.Archive(ctx, userA, acc.ID)
		require.NoError(t, err)
		require.True(t, archived.IsArchived)

		activeList, err := svc.List(ctx, userA, false)
		require.NoError(t, err)
		require.Empty(t, activeList)

		allList, err := svc.List(ctx, userA, true)
		require.NoError(t, err)
		require.Len(t, allList, 1)

		unarchive := false
		newType := "ewallet"
		newName := "GoPay Utama"
		restored, err := svc.Update(ctx, userA, acc.ID, service.UpdateAccountInput{
			Name:       &newName,
			Type:       &newType,
			IsArchived: &unarchive,
		})
		require.NoError(t, err)
		require.False(t, restored.IsArchived)
		require.Equal(t, "GoPay Utama", restored.Name)
		require.Equal(t, "ewallet", restored.Type)
	})
}

func TestCategoryService_SystemReadOnlyInUseAndUserIsolation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	clk := &fakeClock{now: time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)}

	sysCatID := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	repo := newMemCategoryRepo(entity.Category{
		ID:        sysCatID,
		UserID:    nil,
		Name:      "Makanan & Minuman",
		Type:      entity.CategoryTypeExpense,
		CreatedAt: clk.Now(),
		UpdatedAt: clk.Now(),
	})
	svc := service.NewCategoryService(repo, clk)

	userA, _ := uuid.NewV7()
	userB, _ := uuid.NewV7()

	icon := "coffee"
	color := "#ef4444"
	catA, err := svc.Create(ctx, userA, service.CreateCategoryInput{
		Name:  "Kopi",
		Type:  "expense",
		Icon:  &icon,
		Color: &color,
	})
	require.NoError(t, err)
	require.NotNil(t, catA.Color)
	require.Equal(t, "#EF4444", *catA.Color)

	t.Run("system default categories are read-only (403 FORBIDDEN)", func(t *testing.T) {
		rename := "Ubah Sistem"
		_, err := svc.Update(ctx, userA, sysCatID, service.UpdateCategoryInput{Name: &rename})
		requireAppErrorCode(t, err, apperror.CodeForbidden)

		err = svc.Delete(ctx, userA, sysCatID)
		requireAppErrorCode(t, err, apperror.CodeForbidden)
	})

	t.Run("user isolation returns 404 NOT_FOUND when User B modifies User A category", func(t *testing.T) {
		rename := "Milik B"
		_, err := svc.Update(ctx, userB, catA.ID, service.UpdateCategoryInput{Name: &rename})
		requireAppErrorCode(t, err, apperror.CodeNotFound)

		err = svc.Delete(ctx, userB, catA.ID)
		requireAppErrorCode(t, err, apperror.CodeNotFound)
	})

	t.Run("list returns system + own categories and validates type filter", func(t *testing.T) {
		expFilter := "expense"
		listA, err := svc.List(ctx, userA, &expFilter)
		require.NoError(t, err)
		require.Len(t, listA, 2)

		listB, err := svc.List(ctx, userB, &expFilter)
		require.NoError(t, err)
		require.Len(t, listB, 1)

		badFilter := "transfer"
		_, err = svc.List(ctx, userA, &badFilter)
		requireAppErrorCode(t, err, apperror.CodeValidation)
	})

	t.Run("in-use category returns 409 CONFLICT on delete", func(t *testing.T) {
		repo.inUse[catA.ID] = true
		err := svc.Delete(ctx, userA, catA.ID)
		requireAppErrorCode(t, err, apperror.CodeConflict)

		repo.inUse[catA.ID] = false
		require.NoError(t, svc.Delete(ctx, userA, catA.ID))
	})

	t.Run("validation rejects bad hex color and duplicate name+type", func(t *testing.T) {
		badColor := "red"
		_, err := svc.Create(ctx, userA, service.CreateCategoryInput{
			Name:  "Transport",
			Type:  "expense",
			Color: &badColor,
		})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		cat1, err := svc.Create(ctx, userA, service.CreateCategoryInput{
			Name: "Langganan",
			Type: "expense",
		})
		require.NoError(t, err)

		_, err = svc.Create(ctx, userA, service.CreateCategoryInput{
			Name: "LANGGANAN",
			Type: "expense",
		})
		requireAppErrorCode(t, err, apperror.CodeConflict)

		cat2, err := svc.Create(ctx, userA, service.CreateCategoryInput{
			Name: "Hiburan Digital",
			Type: "expense",
		})
		require.NoError(t, err)

		dupName := "Langganan"
		_, err = svc.Update(ctx, userA, cat2.ID, service.UpdateCategoryInput{Name: &dupName})
		requireAppErrorCode(t, err, apperror.CodeConflict)

		emptyStr := ""
		longIcon := strings.Repeat("i", 60)
		badHex := "#GGGGGG"
		_, err = svc.Update(ctx, userA, cat1.ID, service.UpdateCategoryInput{
			Name:  &emptyStr,
			Icon:  &longIcon,
			Color: &badHex,
		})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		_, err = svc.Update(ctx, userA, cat1.ID, service.UpdateCategoryInput{})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		clearField := "   "
		newName := "Langganan Bulanan"
		updatedCat, err := svc.Update(ctx, userA, cat1.ID, service.UpdateCategoryInput{
			Name:  &newName,
			Icon:  &clearField,
			Color: &clearField,
		})
		require.NoError(t, err)
		require.Nil(t, updatedCat.Icon)
		require.Nil(t, updatedCat.Color)
	})

	t.Run("nil userID rejected across account and category services", func(t *testing.T) {
		accSvc := service.NewAccountService(newMemAccountRepo(), clk)
		_, err := accSvc.Create(ctx, uuid.Nil, service.CreateAccountInput{Name: "A", Type: "cash"})
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
		_, err = accSvc.List(ctx, uuid.Nil, false)
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
		_, err = accSvc.GetByID(ctx, uuid.Nil, sysCatID)
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
		_, err = accSvc.Archive(ctx, uuid.Nil, sysCatID)
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)

		_, err = svc.List(ctx, uuid.Nil, nil)
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
		_, err = svc.Create(ctx, uuid.Nil, service.CreateCategoryInput{Name: "A", Type: "income"})
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
		requireAppErrorCode(t, svc.Delete(ctx, uuid.Nil, sysCatID), apperror.CodeUnauthenticated)
	})
}
