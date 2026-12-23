package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/entity"
)

// ReceiptImageSanitizer validates image MIME/dimensions and strips EXIF metadata.
type ReceiptImageSanitizer interface {
	Sanitize(raw []byte) (cleanBytes []byte, mimeType, ext, originalSHA256 string, err error)
}

// ReceiptObjectStorage persists, retrieves, and deletes sanitized receipt images.
type ReceiptObjectStorage interface {
	Put(ctx context.Context, key, contentType string, data []byte) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
}

// ReceiptExtractor extracts candidate receipt fields from sanitized image bytes.
type ReceiptExtractor interface {
	Extract(ctx context.Context, imageBytes []byte, clientOCRText string) (draft entity.ReceiptDraft, extractorName string, err error)
}

// ReceiptRepository defines persistence operations for receipt scan records.
type ReceiptRepository interface {
	Create(ctx context.Context, rec entity.Receipt) (entity.Receipt, error)
	GetByID(ctx context.Context, id, userID uuid.UUID) (entity.Receipt, error)
	GetActiveBySHA256(ctx context.Context, userID uuid.UUID, imageSHA256 string, nowUTC time.Time) (entity.Receipt, error)
}

// MerchantRuleReader looks up learned merchant->category rules for a user.
type MerchantRuleReader interface {
	GetByPattern(ctx context.Context, userID uuid.UUID, pattern string) (entity.MerchantRule, error)
	ListByUser(ctx context.Context, userID uuid.UUID) ([]entity.MerchantRule, error)
}

// ReceiptCategoryLister lists available categories for keyword-based suggestion fallback.
type ReceiptCategoryLister interface {
	ListForUser(ctx context.Context, userID uuid.UUID, categoryType *string) ([]entity.Category, error)
}

// ReceiptServiceDeps groups dependencies for NewReceiptService.
type ReceiptServiceDeps struct {
	Sanitizer     ReceiptImageSanitizer
	Storage       ReceiptObjectStorage
	Extractor     ReceiptExtractor
	Receipts      ReceiptRepository
	MerchantRules MerchantRuleReader
	Categories    ReceiptCategoryLister
	Clock         Clock
	ReceiptTTL    time.Duration
}

// ReceiptService implements receipt upload scanning, deduplication, category suggestion, and draft retrieval.
// Scan never creates or modifies transactions or account balances (AGENTS.md §9.1).
type ReceiptService struct {
	sanitizer     ReceiptImageSanitizer
	storage       ReceiptObjectStorage
	extractor     ReceiptExtractor
	receipts      ReceiptRepository
	merchantRules MerchantRuleReader
	categories    ReceiptCategoryLister
	clock         Clock
	receiptTTL    time.Duration
}

// NewReceiptService constructs a ReceiptService.
func NewReceiptService(deps ReceiptServiceDeps) *ReceiptService {
	return &ReceiptService{
		sanitizer:     deps.Sanitizer,
		storage:       deps.Storage,
		extractor:     deps.Extractor,
		receipts:      deps.Receipts,
		merchantRules: deps.MerchantRules,
		categories:    deps.Categories,
		clock:         deps.Clock,
		receiptTTL:    deps.ReceiptTTL,
	}
}

// ScanReceiptInput carries raw uploaded image bytes and an optional on-device OCR text hint.
type ScanReceiptInput struct {
	ImageBytes    []byte
	ClientOCRText string
}

// Scan validates, deduplicates, stores, and extracts a receipt draft without creating a transaction.
func (s *ReceiptService) Scan(ctx context.Context, userID uuid.UUID, in ScanReceiptInput) (entity.Receipt, error) {
	if userID == uuid.Nil {
		return entity.Receipt{}, apperror.Unauthenticated("Authentication required")
	}

	cleanBytes, mimeType, ext, sha256Hex, err := s.sanitizer.Sanitize(in.ImageBytes)
	if err != nil {
		return entity.Receipt{}, err
	}

	now := s.clock.Now().UTC()

	// Deduplicate active scans of the exact same image per user (AGENTS.md §9.1).
	if existing, dupErr := s.receipts.GetActiveBySHA256(ctx, userID, sha256Hex, now); dupErr == nil {
		return existing, nil
	} else if !errors.Is(dupErr, entity.ErrNotFound) {
		return entity.Receipt{}, apperror.Internal(dupErr)
	}

	receiptID := newID()
	storageKey := fmt.Sprintf("receipts/%s/%s.%s", userID.String(), receiptID.String(), ext)

	if err := s.storage.Put(ctx, storageKey, mimeType, cleanBytes); err != nil {
		return entity.Receipt{}, apperror.Internal(fmt.Errorf("store receipt image: %w", err))
	}

	expiresAt := now.Add(s.receiptTTL)
	draft, extractorName, extractErr := s.extractor.Extract(ctx, cleanBytes, in.ClientOCRText)
	if extractErr != nil {
		errMsg := "OCR failed to extract readable text"
		_, _ = s.receipts.Create(ctx, entity.Receipt{
			ID:           receiptID,
			UserID:       userID,
			StorageKey:   storageKey,
			ImageSHA256:  sha256Hex,
			MIMEType:     mimeType,
			SizeBytes:    int64(len(cleanBytes)),
			Status:       entity.ReceiptStatusFailed,
			ErrorMessage: &errMsg,
			CreatedAt:    now,
			ExpiresAt:    &expiresAt,
		})
		return entity.Receipt{}, apperror.ReceiptUnprocessable("Could not extract readable text from receipt image")
	}

	s.suggestCategory(ctx, userID, &draft)

	rawText := draft.RawText
	saved, err := s.receipts.Create(ctx, entity.Receipt{
		ID:          receiptID,
		UserID:      userID,
		StorageKey:  storageKey,
		ImageSHA256: sha256Hex,
		MIMEType:    mimeType,
		SizeBytes:   int64(len(cleanBytes)),
		Status:      entity.ReceiptStatusProcessed,
		Extractor:   &extractorName,
		RawText:     &rawText,
		Draft:       &draft,
		CreatedAt:   now,
		ExpiresAt:   &expiresAt,
	})
	if err != nil {
		_ = s.storage.Delete(ctx, storageKey)
		return entity.Receipt{}, apperror.Internal(err)
	}

	return saved, nil
}

