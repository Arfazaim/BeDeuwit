package router_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/auth"
	"github.com/ilota/beduwit-api/internal/dto"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/handler"
	"github.com/ilota/beduwit-api/internal/router"
	"github.com/ilota/beduwit-api/internal/service"
)

type stubReportRepo struct {
	ownerID uuid.UUID
	catID   uuid.UUID
	accID   uuid.UUID
	last    entity.ReportFilter
	lastUID uuid.UUID
}

func (s *stubReportRepo) GetPeriodTotals(_ context.Context, userID uuid.UUID, filter entity.ReportFilter) (entity.ReportPeriodTotals, error) {
	s.lastUID = userID
	s.last = filter
	if userID != s.ownerID {
		return entity.ReportPeriodTotals{}, nil
	}
	return entity.ReportPeriodTotals{
		TotalIncome:      decimal.RequireFromString("5000000.00"),
		TotalExpense:     decimal.RequireFromString("125000.50"),
		TransactionCount: 2,
	}, nil
}

func (s *stubReportRepo) GetByCategory(_ context.Context, userID uuid.UUID, _ entity.ReportFilter) ([]entity.CategorySummary, error) {
	if userID != s.ownerID {
		return []entity.CategorySummary{}, nil
	}
	name := "Gaji"
	return []entity.CategorySummary{
		{
			CategoryID:       &s.catID,
			CategoryName:     &name,
			Type:             entity.CategoryTypeIncome,
			Total:            decimal.RequireFromString("5000000.00"),
			TransactionCount: 1,
		},
	}, nil
}

func (s *stubReportRepo) GetByAccount(_ context.Context, userID uuid.UUID, filter entity.ReportFilter) ([]entity.AccountSummary, error) {
	if userID != s.ownerID {
		return []entity.AccountSummary{}, nil
	}
	return []entity.AccountSummary{
		{
			AccountID:        s.accID,
			AccountName:      "BCA",
			AccountType:      entity.AccountTypeBank,
			Currency:         filter.Currency,
			Balance:          decimal.RequireFromString("4874999.50"),
			TotalIncome:      decimal.RequireFromString("5000000.00"),
			TotalExpense:     decimal.RequireFromString("125000.50"),
			Net:              decimal.RequireFromString("4874999.50"),
			TransactionCount: 2,
		},
	}, nil
}

func TestReportSummaryHTTPFlow(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	clk := &stubClock{now: now}
	jwtMgr, err := auth.NewJWTManager("router-report-secret-32-bytes!!!", 15*time.Minute, clk.Now)
	require.NoError(t, err)

	userA, _ := uuid.NewV7()
	userB, _ := uuid.NewV7()
	tokA, _, _ := jwtMgr.IssueAccessToken(userA)
	tokB, _, _ := jwtMgr.IssueAccessToken(userB)

	catID, _ := uuid.NewV7()
	accID, _ := uuid.NewV7()
	repo := &stubReportRepo{ownerID: userA, catID: catID, accID: accID}

	srv := router.New(router.Deps{
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		ReportHandler:      handler.NewReportHandler(service.NewReportService(repo, clk)),
		TokenVerifier:      jwtMgr,
	})

	doGet := func(path, tok string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. Requires auth
	require.Equal(t, http.StatusUnauthorized, doGet("/api/v1/reports/summary", "").Code)

	// 2. Rejects malformed timestamp & reversed range & invalid currency
	require.Equal(t, http.StatusBadRequest, doGet("/api/v1/reports/summary?from=not-a-date", tokA).Code)
	require.Equal(t, http.StatusBadRequest, doGet("/api/v1/reports/summary?from=2026-12-10T00:00:00Z&to=2026-12-01T00:00:00Z", tokA).Code)
	require.Equal(t, http.StatusBadRequest, doGet("/api/v1/reports/summary?currency=INVALID", tokA).Code)

	// 3. Returns valid envelope with string-encoded money fields
	okRec := doGet("/api/v1/reports/summary?from=2026-12-01T00:00:00Z&to=2026-12-31T23:59:59Z", tokA)
	require.Equal(t, http.StatusOK, okRec.Code)
	require.Contains(t, okRec.Body.String(), `"total_income":"5000000.00"`)
	require.Contains(t, okRec.Body.String(), `"total_expense":"125000.50"`)
	require.Contains(t, okRec.Body.String(), `"net":"4874999.50"`)

	var env struct {
		Data dto.ReportSummaryResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(okRec.Body.Bytes(), &env))
	require.Equal(t, "IDR", env.Data.Currency)
	require.Equal(t, int64(2), env.Data.TransactionCount)
	require.Len(t, env.Data.ByCategory, 1)
	require.Len(t, env.Data.ByAccount, 1)

	// 4. User B sees isolated empty summary
	recB := doGet("/api/v1/reports/summary", tokB)
	require.Equal(t, http.StatusOK, recB.Code)
	var envB struct {
		Data dto.ReportSummaryResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recB.Body.Bytes(), &envB))
	require.Equal(t, "0.00", envB.Data.TotalIncome)
	require.Equal(t, int64(0), envB.Data.TransactionCount)
	require.Empty(t, envB.Data.ByCategory)
	require.Empty(t, envB.Data.ByAccount)
}
