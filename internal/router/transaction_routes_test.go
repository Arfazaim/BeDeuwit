package router_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/auth"
	"github.com/ilota/beduwit-api/internal/dto"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/handler"
	"github.com/ilota/beduwit-api/internal/middleware"
	"github.com/ilota/beduwit-api/internal/router"
	"github.com/ilota/beduwit-api/internal/service"
)

type routerLedger struct {
	mu   sync.Mutex
	accs map[uuid.UUID]entity.Account
	cats map[uuid.UUID]entity.Category
	txs  map[uuid.UUID]entity.Transaction
}

func (l *routerLedger) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return fn(ctx)
}

func (l *routerLedger) GetByIDForUpdate(_ context.Context, id, userID uuid.UUID) (entity.Account, error) {
	a, ok := l.accs[id]
	if !ok || a.UserID != userID {
		return entity.Account{}, entity.ErrNotFound
	}
	return a, nil
}

func (l *routerLedger) UpdateBalance(_ context.Context, id, userID uuid.UUID, bal decimal.Decimal, ts time.Time) (entity.Account, error) {
	a, ok := l.accs[id]
	if !ok || a.UserID != userID {
		return entity.Account{}, entity.ErrNotFound
	}
	a.Balance = bal
	a.UpdatedAt = ts
	l.accs[id] = a
	return a, nil
}

func (l *routerLedger) GetByID(_ context.Context, id uuid.UUID) (entity.Category, error) {
	c, ok := l.cats[id]
	if !ok {
		return entity.Category{}, entity.ErrNotFound
	}
	return c, nil
}

type routerTxRepo struct{ l *routerLedger }

func (r *routerTxRepo) Create(_ context.Context, tx entity.Transaction) (entity.Transaction, error) {
	r.l.txs[tx.ID] = tx
	return tx, nil
}

func (r *routerTxRepo) GetByID(_ context.Context, id, userID uuid.UUID) (entity.Transaction, error) {
	r.l.mu.Lock()
	defer r.l.mu.Unlock()
	return r.GetByIDForUpdate(context.Background(), id, userID)
}

func (r *routerTxRepo) GetByIDForUpdate(_ context.Context, id, userID uuid.UUID) (entity.Transaction, error) {
	tx, ok := r.l.txs[id]
	if !ok || tx.UserID != userID || tx.DeletedAt != nil {
		return entity.Transaction{}, entity.ErrNotFound
	}
	return tx, nil
}

func (r *routerTxRepo) GetByIdempotencyKey(_ context.Context, userID uuid.UUID, key string) (entity.Transaction, error) {
	r.l.mu.Lock()
	defer r.l.mu.Unlock()
	for _, tx := range r.l.txs {
		if tx.UserID == userID && tx.IdempotencyKey != nil && *tx.IdempotencyKey == key {
			return tx, nil
		}
	}
	return entity.Transaction{}, entity.ErrNotFound
}

func (r *routerTxRepo) ListByTransferID(_ context.Context, userID, tid uuid.UUID) ([]entity.Transaction, error) {
	r.l.mu.Lock()
	defer r.l.mu.Unlock()
	return r.ListByTransferIDForUpdate(context.Background(), userID, tid)
}

func (r *routerTxRepo) ListByTransferIDForUpdate(_ context.Context, userID, tid uuid.UUID) ([]entity.Transaction, error) {
	var out []entity.Transaction
	for _, tx := range r.l.txs {
		if tx.UserID == userID && tx.DeletedAt == nil && tx.TransferID != nil && *tx.TransferID == tid {
			out = append(out, tx)
		}
	}
	return out, nil
}

