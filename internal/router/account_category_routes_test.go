package router_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/auth"
	"github.com/ilota/beduwit-api/internal/dto"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/handler"
	"github.com/ilota/beduwit-api/internal/router"
	"github.com/ilota/beduwit-api/internal/service"
)

type stubAccounts struct {
	mu   sync.Mutex
	rows map[uuid.UUID]entity.Account
}

func (s *stubAccounts) Create(_ context.Context, acc entity.Account) (entity.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ex := range s.rows {
		if ex.UserID == acc.UserID && ex.Name == acc.Name {
			return entity.Account{}, entity.ErrConflict
		}
	}
	s.rows[acc.ID] = acc
	return acc, nil
}

func (s *stubAccounts) ListByUser(_ context.Context, userID uuid.UUID, includeArchived bool) ([]entity.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []entity.Account
	for _, acc := range s.rows {
		if acc.UserID == userID && (includeArchived || !acc.IsArchived) {
			out = append(out, acc)
		}
	}
	return out, nil
}

func (s *stubAccounts) GetByID(_ context.Context, id, userID uuid.UUID) (entity.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.rows[id]
	if !ok || acc.UserID != userID {
		return entity.Account{}, entity.ErrNotFound
	}
	return acc, nil
}

func (s *stubAccounts) Update(_ context.Context, acc entity.Account) (entity.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[acc.ID] = acc
	return acc, nil
}

func (s *stubAccounts) Archive(_ context.Context, id, userID uuid.UUID, updatedAt time.Time) (entity.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.rows[id]
	if !ok || acc.UserID != userID {
		return entity.Account{}, entity.ErrNotFound
	}
	acc.IsArchived = true
	acc.UpdatedAt = updatedAt
	s.rows[id] = acc
	return acc, nil
}

type stubCategories struct {
	mu   sync.Mutex
	rows map[uuid.UUID]entity.Category
}

func (s *stubCategories) ListForUser(_ context.Context, userID uuid.UUID, categoryType *string) ([]entity.Category, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []entity.Category
	for _, c := range s.rows {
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

func (s *stubCategories) GetByID(_ context.Context, id uuid.UUID) (entity.Category, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.rows[id]
	if !ok {
		return entity.Category{}, entity.ErrNotFound
	}
	return c, nil
}

func (s *stubCategories) Create(_ context.Context, cat entity.Category) (entity.Category, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[cat.ID] = cat
	return cat, nil
}

func (s *stubCategories) Update(_ context.Context, cat entity.Category, _ uuid.UUID) (entity.Category, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[cat.ID] = cat
	return cat, nil
}

func (s *stubCategories) Delete(_ context.Context, id, userID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.rows[id]
	if !ok || c.UserID == nil || *c.UserID != userID {
		return entity.ErrNotFound
	}
	delete(s.rows, id)
	return nil
}

func TestAccountsAndCategoriesHTTPFlow_MoneyStringAndIsolation(t *testing.T) {
	t.Parallel()

	clk := &stubClock{now: time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)}
	jwtMgr, err := auth.NewJWTManager("router-acc-cat-secret-32-bytes!!", 15*time.Minute, clk.Now)
	require.NoError(t, err)

	sysCatID := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	cats := &stubCategories{
		rows: map[uuid.UUID]entity.Category{
			sysCatID: {
				ID:        sysCatID,
				UserID:    nil,
				Name:      "Makanan & Minuman",
				Type:      entity.CategoryTypeExpense,
				CreatedAt: clk.Now(),
				UpdatedAt: clk.Now(),
			},
		},
	}
	accs := &stubAccounts{rows: make(map[uuid.UUID]entity.Account)}

	srv := router.New(router.Deps{
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		AccountHandler:     handler.NewAccountHandler(service.NewAccountService(accs, clk)),
		CategoryHandler:    handler.NewCategoryHandler(service.NewCategoryService(cats, clk)),
		TokenVerifier:      jwtMgr,
	})

	userA, _ := uuid.NewV7()
	userB, _ := uuid.NewV7()
	tokA, _, err := jwtMgr.IssueAccessToken(userA)
	require.NoError(t, err)
	tokB, _, err := jwtMgr.IssueAccessToken(userB)
	require.NoError(t, err)

	reqJSON := func(method, path, body, tok string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. Reject JSON number for opening_balance (money must never be a JSON number/float)
	numRec := reqJSON(http.MethodPost, "/api/v1/accounts", `{"name":"Dompet","type":"cash","opening_balance":250000.50}`, tokA)
	require.Equal(t, http.StatusBadRequest, numRec.Code)
	require.Contains(t, numRec.Body.String(), "opening_balance")

	// 2. Create account with string opening_balance -> serialized back as fixed 2-decimal string
	createAcc := reqJSON(http.MethodPost, "/api/v1/accounts", `{"name":"BCA","type":"bank","opening_balance":"250000"}`, tokA)
	require.Equal(t, http.StatusCreated, createAcc.Code)
	require.Contains(t, createAcc.Body.String(), `"balance":"250000.00"`)
	require.Contains(t, createAcc.Body.String(), `"opening_balance":"250000.00"`)

	var accEnv struct {
		Data dto.AccountResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createAcc.Body.Bytes(), &accEnv))
	accID := accEnv.Data.ID.String()

	// 3. User B accessing User A's account receives 404 NOT_FOUND (never 403)
	require.Equal(t, http.StatusNotFound, reqJSON(http.MethodGet, "/api/v1/accounts/"+accID, "", tokB).Code)
	require.Equal(t, http.StatusNotFound, reqJSON(http.MethodDelete, "/api/v1/accounts/"+accID, "", tokB).Code)

	// 4. Archive account via DELETE, hidden from default list, visible with ?include_archived=true
	delAcc := reqJSON(http.MethodDelete, "/api/v1/accounts/"+accID, "", tokA)
	require.Equal(t, http.StatusOK, delAcc.Code)
	require.Contains(t, delAcc.Body.String(), `"is_archived":true`)

	listActive := reqJSON(http.MethodGet, "/api/v1/accounts", "", tokA)
	require.Equal(t, http.StatusOK, listActive.Code)
	require.Contains(t, listActive.Body.String(), `"data":[]`)

	listAll := reqJSON(http.MethodGet, "/api/v1/accounts?include_archived=true", "", tokA)
	require.Equal(t, http.StatusOK, listAll.Code)
	require.Contains(t, listAll.Body.String(), accID)

	// 5. Categories: system category returns 403 FORBIDDEN on PATCH/DELETE; User B gets 404 on User A's category
	require.Equal(t, http.StatusForbidden, reqJSON(http.MethodDelete, "/api/v1/categories/"+sysCatID.String(), "", tokA).Code)

	createCat := reqJSON(http.MethodPost, "/api/v1/categories", `{"name":"Langganan","type":"expense","color":"#3B82F6"}`, tokA)
	require.Equal(t, http.StatusCreated, createCat.Code)
	var catEnv struct {
		Data dto.CategoryResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createCat.Body.Bytes(), &catEnv))
	require.False(t, catEnv.Data.IsSystem)

	require.Equal(t, http.StatusNotFound, reqJSON(http.MethodPatch, "/api/v1/categories/"+catEnv.Data.ID.String(), `{"name":"Hack"}`, tokB).Code)
	require.Equal(t, http.StatusOK, reqJSON(http.MethodDelete, "/api/v1/categories/"+catEnv.Data.ID.String(), "", tokA).Code)
}