// GetByID fetches a receipt scan result owned by userID.
func (s *ReceiptService) GetByID(ctx context.Context, userID, receiptID uuid.UUID) (entity.Receipt, error) {
	if userID == uuid.Nil {
		return entity.Receipt{}, apperror.Unauthenticated("Authentication required")
	}
	rec, err := s.receipts.GetByID(ctx, receiptID, userID)
	if err != nil {
		return entity.Receipt{}, mapRepoErr(err, "Receipt not found", "")
	}

	now := s.clock.Now().UTC()
	if rec.Status != entity.ReceiptStatusConfirmed && rec.ExpiresAt != nil && !now.Before(*rec.ExpiresAt) {
		rec.Status = entity.ReceiptStatusExpired
	}
	return rec, nil
}

// GetImage returns the stored sanitized receipt image bytes and MIME type for an active/confirmed receipt owned by userID.
func (s *ReceiptService) GetImage(ctx context.Context, userID, receiptID uuid.UUID) ([]byte, string, error) {
	if userID == uuid.Nil {
		return nil, "", apperror.Unauthenticated("Authentication required")
	}
	rec, err := s.receipts.GetByID(ctx, receiptID, userID)
	if err != nil {
		return nil, "", mapRepoErr(err, "Receipt not found", "")
	}

	now := s.clock.Now().UTC()
	if rec.Status == entity.ReceiptStatusExpired || (rec.Status != entity.ReceiptStatusConfirmed && rec.ExpiresAt != nil && !now.Before(*rec.ExpiresAt)) {
		return nil, "", apperror.NotFound("Receipt image not found")
	}

	data, err := s.storage.Get(ctx, rec.StorageKey)
	if err != nil {
		return nil, "", mapRepoErr(err, "Receipt image not found", "")
	}

	mimeType := rec.MIMEType
	if mimeType != "image/jpeg" && mimeType != "image/png" {
		mimeType = "application/octet-stream"
	}
	return data, mimeType, nil
}

func (s *ReceiptService) suggestCategory(ctx context.Context, userID uuid.UUID, draft *entity.ReceiptDraft) {
	pattern := normalizeMerchantPattern(draft.Merchant.Value)
	if pattern == "" {
		return
	}

	// 1. Exact user merchant_rules match (AGENTS.md §9.3 step 6).
	if s.merchantRules != nil {
		if rule, err := s.merchantRules.GetByPattern(ctx, userID, pattern); err == nil {
			draft.SuggestedCategory = entity.Field[uuid.UUID]{Value: rule.CategoryID, Confidence: 0.95}
			return
		}
		if rules, err := s.merchantRules.ListByUser(ctx, userID); err == nil {
			for _, r := range rules {
				if strings.Contains(pattern, r.MerchantPattern) || strings.Contains(r.MerchantPattern, pattern) {
					draft.SuggestedCategory = entity.Field[uuid.UUID]{Value: r.CategoryID, Confidence: 0.80}
					return
				}
			}
		}
	}

	// 2. Keyword heuristics over available expense categories.
	if s.categories == nil {
		return
	}
	expType := entity.CategoryTypeExpense
	cats, err := s.categories.ListForUser(ctx, userID, &expType)
	if err != nil || len(cats) == 0 {
		return
	}

	targetName := matchHeuristicCategoryName(pattern)
	if targetName == "" {
		return
	}
	for _, c := range cats {
		if strings.Contains(strings.ToLower(c.Name), targetName) {
			draft.SuggestedCategory = entity.Field[uuid.UUID]{Value: c.ID, Confidence: 0.65}
			return
		}
	}
}

func normalizeMerchantPattern(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
}

var categoryKeywordMap = []struct {
	categorySubstring string
	keywords          []string
}{
	{categorySubstring: "makanan", keywords: []string{"kopi", "warung", "sate", "bakmi", "resto", "cafe", "kafe", "bakery", "roti", "makan", "ayam", "nasi"}},
	{categorySubstring: "transport", keywords: []string{"spbu", "pertamina", "shell", "parkir", "tol", "kereta", "kai", "mrt", "transjakarta", "grab", "gojek"}},
	{categorySubstring: "belanja", keywords: []string{"indomaret", "alfamart", "minimarket", "supermarket", "toko", "mart", "tokopedia", "shopee"}},
	{categorySubstring: "tagihan", keywords: []string{"pln", "listrik", "pdam", "telkom", "indihome", "bpjs", "pulsa", "internet"}},
	{categorySubstring: "kesehatan", keywords: []string{"apotek", "kimia farma", "klinik", "rs ", "rumah sakit", "halodoc"}},
	{categorySubstring: "hiburan", keywords: []string{"xxi", "cgv", "bioskop", "netflix", "spotify", "steam"}},
	{categorySubstring: "pendidikan", keywords: []string{"buku", "gramedia", "kursus", "sekolah", "kampus", "universitas"}},
}

func matchHeuristicCategoryName(pattern string) string {
	for _, entry := range categoryKeywordMap {
		for _, kw := range entry.keywords {
			if strings.Contains(pattern, kw) {
				return entry.categorySubstring
			}
		}
	}
	return ""
}