func (r *routerTxRepo) List(_ context.Context, userID uuid.UUID, f entity.TransactionFilter) ([]entity.Transaction, error) {
	r.l.mu.Lock()
	defer r.l.mu.Unlock()
	var out []entity.Transaction
	for _, tx := range r.l.txs {
		if tx.UserID != userID || tx.DeletedAt != nil {
			continue
		}
		if f.Type != nil && tx.Type != *f.Type {
			continue
		}
		if f.CursorOccurredAt != nil && f.CursorID != nil {
			if tx.OccurredAt.After(*f.CursorOccurredAt) {
				continue
			}
			if tx.OccurredAt.Equal(*f.CursorOccurredAt) && bytes.Compare(tx.ID[:], (*f.CursorID)[:]) >= 0 {
				continue
			}
		}
		out = append(out, tx)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].OccurredAt.Equal(out[j].OccurredAt) {
			return out[i].OccurredAt.After(out[j].OccurredAt)
		}
		return bytes.Compare(out[i].ID[:], out[j].ID[:]) > 0
	})
	if int32(len(out)) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (r *routerTxRepo) Update(_ context.Context, tx entity.Transaction) (entity.Transaction, error) {
	r.l.txs[tx.ID] = tx
	return tx, nil
}

func (r *routerTxRepo) SoftDelete(_ context.Context, id, _ uuid.UUID, ts time.Time) error {
	tx := r.l.txs[id]
	tx.DeletedAt = &ts
	r.l.txs[id] = tx
	return nil
}

