package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/platform/database"
	"github.com/ilota/beduwit-api/internal/repository/postgres/sqlcgen"
)

// ReceiptRepository persists and queries scanned receipts in PostgreSQL.
type ReceiptRepository struct {
	pool *pgxpool.Pool
}

// NewReceiptRepository constructs a ReceiptRepository backed by pool.
func NewReceiptRepository(pool *pgxpool.Pool) *ReceiptRepository {
	return &ReceiptRepository{pool: pool}
}

func (r *ReceiptRepository) queries(ctx context.Context) *sqlcgen.Queries {
	return sqlcgen.New(database.FromContext(ctx, r.pool))
}

// Create inserts a scanned receipt row including its JSONB-encoded draft.
func (r *ReceiptRepository) Create(ctx context.Context, rec entity.Receipt) (entity.Receipt, error) {
	parsedBytes, err := marshalReceiptDraftJSONB(rec.Draft)
	if err != nil {
		return entity.Receipt{}, fmt.Errorf("marshal receipt draft: %w", err)
	}

	row, err := r.queries(ctx).CreateReceipt(ctx, sqlcgen.CreateReceiptParams{
		ID:           rec.ID,
		UserID:       rec.UserID,
		StorageKey:   rec.StorageKey,
		ImageSha256:  rec.ImageSHA256,
		MimeType:     rec.MIMEType,
		SizeBytes:    rec.SizeBytes,
		Status:       rec.Status,
		Extractor:    rec.Extractor,
		RawText:      rec.RawText,
		Parsed:       parsedBytes,
		ErrorMessage: rec.ErrorMessage,
		CreatedAt:    rec.CreatedAt,
		ExpiresAt:    rec.ExpiresAt,
	})
	if err != nil {
		return entity.Receipt{}, fmt.Errorf("create receipt: %w", err)
	}
	return toEntityReceipt(row)
}

// GetByID fetches a receipt scoped strictly to userID.
func (r *ReceiptRepository) GetByID(ctx context.Context, id, userID uuid.UUID) (entity.Receipt, error) {
	row, err := r.queries(ctx).GetReceiptByID(ctx, sqlcgen.GetReceiptByIDParams{
		ID:     id,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Receipt{}, fmt.Errorf("get receipt by id: %w", entity.ErrNotFound)
		}
		return entity.Receipt{}, fmt.Errorf("get receipt by id: %w", err)
	}
	return toEntityReceipt(row)
}

// GetByIDForUpdate locks and fetches a receipt scoped strictly to userID inside an active transaction.
func (r *ReceiptRepository) GetByIDForUpdate(ctx context.Context, id, userID uuid.UUID) (entity.Receipt, error) {
	row, err := r.queries(ctx).GetReceiptByIDForUpdate(ctx, sqlcgen.GetReceiptByIDForUpdateParams{
		ID:     id,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Receipt{}, fmt.Errorf("lock receipt by id: %w", entity.ErrNotFound)
		}
		return entity.Receipt{}, fmt.Errorf("lock receipt by id: %w", err)
	}
	return toEntityReceipt(row)
}

// GetActiveBySHA256 finds the most recent non-expired processed/confirmed receipt with imageSHA256 owned by userID.
func (r *ReceiptRepository) GetActiveBySHA256(ctx context.Context, userID uuid.UUID, imageSHA256 string, nowUTC time.Time) (entity.Receipt, error) {
	ts := nowUTC.UTC()
	row, err := r.queries(ctx).GetActiveReceiptBySHA256(ctx, sqlcgen.GetActiveReceiptBySHA256Params{
		UserID:      userID,
		ImageSha256: imageSHA256,
		NowUtc:      &ts,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Receipt{}, fmt.Errorf("get receipt by sha256: %w", entity.ErrNotFound)
		}
		return entity.Receipt{}, fmt.Errorf("get receipt by sha256: %w", err)
	}
	return toEntityReceipt(row)
}

// UpdateStatus updates a receipt's status scoped strictly to userID.
func (r *ReceiptRepository) UpdateStatus(ctx context.Context, id, userID uuid.UUID, status string) (entity.Receipt, error) {
	row, err := r.queries(ctx).UpdateReceiptStatus(ctx, sqlcgen.UpdateReceiptStatusParams{
		ID:     id,
		UserID: userID,
		Status: status,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Receipt{}, fmt.Errorf("update receipt status: %w", entity.ErrNotFound)
		}
		return entity.Receipt{}, fmt.Errorf("update receipt status: %w", err)
	}
	return toEntityReceipt(row)
}

