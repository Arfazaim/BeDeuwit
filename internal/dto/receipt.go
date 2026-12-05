package dto

import (
	"time"

	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/entity"
)

// FieldResponse wraps an extracted candidate value together with its confidence score [0, 1].
type FieldResponse[T any] struct {
	Value      T       `json:"value"`
	Confidence float64 `json:"confidence"`
}

// ReceiptDraftResponse represents the extracted transaction draft returned by receipt scanning.
type ReceiptDraftResponse struct {
	Provider          string                    `json:"provider"`
	Amount            FieldResponse[*string]    `json:"amount"`
	OccurredAt        FieldResponse[*time.Time] `json:"occurred_at"`
	Merchant          FieldResponse[*string]    `json:"merchant"`
	SuggestedCategory FieldResponse[*uuid.UUID] `json:"suggested_category"`
	Warnings          []string                  `json:"warnings"`
}

// ReceiptResponse represents a scanned receipt and its extracted draft in API responses.
type ReceiptResponse struct {
	ReceiptID uuid.UUID             `json:"receipt_id"`
	Status    string                `json:"status"`
	Draft     *ReceiptDraftResponse `json:"draft"`
	Warnings  []string              `json:"warnings"`
	CreatedAt time.Time             `json:"created_at"`
	ExpiresAt *time.Time            `json:"expires_at"`
}

// NewReceiptResponse maps an entity.Receipt to ReceiptResponse (omitting raw_text/PII if not needed by UI).
func NewReceiptResponse(rec entity.Receipt) ReceiptResponse {
	var draftResp *ReceiptDraftResponse
	warnings := []string{}

	if rec.Draft != nil {
		d := rec.Draft
		if len(d.Warnings) > 0 {
			warnings = append(warnings, d.Warnings...)
		}

		dr := &ReceiptDraftResponse{
			Provider:          d.Provider,
			Amount:            FieldResponse[*string]{Confidence: d.Amount.Confidence},
			OccurredAt:        FieldResponse[*time.Time]{Confidence: d.OccurredAt.Confidence},
			Merchant:          FieldResponse[*string]{Confidence: d.Merchant.Confidence},
			SuggestedCategory: FieldResponse[*uuid.UUID]{Confidence: d.SuggestedCategory.Confidence},
			Warnings:          warnings,
		}
		if d.Amount.Value.IsPositive() {
			s := d.Amount.Value.StringFixed(2)
			dr.Amount.Value = &s
		}
		if !d.OccurredAt.Value.IsZero() {
			utc := d.OccurredAt.Value.UTC()
			dr.OccurredAt.Value = &utc
		}
		if d.Merchant.Value != "" {
			s := d.Merchant.Value
			dr.Merchant.Value = &s
		}
		if d.SuggestedCategory.Value != uuid.Nil {
			id := d.SuggestedCategory.Value
			dr.SuggestedCategory.Value = &id
		}
		draftResp = dr
	}

	var expUTC *time.Time
	if rec.ExpiresAt != nil {
		utc := rec.ExpiresAt.UTC()
		expUTC = &utc
	}

	return ReceiptResponse{
		ReceiptID: rec.ID,
		Status:    rec.Status,
		Draft:     draftResp,
		Warnings:  warnings,
		CreatedAt: rec.CreatedAt.UTC(),
		ExpiresAt: expUTC,
	}
}
