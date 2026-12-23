package service_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/extractor"
	"github.com/ilota/beduwit-api/internal/extractor/ocr"
	"github.com/ilota/beduwit-api/internal/service"
	"github.com/ilota/beduwit-api/internal/storage"
)

type memObjStore struct {
	mu    sync.Mutex
	files map[string][]byte
	puts  int
}

func newMemObjStore() *memObjStore {
	return &memObjStore{files: make(map[string][]byte)}
}

func (s *memObjStore) Put(_ context.Context, key, _ string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[key] = append([]byte(nil), data...)
	s.puts++
	return nil
}

func (s *memObjStore) Get(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.files[key]
	if !ok {
		return nil, entity.ErrNotFound
	}
	return append([]byte(nil), data...), nil
}

func (s *memObjStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.files, key)
	return nil
}

type memReceiptRepo struct {
	mu   sync.Mutex
	rows map[uuid.UUID]entity.Receipt
}

func newMemReceiptRepo() *memReceiptRepo {
	return &memReceiptRepo{rows: make(map[uuid.UUID]entity.Receipt)}
}

func (r *memReceiptRepo) Create(_ context.Context, rec entity.Receipt) (entity.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows[rec.ID] = rec
	return rec, nil
}

func (r *memReceiptRepo) GetByID(_ context.Context, id, userID uuid.UUID) (entity.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.rows[id]
	if !ok || rec.UserID != userID {
		return entity.Receipt{}, entity.ErrNotFound
	}
	return rec, nil
}

func (r *memReceiptRepo) GetByIDForUpdate(ctx context.Context, id, userID uuid.UUID) (entity.Receipt, error) {
	return r.GetByID(ctx, id, userID)
}

func (r *memReceiptRepo) GetActiveBySHA256(_ context.Context, userID uuid.UUID, sha string, nowUTC time.Time) (entity.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.rows {
		if rec.UserID != userID || rec.ImageSHA256 != sha {
			continue
		}
		if rec.Status != entity.ReceiptStatusProcessed && rec.Status != entity.ReceiptStatusConfirmed {
			continue
		}
		if rec.ExpiresAt != nil && !nowUTC.Before(*rec.ExpiresAt) {
			continue
		}
		return rec, nil
	}
	return entity.Receipt{}, entity.ErrNotFound
}

func (r *memReceiptRepo) UpdateStatus(_ context.Context, id, userID uuid.UUID, status string) (entity.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.rows[id]
	if !ok || rec.UserID != userID {
		return entity.Receipt{}, entity.ErrNotFound
	}
	rec.Status = status
	r.rows[id] = rec
	return rec, nil
}

type memMerchantRules struct {
	mu    sync.Mutex
	rules map[string]entity.MerchantRule
}

func newMemMerchantRules() *memMerchantRules {
	return &memMerchantRules{rules: make(map[string]entity.MerchantRule)}
}

func (m *memMerchantRules) key(uid uuid.UUID, pat string) string {
	return uid.String() + "|" + pat
}

func (m *memMerchantRules) GetByPattern(_ context.Context, userID uuid.UUID, pattern string) (entity.MerchantRule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rules[m.key(userID, pattern)]
	if !ok {
		return entity.MerchantRule{}, entity.ErrNotFound
	}
	return r, nil
}

