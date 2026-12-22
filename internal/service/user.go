package service

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
)

// UserPurger permanently deletes all database records belonging to a user.
type UserPurger interface {
	PurgeByUserID(ctx context.Context, userID uuid.UUID) (storageKeys []string, deleted bool, err error)
}

// UserService implements user lifecycle operations such as UU PDP data erasure.
type UserService struct {
	txMgr   TxManager
	purger  UserPurger
	storage ObjectDeleter
	logger  *slog.Logger
}

// NewUserService constructs a UserService.
func NewUserService(txMgr TxManager, purger UserPurger, storage ObjectDeleter, logger *slog.Logger) *UserService {
	return &UserService{
		txMgr:   txMgr,
		purger:  purger,
		storage: storage,
		logger:  logger,
	}
}

// DeleteAccount permanently erases all database records and stored receipt files owned by userID.
// Storage deletion runs after commit so transient storage failures never roll back database erasure.
func (s *UserService) DeleteAccount(ctx context.Context, userID uuid.UUID) error {
	if userID == uuid.Nil {
		return apperror.Unauthenticated("Authentication required")
	}

	var (
		storageKeys []string
		deleted     bool
	)

	err := s.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		keys, ok, purgeErr := s.purger.PurgeByUserID(txCtx, userID)
		if purgeErr != nil {
			return apperror.Internal(purgeErr)
		}
		storageKeys = keys
		deleted = ok
		return nil
	})
	if err != nil {
		return err
	}
	if !deleted {
		return apperror.NotFound("User not found")
	}

	if s.storage != nil {
		for _, key := range storageKeys {
			if delErr := s.storage.Delete(ctx, key); delErr != nil && s.logger != nil {
				s.logger.WarnContext(ctx, "failed to delete user receipt file during erasure",
					slog.String("user_id", userID.String()),
					slog.String("error", delErr.Error()),
				)
			}
		}
	}

	return nil
}