// ListExpired returns up to limit unconfirmed receipts whose expires_at is at or before nowUTC.
func (r *ReceiptRepository) ListExpired(ctx context.Context, nowUTC time.Time, limit int32) ([]entity.Receipt, error) {
	ts := nowUTC.UTC()
	rows, err := r.queries(ctx).ListExpiredReceipts(ctx, sqlcgen.ListExpiredReceiptsParams{
		NowUtc:     &ts,
		BatchLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list expired receipts: %w", err)
	}
	out := make([]entity.Receipt, len(rows))
	for i, row := range rows {
		rec, convErr := toEntityReceipt(row)
		if convErr != nil {
			return nil, convErr
		}
		out[i] = rec
	}
	return out, nil
}

// Expire transitions an unconfirmed expired receipt owned by userID to status 'expired'.
func (r *ReceiptRepository) Expire(ctx context.Context, id, userID uuid.UUID, nowUTC time.Time) (entity.Receipt, error) {
	ts := nowUTC.UTC()
	row, err := r.queries(ctx).ExpireReceipt(ctx, sqlcgen.ExpireReceiptParams{
		ID:     id,
		UserID: userID,
		NowUtc: &ts,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Receipt{}, fmt.Errorf("expire receipt: %w", entity.ErrNotFound)
		}
		return entity.Receipt{}, fmt.Errorf("expire receipt: %w", err)
	}
	return toEntityReceipt(row)
}

type jsonbField[T any] struct {
	Value      T       `json:"value"`
	Confidence float64 `json:"confidence"`
}

type jsonbDraft struct {
	Provider          string              `json:"provider"`
	Amount            jsonbField[*string] `json:"amount"`
	OccurredAt        jsonbField[*string] `json:"occurred_at"`
	Merchant          jsonbField[*string] `json:"merchant"`
	SuggestedCategory jsonbField[*string] `json:"suggested_category"`
	Warnings          []string            `json:"warnings,omitempty"`
}

func marshalReceiptDraftJSONB(d *entity.ReceiptDraft) ([]byte, error) {
	if d == nil {
		return nil, nil
	}

	payload := jsonbDraft{
		Provider:          d.Provider,
		Warnings:          d.Warnings,
		Amount:            jsonbField[*string]{Confidence: d.Amount.Confidence},
		OccurredAt:        jsonbField[*string]{Confidence: d.OccurredAt.Confidence},
		Merchant:          jsonbField[*string]{Confidence: d.Merchant.Confidence},
		SuggestedCategory: jsonbField[*string]{Confidence: d.SuggestedCategory.Confidence},
	}

	if d.Amount.Value.IsPositive() {
		s := d.Amount.Value.StringFixed(2)
		payload.Amount.Value = &s
	}
	if !d.OccurredAt.Value.IsZero() {
		s := d.OccurredAt.Value.UTC().Format(time.RFC3339)
		payload.OccurredAt.Value = &s
	}
	if d.Merchant.Value != "" {
		s := d.Merchant.Value
		payload.Merchant.Value = &s
	}
	if d.SuggestedCategory.Value != uuid.Nil {
		s := d.SuggestedCategory.Value.String()
		payload.SuggestedCategory.Value = &s
	}

	return json.Marshal(payload)
}

func unmarshalReceiptDraftJSONB(raw []byte, rawText *string) (*entity.ReceiptDraft, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var payload jsonbDraft
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("unmarshal receipt draft jsonb: %w", err)
	}

	out := &entity.ReceiptDraft{
		Provider:          payload.Provider,
		Warnings:          payload.Warnings,
		Amount:            entity.Field[decimal.Decimal]{Confidence: payload.Amount.Confidence},
		OccurredAt:        entity.Field[time.Time]{Confidence: payload.OccurredAt.Confidence},
		Merchant:          entity.Field[string]{Confidence: payload.Merchant.Confidence},
		SuggestedCategory: entity.Field[uuid.UUID]{Confidence: payload.SuggestedCategory.Confidence},
	}
	if rawText != nil {
		out.RawText = *rawText
	}

	if payload.Amount.Value != nil {
		amt, err := decimal.NewFromString(*payload.Amount.Value)
		if err != nil {
			return nil, fmt.Errorf("parse stored draft amount: %w", err)
		}
		out.Amount.Value = amt
	}
	if payload.OccurredAt.Value != nil {
		ts, err := time.Parse(time.RFC3339, *payload.OccurredAt.Value)
		if err != nil {
			return nil, fmt.Errorf("parse stored draft timestamp: %w", err)
		}
		out.OccurredAt.Value = ts.UTC()
	}
	if payload.Merchant.Value != nil {
		out.Merchant.Value = *payload.Merchant.Value
	}
	if payload.SuggestedCategory.Value != nil {
		id, err := uuid.Parse(*payload.SuggestedCategory.Value)
		if err != nil {
			return nil, fmt.Errorf("parse stored draft category uuid: %w", err)
		}
		out.SuggestedCategory.Value = id
	}

	return out, nil
}

func toEntityReceipt(row sqlcgen.Receipt) (entity.Receipt, error) {
	draft, err := unmarshalReceiptDraftJSONB(row.Parsed, row.RawText)
	if err != nil {
		return entity.Receipt{}, err
	}
	return entity.Receipt{
		ID:           row.ID,
		UserID:       row.UserID,
		StorageKey:   row.StorageKey,
		ImageSHA256:  row.ImageSha256,
		MIMEType:     row.MimeType,
		SizeBytes:    row.SizeBytes,
		Status:       row.Status,
		Extractor:    row.Extractor,
		RawText:      row.RawText,
		Draft:        draft,
		ErrorMessage: row.ErrorMessage,
		CreatedAt:    row.CreatedAt,
		ExpiresAt:    row.ExpiresAt,
	}, nil
}
