package entity

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Receipt processing lifecycle statuses.
const (
	ReceiptStatusProcessing = "processing"
	ReceiptStatusProcessed  = "processed"
	ReceiptStatusFailed     = "failed"
	ReceiptStatusConfirmed  = "confirmed"
	ReceiptStatusExpired    = "expired"
)

// Canonical receipt provider identifiers.
const (
	ProviderBCA       = "bca"
	ProviderMandiri   = "mandiri"
	ProviderBRI       = "bri"
	ProviderGoPay     = "gopay"
	ProviderOVO       = "ovo"
	ProviderDANA      = "dana"
	ProviderShopeePay = "shopeepay"
	ProviderJago      = "jago"
	ProviderSeaBank   = "seabank"
	ProviderQRIS      = "qris"
	ProviderMerchant  = "merchant"
	ProviderUnknown   = "unknown"
)

// Field pairs an extracted value with a confidence score in the range [0, 1].
type Field[T any] struct {
	Value      T
	Confidence float64
}

// ReceiptDraft holds extracted candidate transaction fields and per-field confidence scores.
type ReceiptDraft struct {
	Provider          string
	Amount            Field[decimal.Decimal]
	OccurredAt        Field[time.Time]
	Merchant          Field[string]
	SuggestedCategory Field[uuid.UUID]
	RawText           string
	Warnings          []string
}

// Receipt represents a persisted uploaded receipt scan record.
type Receipt struct {
	ID           uuid.UUID
	UserID       uuid.UUID
	StorageKey   string
	ImageSHA256  string
	MIMEType     string
	SizeBytes    int64
	Status       string
	Extractor    *string
	RawText      *string
	Draft        *ReceiptDraft
	ErrorMessage *string
	CreatedAt    time.Time
	ExpiresAt    *time.Time
}

// MerchantRule maps a normalized merchant pattern to a user's preferred category.
type MerchantRule struct {
	ID              uuid.UUID
	UserID          uuid.UUID
	MerchantPattern string
	CategoryID      uuid.UUID
	HitCount        int32
	UpdatedAt       time.Time
}
