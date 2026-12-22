package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/platform/database"
	"github.com/ilota/beduwit-api/internal/repository/postgres/sqlcgen"
)

// RefreshTokenRepository persists and revokes hashed refresh tokens in PostgreSQL.
type RefreshTokenRepository struct {
	pool *pgxpool.Pool
}

// NewRefreshTokenRepository constructs a RefreshTokenRepository backed by pool.
func NewRefreshTokenRepository(pool *pgxpool.Pool) *RefreshTokenRepository {
	return &RefreshTokenRepository{pool: pool}
}

func (r *RefreshTokenRepository) queries(ctx context.Context) *sqlcgen.Queries {
	return sqlcgen.New(database.FromContext(ctx, r.pool))
}

// Create inserts a new hashed refresh token row.
func (r *RefreshTokenRepository) Create(ctx context.Context, tok entity.RefreshToken) (entity.RefreshToken, error) {
	row, err := r.queries(ctx).CreateRefreshToken(ctx, sqlcgen.CreateRefreshTokenParams{
		ID:        tok.ID,
		UserID:    tok.UserID,
		TokenHash: tok.TokenHash,
		FamilyID:  tok.FamilyID,
		ExpiresAt: tok.ExpiresAt,
		UserAgent: tok.UserAgent,
		CreatedAt: tok.CreatedAt,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return entity.RefreshToken{}, fmt.Errorf("create refresh token: %w", entity.ErrConflict)
		}
		return entity.RefreshToken{}, fmt.Errorf("create refresh token: %w", err)
	}
	return toEntityRefreshToken(row), nil
}

// GetByHashForUpdate locks and returns the refresh token row matching tokenHash.
func (r *RefreshTokenRepository) GetByHashForUpdate(ctx context.Context, tokenHash string) (entity.RefreshToken, error) {
	row, err := r.queries(ctx).GetRefreshTokenByHashForUpdate(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.RefreshToken{}, fmt.Errorf("get refresh token for update: %w", entity.ErrNotFound)
		}
		return entity.RefreshToken{}, fmt.Errorf("get refresh token for update: %w", err)
	}
	return toEntityRefreshToken(row), nil
}

// RevokeByID marks a single refresh token as revoked if still active.
func (r *RefreshTokenRepository) RevokeByID(ctx context.Context, id uuid.UUID, revokedAt time.Time) error {
	ts := revokedAt.UTC()
	if err := r.queries(ctx).RevokeRefreshTokenByID(ctx, sqlcgen.RevokeRefreshTokenByIDParams{
		ID:        id,
		RevokedAt: &ts,
	}); err != nil {
		return fmt.Errorf("revoke refresh token by id: %w", err)
	}
	return nil
}

// RevokeFamily revokes every active refresh token in familyID (used on reuse detection).
func (r *RefreshTokenRepository) RevokeFamily(ctx context.Context, familyID uuid.UUID, revokedAt time.Time) error {
	ts := revokedAt.UTC()
	if err := r.queries(ctx).RevokeRefreshTokenFamily(ctx, sqlcgen.RevokeRefreshTokenFamilyParams{
		FamilyID:  familyID,
		RevokedAt: &ts,
	}); err != nil {
		return fmt.Errorf("revoke refresh token family: %w", err)
	}
	return nil
}

// RevokeFamilyByHashForUser revokes the rotation family associated with tokenHash only if owned by userID.
func (r *RefreshTokenRepository) RevokeFamilyByHashForUser(ctx context.Context, userID uuid.UUID, tokenHash string, revokedAt time.Time) error {
	ts := revokedAt.UTC()
	if err := r.queries(ctx).RevokeFamilyByTokenHashForUser(ctx, sqlcgen.RevokeFamilyByTokenHashForUserParams{
		RevokedAt: &ts,
		UserID:    userID,
		TokenHash: tokenHash,
	}); err != nil {
		return fmt.Errorf("revoke family by token hash for user: %w", err)
	}
	return nil
}

// RevokeAllForUser revokes all active refresh tokens owned by userID.
func (r *RefreshTokenRepository) RevokeAllForUser(ctx context.Context, userID uuid.UUID, revokedAt time.Time) error {
	ts := revokedAt.UTC()
	if err := r.queries(ctx).RevokeAllUserRefreshTokens(ctx, sqlcgen.RevokeAllUserRefreshTokensParams{
		UserID:    userID,
		RevokedAt: &ts,
	}); err != nil {
		return fmt.Errorf("revoke all user refresh tokens: %w", err)
	}
	return nil
}

// DeleteExpired removes refresh tokens that are past expires_at or were revoked at or before revokedBefore.
func (r *RefreshTokenRepository) DeleteExpired(ctx context.Context, nowUTC, revokedBefore time.Time) (int64, error) {
	rb := revokedBefore.UTC()
	n, err := r.queries(ctx).DeleteExpiredRefreshTokens(ctx, sqlcgen.DeleteExpiredRefreshTokensParams{
		NowUtc:        nowUTC.UTC(),
		RevokedBefore: &rb,
	})
	if err != nil {
		return 0, fmt.Errorf("delete expired refresh tokens: %w", err)
	}
	return n, nil
}

func toEntityRefreshToken(row sqlcgen.RefreshToken) entity.RefreshToken {
	return entity.RefreshToken{
		ID:        row.ID,
		UserID:    row.UserID,
		TokenHash: row.TokenHash,
		FamilyID:  row.FamilyID,
		ExpiresAt: row.ExpiresAt,
		RevokedAt: row.RevokedAt,
		UserAgent: row.UserAgent,
		CreatedAt: row.CreatedAt,
	}
}
