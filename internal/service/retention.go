package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/entity"
)

const (
	defaultRetentionBatchSize = int32(100)
	// Keep recently revoked tokens briefly so refresh-token reuse detection stays effective.
	defaultRevokedTokenGrace = 7 * 24 * time.Hour
)

// ExpiredReceiptStore lists and marks expired unconfirmed receipts.
type ExpiredReceiptStore interface {
	ListExpired(ctx context.Context, nowUTC time.Time, limit int32) ([]entity.Receipt, error)
	Expire(ctx context.Context, id, userID uuid.UUID, nowUTC time.Time) (entity.Receipt, error)
}

// ExpiredRefreshTokenStore deletes stale expired and long-revoked refresh tokens.
type ExpiredRefreshTokenStore interface {
	DeleteExpired(ctx context.Context, nowUTC, revokedBefore time.Time) (int64, error)
}

// ObjectDeleter deletes stored receipt files from object storage.
type ObjectDeleter interface {
	Delete(ctx context.Context, key string) error
}

// RetentionReport summarizes the outcome of a single retention cleanup pass.
type RetentionReport struct {
	ExpiredReceipts int
	DeletedTokens   int64
	FailedReceipts  int
}

// RetentionServiceDeps groups dependencies for NewRetentionService.
type RetentionServiceDeps struct {
	Receipts      ExpiredReceiptStore
	RefreshTokens ExpiredRefreshTokenStore
	Storage       ObjectDeleter
	Clock         Clock
	Logger        *slog.Logger
	BatchSize     int32
	RevokedGrace  time.Duration
}

// RetentionService cleans up expired unconfirmed receipts (plus stored files) and stale refresh tokens.
type RetentionService struct {
	receipts      ExpiredReceiptStore
	refreshTokens ExpiredRefreshTokenStore
	storage       ObjectDeleter
	clock         Clock
	logger        *slog.Logger
	batchSize     int32
	revokedGrace  time.Duration
}

// NewRetentionService constructs a RetentionService.
func NewRetentionService(deps RetentionServiceDeps) *RetentionService {
	batch := deps.BatchSize
	if batch <= 0 {
		batch = defaultRetentionBatchSize
	}
	grace := deps.RevokedGrace
	if grace <= 0 {
		grace = defaultRevokedTokenGrace
	}
	return &RetentionService{
		receipts:      deps.Receipts,
		refreshTokens: deps.RefreshTokens,
		storage:       deps.Storage,
		clock:         deps.Clock,
		logger:        deps.Logger,
		batchSize:     batch,
		revokedGrace:  grace,
	}
}

// RunOnce executes one bounded cleanup sweep for expired receipts and stale refresh tokens.
func (s *RetentionService) RunOnce(ctx context.Context) (RetentionReport, error) {
	var report RetentionReport
	now := s.clock.Now().UTC()

	expired, err := s.receipts.ListExpired(ctx, now, s.batchSize)
	if err != nil {
		return report, fmt.Errorf("list expired receipts: %w", err)
	}

	for _, rec := range expired {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		// Delete the file before marking expired so a failed DB write stays retryable (storage Delete is idempotent).
		if err := s.storage.Delete(ctx, rec.StorageKey); err != nil {
			report.FailedReceipts++
			s.logWarn(ctx, "failed to delete expired receipt file", slog.String("receipt_id", rec.ID.String()), slog.String("error", err.Error()))
			continue
		}
		if _, err := s.receipts.Expire(ctx, rec.ID, rec.UserID, now); err != nil {
			if errors.Is(err, entity.ErrNotFound) {
				continue
			}
			report.FailedReceipts++
			s.logWarn(ctx, "failed to mark receipt expired", slog.String("receipt_id", rec.ID.String()), slog.String("error", err.Error()))
			continue
		}
		report.ExpiredReceipts++
	}

	deletedTokens, err := s.refreshTokens.DeleteExpired(ctx, now, now.Add(-s.revokedGrace))
	if err != nil {
		return report, fmt.Errorf("delete expired refresh tokens: %w", err)
	}
	report.DeletedTokens = deletedTokens

	return report, nil
}

func (s *RetentionService) logWarn(ctx context.Context, msg string, attrs ...any) {
	if s.logger != nil {
		s.logger.WarnContext(ctx, msg, attrs...)
	}
}
