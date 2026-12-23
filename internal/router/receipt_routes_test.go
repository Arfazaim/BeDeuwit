package router_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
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
	"github.com/ilota/beduwit-api/internal/extractor"
	"github.com/ilota/beduwit-api/internal/extractor/ocr"
	"github.com/ilota/beduwit-api/internal/handler"
	"github.com/ilota/beduwit-api/internal/middleware"
	"github.com/ilota/beduwit-api/internal/router"
	"github.com/ilota/beduwit-api/internal/service"
	"github.com/ilota/beduwit-api/internal/storage"
)

type stubReceiptStore struct {
	mu   sync.Mutex
	rows map[uuid.UUID]entity.Receipt
}

func (s *stubReceiptStore) Create(_ context.Context, rec entity.Receipt) (entity.Receipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[rec.ID] = rec
	return rec, nil
}

func (s *stubReceiptStore) GetByID(_ context.Context, id, userID uuid.UUID) (entity.Receipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.rows[id]
	if !ok || rec.UserID != userID {
		return entity.Receipt{}, entity.ErrNotFound
	}
	return rec, nil
}

func (s *stubReceiptStore) GetByIDForUpdate(ctx context.Context, id, userID uuid.UUID) (entity.Receipt, error) {
	return s.GetByID(ctx, id, userID)
}

func (s *stubReceiptStore) GetActiveBySHA256(_ context.Context, userID uuid.UUID, sha string, nowUTC time.Time) (entity.Receipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.rows {
		if rec.UserID == userID && rec.ImageSHA256 == sha &&
			(rec.Status == entity.ReceiptStatusProcessed || rec.Status == entity.ReceiptStatusConfirmed) &&
			(rec.ExpiresAt == nil || nowUTC.Before(*rec.ExpiresAt)) {
			return rec, nil
		}
	}
	return entity.Receipt{}, entity.ErrNotFound
}

func (s *stubReceiptStore) UpdateStatus(_ context.Context, id, userID uuid.UUID, status string) (entity.Receipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.rows[id]
	if !ok || rec.UserID != userID {
		return entity.Receipt{}, entity.ErrNotFound
	}
	rec.Status = status
	s.rows[id] = rec
	return rec, nil
}

type noopRules struct{}

func (noopRules) GetByPattern(_ context.Context, _ uuid.UUID, _ string) (entity.MerchantRule, error) {
	return entity.MerchantRule{}, entity.ErrNotFound
}
func (noopRules) ListByUser(_ context.Context, _ uuid.UUID) ([]entity.MerchantRule, error) {
	return nil, nil
}
func (noopRules) Upsert(_ context.Context, id, uid uuid.UUID, pat string, cid uuid.UUID, ts time.Time) (entity.MerchantRule, error) {
	return entity.MerchantRule{ID: id, UserID: uid, MerchantPattern: pat, CategoryID: cid, HitCount: 1, UpdatedAt: ts}, nil
}

func buildMultipartReceiptReq(t *testing.T, imgBytes []byte, ocrText, bearer string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("image", "../../untrusted-client-name.png")
	require.NoError(t, err)
	_, err = part.Write(imgBytes)
	require.NoError(t, err)

	if ocrText != "" {
		require.NoError(t, writer.WriteField("ocr_text", ocrText))
	}
	require.NoError(t, writer.Close())

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/receipts/scan", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	return req
}