func TestTransactionsAndTransfersHTTPFlow(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	clk := &stubClock{now: now}
	jwtMgr, err := auth.NewJWTManager("router-tx-secret-32-bytes-key!!!", 15*time.Minute, clk.Now)
	require.NoError(t, err)

	userA, _ := uuid.NewV7()
	userB, _ := uuid.NewV7()
	tokA, _, _ := jwtMgr.IssueAccessToken(userA)
	tokB, _, _ := jwtMgr.IssueAccessToken(userB)

	acc1, _ := uuid.NewV7()
	acc2, _ := uuid.NewV7()
	catExp, _ := uuid.NewV7()

	ledger := &routerLedger{
		accs: map[uuid.UUID]entity.Account{
			acc1: {ID: acc1, UserID: userA, Name: "BCA", Type: "bank", Currency: "IDR", Balance: decimal.RequireFromString("500000.00")},
			acc2: {ID: acc2, UserID: userA, Name: "GoPay", Type: "ewallet", Currency: "IDR", Balance: decimal.RequireFromString("100000.00")},
		},
		cats: map[uuid.UUID]entity.Category{
			catExp: {ID: catExp, Name: "Makanan", Type: entity.CategoryTypeExpense},
		},
		txs: make(map[uuid.UUID]entity.Transaction),
	}

	txSvc := service.NewTransactionService(service.TransactionServiceDeps{
		TxMgr:        ledger,
		Accounts:     ledger,
		Categories:   ledger,
		Transactions: &routerTxRepo{l: ledger},
		Clock:        clk,
	})

	srv := router.New(router.Deps{
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		TransactionHandler: handler.NewTransactionHandler(txSvc),
		TokenVerifier:      jwtMgr,
	})

	doReq := func(method, path, body, tok, idem string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if idem != "" {
			req.Header.Set(handler.HeaderIdempotencyKey, idem)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. Reject raw JSON number for amount
	numRec := doReq(http.MethodPost, "/api/v1/transactions",
		fmt.Sprintf(`{"account_id":%q,"type":"expense","amount":50000,"occurred_at":"2026-12-03T10:00:00Z"}`, acc1), tokA, "")
	require.Equal(t, http.StatusBadRequest, numRec.Code)
	require.Contains(t, numRec.Body.String(), "amount")

	// 2. Create transaction + Idempotency-Key replay (201 -> 200 with identical ID)
	txBody := fmt.Sprintf(`{"account_id":%q,"category_id":%q,"type":"expense","amount":"45000","occurred_at":"2026-12-03T10:00:00Z","merchant":"Warung"}`, acc1, catExp)
	createRec := doReq(http.MethodPost, "/api/v1/transactions", txBody, tokA, "key-http-1")
	require.Equal(t, http.StatusCreated, createRec.Code)
	require.Contains(t, createRec.Body.String(), `"amount":"45000.00"`)

	var txEnv struct {
		Data dto.TransactionResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &txEnv))

	replayRec := doReq(http.MethodPost, "/api/v1/transactions", txBody, tokA, "key-http-1")
	require.Equal(t, http.StatusOK, replayRec.Code)
	var replayEnv struct {
		Data dto.TransactionResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(replayRec.Body.Bytes(), &replayEnv))
	require.Equal(t, txEnv.Data.ID, replayEnv.Data.ID)

	// 3. PATCH with explicit "category_id": null clears category
	patchRec := doReq(http.MethodPatch, "/api/v1/transactions/"+txEnv.Data.ID.String(), `{"category_id":null,"amount":"50000.00"}`, tokA, "")
	require.Equal(t, http.StatusOK, patchRec.Code)
	require.Contains(t, patchRec.Body.String(), `"category_id":null`)
	require.Equal(t, "450000.00", ledger.accs[acc1].Balance.StringFixed(2))

	// 4. User B isolated (404)
	require.Equal(t, http.StatusNotFound, doReq(http.MethodGet, "/api/v1/transactions/"+txEnv.Data.ID.String(), "", tokB, "").Code)

	// 5. POST /transfers + Idempotency-Key replay
	trBody := fmt.Sprintf(`{"from_account_id":%q,"to_account_id":%q,"amount":"100000.00","occurred_at":"2026-12-03T10:05:00Z"}`, acc1, acc2)
	trRec := doReq(http.MethodPost, "/api/v1/transfers", trBody, tokA, "tr-http-1")
	require.Equal(t, http.StatusCreated, trRec.Code)
	require.Equal(t, http.StatusOK, doReq(http.MethodPost, "/api/v1/transfers", trBody, tokA, "tr-http-1").Code)

	// 6. Cursor pagination on GET /api/v1/transactions?limit=2
	list1 := doReq(http.MethodGet, "/api/v1/transactions?limit=2", "", tokA, "")
	require.Equal(t, http.StatusOK, list1.Code)
	var listEnv struct {
		Data []dto.TransactionResponse `json:"data"`
		Meta dto.CursorMeta            `json:"meta"`
	}
	require.NoError(t, json.Unmarshal(list1.Body.Bytes(), &listEnv))
	require.Len(t, listEnv.Data, 2)
	require.NotNil(t, listEnv.Meta.NextCursor)

	list2 := doReq(http.MethodGet, "/api/v1/transactions?limit=2&cursor="+*listEnv.Meta.NextCursor, "", tokA, "")
	require.Equal(t, http.StatusOK, list2.Code)

	// 7. DELETE soft-deletes and reverses balance
	delRec := doReq(http.MethodDelete, "/api/v1/transactions/"+txEnv.Data.ID.String(), "", tokA, "")
	require.Equal(t, http.StatusOK, delRec.Code)
	require.Equal(t, "400000.00", ledger.accs[acc1].Balance.StringFixed(2))

	// 8. POST /transfers with admin fee and POST /accounts/:id/adjust-balance
	trFeeBody := fmt.Sprintf(`{"from_account_id":%q,"to_account_id":%q,"amount":"50000.00","fee":"2500.00","fee_category_id":%q,"occurred_at":"2026-12-03T10:10:00Z"}`, acc1, acc2, catExp)
	trFeeRec := doReq(http.MethodPost, "/api/v1/transfers", trFeeBody, tokA, "tr-fee-http-1")
	require.Equal(t, http.StatusCreated, trFeeRec.Code)
	var trFeeEnv struct {
		Data dto.TransferResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(trFeeRec.Body.Bytes(), &trFeeEnv))
	require.NotNil(t, trFeeEnv.Data.FeeLeg)
	require.Equal(t, "2500.00", trFeeEnv.Data.FeeLeg.Amount)
	require.Equal(t, "347500.00", ledger.accs[acc1].Balance.StringFixed(2))
	require.Equal(t, "250000.00", ledger.accs[acc2].Balance.StringFixed(2))

	adjRec := doReq(http.MethodPost, "/api/v1/accounts/"+acc2.String()+"/adjust-balance", `{"actual_balance":"260000.00","note":"Cashback"}`, tokA, "adj-http-1")
	require.Equal(t, http.StatusCreated, adjRec.Code)
	require.Contains(t, adjRec.Body.String(), `"type":"income"`)
	require.Contains(t, adjRec.Body.String(), `"amount":"10000.00"`)
	require.Equal(t, "260000.00", ledger.accs[acc2].Balance.StringFixed(2))
	require.Equal(t, http.StatusOK, doReq(http.MethodPost, "/api/v1/accounts/"+acc2.String()+"/adjust-balance", `{"actual_balance":"260000.00"}`, tokA, "adj-http-1").Code)
}

func TestRouter_UntrustedXForwardedForCannotBypassIPRateLimit(t *testing.T) {
	t.Parallel()

	// IP limit = 2/min, email limit = 50/min
	srv := newAuthTestServer(t, 2, 50)

	for i := range 2 {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/login",
			strings.NewReader(fmt.Sprintf(`{"email":"u%d@example.com","password":"wrongpassword"}`, i)))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100.42:12345"
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i+1))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	}

	// 3rd request from same RemoteAddr spoofing a fresh X-Forwarded-For MUST still hit 429 RATE_LIMITED
	spoofReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"email":"u99@example.com","password":"wrongpassword"}`))
	spoofReq.Header.Set("Content-Type", "application/json")
	spoofReq.RemoteAddr = "198.51.100.42:12345"
	spoofReq.Header.Set("X-Forwarded-For", "192.0.2.99")
	spoofRec := httptest.NewRecorder()
	srv.ServeHTTP(spoofRec, spoofReq)
	require.Equal(t, http.StatusTooManyRequests, spoofRec.Code)
}

func TestRouter_TrustedProxiesHonorsForwardedClientIPForRateLimit(t *testing.T) {
	t.Parallel()

	clk := &stubClock{now: time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)}
	hasher, err := auth.NewPasswordHasher()
	require.NoError(t, err)
	jwtMgr, err := auth.NewJWTManager("router-proxy-secret-32-bytes!!!!", 15*time.Minute, clk.Now)
	require.NoError(t, err)

	svc := service.NewAuthService(service.AuthServiceDeps{
		TxMgr:         stubTxMgr{},
		Users:         &stubUsers{rows: make(map[uuid.UUID]entity.User)},
		RefreshTokens: &stubRefresh{rows: make(map[uuid.UUID]entity.RefreshToken)},
		Hasher:        hasher,
		JWTIssuer:     jwtMgr,
		RefreshCodec:  auth.NewRefreshTokenManager(),
		Clock:         clk,
		RefreshTTL:    720 * time.Hour,
	})

	ipLim := middleware.NewKeyRateLimiter(1, time.Minute, clk.Now)
	srv := router.New(router.Deps{
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		TrustedProxies:     []string{"10.0.0.0/8"},
		AuthHandler:        handler.NewAuthHandler(svc),
		TokenVerifier:      jwtMgr,
		AuthRateLimiter:    middleware.AuthRateLimit(ipLim, nil),
	})

	sendViaProxy := func(clientIP, email string) int {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/login",
			strings.NewReader(fmt.Sprintf(`{"email":%q,"password":"wrongpassword"}`, email)))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "10.0.0.5:443"
		req.Header.Set("X-Forwarded-For", clientIP)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code
	}

	require.Equal(t, http.StatusUnauthorized, sendViaProxy("203.0.113.10", "a@example.com"))
	// Different forwarded client IP behind trusted proxy is NOT blocked by 203.0.113.10's limit.
	require.Equal(t, http.StatusUnauthorized, sendViaProxy("203.0.113.11", "b@example.com"))
	// Same forwarded client IP hits IP limit.
	require.Equal(t, http.StatusTooManyRequests, sendViaProxy("203.0.113.10", "c@example.com"))
}