func (m *memMerchantRules) ListByUser(_ context.Context, userID uuid.UUID) ([]entity.MerchantRule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []entity.MerchantRule
	for _, r := range m.rules {
		if r.UserID == userID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memMerchantRules) Upsert(_ context.Context, id, userID uuid.UUID, pattern string, categoryID uuid.UUID, updatedAt time.Time) (entity.MerchantRule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.key(userID, pattern)
	if ex, ok := m.rules[k]; ok {
		ex.CategoryID = categoryID
		ex.HitCount++
		ex.UpdatedAt = updatedAt
		m.rules[k] = ex
		return ex, nil
	}
	created := entity.MerchantRule{
		ID:              id,
		UserID:          userID,
		MerchantPattern: pattern,
		CategoryID:      categoryID,
		HitCount:        1,
		UpdatedAt:       updatedAt,
	}
	m.rules[k] = created
	return created, nil
}

func makeValidPNG(t *testing.T, rCol uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: rCol, G: 100, B: 200, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestReceiptService_ScanDedupConfirmAndMerchantRuleLearning(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	now := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)
	clk := &fakeClock{now: now}

	objStore := newMemObjStore()
	recRepo := newMemReceiptRepo()
	ruleRepo := newMemMerchantRules()

	sysFoodID := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	customCoffeeID, _ := uuid.NewV7()
	userA, _ := uuid.NewV7()
	userB, _ := uuid.NewV7()

	catRepo := newMemCategoryRepo(
		entity.Category{ID: sysFoodID, Name: "Makanan & Minuman", Type: entity.CategoryTypeExpense},
		entity.Category{ID: customCoffeeID, UserID: &userA, Name: "Ngopi Harian", Type: entity.CategoryTypeExpense},
	)

	pipe := extractor.NewPipeline(ocr.NewEngine("client"), nil, nil)
	recSvc := service.NewReceiptService(service.ReceiptServiceDeps{
		Sanitizer:     storage.NewImageSanitizer(),
		Storage:       objStore,
		Extractor:     pipe,
		Receipts:      recRepo,
		MerchantRules: ruleRepo,
		Categories:    catRepo,
		Clock:         clk,
		ReceiptTTL:    72 * time.Hour,
	})

	ledger := newLedgerStore()
	accID, _ := uuid.NewV7()
	ledger.accounts[accID] = entity.Account{
		ID: accID, UserID: userA, Name: "GoPay", Type: entity.AccountTypeEWallet,
		Currency: "IDR", OpeningBalance: decimal.RequireFromString("500000.00"), Balance: decimal.RequireFromString("500000.00"),
	}
	ledger.categories[sysFoodID] = entity.Category{ID: sysFoodID, Name: "Makanan & Minuman", Type: entity.CategoryTypeExpense}
	ledger.categories[customCoffeeID] = entity.Category{ID: customCoffeeID, UserID: &userA, Name: "Ngopi Harian", Type: entity.CategoryTypeExpense}

	txSvc := service.NewTransactionService(service.TransactionServiceDeps{
		TxMgr:         ledger,
		Accounts:      ledger,
		Categories:    ledger,
		Transactions:  &ledgerTxRepo{store: ledger},
		Receipts:      recRepo,
		MerchantRules: ruleRepo,
		Clock:         clk,
	})

	img1 := makeValidPNG(t, 10)
	ocrText1 := "GoPay\nPembayaran Berhasil\n05 Des 2026 21:00 WIB\nBayar ke : KOPI KENANGAN SUDIRMAN\nTotal Pembayaran : Rp 32.000"

	// 1. Scan produces processed draft, suggests heuristic category "Makanan & Minuman", NEVER touches balance
	scanned1, err := recSvc.Scan(ctx, userA, service.ScanReceiptInput{
		ImageBytes:    img1,
		ClientOCRText: ocrText1,
	})
	require.NoError(t, err)
	require.Equal(t, entity.ReceiptStatusProcessed, scanned1.Status)
	require.NotNil(t, scanned1.Draft)
	require.Equal(t, entity.ProviderGoPay, scanned1.Draft.Provider)
	require.Equal(t, "32000.00", scanned1.Draft.Amount.Value.StringFixed(2))
	require.Equal(t, "KOPI KENANGAN SUDIRMAN", scanned1.Draft.Merchant.Value)
	require.Equal(t, sysFoodID, scanned1.Draft.SuggestedCategory.Value)
	require.Equal(t, "500000.00", ledger.accounts[accID].Balance.StringFixed(2))
	require.Equal(t, 1, objStore.puts)

	// 2. Duplicate upload of exact same image by User A returns existing receipt without re-uploading
	dupScan, err := recSvc.Scan(ctx, userA, service.ScanReceiptInput{
		ImageBytes:    img1,
		ClientOCRText: ocrText1,
	})
	require.NoError(t, err)
	require.Equal(t, scanned1.ID, dupScan.ID)
	require.Equal(t, 1, objStore.puts)

	// 3. User B cannot access or confirm User A's receipt (404 NOT_FOUND); User A can fetch image bytes
	_, err = recSvc.GetByID(ctx, userB, scanned1.ID)
	requireAppErrorCode(t, err, apperror.CodeNotFound)
	_, _, err = recSvc.GetImage(ctx, userB, scanned1.ID)
	requireAppErrorCode(t, err, apperror.CodeNotFound)

	imgData, mimeType, err := recSvc.GetImage(ctx, userA, scanned1.ID)
	require.NoError(t, err)
	require.Equal(t, "image/png", mimeType)
	require.NotEmpty(t, imgData)

	// 4. Confirming scanned1 via POST /transactions with custom category "Ngopi Harian"
	// updates balance, sets receipt status='confirmed', and learns merchant_rules!
	merch := scanned1.Draft.Merchant.Value
	_, _, err = txSvc.Create(ctx, userA, service.CreateTransactionInput{
		AccountID:  accID,
		CategoryID: &customCoffeeID,
		ReceiptID:  &scanned1.ID,
		Type:       entity.TransactionTypeExpense,
		Amount:     "32000.00",
		OccurredAt: scanned1.Draft.OccurredAt.Value,
		Merchant:   &merch,
		Source:     entity.TransactionSourceShare,
	})
	require.NoError(t, err)
	require.Equal(t, "468000.00", ledger.accounts[accID].Balance.StringFixed(2))

	confirmedRec, err := recSvc.GetByID(ctx, userA, scanned1.ID)
	require.NoError(t, err)
	require.Equal(t, entity.ReceiptStatusConfirmed, confirmedRec.Status)

	// Double confirmation of same receipt -> 409 CONFLICT
	_, _, err = txSvc.Create(ctx, userA, service.CreateTransactionInput{
		AccountID: accID, ReceiptID: &scanned1.ID, Type: entity.TransactionTypeExpense, Amount: "32000.00", OccurredAt: now,
	})
	requireAppErrorCode(t, err, apperror.CodeConflict)

	// 5. Next scan from same merchant automatically suggests learned category "Ngopi Harian" (confidence 0.95)!
	img2 := makeValidPNG(t, 20)
	scanned2, err := recSvc.Scan(ctx, userA, service.ScanReceiptInput{
		ImageBytes:    img2,
		ClientOCRText: "GoPay\nPembayaran Berhasil\n06 Des 2026 09:00 WIB\nBayar ke : KOPI KENANGAN SUDIRMAN\nTotal Pembayaran : Rp 28.000",
	})
	require.NoError(t, err)
	require.Equal(t, customCoffeeID, scanned2.Draft.SuggestedCategory.Value)
	require.GreaterOrEqual(t, scanned2.Draft.SuggestedCategory.Confidence, 0.95)

	// 6. Spoofed non-image -> 400 VALIDATION_ERROR; empty OCR -> 422 RECEIPT_UNPROCESSABLE
	_, err = recSvc.Scan(ctx, userA, service.ScanReceiptInput{ImageBytes: []byte("not-an-image")})
	requireAppErrorCode(t, err, apperror.CodeValidation)

	img3 := makeValidPNG(t, 30)
	_, err = recSvc.Scan(ctx, userA, service.ScanReceiptInput{ImageBytes: img3, ClientOCRText: ""})
	requireAppErrorCode(t, err, apperror.CodeReceiptUnprocessable)

	// 7. Unconfirmed receipt reports expired status once TTL elapses and image retrieval returns 404
	clk.Advance(73 * time.Hour)
	expiredView, err := recSvc.GetByID(ctx, userA, scanned2.ID)
	require.NoError(t, err)
	require.Equal(t, entity.ReceiptStatusExpired, expiredView.Status)
	_, _, err = recSvc.GetImage(ctx, userA, scanned2.ID)
	requireAppErrorCode(t, err, apperror.CodeNotFound)
}