func TestReceiptScanAndConfirmHTTPFlow_UploadLimitsRateLimitAndIsolation(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	clk := &stubClock{now: now}
	jwtMgr, err := auth.NewJWTManager("router-receipt-secret-32-bytes!!", 15*time.Minute, clk.Now)
	require.NoError(t, err)

	userA, _ := uuid.NewV7()
	userB, _ := uuid.NewV7()
	tokA, _, _ := jwtMgr.IssueAccessToken(userA)
	tokB, _, _ := jwtMgr.IssueAccessToken(userB)

	localStore, err := storage.NewLocalStorage(t.TempDir())
	require.NoError(t, err)

	recStore := &stubReceiptStore{rows: make(map[uuid.UUID]entity.Receipt)}
	accID, _ := uuid.NewV7()
	foodCatID, _ := uuid.NewV7()

	ledger := &routerLedger{
		accs: map[uuid.UUID]entity.Account{
			accID: {ID: accID, UserID: userA, Name: "BCA", Type: "bank", Currency: "IDR", Balance: decimal.RequireFromString("500000.00")},
		},
		cats: map[uuid.UUID]entity.Category{
			foodCatID: {ID: foodCatID, Name: "Makanan & Minuman", Type: entity.CategoryTypeExpense},
		},
		txs: make(map[uuid.UUID]entity.Transaction),
	}

	catStub := &stubCategories{rows: map[uuid.UUID]entity.Category{
		foodCatID: {ID: foodCatID, Name: "Makanan & Minuman", Type: entity.CategoryTypeExpense},
	}}

	recSvc := service.NewReceiptService(service.ReceiptServiceDeps{
		Sanitizer:     storage.NewImageSanitizer(),
		Storage:       localStore,
		Extractor:     extractor.NewPipeline(ocr.NewEngine("client"), nil, nil),
		Receipts:      recStore,
		MerchantRules: noopRules{},
		Categories:    catStub,
		Clock:         clk,
		ReceiptTTL:    72 * time.Hour,
	})
	txSvc := service.NewTransactionService(service.TransactionServiceDeps{
		TxMgr:         ledger,
		Accounts:      ledger,
		Categories:    ledger,
		Transactions:  &routerTxRepo{l: ledger},
		Receipts:      recStore,
		MerchantRules: noopRules{},
		Clock:         clk,
	})

	scanLim := middleware.NewKeyRateLimiter(3, time.Minute, clk.Now)
	srv := router.New(router.Deps{
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		TransactionHandler: handler.NewTransactionHandler(txSvc),
		ReceiptHandler:     handler.NewReceiptHandler(recSvc, 4096), // 4 KiB max upload for test
		TokenVerifier:      jwtMgr,
		ScanRateLimiter:    middleware.UserRateLimit(scanLim),
	})

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 50, G: 100, B: 150, A: 255})
	var pngBuf bytes.Buffer
	require.NoError(t, png.Encode(&pngBuf, img))

	// 1. Scan receipt -> 200 draft, balance still 500000.00
	scanReq := buildMultipartReceiptReq(t, pngBuf.Bytes(),
		"m-Transfer\nBERHASIL\n05/12/2026 21:15:00 WIB\nKe : WARUNG SATE PAK BUDI\nNominal : Rp 60.000,00", tokA)
	scanRec := httptest.NewRecorder()
	srv.ServeHTTP(scanRec, scanReq)
	require.Equal(t, http.StatusOK, scanRec.Code)

	var recEnv struct {
		Data dto.ReceiptResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(scanRec.Body.Bytes(), &recEnv))
	require.Equal(t, "processed", recEnv.Data.Status)
	require.Equal(t, "bca", recEnv.Data.Draft.Provider)
	require.Equal(t, "60000.00", *recEnv.Data.Draft.Amount.Value)
	require.Equal(t, "500000.00", ledger.accs[accID].Balance.StringFixed(2))

	// 2. User B cannot read User A's receipt or image (404 NOT_FOUND); User A can read receipt image
	getB := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/receipts/"+recEnv.Data.ReceiptID.String(), nil)
	getB.Header.Set("Authorization", "Bearer "+tokB)
	recB := httptest.NewRecorder()
	srv.ServeHTTP(recB, getB)
	require.Equal(t, http.StatusNotFound, recB.Code)

	getImgB := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/receipts/"+recEnv.Data.ReceiptID.String()+"/image", nil)
	getImgB.Header.Set("Authorization", "Bearer "+tokB)
	recImgB := httptest.NewRecorder()
	srv.ServeHTTP(recImgB, getImgB)
	require.Equal(t, http.StatusNotFound, recImgB.Code)

	getImgA := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/receipts/"+recEnv.Data.ReceiptID.String()+"/image", nil)
	getImgA.Header.Set("Authorization", "Bearer "+tokA)
	recImgA := httptest.NewRecorder()
	srv.ServeHTTP(recImgA, getImgA)
	require.Equal(t, http.StatusOK, recImgA.Code)
	require.Equal(t, "image/png", recImgA.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", recImgA.Header().Get("X-Content-Type-Options"))
	require.NotEmpty(t, recImgA.Body.Bytes())

	// 3. Confirm receipt via POST /api/v1/transactions -> balance 440000.00, receipt status becomes "confirmed"
	confirmBody := fmt.Sprintf(`{"account_id":%q,"category_id":%q,"receipt_id":%q,"type":"expense","amount":"60000.00","occurred_at":"2026-12-05T14:15:00Z","merchant":"WARUNG SATE PAK BUDI","source":"share"}`,
		accID, foodCatID, recEnv.Data.ReceiptID)
	confirmReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/transactions", strings.NewReader(confirmBody))
	confirmReq.Header.Set("Content-Type", "application/json")
	confirmReq.Header.Set("Authorization", "Bearer "+tokA)
	confirmRec := httptest.NewRecorder()
	srv.ServeHTTP(confirmRec, confirmReq)
	require.Equal(t, http.StatusCreated, confirmRec.Code)
	require.Equal(t, "440000.00", ledger.accs[accID].Balance.StringFixed(2))

	getA := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/receipts/"+recEnv.Data.ReceiptID.String(), nil)
	getA.Header.Set("Authorization", "Bearer "+tokA)
	getARec := httptest.NewRecorder()
	srv.ServeHTTP(getARec, getA)
	require.Equal(t, http.StatusOK, getARec.Code)
	require.Contains(t, getARec.Body.String(), `"status":"confirmed"`)

	// 4. Oversized upload (> 4 KiB) returns 413 PAYLOAD_TOO_LARGE
	bigBytes := bytes.Repeat([]byte("a"), 8192)
	bigReq := buildMultipartReceiptReq(t, bigBytes, "x", tokA)
	bigRec := httptest.NewRecorder()
	srv.ServeHTTP(bigRec, bigReq)
	require.Equal(t, http.StatusRequestEntityTooLarge, bigRec.Code)

	// 5. Spoofed non-image returns 400 VALIDATION_ERROR, then 4th scan in same minute hits 429 RATE_LIMITED
	spoofReq := buildMultipartReceiptReq(t, []byte("plain text spoof"), "x", tokA)
	spoofRec := httptest.NewRecorder()
	srv.ServeHTTP(spoofRec, spoofReq)
	require.Equal(t, http.StatusBadRequest, spoofRec.Code)

	rateReq := buildMultipartReceiptReq(t, pngBuf.Bytes(), "x", tokA)
	rateRec := httptest.NewRecorder()
	srv.ServeHTTP(rateRec, rateReq)
	require.Equal(t, http.StatusTooManyRequests, rateRec.Code)
}
